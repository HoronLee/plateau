package data

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	devopsv1 "github.com/HoronLee/plateau/api/gen/go/plateau/devops/v1"
	"github.com/HoronLee/plateau/app/devops/service/internal/biz"
	devopsv1alpha1 "github.com/HoronLee/plateau/controller/api/devops/v1alpha1"
	corecrud "github.com/Servora-Kit/servora/crud"
	crudmapper "github.com/Servora-Kit/servora/crud/mapper"
	slicecrud "github.com/Servora-Kit/servora/crud/slice"
	k8scrud "github.com/Servora-Kit/servora/infra/k8s/crud"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"
)

type repoConnectionRepo struct {
	data       *Data
	readMapper *crudmapper.ResourceMapper[*devopsv1.RepoConnection, devopsv1alpha1.RepoConnection]
	listFields *slicecrud.ListFields[devopsv1alpha1.RepoConnection]
}

// NewRepoConnectionRepo constructs the stateless Kubernetes-backed RepoConnectionRepo.
func NewRepoConnectionRepo(d *Data) (biz.RepoConnectionRepo, error) {
	if d == nil {
		return nil, fmt.Errorf("devops repo connection repo: data is nil")
	}
	webhookURL := d.cfg.GetPacWebhookUrl()
	readMapper, err := crudmapper.NewResourceMapper[*devopsv1.RepoConnection, devopsv1alpha1.RepoConnection](
		k8scrud.WithObjectMeta[*devopsv1.RepoConnection, devopsv1alpha1.RepoConnection](func(cr *devopsv1alpha1.RepoConnection) int64 {
			return cr.Status.ObservedGeneration
		}),
		devopsConditionStatusOption(),
		crudmapper.WithStructPrefix("Spec", "Status"),
		crudmapper.WithPostToDTOHook(func(_ *devopsv1alpha1.RepoConnection, dto *devopsv1.RepoConnection) error {
			dto.WebhookUrl = webhookURL
			return nil
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("devops repo connection repo: build ResourceMapper: %w", err)
	}

	listFields, err := slicecrud.NewListFields[devopsv1alpha1.RepoConnection](
		slicecrud.Bind(devopsv1.RepoConnectionFields.DisplayName, func(cr devopsv1alpha1.RepoConnection) string {
			return cr.Spec.DisplayName
		}).Filter().Order(),
		slicecrud.Bind(devopsv1.RepoConnectionFields.RepoUrl, func(cr devopsv1alpha1.RepoConnection) string {
			return cr.Spec.RepoURL
		}).Filter().Order(),
		slicecrud.Bind(devopsv1.RepoConnectionFields.Provider, func(cr devopsv1alpha1.RepoConnection) string {
			return cr.Spec.Provider
		}).Filter().Order(),
		slicecrud.Bind(devopsv1.RepoConnectionFields.ProviderUrl, func(cr devopsv1alpha1.RepoConnection) string {
			return cr.Spec.ProviderURL
		}).Filter(),
		slicecrud.Bind(devopsv1.RepoConnectionFields.PacRepositoryName, func(cr devopsv1alpha1.RepoConnection) string {
			return cr.Status.PaCRepositoryName
		}).Filter(),
		slicecrud.Bind(devopsv1.RepoConnectionFields.HasToken, func(cr devopsv1alpha1.RepoConnection) bool {
			return cr.Status.HasToken
		}).Filter(),
		slicecrud.Bind(devopsv1.RepoConnectionFields.HasWebhookSecret, func(cr devopsv1alpha1.RepoConnection) bool {
			return cr.Status.HasWebhookSecret
		}).Filter(),
		slicecrud.Bind(devopsv1.RepoConnectionFields.CreateTime, func(cr devopsv1alpha1.RepoConnection) time.Time {
			return cr.CreationTimestamp.Time
		}).Filter().Order(),
		slicecrud.DefaultOrder[devopsv1alpha1.RepoConnection](devopsv1.RepoConnectionFields.CreateTime, corecrud.OrderDescending),
		slicecrud.CursorKey("name", corecrud.OrderAscending, func(cr devopsv1alpha1.RepoConnection) string {
			return cr.Name
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("devops repo connection repo: build ListFields: %w", err)
	}

	return &repoConnectionRepo{
		data:       d,
		readMapper: readMapper,
		listFields: listFields,
	}, nil
}

func (r *repoConnectionRepo) CreateRepoConnection(
	ctx context.Context,
	name devopsv1.RepoConnectionName,
	input biz.RepoConnectionWriteInput,
) (*devopsv1.RepoConnection, error) {
	ns, err := r.data.ensureProjectNamespace(ctx, name.Project)
	if err != nil {
		return nil, err
	}
	cl := r.data.client

	if err := r.ensureUniqueRepoURL(ctx, cl, ns, "", input.RepoURL); err != nil {
		return nil, err
	}

	var secretRef *corev1.LocalObjectReference
	var createdSecret *corev1.Secret
	secretData := buildRepoSecretData(input.Username, input.Token, input.WebhookSecret)
	if len(secretData) > 0 {
		secName := managedRepoSecretName(name.RepoConnection)
		sec := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Name:      secName,
				Namespace: ns,
				Labels: map[string]string{
					labelManagedBy:      "plateau",
					labelConnectionName: name.RepoConnection,
				},
			},
			Type: corev1.SecretTypeOpaque,
			Data: secretData,
		}
		if err := upsertManagedSecret(ctx, cl, sec); err != nil {
			return nil, translateK8sError(err)
		}
		createdSecret = sec
		secretRef = &corev1.LocalObjectReference{Name: secName}
	}

	cr := &devopsv1alpha1.RepoConnection{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name.RepoConnection,
			Namespace: ns,
		},
		Spec: devopsv1alpha1.RepoConnectionSpec{
			DisplayName: input.DisplayName,
			RepoURL:     input.RepoURL,
			Provider:    input.Provider,
			ProviderURL: input.ProviderURL,
			SecretRef:   secretRef,
		},
	}
	if err := k8scrud.Create(ctx, cl, cr); err != nil {
		if createdSecret != nil {
			_ = cl.Delete(context.WithoutCancel(ctx), createdSecret)
		}
		return nil, translateK8sError(err)
	}

	return r.projectRepoConnection(ctx, cl, name.Project, cr, createdSecret)
}

func (r *repoConnectionRepo) GetRepoConnection(
	ctx context.Context,
	name devopsv1.RepoConnectionName,
) (*devopsv1.RepoConnection, error) {
	ns, err := resolveProjectNamespace(name.Project)
	if err != nil {
		return nil, err
	}
	cl := r.data.client

	var cr devopsv1alpha1.RepoConnection
	if err := k8scrud.Get(ctx, cl, types.NamespacedName{Namespace: ns, Name: name.RepoConnection}, &cr); err != nil {
		return nil, translateK8sError(err)
	}
	return r.projectRepoConnection(ctx, cl, name.Project, &cr, nil)
}

func (r *repoConnectionRepo) ListRepoConnections(
	ctx context.Context,
	projectID string,
	query corecrud.ListQuery,
) (corecrud.ListResult[*devopsv1.RepoConnection], error) {
	ns, err := resolveProjectNamespace(projectID)
	if err != nil {
		return corecrud.ListResult[*devopsv1.RepoConnection]{}, err
	}
	cl := r.data.client

	var list devopsv1alpha1.RepoConnectionList
	result, err := k8scrud.ListNamespace(
		ctx,
		cl,
		ns,
		&list,
		func(l *devopsv1alpha1.RepoConnectionList) []devopsv1alpha1.RepoConnection { return l.Items },
		query,
		r.listFields,
		[]byte("devops.repoConnections.v1:"+projectID),
	)
	if err != nil {
		return corecrud.ListResult[*devopsv1.RepoConnection]{}, translateK8sError(err)
	}

	rawItems := result.Items()
	dtos := make([]*devopsv1.RepoConnection, 0, len(rawItems))
	for i := range rawItems {
		dto, projErr := r.projectRepoConnection(ctx, cl, projectID, &rawItems[i], nil)
		if projErr != nil {
			return corecrud.ListResult[*devopsv1.RepoConnection]{}, projErr
		}
		dtos = append(dtos, dto)
	}
	return corecrud.MapListResult(result, dtos), nil
}

func (r *repoConnectionRepo) UpdateRepoConnection(
	ctx context.Context,
	name devopsv1.RepoConnectionName,
	expectedEtag string,
	patch biz.RepoConnectionPatch,
) (*devopsv1.RepoConnection, error) {
	ns, err := resolveProjectNamespace(name.Project)
	if err != nil {
		return nil, err
	}
	cl := r.data.client

	var cr devopsv1alpha1.RepoConnection
	if err := k8scrud.Get(ctx, cl, types.NamespacedName{Namespace: ns, Name: name.RepoConnection}, &cr); err != nil {
		return nil, translateK8sError(err)
	}
	if expectedEtag != "" && cr.ResourceVersion != expectedEtag {
		return nil, biz.ErrEtagMismatch
	}

	if patch.RepoURL != nil && !strings.EqualFold(*patch.RepoURL, cr.Spec.RepoURL) {
		if err := r.ensureUniqueRepoURL(ctx, cl, ns, cr.Name, *patch.RepoURL); err != nil {
			return nil, err
		}
		cr.Spec.RepoURL = *patch.RepoURL
	}
	if patch.DisplayName != nil {
		cr.Spec.DisplayName = *patch.DisplayName
	}
	if patch.Provider != nil {
		cr.Spec.Provider = *patch.Provider
	}
	if patch.ProviderURL != nil {
		cr.Spec.ProviderURL = *patch.ProviderURL
	}

	var updatedSecret *corev1.Secret
	if patch.Username != nil || patch.Token != nil || patch.WebhookSecret != nil {
		secName := managedRepoSecretName(name.RepoConnection)
		if cr.Spec.SecretRef != nil && strings.TrimSpace(cr.Spec.SecretRef.Name) != "" {
			secName = cr.Spec.SecretRef.Name
		}

		var existingSec corev1.Secret
		secExists := true
		if err := cl.Get(ctx, types.NamespacedName{Namespace: ns, Name: secName}, &existingSec); err != nil {
			if !apierrors.IsNotFound(err) {
				return nil, translateK8sError(err)
			}
			secExists = false
		}

		data := map[string][]byte{}
		if secExists {
			for k, v := range existingSec.Data {
				data[k] = v
			}
		}
		applySecretKeyPatch(data, secretKeyUsername, patch.Username)
		applySecretKeyPatch(data, secretKeyToken, patch.Token)
		applySecretKeyPatch(data, secretKeyWebhookSecret, patch.WebhookSecret)

		if len(data) == 0 {
			if secExists && existingSec.Labels[labelManagedBy] == "plateau" && existingSec.Labels[labelConnectionName] == name.RepoConnection {
				if err := cl.Delete(ctx, &existingSec); err != nil && !apierrors.IsNotFound(err) {
					return nil, translateK8sError(err)
				}
			}
			cr.Spec.SecretRef = nil
		} else {
			sec := &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      secName,
					Namespace: ns,
					Labels: map[string]string{
						labelManagedBy:      "plateau",
						labelConnectionName: name.RepoConnection,
					},
				},
				Type: corev1.SecretTypeOpaque,
				Data: data,
			}
			if err := upsertManagedSecret(ctx, cl, sec); err != nil {
				return nil, translateK8sError(err)
			}
			updatedSecret = sec
			cr.Spec.SecretRef = &corev1.LocalObjectReference{Name: secName}
		}
	}

	if err := cl.Update(ctx, &cr); err != nil {
		return nil, translateK8sError(err)
	}
	return r.projectRepoConnection(ctx, cl, name.Project, &cr, updatedSecret)
}

