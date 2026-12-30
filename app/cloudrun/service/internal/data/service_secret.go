package data

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"time"

	cloudrunv1 "github.com/HoronLee/plateau/api/gen/go/plateau/cloudrun/v1"
	"github.com/HoronLee/plateau/app/cloudrun/service/internal/biz"
	"github.com/HoronLee/plateau/infra/k8s"
	"github.com/google/uuid"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	coreclient "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/util/retry"
	"k8s.io/utils/ptr"
	"knative.dev/networking/pkg/apis/networking"
	"knative.dev/pkg/kmeta"
	"knative.dev/serving/pkg/apis/serving"
	servingv1 "knative.dev/serving/pkg/apis/serving/v1"
	servingclient "knative.dev/serving/pkg/client/clientset/versioned/typed/serving/v1"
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

type credentialRefs struct {
	env      string
	registry string
}

func (refs credentialRefs) pullSecrets() []corev1.LocalObjectReference {
	if refs.registry == "" {
		return nil
	}
	return []corev1.LocalObjectReference{{Name: refs.registry}}
}

func revisionCredentials(spec *servingv1.RevisionSpec) credentialRefs {
	var refs credentialRefs
	if len(spec.ImagePullSecrets) > 0 {
		refs.registry = spec.ImagePullSecrets[0].Name
	}
	for _, container := range spec.Containers {
		if container.Name != biz.UserContainerName {
			continue
		}
		for _, variable := range container.Env {
			if source := variable.ValueFrom; source != nil && source.SecretKeyRef != nil {
				refs.env = source.SecretKeyRef.Name
				return refs
			}
		}
	}
	return refs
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

type credentialChange struct {
	secrets coreclient.SecretInterface
	name    cloudrunv1.ServiceName
	uid     string
	service *servingv1.Service
	created []*corev1.Secret
	retired []*corev1.Secret
}

func (change *credentialChange) current(ctx context.Context, name string, kind corev1.SecretType) (*corev1.Secret, error) {
	if name == "" {
		return nil, nil
	}
	secret, err := change.secrets.Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, k8sErrorKind(err)
	}
	if !change.ownsSnapshot(secret, kind) || secret.Name != name {
		return nil, biz.ErrConflict
	}
	return secret, nil
}

func (change *credentialChange) ownsSnapshot(secret *corev1.Secret, kind corev1.SecretType) bool {
	if secret.UID == "" || secret.DeletionTimestamp != nil || secret.Type != kind || !ptr.Deref(secret.Immutable, false) ||
		secret.Annotations[annotationServiceUID] != change.uid || secret.Annotations[k8s.MetadataKeyProjectID] != change.name.Project ||
		secret.Labels[k8s.LabelManagedBy] != k8s.ManagedByPlateau || secret.Labels[labelCloudRunService] != change.name.Service ||
		!matchesProject(secret, change.name.Project) {
		return false
	}
	if change.service == nil {
		return len(secret.OwnerReferences) == 0
	}
	return len(secret.OwnerReferences) == 1 && secret.OwnerReferences[0] == credentialOwner(change.service)
}

func (change *credentialChange) environment(ctx context.Context, previous string, variables []*cloudrunv1.EnvVar) (string, error) {
	current, err := change.current(ctx, previous, corev1.SecretTypeOpaque)
	if err != nil {
		return "", err
	}
	desired := make(map[string][]byte)
	for _, item := range variables {
		switch src := item.GetValueSource().(type) {
		case *cloudrunv1.EnvVar_SecretValue:
			desired[item.GetName()] = []byte(src.SecretValue)
		case *cloudrunv1.EnvVar_RetainSecret:
			if current == nil || len(current.Data[item.GetName()]) == 0 {
				return "", biz.InvalidSpecf("secret environment variable %q does not exist to retain", item.GetName())
			}
			desired[item.GetName()] = current.Data[item.GetName()]
		}
	}
	return change.snapshot(ctx, current, corev1.SecretTypeOpaque, desired)
}

func (change *credentialChange) registry(ctx context.Context, previous string, auth *cloudrunv1.RegistryAuth) (string, error) {
	current, err := change.current(ctx, previous, corev1.SecretTypeDockerConfigJson)
	if err != nil {
		return "", err
	}
	if auth == nil {
		return change.snapshot(ctx, current, corev1.SecretTypeDockerConfigJson, nil)
	}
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
		return "", fmt.Errorf("marshal dockerconfigjson: %w", err)
	}
	return change.snapshot(ctx, current, corev1.SecretTypeDockerConfigJson, map[string][]byte{corev1.DockerConfigJsonKey: payload})
}

func credentialOwner(obj kmeta.OwnerRefable) metav1.OwnerReference {
	ref := kmeta.NewControllerRef(obj)
	ref.Controller = nil
	ref.BlockOwnerDeletion = nil
	return *ref
}

