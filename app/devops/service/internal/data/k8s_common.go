package data

import (
	"context"
	"errors"

	devopsv1 "github.com/HoronLee/plateau/api/gen/go/plateau/devops/v1"
	"github.com/HoronLee/plateau/app/devops/service/internal/biz"
	"github.com/HoronLee/plateau/infra/k8s"
	crudmapper "github.com/Servora-Kit/servora/crud/mapper"
	k8scrud "github.com/Servora-Kit/servora/infra/k8s/crud"
)

const (
	labelManagedBy      = "plateau.dev/managed-by"
	labelConnectionName = "plateau.dev/connection-name"

	annotationDeletePolicy = "devops.plateau.dev/delete-policy"
	deletePolicyCascade    = "cascade"

	secretKeyUsername      = "username"
	secretKeyToken         = "token"
	secretKeyWebhookSecret = "webhookSecret"
)

func (d *Data) ensureProjectNamespace(ctx context.Context, projectID string) (string, error) {
	ns, err := d.pool.EnsureWorkloadNamespace(ctx, biz.DefaultControlLocation, biz.ProductDevOps, projectID)
	if err != nil {
		if errors.Is(err, k8s.ErrNamespaceConflict) {
			return "", errors.Join(biz.ErrConflict, err)
		}
		return "", translateK8sError(err)
	}
	return ns, nil
}

func resolveProjectNamespace(projectID string) (string, error) {
	ns, err := k8s.WorkloadNamespaceName(projectID)
	if err != nil {
		return "", biz.InvalidSpecf("invalid project id %q", projectID)
	}
	return ns, nil
}

func managedRepoSecretName(connID string) string {
	return "devops-repo-" + connID
}

func devopsConditionStatusOption() crudmapper.Option {
	return k8scrud.WithConditionStatus(
		devopsv1.ConditionStatus_CONDITION_STATUS_TRUE,
		devopsv1.ConditionStatus_CONDITION_STATUS_FALSE,
		devopsv1.ConditionStatus_CONDITION_STATUS_UNKNOWN,
		devopsv1.ConditionStatus_CONDITION_STATUS_UNSPECIFIED,
	)
}

func translateK8sError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	classified := k8scrud.ClassifyError(err)
	switch {
	case errors.Is(classified, k8scrud.ErrNotFound):
		return errors.Join(biz.ErrNotFound, err)
	case errors.Is(classified, k8scrud.ErrAlreadyExists):
		return errors.Join(biz.ErrAlreadyExists, err)
	case errors.Is(classified, k8scrud.ErrEtagMismatch):
		return errors.Join(biz.ErrEtagMismatch, err)
	case errors.Is(classified, k8scrud.ErrConflict):
		return errors.Join(biz.ErrConflict, err)
	case errors.Is(classified, k8scrud.ErrInvalid):
		return errors.Join(biz.ErrInvalidSpec, err)
	default:
		return errors.Join(biz.ErrClusterUnavailable, err)
	}
}
