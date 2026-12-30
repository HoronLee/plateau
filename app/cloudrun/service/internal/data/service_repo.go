package data

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"time"

	cloudrunv1 "github.com/HoronLee/plateau/api/gen/go/plateau/cloudrun/v1"
	locationv1 "github.com/HoronLee/plateau/api/gen/go/plateau/location/v1"
	"github.com/HoronLee/plateau/app/cloudrun/service/internal/biz"
	entmodel "github.com/HoronLee/plateau/app/cloudrun/service/internal/data/ent"
	"github.com/HoronLee/plateau/app/cloudrun/service/internal/data/ent/service"
	"github.com/HoronLee/plateau/infra/k8s"
	"github.com/HoronLee/plateau/internal/ns"
	corecrud "github.com/Servora-Kit/servora/crud"
	crudmapper "github.com/Servora-Kit/servora/crud/mapper"
	entcrud "github.com/Servora-Kit/servora/infra/entgo/crud"
	"go.einride.tech/aip/resourcename"
	"golang.org/x/sync/errgroup"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	servingv1 "knative.dev/serving/pkg/apis/serving/v1"
	servingclient "knative.dev/serving/pkg/client/clientset/versioned/typed/serving/v1"
)

type serviceRepo struct {
	data       *Data
	listFields *entcrud.ListFields[*entmodel.Service]
	mapper     *crudmapper.ResourceMapper[*cloudrunv1.Service, entmodel.Service]
}

