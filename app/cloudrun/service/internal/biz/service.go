package biz

import (
	"context"
	"errors"
	"fmt"

	cloudrunv1 "github.com/HoronLee/plateau/api/gen/go/plateau/cloudrun/v1"
	locationv1 "github.com/HoronLee/plateau/api/gen/go/plateau/location/v1"
	conf "github.com/HoronLee/plateau/app/cloudrun/service/internal/conf/gen"
	corecrud "github.com/Servora-Kit/servora/crud"
)

// ServiceRepo abstracts PostgreSQL catalog persistence and regional Knative / Kubernetes Secret orchestration.
type ServiceRepo interface {
	HasLocation(locationID string) bool
	CreateCatalog(ctx context.Context, name cloudrunv1.ServiceName, spec *cloudrunv1.Service) (*cloudrunv1.Service, error)
	GetCatalog(ctx context.Context, name cloudrunv1.ServiceName) (*cloudrunv1.Service, error)
	UpdateCatalog(ctx context.Context, uid, displayName string, description *string, newEtag string) (*cloudrunv1.Service, error)
	DeleteCatalog(ctx context.Context, uid string) error
	ListServices(ctx context.Context, locName locationv1.LocationName, query corecrud.ListQuery) (corecrud.ListResult[*cloudrunv1.Service], error)
	DeployRuntime(ctx context.Context, name cloudrunv1.ServiceName, catalog, spec *cloudrunv1.Service) (*cloudrunv1.Service, error)
	GetRuntime(ctx context.Context, name cloudrunv1.ServiceName, catalog *cloudrunv1.Service) (*cloudrunv1.Service, error)
	UpdateRuntime(ctx context.Context, name cloudrunv1.ServiceName, current *cloudrunv1.Service, plan ServiceUpdatePlan) (*cloudrunv1.Service, error)
	DeleteRuntime(ctx context.Context, name cloudrunv1.ServiceName, uid string) error
	ListServiceEvents(ctx context.Context, name cloudrunv1.ServiceName, uid string, query EventListQuery) (EventPage, error)
}

// EventListQuery carries validated event filter and pagination parameters into biz and data.
type EventListQuery struct {
	PageSize  int32
	PageToken string
	Filter    string
}

// EventPage carries a paginated slice of domain ServiceEvent items.
type EventPage struct {
	Events        []*cloudrunv1.ServiceEvent
	NextPageToken string
}

// ServiceUsecase coordinates CloudRun Service lifecycle, validation guardrails, and cross-system consistency.
type ServiceUsecase struct {
	repo ServiceRepo
	cfg  *conf.Cloudrun
}

// NewServiceUsecase constructs ServiceUsecase.
func NewServiceUsecase(repo ServiceRepo, cfg *conf.Cloudrun) (*ServiceUsecase, error) {
	if repo == nil {
		return nil, fmt.Errorf("cloudrun service usecase: repo is nil")
	}
	normCfg, err := NormalizeConfig(cfg)
	if err != nil {
		return nil, err
	}
	return &ServiceUsecase{repo: repo, cfg: normCfg}, nil
}

// CreateService persists the catalog reservation first and rolls it back if runtime deployment fails.
func (uc *ServiceUsecase) CreateService(
	ctx context.Context,
	name cloudrunv1.ServiceName,
	prepared corecrud.PreparedCreate[*cloudrunv1.Service],
) (*cloudrunv1.Service, error) {
	if err := ValidateServiceID(name.Service); err != nil {
		return nil, err
	}
	if !uc.repo.HasLocation(name.Location) {
		return nil, ErrLocationNotFound
	}
	spec, err := normalizeAndValidateCreateSpec(uc.cfg, name, prepared.Resource())
	if err != nil {
		return nil, err
	}
	uid, err := corecrud.NewUUIDv7()
	if err != nil {
		return nil, err
	}
	etag, err := corecrud.NewETag()
	if err != nil {
		return nil, err
	}
	spec.Name = name.MustFormat()
	spec.Uid = uid
	spec.Etag = etag

	catalog, err := uc.repo.CreateCatalog(ctx, name, spec)
	if err != nil {
		return nil, err
	}

	deployed, err := uc.repo.DeployRuntime(ctx, name, catalog, spec)
	if err != nil {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackCleanupTimeout)
		defer cancel()
		if cleanupErr := uc.repo.DeleteRuntime(cleanupCtx, name, catalog.GetUid()); cleanupErr == nil || errors.Is(cleanupErr, ErrConflict) {
			_ = uc.repo.DeleteCatalog(cleanupCtx, catalog.GetUid())
		}
		return nil, err
	}
	return deployed, nil
}

