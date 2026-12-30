package data

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	devopsv1 "github.com/HoronLee/plateau/api/gen/go/plateau/devops/v1"
	"github.com/HoronLee/plateau/app/devops/service/internal/biz"
	devopsv1alpha1 "github.com/HoronLee/plateau/controller/api/devops/v1alpha1"
	"github.com/HoronLee/plateau/internal/ns"
	corecrud "github.com/Servora-Kit/servora/crud"
	crudmapper "github.com/Servora-Kit/servora/crud/mapper"
	slicecrud "github.com/Servora-Kit/servora/crud/slice"
	k8scrud "github.com/Servora-Kit/servora/infra/k8s/crud"
	"google.golang.org/protobuf/proto"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"
)

type applicationRepo struct {
	data       *Data
	argoBase   string
	specMapper *crudmapper.SpecMapper[*devopsv1.Application, devopsv1alpha1.ApplicationSpec]
	readMapper *crudmapper.ResourceMapper[*devopsv1.Application, devopsv1alpha1.Application]
	listFields *slicecrud.ListFields[devopsv1alpha1.Application]
}

// NewApplicationRepo constructs the stateless Kubernetes-backed ApplicationRepo.
func NewApplicationRepo(d *Data) (biz.ApplicationRepo, error) {
	if d == nil {
		return nil, fmt.Errorf("devops application repo: data is nil")
	}
	specMapper, err := crudmapper.NewSpecMapper[*devopsv1.Application, devopsv1alpha1.ApplicationSpec](
		crudmapper.WithPostToSpecHook(func(_ *devopsv1.Application, spec *devopsv1alpha1.ApplicationSpec) error {
			if spec.Artifact != nil && spec.Artifact.Repo == "" {
				spec.Artifact = nil
			}
			if spec.Delivery != nil && len(spec.Delivery.Targets) == 0 {
				spec.Delivery = nil
			}
			if spec.Delivery != nil {
				for i := range spec.Delivery.Targets {
					if spec.Delivery.Targets[i].AutoSync == nil {
						spec.Delivery.Targets[i].AutoSync = proto.Bool(true)
					}
				}
			}
			return nil
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("devops application repo: build SpecMapper: %w", err)
	}

	argoBase := strings.TrimRight(d.cfg.GetArgocdPublicUrl(), "/")
	registryURL := d.cfg.GetRegistryPublicUrl()
	readMapper, err := crudmapper.NewResourceMapper[*devopsv1.Application, devopsv1alpha1.Application](
		k8scrud.WithObjectMeta[*devopsv1.Application, devopsv1alpha1.Application](func(cr *devopsv1alpha1.Application) int64 {
			return cr.Status.ObservedGeneration
		}),
		devopsConditionStatusOption(),
		crudmapper.WithStructPrefix("Spec", "Status"),
		crudmapper.WithFieldMapping("Status.Targets", devopsv1.ApplicationFields.TargetStatuses),
		crudmapper.WithPostToDTOHook(func(cr *devopsv1alpha1.Application, dto *devopsv1.Application) error {
			if dto.GetArtifact().GetRepo() != "" {
				dto.RegistryUrl = registryURL
			}
			if cr.Spec.Delivery != nil && dto.Delivery != nil {
				for i, target := range dto.Delivery.Targets {
					if target.AutoSync == nil {
						target.AutoSync = proto.Bool(true)
					}
					if i < len(cr.Spec.Delivery.Targets) && cr.Spec.Delivery.Targets[i].AutoSync == nil {
						target.AutoSync = proto.Bool(true)
					}
				}
			}
			return nil
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("devops application repo: build ResourceMapper: %w", err)
	}

	listFields, err := slicecrud.NewListFields[devopsv1alpha1.Application](
		slicecrud.Bind(devopsv1.ApplicationFields.DisplayName, func(cr devopsv1alpha1.Application) string {
			return cr.Spec.DisplayName
		}).Filter().Order(),
		slicecrud.Bind(devopsv1.ApplicationFields.SourceConnRef, func(cr devopsv1alpha1.Application) string {
			if cr.Spec.Source == nil {
				return ""
			}
			return cr.Spec.Source.ConnRef
		}).Filter().Order(),
		slicecrud.Bind(devopsv1.ApplicationFields.SourceContextDir, func(cr devopsv1alpha1.Application) string {
			if cr.Spec.Source == nil {
				return ""
			}
			return cr.Spec.Source.ContextDir
		}).Filter(),
		slicecrud.Bind(devopsv1.ApplicationFields.ArtifactRepo, func(cr devopsv1alpha1.Application) string {
			if cr.Spec.Artifact == nil {
				return ""
			}
			return cr.Spec.Artifact.Repo
		}).Filter().Order(),
		slicecrud.Bind(devopsv1.ApplicationFields.CreateTime, func(cr devopsv1alpha1.Application) time.Time {
			return cr.CreationTimestamp.Time
		}).Filter().Order(),
		slicecrud.DefaultOrder[devopsv1alpha1.Application](devopsv1.ApplicationFields.CreateTime, corecrud.OrderDescending),
		slicecrud.CursorKey("name", corecrud.OrderAscending, func(cr devopsv1alpha1.Application) string {
			return cr.Name
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("devops application repo: build ListFields: %w", err)
	}

	return &applicationRepo{
		data:       d,
		argoBase:   argoBase,
		specMapper: specMapper,
		readMapper: readMapper,
		listFields: listFields,
	}, nil
}

func (r *applicationRepo) EnvExists(ctx context.Context, projectID, envID string) (bool, error) {
	ns, err := r.data.resolveProjectNamespace(ctx, projectID)
	if errors.Is(err, biz.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var env devopsv1alpha1.Env
	if err := r.data.client.Get(ctx, types.NamespacedName{Namespace: ns, Name: envID}, &env); err != nil {
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		return false, translateK8sError(err)
	}
	return env.DeletionTimestamp.IsZero(), nil
}

func (r *applicationRepo) RepoConnExists(ctx context.Context, projectID, connID string) (bool, error) {
	ns, err := r.data.resolveProjectNamespace(ctx, projectID)
	if errors.Is(err, biz.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var conn devopsv1alpha1.RepoConn
	if err := r.data.client.Get(ctx, types.NamespacedName{Namespace: ns, Name: connID}, &conn); err != nil {
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		return false, translateK8sError(err)
	}
	return conn.DeletionTimestamp.IsZero(), nil
}

func (r *applicationRepo) CreateApplication(
	ctx context.Context,
	name devopsv1.ApplicationName,
	app *devopsv1.Application,
) (*devopsv1.Application, error) {
	ns, err := r.data.ensureProjectNamespace(ctx, name.Project)
	if err != nil {
		return nil, err
	}
	spec, err := r.specMapper.TryToSpec(app)
	if err != nil {
		return nil, biz.InvalidSpecf("encode application spec: %v", err)
	}

	cr := &devopsv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name.Application,
			Namespace: ns,
		},
		Spec: spec,
	}
	if err := k8scrud.Create(ctx, r.data.client, cr); err != nil {
		return nil, translateK8sError(err)
	}
	envsByName, err := r.loadEnvsForApp(ctx, ns, cr)
	if err != nil {
		return nil, err
	}
	return r.projectApplication(name.Project, cr, envsByName)
}

func (r *applicationRepo) GetApplication(
	ctx context.Context,
	name devopsv1.ApplicationName,
) (*devopsv1.Application, error) {
	ns, err := r.data.resolveProjectNamespace(ctx, name.Project)
	if err != nil {
		return nil, err
	}

	var cr devopsv1alpha1.Application
	if err := k8scrud.Get(ctx, r.data.client, types.NamespacedName{Namespace: ns, Name: name.Application}, &cr); err != nil {
		return nil, translateK8sError(err)
	}
	envsByName, err := r.loadEnvsForApp(ctx, ns, &cr)
	if err != nil {
		return nil, err
	}
	return r.projectApplication(name.Project, &cr, envsByName)
}

func (r *applicationRepo) ListApplications(
	ctx context.Context,
	projectID string,
	query corecrud.ListQuery,
) (corecrud.ListResult[*devopsv1.Application], error) {
	ns, err := r.data.resolveProjectNamespace(ctx, projectID)
	if errors.Is(err, biz.ErrNotFound) {
		return emptyListResult[devopsv1alpha1.Application, devopsv1.Application](query, r.listFields, "devops.applications.v1:"+projectID)
	}
	if err != nil {
		return corecrud.ListResult[*devopsv1.Application]{}, err
	}

	var list devopsv1alpha1.ApplicationList
	result, err := k8scrud.ListNamespace(
		ctx,
		r.data.client,
		ns,
		&list,
		func(l *devopsv1alpha1.ApplicationList) []devopsv1alpha1.Application { return l.Items },
		query,
		r.listFields,
		[]byte("devops.applications.v1:"+projectID),
	)
	if err != nil {
		return corecrud.ListResult[*devopsv1.Application]{}, translateK8sError(err)
	}

	rawItems := result.Items()
	var envsByName map[string]*devopsv1alpha1.Env
	for i := range rawItems {
		if rawItems[i].Spec.Delivery != nil && len(rawItems[i].Spec.Delivery.Targets) > 0 {
			envsByName, err = r.listNamespaceEnvs(ctx, ns)
			if err != nil {
				return corecrud.ListResult[*devopsv1.Application]{}, err
			}
			break
		}
	}

	dtos := make([]*devopsv1.Application, 0, len(rawItems))
	for i := range rawItems {
		dto, projErr := r.projectApplication(projectID, &rawItems[i], envsByName)
		if projErr != nil {
			return corecrud.ListResult[*devopsv1.Application]{}, projErr
		}
		dtos = append(dtos, dto)
	}
	return corecrud.MapListResult(result, dtos), nil
}

func (r *applicationRepo) UpdateApplication(
	ctx context.Context,
	name devopsv1.ApplicationName,
	expectedEtag string,
	desired *devopsv1.Application,
) (*devopsv1.Application, error) {
	ns, err := r.data.resolveProjectNamespace(ctx, name.Project)
	if err != nil {
		return nil, err
	}
	spec, err := r.specMapper.TryToSpec(desired)
	if err != nil {
		return nil, biz.InvalidSpecf("encode application spec: %v", err)
	}

	var cr devopsv1alpha1.Application
	err = k8scrud.Update(
		ctx,
		r.data.client,
		types.NamespacedName{Namespace: ns, Name: name.Application},
		&cr,
		expectedEtag,
		func(obj *devopsv1alpha1.Application) error {
			if !obj.DeletionTimestamp.IsZero() {
				return k8scrud.ErrConflict
			}
			obj.Spec = spec
			return nil
		},
	)
	if err != nil {
		return nil, translateK8sError(err)
	}
	envsByName, err := r.loadEnvsForApp(ctx, ns, &cr)
	if err != nil {
		return nil, err
	}
	return r.projectApplication(name.Project, &cr, envsByName)
}

func (r *applicationRepo) DeleteApplication(
	ctx context.Context,
	name devopsv1.ApplicationName,
	expectedEtag string,
	allowMissing, cascadeDeleteWorkloads bool,
) error {
	ns, err := r.data.resolveProjectNamespace(ctx, name.Project)
	if allowMissing && errors.Is(err, biz.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}

	var cr devopsv1alpha1.Application
	key := types.NamespacedName{Namespace: ns, Name: name.Application}
	if err := k8scrud.Get(ctx, r.data.client, key, &cr); err != nil {
		if allowMissing && errors.Is(err, k8scrud.ErrNotFound) {
			return nil
		}
		return translateK8sError(err)
	}
	if expectedEtag != "" && cr.ResourceVersion != expectedEtag {
		return biz.ErrEtagMismatch
	}
	if cascadeDeleteWorkloads != (cr.Annotations[devopsv1alpha1.AnnotationDeletePolicy] == devopsv1alpha1.DeletePolicyCascade) {
		if !cr.DeletionTimestamp.IsZero() {
			return biz.ErrConflict
		}
		if cascadeDeleteWorkloads {
			if cr.Annotations == nil {
				cr.Annotations = map[string]string{}
			}
			cr.Annotations[devopsv1alpha1.AnnotationDeletePolicy] = devopsv1alpha1.DeletePolicyCascade
		} else {
			delete(cr.Annotations, devopsv1alpha1.AnnotationDeletePolicy)
		}
		if err := r.data.client.Update(ctx, &cr); err != nil {
			if allowMissing && apierrors.IsNotFound(err) {
				return nil
			}
			return translateK8sError(err)
		}
	}
	return deleteVerified(ctx, r.data.client, &cr, allowMissing)
}

func (r *applicationRepo) loadEnvsForApp(ctx context.Context, ns string, cr *devopsv1alpha1.Application) (map[string]*devopsv1alpha1.Env, error) {
	if cr.Spec.Delivery == nil || len(cr.Spec.Delivery.Targets) == 0 {
		return nil, nil
	}
	return r.listNamespaceEnvs(ctx, ns)
}

func (r *applicationRepo) listNamespaceEnvs(ctx context.Context, ns string) (map[string]*devopsv1alpha1.Env, error) {
	var list devopsv1alpha1.EnvList
	if err := r.data.client.List(ctx, &list, ctrlclient.InNamespace(ns)); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, nil
		}
		return nil, translateK8sError(err)
	}
	out := make(map[string]*devopsv1alpha1.Env, len(list.Items))
	for i := range list.Items {
		out[list.Items[i].Name] = &list.Items[i]
	}
	return out, nil
}

func (r *applicationRepo) projectApplication(
	projectID string,
	cr *devopsv1alpha1.Application,
	envsByName map[string]*devopsv1alpha1.Env,
) (*devopsv1.Application, error) {
	dto, err := r.readMapper.TryToDTO(cr)
	if err != nil {
		return nil, err
	}
	dto.Name = devopsv1.NewApplicationName(projectID, cr.Name).MustFormat()

	if cr.Spec.Delivery != nil && len(cr.Spec.Delivery.Targets) > 0 {
		statusByEnv := make(map[string]*devopsv1.DeliveryTargetStatus, len(dto.TargetStatuses))
		for _, ts := range dto.TargetStatuses {
			if envsByName[ts.GetEnv()] != nil {
				statusByEnv[ts.GetEnv()] = ts
			}
		}
		enriched := make([]*devopsv1.DeliveryTargetStatus, 0, len(cr.Spec.Delivery.Targets))
		for _, target := range cr.Spec.Delivery.Targets {
			ts := statusByEnv[target.Env]
			if ts == nil {
				ts = &devopsv1.DeliveryTargetStatus{Env: target.Env}
			}
			if envCR := envsByName[target.Env]; envCR != nil {
				ts.EnvDisplayName = envCR.Spec.DisplayName
				if ts.Location == "" {
					ts.Location = envCR.Spec.Location
				}
				if ts.TargetNamespace == "" {
					ts.TargetNamespace = envCR.Status.TargetNamespace
				}
			}
			if ts.TargetNamespace == "" {
				if derived, nsErr := ns.DevOpsCD.Name(projectID, target.Env); nsErr == nil {
					ts.TargetNamespace = derived
				}
			}
			if r.argoBase != "" && ts.ArgoApplication != "" {
				ts.ArgoUrl = r.argoBase + "/applications/" + ts.ArgoApplication
			}
			enriched = append(enriched, ts)
		}
		dto.TargetStatuses = enriched
	} else {
		dto.TargetStatuses = nil
	}
	return dto, nil
}