// NewServiceRepo constructs biz.ServiceRepo backed by Ent PostgreSQL catalog and regional Knative clusters.
func NewServiceRepo(data *Data) (biz.ServiceRepo, error) {
	if data == nil {
		return nil, fmt.Errorf("cloudrun service repo: data is nil")
	}
	listFields, err := entcrud.NewListFields[*entmodel.Service](
		entcrud.Columns(service.ValidColumn),
		entcrud.Bind(cloudrunv1.ServiceFields.DisplayName, service.FieldDisplayName).Filter().Order(),
		entcrud.Bind(cloudrunv1.ServiceFields.CreateTime, service.FieldCreateTime).Filter().Order(),
		entcrud.Bind(cloudrunv1.ServiceFields.UpdateTime, service.FieldUpdateTime).Filter().Order(),
		entcrud.DefaultOrder(cloudrunv1.ServiceFields.CreateTime, corecrud.OrderDescending),
		entcrud.CursorKey[string](service.FieldID, corecrud.OrderAscending),
	)
	if err != nil {
		return nil, fmt.Errorf("build CloudRun Service ListFields: %w", err)
	}
	mapper, err := crudmapper.NewResourceMapper[*cloudrunv1.Service, entmodel.Service](
		crudmapper.WithFieldMapping("ID", cloudrunv1.ServiceFields.Uid),
		crudmapper.WithResourceName(func(po *entmodel.Service) (string, error) {
			return cloudrunv1.NewServiceName(po.ProjectID, po.LocationID, po.ServiceID).Format()
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("build CloudRun Service ResourceMapper: %w", err)
	}
	return &serviceRepo{
		data:       data,
		listFields: listFields,
		mapper:     mapper,
	}, nil
}

func (r *serviceRepo) HasLocation(locationID string) bool {
	_, ok := r.data.pool.GetLocation(locationID, ns.CloudRun.Product)
	return ok
}

func (r *serviceRepo) CreateCatalog(
	ctx context.Context,
	name cloudrunv1.ServiceName,
	spec *cloudrunv1.Service,
) (*cloudrunv1.Service, error) {
	if _, err := ns.CloudRun.Name(name.Project); err != nil {
		return nil, biz.InvalidSpecf("%v", err)
	}
	builder := r.data.ent.Service.Create().
		SetID(spec.GetUid()).
		SetProjectID(name.Project).
		SetLocationID(name.Location).
		SetServiceID(name.Service).
		SetRouteCode(RouteCode(name.Project, name.Location)).
		SetDisplayName(spec.GetDisplayName()).
		SetEtag(spec.GetEtag())
	if spec.Description != nil && spec.GetDescription() != "" {
		builder.SetDescription(spec.GetDescription())
	}
	saved, err := builder.Save(ctx)
	if entmodel.IsConstraintError(err) {
		duplicate, lookupErr := r.data.ent.Service.Query().Where(
			service.ProjectIDEQ(name.Project),
			service.LocationIDEQ(name.Location),
			service.ServiceIDEQ(name.Service),
		).Exist(ctx)
		if lookupErr != nil {
			return nil, lookupErr
		}
		if !duplicate {
			return nil, errors.Join(biz.ErrConflict, err)
		}
	}
	if err != nil {
		return nil, translateEntError(err)
	}
	return r.mapper.TryToDTO(saved)
}

func (r *serviceRepo) GetCatalog(ctx context.Context, name cloudrunv1.ServiceName) (*cloudrunv1.Service, error) {
	po, err := r.data.ent.Service.Query().
		Where(
			service.ProjectIDEQ(name.Project),
			service.LocationIDEQ(name.Location),
			service.ServiceIDEQ(name.Service),
		).
		Only(ctx)
	if err != nil {
		return nil, translateEntError(err)
	}
	if po.RouteCode != RouteCode(name.Project, name.Location) {
		return nil, fmt.Errorf("%w: catalog route code mismatch", biz.ErrConflict)
	}
	return r.mapper.TryToDTO(po)
}

func (r *serviceRepo) UpdateCatalog(
	ctx context.Context,
	uid, displayName string,
	description *string,
	newEtag string,
) (*cloudrunv1.Service, error) {
	upd := r.data.ent.Service.UpdateOneID(uid).
		SetDisplayName(displayName).
		SetEtag(newEtag).
		SetUpdateTime(time.Now())
	if description == nil {
		upd.ClearDescription()
	} else {
		upd.SetDescription(*description)
	}
	saved, err := upd.Save(ctx)
	if err != nil {
		return nil, translateEntError(err)
	}
	return r.mapper.TryToDTO(saved)
}

func (r *serviceRepo) DeleteCatalog(ctx context.Context, uid string) error {
	return translateEntError(r.data.ent.Service.DeleteOneID(uid).Exec(ctx))
}

func (r *serviceRepo) ListServices(
	ctx context.Context,
	locName locationv1.LocationName,
	query corecrud.ListQuery,
) (corecrud.ListResult[*cloudrunv1.Service], error) {
	q := r.data.ent.Service.Query().Where(service.ProjectIDEQ(locName.Project))
	if locName.Location != resourcename.Wildcard {
		q = q.Where(service.LocationIDEQ(locName.Location))
	}
	scope := []byte("cloudrun.services.v1:" + locName.Project + ":" + locName.Location)

	result, err := entcrud.List(ctx, q, query, r.listFields, scope)
	if err != nil {
		return corecrud.ListResult[*cloudrunv1.Service]{}, translateEntError(err)
	}
	rows := result.Items()
	if len(rows) == 0 {
		return corecrud.MapListResult[*entmodel.Service, *cloudrunv1.Service](result, nil), nil
	}

	catalogDTOs, err := r.mapper.TryToDTOs(rows)
	if err != nil {
		return corecrud.ListResult[*cloudrunv1.Service]{}, err
	}

	byLocation := make(map[string][]int)
	for idx, row := range rows {
		byLocation[row.LocationID] = append(byLocation[row.LocationID], idx)
	}

	enriched := catalogDTOs
	g, groupCtx := errgroup.WithContext(ctx)
	for locID, indices := range byLocation {
		g.Go(func() error {
			region, fetchErr := r.data.existingRegion(groupCtx, locName.Project, locID)
			var runtimeMap map[string]*servingv1.Service
			if fetchErr == nil {
				runtimeMap, fetchErr = r.fetchLocationServices(groupCtx, region, rows, indices)
			}
			code := RouteCode(locName.Project, locID)
			for _, idx := range indices {
				row := rows[idx]
				catalog := catalogDTOs[idx]
				svcName := cloudrunv1.NewServiceName(row.ProjectID, row.LocationID, row.ServiceID)
				svc := runtimeMap[row.ServiceID]
				switch {
				case errors.Is(fetchErr, biz.ErrConflict), row.RouteCode != code,
					svc != nil && (!ownedService(svc, region.space.Name, svcName, row.ID) || svc.DeletionTimestamp != nil):
					enriched[idx] = projectCatalogConditionService(catalog, cloudrunv1.ConditionStatus_CONDITION_STATUS_FALSE,
						"OwnershipConflict", "regional deployment is terminating or its identity no longer matches the catalog")
				case fetchErr != nil && !errors.Is(fetchErr, biz.ErrNotFound):
					enriched[idx] = projectCatalogConditionService(catalog, cloudrunv1.ConditionStatus_CONDITION_STATUS_UNKNOWN,
						"ClusterUnavailable", "regional cluster is temporarily unreachable")
				case svc == nil:
					enriched[idx] = projectCatalogConditionService(catalog, cloudrunv1.ConditionStatus_CONDITION_STATUS_FALSE,
						"ServiceNotFound", "knative service resource is missing in regional cluster")
				default:
					enriched[idx] = projectKnativeService(svcName, catalog, svc, r.data.cfg)
					if err := r.data.enrichDeployment(groupCtx, region, svc, enriched[idx]); err != nil {
						return err
					}
				}
			}
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return corecrud.ListResult[*cloudrunv1.Service]{}, err
	}
	return corecrud.MapListResult(result, enriched), nil
}

func (r *serviceRepo) DeployRuntime(
	ctx context.Context,
	name cloudrunv1.ServiceName,
	catalog, spec *cloudrunv1.Service,
) (*cloudrunv1.Service, error) {
	region, err := r.data.region(name.Location)
	if err != nil {
		return nil, err
	}
	space, err := ns.CloudRun.Ensure(ctx, region.core, name.Project, name.Location)
	if err != nil {
		return nil, translateK8sError(err)
	}
	change := credentialChange{secrets: region.core.CoreV1().Secrets(space.Name), name: name, uid: catalog.GetUid()}
	var refs credentialRefs
	refs.env, err = change.environment(ctx, "", spec.GetTemplate().GetContainer().GetEnv())
	if err != nil {
		return nil, err
	}
	refs.registry, err = change.registry(ctx, "", spec.GetRegistryAuth())
	if err != nil {
		r.discardCredentials(ctx, &change)
		return nil, err
	}
	desired, err := buildKnativeService(space.Name, name, catalog.GetUid(), spec, refs)
	if err != nil {
		r.discardCredentials(ctx, &change)
		return nil, err
	}

	created, err := r.writeService(ctx, region.serving.ServingV1().Services(space.Name), desired, &change)
	if err != nil {
		return nil, err
	}
	return projectKnativeService(name, catalog, created, r.data.cfg), nil
}

func (r *serviceRepo) GetRuntime(
	ctx context.Context,
	name cloudrunv1.ServiceName,
	catalog *cloudrunv1.Service,
) (*cloudrunv1.Service, error) {
	region, knSvc, err := r.data.liveService(ctx, name, catalog.GetUid())
	if err != nil {
		return nil, err
	}
	out := projectKnativeService(name, catalog, knSvc, r.data.cfg)
	if err := r.data.enrichDeployment(ctx, region, knSvc, out); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *serviceRepo) UpdateRuntime(
	ctx context.Context,
	name cloudrunv1.ServiceName,
	current *cloudrunv1.Service,
	plan biz.ServiceUpdatePlan,
) (*cloudrunv1.Service, error) {
	region, existing, err := r.data.liveService(ctx, name, current.GetUid())
	if err != nil {
		return nil, err
	}
	coreClient, servingClient, space := region.core, region.serving, region.space.Name
	services := servingClient.ServingV1().Services(space)
	if existing.Generation != current.GetGeneration() {
		return nil, biz.ErrConflict
	}

	if plan.TrafficUpdated {
		if err := r.validateTraffic(ctx, servingClient.ServingV1().Revisions(space), existing, plan.Traffic); err != nil {
			return nil, err
		}
	}

	patched := existing.DeepCopy()
	if _, ok := patched.Labels[k8s.MetadataKeyProjectID]; !ok && len(validation.IsValidLabelValue(name.Project)) == 0 {
		patched.Labels[k8s.MetadataKeyProjectID] = name.Project
	}
	if plan.IngressUpdated {
		applyIngressVisibilityLabel(patched.Labels, plan.Ingress)
	}

	change := credentialChange{secrets: coreClient.CoreV1().Secrets(space), name: name, uid: current.GetUid(), service: existing}
	refs := revisionCredentials(&existing.Spec.Template.Spec)
	if plan.EnvUpdated {
		refs.env, err = change.environment(ctx, refs.env, plan.Template.GetContainer().GetEnv())
		if err != nil {
			return nil, err
		}
	}
	if plan.RegistryUpdated {
		refs.registry, err = change.registry(ctx, refs.registry, plan.RegistryAuth)
		if err != nil {
			r.discardCredentials(ctx, &change)
			return nil, err
		}
	}
	if plan.TemplateUpdated {
		template, err := buildKnativeRevisionTemplate(name, plan.Template, refs)
		if err != nil {
			r.discardCredentials(ctx, &change)
			return nil, err
		}
		if patched.Spec.Template.Labels == nil {
			patched.Spec.Template.Labels = template.Labels
		} else {
			maps.Copy(patched.Spec.Template.Labels, template.Labels)
		}
		if patched.Spec.Template.Annotations == nil {
			patched.Spec.Template.Annotations = template.Annotations
		} else {
			maps.Copy(patched.Spec.Template.Annotations, template.Annotations)
		}
		patched.Spec.Template.Spec = template.Spec
	} else if plan.RegistryUpdated {
		patched.Spec.Template.Spec.ImagePullSecrets = refs.pullSecrets()
	}

	if plan.TrafficUpdated {
		patched.Spec.Traffic = buildKnativeTraffic(plan.Traffic)
	}

	if err := change.prepareRetirement(ctx, servingClient.ServingV1().Revisions(space)); err != nil {
		r.discardCredentials(ctx, &change)
		return nil, err
	}
	saved, err := r.writeService(ctx, services, patched, &change)
	if err != nil {
		return nil, err
	}
	return projectKnativeService(name, current, saved, r.data.cfg), nil
}

func (r *serviceRepo) DeleteRuntime(ctx context.Context, name cloudrunv1.ServiceName, uid string) error {
	region, err := r.data.existingRegion(ctx, name.Project, name.Location)
	if errors.Is(err, biz.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	space := region.space.Name
	services := region.serving.ServingV1().Services(space)
	existing, err := services.Get(ctx, name.Service, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return translateK8sError(err)
	}
	if !ownedService(existing, space, name, uid) {
		return fmt.Errorf("%w: Knative Service %s ownership mismatch", biz.ErrConflict, name.Service)
	}
	if err := services.Delete(ctx, name.Service, deleteOptions(existing)); err != nil && !apierrors.IsNotFound(err) {
		return translateK8sError(err)
	}
	return nil
}

func (r *serviceRepo) fetchLocationServices(
	ctx context.Context,
	region *serviceRegion,
	rows []*entmodel.Service,
	indices []int,
) (map[string]*servingv1.Service, error) {
	services := region.serving.ServingV1().Services(region.space.Name)
	out := make(map[string]*servingv1.Service, len(indices))
	if len(indices) == 1 {
		svcID := rows[indices[0]].ServiceID
		knSvc, getErr := services.Get(ctx, svcID, metav1.GetOptions{})
		if apierrors.IsNotFound(getErr) {
			return out, nil
		}
		if getErr != nil {
			return nil, getErr
		}
		out[svcID] = knSvc
		return out, nil
	}

	list, listErr := services.List(ctx, metav1.ListOptions{})
	if apierrors.IsNotFound(listErr) {
		return out, nil
	}
	if listErr != nil {
		return nil, listErr
	}
	for i := range list.Items {
		item := &list.Items[i]
		out[item.Name] = item
	}
	return out, nil
}

func (r *serviceRepo) validateTraffic(ctx context.Context, client servingclient.RevisionInterface, svc *servingv1.Service, traffic []*cloudrunv1.TrafficTarget) error {
	seen := make(map[string]bool)
	for _, target := range traffic {
		id := target.GetRevision()
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		revision, err := client.Get(ctx, id, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return biz.ErrRevisionNotFound
		}
		if err != nil {
			return translateK8sError(err)
		}
		if !ownedRevision(svc, revision) {
			return biz.ErrRevisionNotFound
		}
	}
	return nil
}
