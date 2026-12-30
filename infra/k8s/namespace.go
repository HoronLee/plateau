package k8s

import (
	"context"
	"crypto/sha256"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes"
)

// MaxNamespaceScopeLength caps scoped workload IDs (e.g. Env names) so scoped
// Namespace names remain at most 62 characters.
const MaxNamespaceScopeLength = 40

var workloadBase32 = base32.NewEncoding("abcdefghijklmnopqrstuvwxyz234567").WithPadding(base32.NoPadding)

// IdentityCode derives an 80-bit name component from an ordered tuple of UTF-8 fields.
// Framing the fields before hashing keeps embedded delimiters unambiguous.
func IdentityCode(parts ...string) string {
	h := sha256.New()
	var length [4]byte
	for _, part := range parts {
		binary.BigEndian.PutUint32(length[:], uint32(len(part)))
		h.Write(length[:])
		h.Write([]byte(part))
	}
	var digest [sha256.Size]byte
	return workloadBase32.EncodeToString(h.Sum(digest[:0])[:10])
}

// ProjectNsRule identifies a product's project-wide namespace in a cluster.
type ProjectNsRule struct {
	Product string
	Prefix  string
}

// ScopedNsRule requires an additional project-local ID and an owning resource UID.
type ScopedNsRule ProjectNsRule

func (r ProjectNsRule) Name(projectID string) (string, error) {
	if projectID == "" || projectID != strings.TrimSpace(projectID) || strings.Contains(projectID, "/") || projectID == "-" {
		return "", errors.New("k8s: invalid project_id for namespace")
	}
	if len(validation.IsDNS1123Label(r.Product)) != 0 || len(validation.IsDNS1123Label(r.Prefix)) != 0 || len(r.Prefix)+17 > 63 {
		return "", fmt.Errorf("k8s: invalid namespace rule for %q with prefix %q", r.Product, r.Prefix)
	}
	sum := sha256.Sum256([]byte(projectID))
	return r.Prefix + "-" + workloadBase32.EncodeToString(sum[:10]), nil
}

func (r ScopedNsRule) Name(projectID, scope string) (string, error) {
	base, err := ProjectNsRule(r).Name(projectID)
	if err != nil {
		return "", err
	}
	if len(scope) > MaxNamespaceScopeLength || len(validation.IsDNS1123Label(scope)) != 0 || len(base)+1+len(scope) > 63 {
		return "", fmt.Errorf("k8s: invalid namespace scope %q", scope)
	}
	return base + "-" + scope, nil
}

type namespaceIdentity struct {
	name, product, project, location, scope string
	owner                                   types.UID
}

func (r ProjectNsRule) identity(projectID, location string) (namespaceIdentity, error) {
	name, err := r.Name(projectID)
	return namespaceIdentity{name: name, product: r.Product, project: projectID, location: location}, err
}

func (r ScopedNsRule) identity(projectID, scope, location string, owner types.UID) (namespaceIdentity, error) {
	if owner == "" || location == "" {
		return namespaceIdentity{}, errors.New("k8s: scoped namespace requires location and owner UID")
	}
	name, err := r.Name(projectID, scope)
	return namespaceIdentity{name: name, product: r.Product, project: projectID, location: location, scope: scope, owner: owner}, err
}

// Verify checks an already-fetched namespace without issuing a second API request.
func (r ProjectNsRule) Verify(obj *corev1.Namespace, projectID, location string) error {
	id, err := r.identity(projectID, location)
	if err != nil {
		return err
	}
	return id.verify(obj, false)
}

func (id namespaceIdentity) verify(obj *corev1.Namespace, deleting bool) error {
	if obj.Name != id.name || obj.Labels[LabelManagedBy] != ManagedByPlateau ||
		obj.Labels[MetadataKeyProduct] != id.product || obj.Labels[MetadataKeyScope] != id.scope ||
		obj.Annotations[MetadataKeyProjectID] != id.project || obj.Annotations[LabelLocation] != id.location ||
		obj.Annotations[AnnotationOwnerUID] != string(id.owner) {
		return fmt.Errorf("%w: ownership mismatch for namespace %q", ErrNamespaceConflict, id.name)
	}
	if label, ok := obj.Labels[MetadataKeyProjectID]; ok && label != id.project {
		return fmt.Errorf("%w: conflicting project label on %q", ErrNamespaceConflict, id.name)
	}
	if !deleting && !obj.DeletionTimestamp.IsZero() {
		return fmt.Errorf("%w: namespace %q is terminating", ErrNamespaceConflict, id.name)
	}
	return nil
}

