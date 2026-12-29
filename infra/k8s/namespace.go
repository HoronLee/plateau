package k8s

import (
	"context"
	"crypto/sha256"
	"encoding/base32"
	"errors"
	"fmt"
	"maps"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
)

const workloadNamespacePrefix = "pcp-"

var workloadBase32 = base32.NewEncoding("abcdefghijklmnopqrstuvwxyz234567").WithPadding(base32.NoPadding)

// WorkloadNSName computes the deterministic 20-character RFC 1123 Namespace name
// ("pcp-" + 16-char lowercase unpadded Base32 of SHA-256(projectID)[:10]) for a tenant project.
func WorkloadNSName(projectID string) (string, error) {
	if err := validateProjectID(projectID); err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(projectID))
	return workloadNamespacePrefix + workloadBase32.EncodeToString(sum[:10]), nil
}

// ScopedWorkloadNSName computes a deterministic 20-character RFC 1123 Namespace name
// ("pcp-" + 16-char lowercase unpadded Base32 of SHA-256(projectID+"\x00"+product+"\x00"+scope)[:10])
// isolating a product-defined sub-scope (such as a DevOps environment) under a tenant project.
func ScopedWorkloadNSName(projectID, product, scope string) (string, error) {
	if err := validateProjectID(projectID); err != nil {
		return "", err
	}
	if errs := validation.IsDNS1123Label(product); len(errs) > 0 {
		return "", fmt.Errorf("k8s: invalid product %q for scoped workload namespace: %s", product, strings.Join(errs, "; "))
	}
	if errs := validation.IsDNS1123Label(scope); len(errs) > 0 {
		return "", fmt.Errorf("k8s: invalid scope %q for scoped workload namespace: %s", scope, strings.Join(errs, "; "))
	}
	sum := sha256.Sum256([]byte(projectID + "\x00" + product + "\x00" + scope))
	return workloadNamespacePrefix + workloadBase32.EncodeToString(sum[:10]), nil
}

// EnsureWorkloadNS idempotently ensures that the tenant project's default workload Namespace exists
// in the target regional cluster with required gateway-selector and ownership metadata.
//
// If a Namespace with the derived name already exists without a matching "plateau.dev/project-id"
// annotation, EnsureWorkloadNS returns ErrNamespaceConflict and refuses to hijack it.
func (p *Pool) EnsureWorkloadNS(ctx context.Context, locationID, product, projectID string) (string, error) {
	nsName, err := WorkloadNSName(projectID)
	if err != nil {
		return "", err
	}
	requiredAnnotations := map[string]string{
		MetadataKeyProjectID: projectID,
	}
	return p.ensureWorkloadNS(ctx, locationID, product, nsName, requiredWorkloadLabels(projectID, "", ""), requiredAnnotations)
}

// EnsureScopedWorkloadNS idempotently ensures that a product- and scope-isolated workload Namespace
// exists in the target regional cluster with full ownership labels and annotations.
func (p *Pool) EnsureScopedWorkloadNS(ctx context.Context, locationID, product, projectID, scope string) (string, error) {
	nsName, err := ScopedWorkloadNSName(projectID, product, scope)
	if err != nil {
		return "", err
	}
	requiredAnnotations := map[string]string{
		MetadataKeyProjectID: projectID,
		MetadataKeyProduct:   product,
		MetadataKeyScope:     scope,
	}
	return p.ensureWorkloadNS(ctx, locationID, product, nsName, requiredWorkloadLabels(projectID, product, scope), requiredAnnotations)
}

// DeleteScopedWorkloadNS deletes a Plateau-managed scoped workload Namespace on the target cluster
// after verifying both managed-by label and all three ownership annotations (project-id, product, scope).
func (p *Pool) DeleteScopedWorkloadNS(ctx context.Context, locationID, product, projectID, scope string) error {
	nsName, err := ScopedWorkloadNSName(projectID, product, scope)
	if err != nil {
		return err
	}
	client, err := p.ClientFor(locationID, product)
	if err != nil {
		return err
	}

	nsClient := client.CoreV1().Namespaces()
	existing, err := nsClient.Get(ctx, nsName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("k8s: get scoped workload namespace %q: %w", nsName, err)
	}

	if existing.Labels[LabelManagedBy] != ManagedByPlateau {
		return fmt.Errorf("%w: namespace %q is not managed by %q", ErrNamespaceConflict, nsName, ManagedByPlateau)
	}
	if err := verifyOwnershipAnnotations(nsName, existing.Annotations, map[string]string{
		MetadataKeyProjectID: projectID,
		MetadataKeyProduct:   product,
		MetadataKeyScope:     scope,
	}); err != nil {
		return err
	}

	if err := nsClient.Delete(ctx, nsName, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("k8s: delete scoped workload namespace %q: %w", nsName, err)
	}
	return nil
}

func (p *Pool) ensureWorkloadNS(
	ctx context.Context,
	locationID, product, nsName string,
	requiredLabels, requiredAnnotations map[string]string,
) (string, error) {
	client, err := p.ClientFor(locationID, product)
	if err != nil {
		return "", err
	}

	nsClient := client.CoreV1().Namespaces()
	existing, err := nsClient.Get(ctx, nsName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		desired := &corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{
				Name:        nsName,
				Labels:      maps.Clone(requiredLabels),
				Annotations: maps.Clone(requiredAnnotations),
			},
		}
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

	if err := verifyOwnershipAnnotations(nsName, existing.Annotations, requiredAnnotations); err != nil {
		return "", err
	}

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
	maps.Copy(patched.Labels, requiredLabels)
	if _, err := nsClient.Update(ctx, patched, metav1.UpdateOptions{}); err != nil {
		return "", fmt.Errorf("k8s: update workload namespace %q labels: %w", nsName, err)
	}
	return nsName, nil
}

func validateProjectID(projectID string) error {
	if projectID == "" || projectID != strings.TrimSpace(projectID) ||
		strings.Contains(projectID, "/") || projectID == "-" {
		return errors.New("k8s: invalid project_id for workload namespace")
	}
	return nil
}

func verifyOwnershipAnnotations(nsName string, actual, required map[string]string) error {
	for k, want := range required {
		if got := actual[k]; got != want {
			return fmt.Errorf("%w: namespace %q annotation %q = %q, want %q", ErrNamespaceConflict, nsName, k, got, want)
		}
	}
	return nil
}

func requiredWorkloadLabels(projectID, product, scope string) map[string]string {
	lbls := map[string]string{
		LabelWorkloadNamespace: "true",
		LabelManagedBy:         ManagedByPlateau,
	}
	if len(validation.IsValidLabelValue(projectID)) == 0 {
		lbls[MetadataKeyProjectID] = projectID
	}
	if product != "" {
		lbls[MetadataKeyProduct] = product
	}
	if scope != "" {
		lbls[MetadataKeyScope] = scope
	}
	return lbls
}
