package data

import (
	"context"
	"errors"

	devopsv1 "github.com/HoronLee/plateau/api/gen/go/plateau/devops/v1"
	"github.com/HoronLee/plateau/app/devops/service/internal/biz"
	"github.com/HoronLee/plateau/infra/k8s"
	"github.com/HoronLee/plateau/internal/ns"
	corecrud "github.com/Servora-Kit/servora/crud"
	crudmapper "github.com/Servora-Kit/servora/crud/mapper"
	slicecrud "github.com/Servora-Kit/servora/crud/slice"
	k8scrud "github.com/Servora-Kit/servora/infra/k8s/crud"
	corev1 "k8s.io/api/core/v1"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"
)

func (d *Data) ensureProjectNamespace(ctx context.Context, projectID string) (string, error) {
	space, err := ns.DevOps.Ensure(ctx, d.control, projectID, "")
	return namespaceName(space, projectID, err)
}

func (d *Data) resolveProjectNamespace(ctx context.Context, projectID string) (string, error) {
	space, err := ns.DevOps.Get(ctx, d.control, projectID, "")
	return namespaceName(space, projectID, err)
}

func (d *Data) ciNamespace(ctx context.Context, projectID string) (string, error) {
	space, err := ns.DevOpsCI.Get(ctx, d.control, projectID, "")
	return namespaceName(space, projectID, err)
}

func namespaceName(space *corev1.Namespace, projectID string, err error) (string, error) {
	if err == nil {
		return space.Name, nil
	}
	if errors.Is(err, k8s.ErrNamespaceConflict) {
		return "", errors.Join(biz.ErrConflict, err)
	}
	if _, invalid := ns.DevOps.Name(projectID); invalid != nil {
		return "", biz.InvalidSpecf("invalid project id %q", projectID)
	}
	return "", translateK8sError(err)
}

func emptyListResult[T any, R any](query corecrud.ListQuery, fields *slicecrud.ListFields[T], scope string) (corecrud.ListResult[*R], error) {
	page, err := slicecrud.List(nil, query, fields, []byte(scope))
	return corecrud.MapListResult(page, []*R(nil)), err
}

// deleteVerified prevents deleting a same-name replacement recreated after the last ownership check.
func deleteVerified(ctx context.Context, cl ctrlclient.Client, obj ctrlclient.Object, allowMissing bool) error {
	uid := obj.GetUID()
	if uid == "" {
		return biz.ErrConflict
	}
	err := cl.Delete(ctx, obj, ctrlclient.Preconditions{UID: &uid})
	if allowMissing {
		err = ctrlclient.IgnoreNotFound(err)
	}
	return translateK8sError(err)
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
