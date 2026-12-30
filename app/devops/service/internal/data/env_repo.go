package data

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	devopsv1 "github.com/HoronLee/plateau/api/gen/go/plateau/devops/v1"
	"github.com/HoronLee/plateau/app/devops/service/internal/biz"
	devopsv1alpha1 "github.com/HoronLee/plateau/controller/api/devops/v1alpha1"
	"github.com/HoronLee/plateau/internal/ns"
	corecrud "github.com/Servora-Kit/servora/crud"
	crudmapper "github.com/Servora-Kit/servora/crud/mapper"
	slicecrud "github.com/Servora-Kit/servora/crud/slice"
	k8scrud "github.com/Servora-Kit/servora/infra/k8s/crud"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"
)

type envRepo struct {
	data       *Data
	specMapper *crudmapper.SpecMapper[*devopsv1.Env, devopsv1alpha1.EnvSpec]
	readMapper *crudmapper.ResourceMapper[*devopsv1.Env, devopsv1alpha1.Env]
	listFields *slicecrud.ListFields[devopsv1alpha1.Env]
}

// NewEnvRepo constructs the stateless Kubernetes-backed EnvRepo.
func NewEnvRepo(d *Data) (biz.EnvRepo, error) {
	if d == nil {
		return nil, fmt.Errorf("devops env repo: data is nil")
	}
	specMapper, err := crudmapper.NewSpecMapper[*devopsv1.Env, devopsv1alpha1.EnvSpec]()
	if err != nil {
		return nil, fmt.Errorf("devops env repo: build SpecMapper: %w", err)
	}
	readMapper, err := crudmapper.NewResourceMapper[*devopsv1.Env, devopsv1alpha1.Env](
		k8scrud.WithObjectMeta[*devopsv1.Env, devopsv1alpha1.Env](func(cr *devopsv1alpha1.Env) int64 {
			return cr.Status.ObservedGeneration
		}),
		devopsConditionStatusOption(),
		crudmapper.WithStructPrefix("Spec", "Status"),
	)
	if err != nil {
		return nil, fmt.Errorf("devops env repo: build ResourceMapper: %w", err)
	}
	listFields, err := slicecrud.NewListFields[devopsv1alpha1.Env](
		slicecrud.Bind(devopsv1.EnvFields.DisplayName, func(cr devopsv1alpha1.Env) string {
			return cr.Spec.DisplayName
		}).Filter().Order(),
		slicecrud.Bind(devopsv1.EnvFields.Location, func(cr devopsv1alpha1.Env) string {
			return cr.Spec.Location
		}).Filter().Order(),
		slicecrud.Bind(devopsv1.EnvFields.CreateTime, func(cr devopsv1alpha1.Env) time.Time {
			return cr.CreationTimestamp.Time
		}).Filter().Order(),
		slicecrud.DefaultOrder[devopsv1alpha1.Env](devopsv1.EnvFields.CreateTime, corecrud.OrderAscending),
		slicecrud.CursorKey("name", corecrud.OrderAscending, func(cr devopsv1alpha1.Env) string {
			return cr.Name
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("devops env repo: build ListFields: %w", err)
	}
	return &envRepo{
		data:       d,
		specMapper: specMapper,
		readMapper: readMapper,
		listFields: listFields,
	}, nil
}

func (r *envRepo) HasLocation(locationID string) bool {
	_, ok := r.data.pool.GetLocation(locationID, ns.DevOps.Product)
	return ok
}

func (r *envRepo) CreateEnv(
	ctx context.Context,
	name devopsv1.EnvName,
	env *devopsv1.Env,
) (*devopsv1.Env, error) {
	ns, err := r.data.ensureProjectNamespace(ctx, name.Project)
	if err != nil {
		return nil, err
	}
	spec, err := r.specMapper.TryToSpec(env)
	if err != nil {
		return nil, biz.InvalidSpecf("encode env spec: %v", err)
	}

	cr := &devopsv1alpha1.Env{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name.Env,
			Namespace: ns,
		},
		Spec: spec,
	}
	if err := k8scrud.Create(ctx, r.data.client, cr); err != nil {
		return nil, translateK8sError(err)
	}
	return r.projectEnv(name.Project, cr, nil)
}

func (r *envRepo) GetEnv(
	ctx context.Context,
	name devopsv1.EnvName,
) (*devopsv1.Env, error) {
	ns, err := r.data.resolveProjectNamespace(ctx, name.Project)
	if err != nil {
		return nil, err
	}
	var cr devopsv1alpha1.Env
	if err := k8scrud.Get(ctx, r.data.client, types.NamespacedName{Namespace: ns, Name: name.Env}, &cr); err != nil {
		return nil, translateK8sError(err)
	}
	refsByEnv, err := r.collectEnvReferences(ctx, ns)
	if err != nil {
		return nil, err
	}
	return r.projectEnv(name.Project, &cr, refsByEnv[cr.Name])
}

func (r *envRepo) ListEnvs(
	ctx context.Context,
	projectID string,
	query corecrud.ListQuery,
) (corecrud.ListResult[*devopsv1.Env], error) {
	ns, err := r.data.resolveProjectNamespace(ctx, projectID)
	if errors.Is(err, biz.ErrNotFound) {
		return emptyListResult[devopsv1alpha1.Env, devopsv1.Env](query, r.listFields, "devops.envs.v1:"+projectID)
	}
	if err != nil {
		return corecrud.ListResult[*devopsv1.Env]{}, err
	}

	var list devopsv1alpha1.EnvList
	result, err := k8scrud.ListNamespace(
		ctx,
		r.data.client,
		ns,
		&list,
		func(l *devopsv1alpha1.EnvList) []devopsv1alpha1.Env { return l.Items },
		query,
		r.listFields,
		[]byte("devops.envs.v1:"+projectID),
	)
	if err != nil {
		return corecrud.ListResult[*devopsv1.Env]{}, translateK8sError(err)
	}

	rawItems := result.Items()
	var refsByEnv map[string][]string
	if len(rawItems) > 0 {
		refsByEnv, err = r.collectEnvReferences(ctx, ns)
		if err != nil {
			return corecrud.ListResult[*devopsv1.Env]{}, err
		}
	}

	dtos := make([]*devopsv1.Env, 0, len(rawItems))
	for i := range rawItems {
		dto, projErr := r.projectEnv(projectID, &rawItems[i], refsByEnv[rawItems[i].Name])
		if projErr != nil {
			return corecrud.ListResult[*devopsv1.Env]{}, projErr
		}
		dtos = append(dtos, dto)
	}
	return corecrud.MapListResult(result, dtos), nil
}

func (r *envRepo) UpdateEnv(
	ctx context.Context,
	name devopsv1.EnvName,
	expectedEtag string,
	desired *devopsv1.Env,
) (*devopsv1.Env, error) {
	ns, err := r.data.resolveProjectNamespace(ctx, name.Project)
	if err != nil {
		return nil, err
	}
	spec, err := r.specMapper.TryToSpec(desired)
	if err != nil {
		return nil, biz.InvalidSpecf("encode env spec: %v", err)
	}

	var cr devopsv1alpha1.Env
	err = k8scrud.Update(
		ctx,
		r.data.client,
		types.NamespacedName{Namespace: ns, Name: name.Env},
		&cr,
		expectedEtag,
		func(obj *devopsv1alpha1.Env) error {
			if !obj.DeletionTimestamp.IsZero() {
				return k8scrud.ErrConflict
			}
			obj.Spec.DisplayName = spec.DisplayName
			return nil
		},
	)
	if err != nil {
		return nil, translateK8sError(err)
	}
	refsByEnv, err := r.collectEnvReferences(ctx, ns)
	if err != nil {
		return nil, err
	}
	return r.projectEnv(name.Project, &cr, refsByEnv[cr.Name])
}

func (r *envRepo) DeleteEnv(
	ctx context.Context,
	name devopsv1.EnvName,
	expectedEtag string,
	allowMissing bool,
) error {
	ns, err := r.data.resolveProjectNamespace(ctx, name.Project)
	if allowMissing && errors.Is(err, biz.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}

	var existing devopsv1alpha1.Env
	if err := k8scrud.Get(ctx, r.data.client, types.NamespacedName{Namespace: ns, Name: name.Env}, &existing); err != nil {
		if allowMissing && errors.Is(err, k8scrud.ErrNotFound) {
			return nil
		}
		return translateK8sError(err)
	}
	if expectedEtag != "" && existing.ResourceVersion != expectedEtag {
		return biz.ErrEtagMismatch
	}
	if len(existing.Status.ReferencedBy) > 0 {
		return fmt.Errorf("%w: env %q is referenced by applications %v", biz.ErrInUse, name.Env, existing.Status.ReferencedBy)
	}

	refsByEnv, err := r.collectEnvReferences(ctx, ns)
	if err != nil {
		return err
	}
	if len(refsByEnv[name.Env]) > 0 {
		return fmt.Errorf("%w: env %q is referenced by applications %v", biz.ErrInUse, name.Env, refsByEnv[name.Env])
	}

	return deleteVerified(ctx, r.data.client, &existing, allowMissing)
}

func (r *envRepo) collectEnvReferences(ctx context.Context, ns string) (map[string][]string, error) {
	var apps devopsv1alpha1.ApplicationList
	if err := r.data.client.List(ctx, &apps, ctrlclient.InNamespace(ns)); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, nil
		}
		return nil, translateK8sError(err)
	}
	out := make(map[string][]string)
	for i := range apps.Items {
		app := &apps.Items[i]
		if !app.DeletionTimestamp.IsZero() || app.Spec.Delivery == nil {
			continue
		}
		for _, target := range app.Spec.Delivery.Targets {
			if target.Env != "" {
				out[target.Env] = append(out[target.Env], app.Name)
			}
		}
	}
	for envName := range out {
		slices.Sort(out[envName])
		out[envName] = slices.Compact(out[envName])
	}
	return out, nil
}

func (r *envRepo) projectEnv(projectID string, cr *devopsv1alpha1.Env, liveRefs []string) (*devopsv1.Env, error) {
	dto, err := r.readMapper.TryToDTO(cr)
	if err != nil {
		return nil, err
	}
	dto.Name = devopsv1.NewEnvName(projectID, cr.Name).MustFormat()
	if dto.TargetNamespace == "" {
		if derived, nsErr := ns.DevOpsCD.Name(projectID, cr.Name); nsErr == nil {
			dto.TargetNamespace = derived
		}
	}
	if len(liveRefs) > 0 {
		dto.ReferencedBy = slices.Clone(liveRefs)
	} else {
		dto.ReferencedBy = nil
	}
	return dto, nil
}