// GetService returns one CloudRun Service merged with live regional reconciliation status.
func (uc *ServiceUsecase) GetService(ctx context.Context, name cloudrunv1.ServiceName) (*cloudrunv1.Service, error) {
	catalog, err := uc.repo.GetCatalog(ctx, name)
	if err != nil {
		return nil, err
	}
	return uc.repo.GetRuntime(ctx, name, catalog)
}

// ListServices paginates CloudRun services within one location or across all project locations ("-").
func (uc *ServiceUsecase) ListServices(
	ctx context.Context,
	locName locationv1.LocationName,
	query corecrud.ListQuery,
) (corecrud.ListResult[*cloudrunv1.Service], error) {
	return uc.repo.ListServices(ctx, locName, query)
}

// UpdateService applies partial configuration, secret, or traffic updates with ETag concurrency control.
func (uc *ServiceUsecase) UpdateService(
	ctx context.Context,
	name cloudrunv1.ServiceName,
	prepared corecrud.PreparedUpdate[*cloudrunv1.Service],
) (*cloudrunv1.Service, error) {
	catalog, err := uc.repo.GetCatalog(ctx, name)
	if err != nil {
		return nil, err
	}
	if expected := prepared.Etag(); expected != "" && catalog.GetEtag() != expected {
		return nil, ErrEtagMismatch
	}
	current, err := uc.repo.GetRuntime(ctx, name, catalog)
	if err != nil {
		return nil, err
	}
	newEtag, err := corecrud.NewETag()
	if err != nil {
		return nil, err
	}
	plan, err := buildAndValidateUpdatePlan(uc.cfg, name, current, prepared, newEtag)
	if err != nil {
		return nil, err
	}

	runtimeChanged := plan.IngressUpdated || plan.RegistryUpdated || plan.TemplateUpdated || plan.TrafficUpdated
	var updatedRuntime *cloudrunv1.Service
	catalogCtx := ctx
	if runtimeChanged {
		updatedRuntime, err = uc.repo.UpdateRuntime(ctx, name, current, plan)
		if err != nil {
			return nil, err
		}
		var cancel context.CancelFunc
		catalogCtx, cancel = context.WithTimeout(context.WithoutCancel(ctx), rollbackCleanupTimeout)
		defer cancel()
	} else {
		updatedRuntime = current
	}

	updatedCatalog, err := uc.repo.UpdateCatalog(catalogCtx, catalog.GetUid(), plan.DisplayName, plan.Description, newEtag)
	if err != nil && runtimeChanged && !errors.Is(err, ErrNotFound) {
		updatedCatalog, err = uc.repo.UpdateCatalog(catalogCtx, catalog.GetUid(), plan.DisplayName, plan.Description, newEtag)
	}
	if err != nil {
		return nil, err
	}
	updatedRuntime.DisplayName = updatedCatalog.DisplayName
	updatedRuntime.Description = updatedCatalog.Description
	updatedRuntime.Etag = updatedCatalog.GetEtag()
	updatedRuntime.UpdateTime = updatedCatalog.GetUpdateTime()
	return updatedRuntime, nil
}

// DeleteService idempotently deletes remote Knative/Secret resources first and then hard-deletes the PG catalog row.
func (uc *ServiceUsecase) DeleteService(
	ctx context.Context,
	name cloudrunv1.ServiceName,
	etag string,
	allowMissing bool,
) error {
	catalog, err := uc.repo.GetCatalog(ctx, name)
	if err != nil {
		if errors.Is(err, ErrNotFound) && allowMissing {
			return nil
		}
		return err
	}
	if etag != "" && catalog.GetEtag() != etag {
		return ErrEtagMismatch
	}
	if err := uc.repo.DeleteRuntime(ctx, name, catalog.GetUid()); err != nil {
		return err
	}
	if err := uc.repo.DeleteCatalog(ctx, catalog.GetUid()); err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	return nil
}

// ListServiceEvents scopes the event cursor to a particular catalog incarnation.
func (uc *ServiceUsecase) ListServiceEvents(ctx context.Context, name cloudrunv1.ServiceName, query EventListQuery) (EventPage, error) {
	if query.PageSize < 0 || query.PageSize > 1000 {
		return EventPage{}, InvalidSpecf("invalid event page_size")
	}
	if query.PageSize == 0 {
		query.PageSize = DefaultEventPageSize
	}
	catalog, err := uc.repo.GetCatalog(ctx, name)
	if err != nil {
		return EventPage{}, err
	}
	return uc.repo.ListServiceEvents(ctx, name, catalog.GetUid(), query)
}
