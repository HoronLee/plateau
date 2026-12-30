package devops

import (
	"context"
	"fmt"
	"strings"

	"github.com/HoronLee/plateau/infra/k8s"
	"github.com/HoronLee/plateau/internal/ns"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func argoNamespaceOrDefault(raw string) string {
	if name := strings.TrimSpace(raw); name != "" {
		return name
	}
	return DefaultArgoCDNamespace
}

func platformNamespaceOrDefault(raw string) string {
	if name := strings.TrimSpace(raw); name != "" {
		return name
	}
	return DefaultPlatformNamespace
}

func verifyProjectSpace(ctx context.Context, c client.Client, projectNS string) (*corev1.Namespace, error) {
	var space corev1.Namespace
	if err := c.Get(ctx, client.ObjectKey{Name: projectNS}, &space); err != nil {
		return nil, err
	}
	if err := ns.DevOps.Verify(&space, space.Annotations[k8s.MetadataKeyProjectID], ""); err != nil {
		return nil, err
	}
	return &space, nil
}

// verifyOwner checks the source incarnation UID and expected Plateau business labels.
func verifyOwner(obj metav1.Object, owner types.UID, labels map[string]string) error {
	actual := obj.GetLabels()
	if owner == "" || obj.GetAnnotations()[k8s.AnnotationOwnerUID] != string(owner) || actual[k8s.LabelManagedBy] != k8s.ManagedByPlateau {
		return fmt.Errorf("%w: owner of %s/%s does not match", k8s.ErrNamespaceConflict, obj.GetNamespace(), obj.GetName())
	}
	for k, v := range labels {
		if value, ok := actual[k]; !ok || value != v {
			return fmt.Errorf("%w: %s/%s has conflicting %s", k8s.ErrNamespaceConflict, obj.GetNamespace(), obj.GetName(), k)
		}
	}
	return nil
}

// deleteOwned guards against removing a same-name replacement recreated after ownership check.
func deleteOwned(ctx context.Context, c client.Client, obj client.Object) error {
	uid := obj.GetUID()
	if uid == "" {
		return fmt.Errorf("%w: %s/%s lacks UID", k8s.ErrNamespaceConflict, obj.GetNamespace(), obj.GetName())
	}
	return client.IgnoreNotFound(c.Delete(ctx, obj, client.Preconditions{UID: &uid}))
}
