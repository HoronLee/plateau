package data

import (
	"context"
	"fmt"
	"sync"
	"time"

	cloudrunv1 "github.com/HoronLee/plateau/api/gen/go/plateau/cloudrun/v1"
	locationv1 "github.com/HoronLee/plateau/api/gen/go/plateau/location/v1"
	"github.com/HoronLee/plateau/app/cloudrun/service/internal/biz"
	entmodel "github.com/HoronLee/plateau/app/cloudrun/service/internal/data/ent"
	"github.com/HoronLee/plateau/app/cloudrun/service/internal/data/ent/service"
	"github.com/HoronLee/plateau/infra/k8s"
	corecrud "github.com/Servora-Kit/servora/crud"
	crudmapper "github.com/Servora-Kit/servora/crud/mapper"
	entcrud "github.com/Servora-Kit/servora/infra/entgo/crud"
	"go.einride.tech/aip/resourcename"
	"golang.org/x/sync/errgroup"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	servingv1 "knative.dev/serving/pkg/apis/serving/v1"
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
	_, ok := r.data.pool.GetLocation(locationID, biz.ProductCloudRun)
	return ok
}

func (r *serviceRepo) CreateCatalog(
	ctx context.Context,
	name cloudrunv1.ServiceName,
	spec *cloudrunv1.Service,
) (*cloudrunv1.Service, error) {
	builder := r.data.ent.Service.Create().
		SetID(spec.GetUid()).
		SetProjectID(name.Project).
		SetLocationID(name.Location).
		SetServiceID(name.Service).
		SetDisplayName(spec.GetDisplayName()).
		SetEtag(spec.GetEtag())
	if spec.Description != nil && spec.GetDescription() != "" {
		builder.SetDescription(spec.GetDescription())
	}
	saved, err := builder.Save(ctx)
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

	ns, err := k8s.WorkloadNamespaceName(locName.Project)
	if err != nil {
		return corecrud.ListResult[*cloudrunv1.Service]{}, biz.InvalidSpecf("%v", err)
	}

	byLocation := make(map[string][]int)
	for idx, row := range rows {
		byLocation[row.LocationID] = append(byLocation[row.LocationID], idx)
	}

	enriched := make([]*cloudrunv1.Service, len(rows))
	var mu sync.Mutex
	g, groupCtx := errgroup.WithContext(ctx)
	for locID, indices := range byLocation {
		g.Go(func() error {
			runtimeMap, fetchErr := r.fetchLocationServices(groupCtx, locID, ns, rows, indices)
			mu.Lock()
			defer mu.Unlock()
			for _, idx := range indices {
				row := rows[idx]
				catalog := catalogDTOs[idx]
				if fetchErr != nil {
					enriched[idx] = projectCatalogConditionService(
						catalog,
						cloudrunv1.ConditionStatus_CONDITION_STATUS_UNKNOWN,
						"ClusterUnavailable",
						"regional cluster is temporarily unreachable",
					)
					continue
				}
				if knSvc, ok := runtimeMap[row.ServiceID]; ok {
					svcName := cloudrunv1.NewServiceName(row.ProjectID, row.LocationID, row.ServiceID)
					enriched[idx] = projectKnativeService(svcName, catalog, knSvc, r.data.cfg)
				} else {
					enriched[idx] = projectCatalogConditionService(
						catalog,
						cloudrunv1.ConditionStatus_CONDITION_STATUS_FALSE,
						"ServiceNotFound",
						"knative service resource is missing in regional cluster",
					)
				}
			}
			return nil
		})
	}
	_ = g.Wait()

	return corecrud.MapListResult(result, enriched), nil
}

