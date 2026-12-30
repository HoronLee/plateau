package devops

import (
	"bytes"
	"context"
	"errors"
	"fmt"

	"github.com/HoronLee/plateau/infra/k8s"
	"golang.org/x/sync/singleflight"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const defaultRegistryHost = "registry.plateau.localhost"

// ProjectRegistry coordinates single-flight issuance of the project-level
// plateau-registry Secret in pdo-<H> across App, RepoConn, and Env reconcilers.
type ProjectRegistry struct {
	Host        string
	Provisioner RegistryCredentialProvisioner
	issues      singleflight.Group
}

// NewProjectRegistry constructs a shared project registry Secret coordinator.
func NewProjectRegistry(host string, provisioner RegistryCredentialProvisioner) *ProjectRegistry {
	return &ProjectRegistry{
		Host:        host,
		Provisioner: provisioner,
	}
}

func (m *ProjectRegistry) ensure(ctx context.Context, c client.Client, projectNS string) (*corev1.Secret, error) {
	space, err := verifyProjectSpace(ctx, c, projectNS)
	if err != nil {
		return nil, err
	}
	key := client.ObjectKey{Namespace: projectNS, Name: RegistrySecretName}
	get := func() (*corev1.Secret, error) {
		var s corev1.Secret
		if err := c.Get(ctx, key, &s); err != nil {
			return nil, err
		}
		if err := verifyOwner(&s, space.UID, map[string]string{LabelProjectNamespace: projectNS}); err != nil {
			return nil, err
		}
		if !s.DeletionTimestamp.IsZero() || s.Type != corev1.SecretTypeDockerConfigJson || len(s.Data[corev1.DockerConfigJsonKey]) == 0 {
			return nil, fmt.Errorf("registry Secret %s is not usable", key)
		}
		return &s, nil
	}
	if s, err := get(); !apierrors.IsNotFound(err) {
		return s, err
	}
	if m == nil || m.Provisioner == nil {
		return nil, errors.New("registry credential provisioner is disabled")
	}
	host := normalizeRegistryHost(m.Host)
	if host == "" {
		host = defaultRegistryHost
	}
	v, err, _ := m.issues.Do(string(space.UID), func() (any, error) {
		if s, err := get(); !apierrors.IsNotFound(err) {
			return s, err
		}
		payload, err := m.Provisioner.EnsureRegistryDockerConfig(ctx, space.Annotations[k8s.MetadataKeyProjectID], host)
		if err != nil {
			return nil, err
		}
		s := registrySecret(projectNS, projectNS, space.UID, payload)
		if err := c.Create(ctx, s); apierrors.IsAlreadyExists(err) {
			return get()
		} else if err != nil {
			return nil, err
		}
		return s, nil
	})
	if err != nil {
		return nil, err
	}
	return v.(*corev1.Secret), nil
}

func registrySecret(targetNS, projectNS string, owner types.UID, payload []byte) *corev1.Secret {
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:        RegistrySecretName,
			Namespace:   targetNS,
			Labels:      map[string]string{k8s.LabelManagedBy: k8s.ManagedByPlateau, LabelProjectNamespace: projectNS},
			Annotations: map[string]string{k8s.AnnotationOwnerUID: string(owner)},
		},
		Type: corev1.SecretTypeDockerConfigJson,
		Data: map[string][]byte{corev1.DockerConfigJsonKey: payload},
	}
}

func syncRegistryCopy(ctx context.Context, cluster kubernetes.Interface, targetNS string, source *corev1.Secret, owner types.UID) error {
	secrets := cluster.CoreV1().Secrets(targetNS)
	payload := source.Data[corev1.DockerConfigJsonKey]
	current, err := secrets.Get(ctx, RegistrySecretName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		_, err = secrets.Create(ctx, registrySecret(targetNS, source.Namespace, owner, payload), metav1.CreateOptions{})
		return err
	}
	if err != nil {
		return err
	}
	if err := verifyOwner(current, owner, map[string]string{LabelProjectNamespace: source.Namespace}); err != nil {
		return err
	}
	if !current.DeletionTimestamp.IsZero() || current.Type != corev1.SecretTypeDockerConfigJson {
		return fmt.Errorf("%w: invalid registry Secret in %s", k8s.ErrNamespaceConflict, targetNS)
	}
	if len(current.Data) == 1 && bytes.Equal(current.Data[corev1.DockerConfigJsonKey], payload) {
		return nil
	}
	current.Data = map[string][]byte{corev1.DockerConfigJsonKey: payload}
	_, err = secrets.Update(ctx, current, metav1.UpdateOptions{})
	return err
}