func (r *repoConnectionRepo) DeleteRepoConnection(
	ctx context.Context,
	name devopsv1.RepoConnectionName,
	expectedEtag string,
	allowMissing bool,
) error {
	ns, err := resolveProjectNamespace(name.Project)
	if err != nil {
		return err
	}
	cl := r.data.client
	key := types.NamespacedName{Namespace: ns, Name: name.RepoConnection}

	var cr devopsv1alpha1.RepoConnection
	if err := k8scrud.Get(ctx, cl, key, &cr); err != nil {
		if errors.Is(err, k8scrud.ErrNotFound) && allowMissing {
			return nil
		}
		return translateK8sError(err)
	}
	if expectedEtag != "" && cr.ResourceVersion != expectedEtag {
		return biz.ErrEtagMismatch
	}
	if len(cr.Status.ReferencedBy) > 0 {
		return fmt.Errorf("%w: referenced by %s", biz.ErrInUse, strings.Join(cr.Status.ReferencedBy, ", "))
	}

	// Perform a live check against Applications in the same namespace to prevent deletion races before status catches up.
	var apps devopsv1alpha1.ApplicationList
	if err := cl.List(ctx, &apps, ctrlclient.InNamespace(ns)); err != nil && !apierrors.IsNotFound(err) {
		return translateK8sError(err)
	}
	var liveRefs []string
	for i := range apps.Items {
		app := &apps.Items[i]
		if !app.DeletionTimestamp.IsZero() {
			continue
		}
		if appReferencesConnection(app, name.RepoConnection) {
			liveRefs = append(liveRefs, app.Name)
		}
	}
	if len(liveRefs) > 0 {
		slices.Sort(liveRefs)
		return fmt.Errorf("%w: referenced by %s", biz.ErrInUse, strings.Join(liveRefs, ", "))
	}

	err = k8scrud.Delete(
		ctx,
		cl,
		key,
		&devopsv1alpha1.RepoConnection{},
		k8scrud.WithExpectedEtag(expectedEtag),
		k8scrud.WithAllowMissing(allowMissing),
	)
	return translateK8sError(err)
}