func (change *credentialChange) snapshot(ctx context.Context, current *corev1.Secret, kind corev1.SecretType, desired map[string][]byte) (string, error) {
	if current != nil {
		if maps.EqualFunc(current.Data, desired, bytes.Equal) {
			return current.Name, nil
		}
		change.retired = append(change.retired, current)
	}
	if len(desired) == 0 {
		return "", nil
	}
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:        change.name.Service + "-" + uuid.NewString(),
			Labels:      managedObjectLabels(change.name.Project, change.name.Service),
			Annotations: managedObjectAnnotations(change.name.Project),
		},
		Immutable: ptr.To(true),
		Type:      kind,
		Data:      desired,
	}
	secret.Annotations[annotationServiceUID] = change.uid
	if change.service != nil {
		secret.OwnerReferences = []metav1.OwnerReference{credentialOwner(change.service)}
	}
	created, err := change.secrets.Create(ctx, secret, metav1.CreateOptions{})
	if err != nil {
		if k8sWriteRejected(err) {
			return "", k8sErrorKind(err)
		}
		verify, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		stored, readErr := change.current(verify, secret.Name, kind)
		if readErr != nil || stored == nil || !maps.EqualFunc(stored.Data, desired, bytes.Equal) {
			return "", k8sErrorKind(err)
		}
		created = stored
	}
	change.created = append(change.created, created)
	return created.Name, nil
}

func k8sWriteRejected(err error) bool {
	var status apierrors.APIStatus
	if !errors.As(err, &status) {
		return false
	}
	code := status.Status().Code
	return code >= 400 && code < 500 && code != http.StatusRequestTimeout
}

func (change *credentialChange) prepareRetirement(ctx context.Context, revisions servingclient.RevisionInterface) error {
	if len(change.retired) == 0 {
		return nil
	}
	if change.service.Status.ObservedGeneration != change.service.Generation {
		return biz.ErrConflict
	}
	items, err := revisions.List(ctx, metav1.ListOptions{LabelSelector: serving.ServiceUIDLabelKey + "=" + string(change.service.UID)})
	if err != nil {
		return translateK8sError(err)
	}
	for _, secret := range change.retired {
		secret.OwnerReferences = nil
		for index := range items.Items {
			revision := &items.Items[index]
			if !ownedRevision(change.service, revision) {
				continue
			}
			refs := revisionCredentials(&revision.Spec)
			if refs.env == secret.Name || refs.registry == secret.Name {
				secret.OwnerReferences = append(secret.OwnerReferences, credentialOwner(revision))
			}
		}
		if len(secret.OwnerReferences) == 0 {
			return biz.ErrConflict
		}
	}
	return nil
}

func (change *credentialChange) updateOwners(ctx context.Context, secret *corev1.Secret) error {
	saved, err := change.secrets.Update(ctx, secret, metav1.UpdateOptions{})
	if !apierrors.IsConflict(err) {
		if err == nil {
			secret.ResourceVersion = saved.ResourceVersion
		}
		return err
	}
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		latest, err := change.secrets.Get(ctx, secret.Name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if latest.UID != secret.UID || !change.ownsSnapshot(latest, secret.Type) {
			return biz.ErrConflict
		}
		latest.OwnerReferences = secret.OwnerReferences
		saved, err := change.secrets.Update(ctx, latest, metav1.UpdateOptions{})
		if err == nil {
			secret.ResourceVersion = saved.ResourceVersion
		}
		return err
	})
}

func (r *serviceRepo) writeService(ctx context.Context, services servingclient.ServiceInterface, desired *servingv1.Service, change *credentialChange) (*servingv1.Service, error) {
	if err := ctx.Err(); err != nil {
		r.discardCredentials(ctx, change)
		return nil, err
	}
	var saved *servingv1.Service
	var err error
	if change.service == nil {
		saved, err = services.Create(ctx, desired, metav1.CreateOptions{})
	} else {
		saved, err = services.Update(ctx, desired, metav1.UpdateOptions{})
	}

	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err != nil {
		if k8sWriteRejected(err) {
			r.discardCredentials(ctx, change)
			return nil, translateK8sError(err)
		}
		stored, readErr := services.Get(finish, desired.Name, metav1.GetOptions{})
		if readErr != nil || !equality.Semantic.DeepEqual(stored.Spec, desired.Spec) ||
			stored.Labels[networking.VisibilityLabelKey] != desired.Labels[networking.VisibilityLabelKey] {
			return nil, translateK8sError(err)
		}
		saved = stored
	}
	if !ownedService(saved, desired.Namespace, change.name, change.uid) || saved.DeletionTimestamp != nil {
		return nil, biz.ErrConflict
	}

	if change.service == nil {
		for _, secret := range change.created {
			secret.OwnerReferences = []metav1.OwnerReference{credentialOwner(saved)}
			if bindErr := change.updateOwners(finish, secret); bindErr != nil {
				if deleteErr := services.Delete(finish, saved.Name, deleteOptions(saved)); deleteErr == nil || apierrors.IsNotFound(deleteErr) {
					r.discardCredentials(ctx, change)
				}
				if errors.Is(bindErr, biz.ErrConflict) {
					return nil, biz.ErrConflict
				}
				return nil, k8sErrorKind(bindErr)
			}
		}
	} else {
		for _, secret := range change.retired {
			if bindErr := change.updateOwners(finish, secret); bindErr != nil {
				r.data.log.WarnContext(finish, "CloudRun credential retained by service after revision handoff failure",
					"service", change.name.MustFormat(), "secret", secret.Name, "reason", apierrors.ReasonForError(bindErr))
			}
		}
	}
	return saved, nil
}

func (r *serviceRepo) discardCredentials(ctx context.Context, change *credentialChange) {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	for _, secret := range change.created {
		if err := change.secrets.Delete(cleanup, secret.Name, deleteOptions(secret)); err != nil && !apierrors.IsNotFound(err) {
			r.data.log.WarnContext(cleanup, "cannot discard unused CloudRun credential",
				"service", change.name.MustFormat(), "secret", secret.Name, "reason", apierrors.ReasonForError(err))
		}
	}
}