func (r *serviceRepo) fetchLocationServices(
	ctx context.Context,
	locationID, ns string,
	rows []*entmodel.Service,
	indices []int,
) (map[string]*servingv1.Service, error) {
	_, servingClient, err := r.data.clientsFor(locationID)
	if err != nil {
		return nil, err
	}
	out := make(map[string]*servingv1.Service, len(indices))
	if len(indices) == 1 {
		svcID := rows[indices[0]].ServiceID
		knSvc, getErr := servingClient.ServingV1().Services(ns).Get(ctx, svcID, metav1.GetOptions{})
		if apierrors.IsNotFound(getErr) {
			return out, nil
		}
		if getErr != nil {
			return nil, getErr
		}
		out[svcID] = knSvc
		return out, nil
	}

	list, listErr := servingClient.ServingV1().Services(ns).List(ctx, metav1.ListOptions{})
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

func (r *serviceRepo) DeployRuntime(
	ctx context.Context,
	name cloudrunv1.ServiceName,
	catalog, spec *cloudrunv1.Service,
) (*cloudrunv1.Service, error) {
	ns, err := r.data.pool.EnsureWorkloadNamespace(ctx, name.Location, biz.ProductCloudRun, name.Project)
	if err != nil {
		return nil, translateK8sError(err)
	}
	coreClient, servingClient, err := r.data.clientsFor(name.Location)
	if err != nil {
		return nil, translateK8sError(err)
	}

	desired, err := buildKnativeService(ns, name, catalog.GetUid(), spec)
	if err != nil {
		return nil, err
	}

	if _, err := syncEnvSecret(ctx, coreClient, ns, name, spec.GetTemplate().GetContainer().GetEnv()); err != nil {
		return nil, err
	}
	if spec.GetRegistryAuth() != nil {
		if err := upsertRegistrySecret(ctx, coreClient, ns, name, spec.GetRegistryAuth()); err != nil {
			return nil, err
		}
	}

	created, err := servingClient.ServingV1().Services(ns).Create(ctx, desired, metav1.CreateOptions{})
	if err != nil {
		return nil, translateK8sError(err)
	}
	return projectKnativeService(name, catalog, created, r.data.cfg), nil
}

func (r *serviceRepo) GetRuntime(
	ctx context.Context,
	name cloudrunv1.ServiceName,
	catalog *cloudrunv1.Service,
) (*cloudrunv1.Service, error) {
	ns, err := k8s.WorkloadNamespaceName(name.Project)
	if err != nil {
		return nil, biz.InvalidSpecf("%v", err)
	}
	_, servingClient, err := r.data.clientsFor(name.Location)
	if err != nil {
		return nil, translateK8sError(err)
	}
	knSvc, err := servingClient.ServingV1().Services(ns).Get(ctx, name.Service, metav1.GetOptions{})
	if err != nil {
		return nil, translateK8sError(err)
	}
	return projectKnativeService(name, catalog, knSvc, r.data.cfg), nil
}

func (r *serviceRepo) UpdateRuntime(
	ctx context.Context,
	name cloudrunv1.ServiceName,
	catalog *cloudrunv1.Service,
	plan biz.ServiceUpdatePlan,
) (*cloudrunv1.Service, error) {
	ns, err := k8s.WorkloadNamespaceName(name.Project)
	if err != nil {
		return nil, biz.InvalidSpecf("%v", err)
	}
	coreClient, servingClient, err := r.data.clientsFor(name.Location)
	if err != nil {
		return nil, translateK8sError(err)
	}
	existing, err := servingClient.ServingV1().Services(ns).Get(ctx, name.Service, metav1.GetOptions{})
	if err != nil {
		return nil, translateK8sError(err)
	}

	patched := existing.DeepCopy()
	if patched.Labels == nil {
		patched.Labels = managedObjectLabels(name.Project, name.Service)
	}
	if plan.IngressUpdated {
		applyIngressVisibilityLabel(patched.Labels, plan.Ingress)
	}

	hasRegistry := hasPullSecret(patched.Spec.Template.Spec.ImagePullSecrets, registrySecretName(name.Service))
	if plan.RegistryUpdated {
		if plan.ClearRegistryAuth {
			hasRegistry = false
		} else {
			if err := upsertRegistrySecret(ctx, coreClient, ns, name, plan.RegistryAuth); err != nil {
				return nil, err
			}
			hasRegistry = true
		}
	}

	deleteObsoleteEnvSecret := false
	if plan.TemplateUpdated {
		if plan.EnvUpdated {
			deleteObsoleteEnvSecret, err = syncEnvSecret(ctx, coreClient, ns, name, plan.Template.GetContainer().GetEnv())
			if err != nil {
				return nil, err
			}
		}
		tmplSpec, tmplErr := buildKnativeRevisionTemplate(name, plan.Template, hasRegistry)
		if tmplErr != nil {
			return nil, tmplErr
		}
		patched.Spec.Template = tmplSpec
	} else if plan.RegistryUpdated {
		if hasRegistry {
			patched.Spec.Template.Spec.ImagePullSecrets = []corev1.LocalObjectReference{{Name: registrySecretName(name.Service)}}
		} else {
			patched.Spec.Template.Spec.ImagePullSecrets = nil
		}
	}

	if plan.TrafficUpdated {
		patched.Spec.Traffic = buildKnativeTraffic(plan.Traffic)
	}

	saved, err := servingClient.ServingV1().Services(ns).Update(ctx, patched, metav1.UpdateOptions{})
	if err != nil {
		return nil, translateK8sError(err)
	}

	if deleteObsoleteEnvSecret {
		_ = deleteSecretIfExists(ctx, coreClient, ns, envSecretName(name.Service))
	}
	if plan.RegistryUpdated && plan.ClearRegistryAuth {
		_ = deleteSecretIfExists(ctx, coreClient, ns, registrySecretName(name.Service))
	}

	return projectKnativeService(name, catalog, saved, r.data.cfg), nil
}

func (r *serviceRepo) DeleteRuntime(ctx context.Context, name cloudrunv1.ServiceName) error {
	ns, err := k8s.WorkloadNamespaceName(name.Project)
	if err != nil {
		return biz.InvalidSpecf("%v", err)
	}
	coreClient, servingClient, err := r.data.clientsFor(name.Location)
	if err != nil {
		return translateK8sError(err)
	}
	if delErr := servingClient.ServingV1().Services(ns).Delete(ctx, name.Service, metav1.DeleteOptions{}); delErr != nil && !apierrors.IsNotFound(delErr) {
		return translateK8sError(delErr)
	}
	if err := deleteSecretIfExists(ctx, coreClient, ns, envSecretName(name.Service)); err != nil {
		return err
	}
	return deleteSecretIfExists(ctx, coreClient, ns, registrySecretName(name.Service))
}

func (r *serviceRepo) CleanupRuntime(ctx context.Context, name cloudrunv1.ServiceName) error {
	return r.DeleteRuntime(ctx, name)
}
