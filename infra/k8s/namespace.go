package k8s

import (
	"context"
	"crypto/sha256"
	"encoding/base32"
	"errors"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
)

const workloadNamespacePrefix = "pcp-"

var workloadBase32 = base32.NewEncoding("abcdefghijklmnopqrstuvwxyz234567").WithPadding(base32.NoPadding)

// WorkloadNamespaceName computes the deterministic 20-character RFC 1123 Namespace name
// ("pcp-" + 16-char lowercase unpadded Base32 of SHA-256(projectID)[:10]) for a tenant project.
func WorkloadNamespaceName(projectID string) (string, error) {
	if projectID == "" || projectID != strings.TrimSpace(projectID) ||
		strings.Contains(projectID, "/") || projectID == "-" {
		return "", errors.New("k8s: invalid project_id for workload namespace")
	}
	sum := sha256.Sum256([]byte(projectID))
	return workloadNamespacePrefix + workloadBase32.EncodeToString(sum[:10]), nil
}

// EnsureWorkloadNamespace idempotently ensures that the tenant project's workload Namespace exists
// in the target regional cluster with required gateway-selector and ownership metadata.
//
// If a Namespace with the derived name already exists without a matching "plateau.dev/project-id"
// annotation, EnsureWorkloadNamespace returns ErrNamespaceConflict and refuses to hijack it.
func (p *Pool) EnsureWorkloadNamespace(ctx context.Context, locationID, product, projectID string) (string, error) {
	nsName, err := WorkloadNamespaceName(projectID)
	if err != nil {
		return "", err
	}
	client, err := p.ClientFor(locationID, product)
	if err != nil {
		return "", err
	}

	nsClient := client.CoreV1().Namespaces()
	existing, err := nsClient.Get(ctx, nsName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		desired := newWorkloadNamespace(nsName, projectID)
		if _, createErr := nsClient.Create(ctx, desired, metav1.CreateOptions{}); createErr == nil {
			return nsName, nil
		} else if !apierrors.IsAlreadyExists(createErr) {
			return "", fmt.Errorf("k8s: create workload namespace %q: %w", nsName, createErr)
		}
		existing, err = nsClient.Get(ctx, nsName, metav1.GetOptions{})
	}
	if err != nil {
		return "", fmt.Errorf("k8s: get workload namespace %q: %w", nsName, err)
	}

	if owner := existing.Annotations[MetadataKeyProjectID]; owner != projectID {
		return "", fmt.Errorf("%w: namespace %q owner %q != requested %q", ErrNamespaceConflict, nsName, owner, projectID)
	}

	requiredLabels := requiredWorkloadLabels(projectID)
	needsUpdate := false
	for k, want := range requiredLabels {
		if existing.Labels[k] != want {
			needsUpdate = true
			break
		}
	}
	if !needsUpdate {
		return nsName, nil
	}

	patched := existing.DeepCopy()
	if patched.Labels == nil {
		patched.Labels = make(map[string]string, len(requiredLabels))
	}
	for k, want := range requiredLabels {
		patched.Labels[k] = want
	}
	if _, err := nsClient.Update(ctx, patched, metav1.UpdateOptions{}); err != nil {
		return "", fmt.Errorf("k8s: update workload namespace %q labels: %w", nsName, err)
	}
	return nsName, nil
}

func newWorkloadNamespace(name, projectID string) *corev1.Namespace {
	return &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name:   name,
			Labels: requiredWorkloadLabels(projectID),
			Annotations: map[string]string{
				MetadataKeyProjectID: projectID,
			},
		},
	}
}

func requiredWorkloadLabels(projectID string) map[string]string {
	lbls := map[string]string{
		LabelWorkloadNamespace: "true",
		LabelManagedBy:         ManagedByPlateau,
	}
	if len(validation.IsValidLabelValue(projectID)) == 0 {
		lbls[MetadataKeyProjectID] = projectID
	}
	return lbls
}