func (r *repoConnectionRepo) ensureUniqueRepoURL(
	ctx context.Context,
	cl ctrlclient.Client,
	namespace, ignoreName, repoURL string,
) error {
	var list devopsv1alpha1.RepoConnectionList
	if err := cl.List(ctx, &list, ctrlclient.InNamespace(namespace)); err != nil {
		if apierrors.IsNotFound(err) {
			return nil
		}
		return translateK8sError(err)
	}
	for i := range list.Items {
		item := &list.Items[i]
		if item.Name == ignoreName {
			continue
		}
		if strings.EqualFold(strings.TrimRight(item.Spec.RepoURL, "/"), strings.TrimRight(repoURL, "/")) {
			return errors.Join(biz.ErrAlreadyExists, fmt.Errorf("repo_url %q is already registered by connection %q", repoURL, item.Name))
		}
	}
	return nil
}

func (r *repoConnectionRepo) projectRepoConnection(
	ctx context.Context,
	cl ctrlclient.Client,
	projectID string,
	cr *devopsv1alpha1.RepoConnection,
	knownSecret *corev1.Secret,
) (*devopsv1.RepoConnection, error) {
	out, err := r.readMapper.TryToDTO(cr)
	if err != nil {
		return nil, err
	}
	out.Name = devopsv1.NewRepoConnectionName(projectID, cr.Name).MustFormat()

	hasToken := cr.Status.HasToken
	hasWebhook := cr.Status.HasWebhookSecret
	if cr.Spec.SecretRef == nil || strings.TrimSpace(cr.Spec.SecretRef.Name) == "" {
		hasToken = false
		hasWebhook = false
	} else if knownSecret != nil {
		hasToken = strings.TrimSpace(string(knownSecret.Data[secretKeyToken])) != ""
		hasWebhook = strings.TrimSpace(string(knownSecret.Data[secretKeyWebhookSecret])) != ""
	} else {
		var sec corev1.Secret
		if err := cl.Get(ctx, types.NamespacedName{Namespace: cr.Namespace, Name: cr.Spec.SecretRef.Name}, &sec); err == nil {
			hasToken = strings.TrimSpace(string(sec.Data[secretKeyToken])) != ""
			hasWebhook = strings.TrimSpace(string(sec.Data[secretKeyWebhookSecret])) != ""
		}
	}
	out.HasToken = hasToken
	out.HasWebhookSecret = hasWebhook
	return out, nil
}

