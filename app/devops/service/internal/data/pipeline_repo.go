package data

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	devopsv1 "github.com/HoronLee/plateau/api/gen/go/plateau/devops/v1"
	"github.com/HoronLee/plateau/app/devops/service/internal/biz"
	devopsv1alpha1 "github.com/HoronLee/plateau/controller/api/devops/v1alpha1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"
)

type pipelineRepo struct {
	data    *Data
	rcRepo  biz.RepoConnRepo
	appRepo biz.ApplicationRepo
}

// NewPipelineRepo constructs the stateless Kubernetes-backed PipelineRepo.
func NewPipelineRepo(d *Data, rcRepo biz.RepoConnRepo, appRepo biz.ApplicationRepo) (biz.PipelineRepo, error) {
	if d == nil {
		return nil, fmt.Errorf("devops pipeline repo: data is nil")
	}
	if rcRepo == nil {
		return nil, fmt.Errorf("devops pipeline repo: repo connection repo is nil")
	}
	if appRepo == nil {
		return nil, fmt.Errorf("devops pipeline repo: application repo is nil")
	}
	return &pipelineRepo{
		data:    d,
		rcRepo:  rcRepo,
		appRepo: appRepo,
	}, nil
}

func (r *pipelineRepo) GetRepoConnContext(
	ctx context.Context,
	name devopsv1.RepoConnName,
) (*biz.RepoConnContext, error) {
	dto, ep, _, err := r.rcRepo.GetRepoConnCredentials(ctx, name)
	if err != nil {
		return nil, err
	}
	return &biz.RepoConnContext{
		ConnID:   name.RepoConn,
		Conn:     dto,
		Endpoint: ep,
	}, nil
}

func (r *pipelineRepo) ListProjectRepoConnContexts(
	ctx context.Context,
	projectID string,
) ([]biz.RepoConnContext, error) {
	ns, err := r.data.resolveProjectNamespace(ctx, projectID)
	if errors.Is(err, biz.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var list devopsv1alpha1.RepoConnList
	if err := r.data.client.List(ctx, &list, ctrlclient.InNamespace(ns)); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, nil
		}
		return nil, translateK8sError(err)
	}
	slices.SortFunc(list.Items, func(a, b devopsv1alpha1.RepoConn) int {
		return strings.Compare(a.Name, b.Name)
	})

	concreteRC, _ := r.rcRepo.(*repoConnRepo)
	out := make([]biz.RepoConnContext, 0, len(list.Items))
	for i := range list.Items {
		item := &list.Items[i]
		if !item.DeletionTimestamp.IsZero() {
			continue
		}
		if concreteRC != nil {
			dto, ep, _, projErr := concreteRC.projectRepoConnCredentials(ctx, projectID, item)
			if projErr != nil {
				return nil, projErr
			}
			out = append(out, biz.RepoConnContext{ConnID: item.Name, Conn: dto, Endpoint: ep})
			continue
		}
		rcCtx, err := r.GetRepoConnContext(ctx, devopsv1.NewRepoConnName(projectID, item.Name))
		if err != nil {
			if errors.Is(err, biz.ErrNotFound) {
				continue
			}
			return nil, err
		}
		out = append(out, *rcCtx)
	}
	return out, nil
}

func (r *pipelineRepo) GetApplication(
	ctx context.Context,
	name devopsv1.ApplicationName,
) (*devopsv1.Application, error) {
	return r.appRepo.GetApplication(ctx, name)
}

func (r *pipelineRepo) ListProjectApplications(
	ctx context.Context,
	projectID string,
) ([]*devopsv1.Application, error) {
	ns, err := r.data.resolveProjectNamespace(ctx, projectID)
	if errors.Is(err, biz.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var list devopsv1alpha1.ApplicationList
	if err := r.data.client.List(ctx, &list, ctrlclient.InNamespace(ns)); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, nil
		}
		return nil, translateK8sError(err)
	}
	slices.SortFunc(list.Items, func(a, b devopsv1alpha1.Application) int {
		return strings.Compare(a.Name, b.Name)
	})

	concreteApp, _ := r.appRepo.(*applicationRepo)
	var envsByName map[string]*devopsv1alpha1.Env
	if concreteApp != nil {
		for i := range list.Items {
			if list.Items[i].DeletionTimestamp.IsZero() && list.Items[i].Spec.Delivery != nil && len(list.Items[i].Spec.Delivery.Targets) > 0 {
				envsByName, err = concreteApp.listNamespaceEnvs(ctx, ns)
				if err != nil {
					return nil, err
				}
				break
			}
		}
	}

	out := make([]*devopsv1.Application, 0, len(list.Items))
	for i := range list.Items {
		item := &list.Items[i]
		if !item.DeletionTimestamp.IsZero() {
			continue
		}
		if concreteApp != nil {
			dto, projErr := concreteApp.projectApplication(projectID, item, envsByName)
			if projErr != nil {
				return nil, projErr
			}
			out = append(out, dto)
			continue
		}
		dto, err := r.appRepo.GetApplication(ctx, devopsv1.NewApplicationName(projectID, item.Name))
		if err != nil {
			if errors.Is(err, biz.ErrNotFound) {
				continue
			}
			return nil, err
		}
		out = append(out, dto)
	}
	return out, nil
}
