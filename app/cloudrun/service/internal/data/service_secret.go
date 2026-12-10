package data

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"

	cloudrunv1 "github.com/HoronLee/plateau/api/gen/go/plateau/cloudrun/v1"
	"github.com/HoronLee/plateau/app/cloudrun/service/internal/biz"
	"github.com/HoronLee/plateau/infra/k8s"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes"
)

const labelCloudRunService = "plateau.dev/cloudrun-service"

type dockerConfigJSON struct {
	Auths map[string]dockerConfigEntry `json:"auths"`
}

type dockerConfigEntry struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Auth     string `json:"auth"`
}

func envSecretName(serviceID string) string {
	return serviceID + "-env"
}

func registrySecretName(serviceID string) string {
	return serviceID + "-registry"
}

func managedObjectLabels(projectID, serviceID string) map[string]string {
	lbls := map[string]string{
		k8s.LabelManagedBy:   k8s.ManagedByPlateau,
		labelCloudRunService: serviceID,
	}
	if len(validation.IsValidLabelValue(projectID)) == 0 {
		lbls[k8s.MetadataKeyProjectID] = projectID
	}
	return lbls
}

func managedObjectAnnotations(projectID string) map[string]string {
	return map[string]string{
		k8s.MetadataKeyProjectID: projectID,
	}
}

// syncEnvSecret reconciles <service_id>-env before Knative Service write and returns whether
// an obsolete <service_id>-env Secret should be deleted after Knative Service update completes.
func syncEnvSecret(
	ctx context.Context,
	coreClient kubernetes.Interface,
	ns string,
	name cloudrunv1.ServiceName,
	envVars []*cloudrunv1.EnvVar,
) (bool, error) {
	secName := envSecretName(name.Service)
	needsExisting := false
	desired := make(map[string][]byte)

	for _, item := range envVars {
		if _, ok := item.GetValueSource().(*cloudrunv1.EnvVar_RetainSecret); ok {
			needsExisting = true
			break
		}
	}

	var existingData map[string][]byte
	if needsExisting {
		existing, err := coreClient.CoreV1().Secrets(ns).Get(ctx, secName, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return false, biz.InvalidSpecf("no existing secret environment variables found to retain for service %q", name.Service)
		}
		if err != nil {
			return false, translateK8sError(err)
		}
		existingData = existing.Data
	}

	for _, item := range envVars {
		switch src := item.GetValueSource().(type) {
		case *cloudrunv1.EnvVar_SecretValue:
			desired[item.GetName()] = []byte(src.SecretValue)
		case *cloudrunv1.EnvVar_RetainSecret:
			raw, ok := existingData[item.GetName()]
			if !ok {
				return false, biz.InvalidSpecf("secret environment variable %q does not exist to retain", item.GetName())
			}
			desired[item.GetName()] = slices.Clone(raw)
		}
	}

	if len(desired) == 0 {
		return true, nil
	}

	if err := upsertSecret(ctx, coreClient, ns, secName, corev1.SecretTypeOpaque, name, desired); err != nil {
		return false, err
	}
	return false, nil
}

func upsertRegistrySecret(
	ctx context.Context,
	coreClient kubernetes.Interface,
	ns string,
	name cloudrunv1.ServiceName,
	auth *cloudrunv1.RegistryAuth,
) error {
	token := base64.StdEncoding.EncodeToString([]byte(auth.GetUsername() + ":" + auth.GetPassword()))
	payload, err := json.Marshal(dockerConfigJSON{
		Auths: map[string]dockerConfigEntry{
			auth.GetServer(): {
				Username: auth.GetUsername(),
				Password: auth.GetPassword(),
				Auth:     token,
			},
		},
	})
	if err != nil {
		return fmt.Errorf("marshal dockerconfigjson: %w", err)
	}
	return upsertSecret(
		ctx,
		coreClient,
		ns,
		registrySecretName(name.Service),
		corev1.SecretTypeDockerConfigJson,
		name,
		map[string][]byte{corev1.DockerConfigJsonKey: payload},
	)
}

func upsertSecret(
	ctx context.Context,
	coreClient kubernetes.Interface,
	ns, secName string,
	secType corev1.SecretType,
	svcName cloudrunv1.ServiceName,
	data map[string][]byte,
) error {
	secrets := coreClient.CoreV1().Secrets(ns)
	existing, err := secrets.Get(ctx, secName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		sec := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Name:        secName,
				Namespace:   ns,
				Labels:      managedObjectLabels(svcName.Project, svcName.Service),
				Annotations: managedObjectAnnotations(svcName.Project),
			},
			Type: secType,
			Data: data,
		}
		_, createErr := secrets.Create(ctx, sec, metav1.CreateOptions{})
		return translateK8sError(createErr)
	}
	if err != nil {
		return translateK8sError(err)
	}

	updated := existing.DeepCopy()
	if updated.Labels == nil {
		updated.Labels = make(map[string]string, 3)
	}
	for k, v := range managedObjectLabels(svcName.Project, svcName.Service) {
		updated.Labels[k] = v
	}
	if updated.Annotations == nil {
		updated.Annotations = make(map[string]string, 1)
	}
	for k, v := range managedObjectAnnotations(svcName.Project) {
		updated.Annotations[k] = v
	}
	updated.Type = secType
	updated.Data = data
	_, updateErr := secrets.Update(ctx, updated, metav1.UpdateOptions{})
	return translateK8sError(updateErr)
}

func deleteSecretIfExists(ctx context.Context, coreClient kubernetes.Interface, ns, secName string) error {
	err := coreClient.CoreV1().Secrets(ns).Delete(ctx, secName, metav1.DeleteOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	return translateK8sError(err)
}