func buildRepoSecretData(username, token, webhookSecret string) map[string][]byte {
	data := map[string][]byte{}
	if username != "" {
		data[secretKeyUsername] = []byte(username)
	}
	if token != "" {
		data[secretKeyToken] = []byte(token)
	}
	if webhookSecret != "" {
		data[secretKeyWebhookSecret] = []byte(webhookSecret)
	}
	return data
}

func applySecretKeyPatch(data map[string][]byte, key string, val *string) {
	if val == nil {
		return
	}
	if *val == "" {
		delete(data, key)
		return
	}
	data[key] = []byte(*val)
}

func upsertManagedSecret(ctx context.Context, cl ctrlclient.Client, desired *corev1.Secret) error {
	var existing corev1.Secret
	err := cl.Get(ctx, types.NamespacedName{Namespace: desired.Namespace, Name: desired.Name}, &existing)
	if err != nil {
		if !apierrors.IsNotFound(err) {
			return err
		}
		return cl.Create(ctx, desired)
	}
	if existing.Labels == nil {
		existing.Labels = map[string]string{}
	}
	for k, v := range desired.Labels {
		existing.Labels[k] = v
	}
	existing.Type = desired.Type
	existing.Data = desired.Data
	return cl.Update(ctx, &existing)
}

func appReferencesConnection(app *devopsv1alpha1.Application, connName string) bool {
	if app.Spec.Source != nil && app.Spec.Source.ConnectionRef == connName {
		return true
	}
	if app.Spec.Delivery != nil {
		for _, t := range app.Spec.Delivery.Targets {
			if t.ConnectionRef == connName {
				return true
			}
		}
	}
	return false
}