func (r ProjectNsRule) Get(ctx context.Context, c kubernetes.Interface, projectID, location string) (*corev1.Namespace, error) {
	id, err := r.identity(projectID, location)
	if err != nil {
		return nil, err
	}
	return id.get(ctx, c, false)
}

func (r ScopedNsRule) Get(ctx context.Context, c kubernetes.Interface, projectID, scope, location string, owner types.UID) (*corev1.Namespace, error) {
	id, err := r.identity(projectID, scope, location, owner)
	if err != nil {
		return nil, err
	}
	return id.get(ctx, c, false)
}

func (id namespaceIdentity) get(ctx context.Context, c kubernetes.Interface, deleting bool) (*corev1.Namespace, error) {
	obj, err := c.CoreV1().Namespaces().Get(ctx, id.name, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	if err := id.verify(obj, deleting); err != nil {
		return nil, err
	}
	return obj, nil
}

// Ensure uses an empty location for control-plane namespaces. Only regional
// workloads receive the existing gateway selector on first creation.
func (r ProjectNsRule) Ensure(ctx context.Context, c kubernetes.Interface, projectID, location string) (*corev1.Namespace, error) {
	id, err := r.identity(projectID, location)
	if err != nil {
		return nil, err
	}
	return id.ensure(ctx, c)
}

func (r ScopedNsRule) Ensure(ctx context.Context, c kubernetes.Interface, projectID, scope, location string, owner types.UID) (*corev1.Namespace, error) {
	id, err := r.identity(projectID, scope, location, owner)
	if err != nil {
		return nil, err
	}
	return id.ensure(ctx, c)
}

func (id namespaceIdentity) ensure(ctx context.Context, c kubernetes.Interface) (*corev1.Namespace, error) {
	api := c.CoreV1().Namespaces()
	obj, err := id.get(ctx, c, false)
	if apierrors.IsNotFound(err) {
		labels := map[string]string{LabelManagedBy: ManagedByPlateau, MetadataKeyProduct: id.product}
		annotations := map[string]string{MetadataKeyProjectID: id.project}
		if len(validation.IsValidLabelValue(id.project)) == 0 {
			labels[MetadataKeyProjectID] = id.project
		}
		if id.location != "" {
			annotations[LabelLocation] = id.location
			labels[LabelWorkloadNamespace] = "true"
		}
		if id.scope != "" {
			labels[MetadataKeyScope] = id.scope
			annotations[AnnotationOwnerUID] = string(id.owner)
		}
		obj, err = api.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{
			Name: id.name, Labels: labels, Annotations: annotations,
		}}, metav1.CreateOptions{})
		if apierrors.IsAlreadyExists(err) {
			obj, err = id.get(ctx, c, false)
		} else if err == nil {
			err = id.verify(obj, false)
		}
	}
	if err != nil {
		return nil, err
	}
	return obj, nil
}

// Delete reports true only after the target is confirmed absent. A namespace
// pending finalization must not release its source object's finalizer.
func (r ScopedNsRule) Delete(ctx context.Context, c kubernetes.Interface, projectID, scope, location string, owner types.UID) (bool, error) {
	id, err := r.identity(projectID, scope, location, owner)
	if err != nil {
		return false, err
	}
	obj, err := id.get(ctx, c, true)
	if apierrors.IsNotFound(err) {
		return true, nil
	}
	if err != nil || !obj.DeletionTimestamp.IsZero() {
		return false, err
	}
	var opts metav1.DeleteOptions
	if obj.UID != "" {
		opts.Preconditions = &metav1.Preconditions{UID: &obj.UID}
	}
	err = c.CoreV1().Namespaces().Delete(ctx, id.name, opts)
	if apierrors.IsNotFound(err) {
		return true, nil
	}
	return false, err
}
