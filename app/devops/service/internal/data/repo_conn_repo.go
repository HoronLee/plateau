package data

import (
	"context"
	"errors"
	"fmt"
	"maps"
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

type repoConnRepo struct {
	data       *Data
	readMapper *crudmapper.ResourceMapper[*devopsv1.RepoConn, devopsv1alpha1.RepoConn]
	listFields *slicecrud.ListFields[devopsv1alpha1.RepoConn]
}

// NewRepoConnRepo constructs the stateless Kubernetes-backed RepoConnRepo.
func NewRepoConnRepo(d *Data) (biz.RepoConnRepo, error) {
	if d == nil {
		return nil, fmt.Errorf("devops repo connection repo: data is nil")
	}
	readMapper, err := crudmapper.NewResourceMapper[*devopsv1.RepoConn, devopsv1alpha1.RepoConn](
		k8scrud.WithObjectMeta[*devopsv1.RepoConn, devopsv1alpha1.RepoConn](func(cr *devopsv1alpha1.RepoConn) int64 {
			return cr.Status.ObservedGeneration
		}),
		devopsConditionStatusOption(),
		crudmapper.WithStructPrefix("Spec", "Status"),
		crudmapper.WithPostToDTOHook(func(cr *devopsv1alpha1.RepoConn, dto *devopsv1.RepoConn) error {
			if targetURL, ok := biz.ResolveWebhookTargetURL(d.cfg, cr.Spec.RepoURL); ok {
				dto.WebhookUrl = targetURL
			} else {
				dto.WebhookUrl = d.cfg.GetPacWebhookUrl()
			}
			return nil
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("devops repo connection repo: build ResourceMapper: %w", err)
	}

	listFields, err := slicecrud.NewListFields[devopsv1alpha1.RepoConn](
		slicecrud.Bind(devopsv1.RepoConnFields.DisplayName, func(cr devopsv1alpha1.RepoConn) string {
			return cr.Spec.DisplayName
		}).Filter().Order(),
		slicecrud.Bind(devopsv1.RepoConnFields.RepoUrl, func(cr devopsv1alpha1.RepoConn) string {
			return cr.Spec.RepoURL
		}).Filter().Order(),
		slicecrud.Bind(devopsv1.RepoConnFields.Provider, func(cr devopsv1alpha1.RepoConn) string {
			return cr.Spec.Provider
		}).Filter().Order(),
		slicecrud.Bind(devopsv1.RepoConnFields.ProviderUrl, func(cr devopsv1alpha1.RepoConn) string {
			return cr.Spec.ProviderURL
		}).Filter(),
		slicecrud.Bind(devopsv1.RepoConnFields.PacRepoName, func(cr devopsv1alpha1.RepoConn) string {
			return cr.Status.PaCRepoName
		}).Filter(),
		slicecrud.Bind(devopsv1.RepoConnFields.HasToken, func(cr devopsv1alpha1.RepoConn) bool {
			return cr.Status.HasToken
		}).Filter(),
		slicecrud.Bind(devopsv1.RepoConnFields.HasWebhookSecret, func(cr devopsv1alpha1.RepoConn) bool {
			return cr.Status.HasWebhookSecret
		}).Filter(),
		slicecrud.Bind(devopsv1.RepoConnFields.CreateTime, func(cr devopsv1alpha1.RepoConn) time.Time {
			return cr.CreationTimestamp.Time
		}).Filter().Order(),
		slicecrud.DefaultOrder[devopsv1alpha1.RepoConn](devopsv1.RepoConnFields.CreateTime, corecrud.OrderDescending),
		slicecrud.CursorKey("name", corecrud.OrderAscending, func(cr devopsv1alpha1.RepoConn) string {
			return cr.Name
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("devops repo connection repo: build ListFields: %w", err)
	}

	return &repoConnRepo{
		data:       d,
		readMapper: readMapper,
		listFields: listFields,
	}, nil
}

// CheckRepoConnWrite rejects known collisions before a remote webhook is changed.
// Writes still enforce uniqueness and Kubernetes create/update preconditions.
func (r *repoConnRepo) CheckRepoConnWrite(ctx context.Context, name devopsv1.RepoConnName, repoURL string, creating bool) error {
	ns, err := resolveProjectNamespace(name.Project)
	if err != nil {
		return err
	}
	cl := r.data.client
	var list devopsv1alpha1.RepoConnList
	if err := cl.List(ctx, &list, ctrlclient.InNamespace(ns)); err != nil && !apierrors.IsNotFound(err) {
		return translateK8sError(err)
	}
	var current *devopsv1alpha1.RepoConn
	target := stripGitSuffixURL(repoURL)
	for i := range list.Items {
		item := &list.Items[i]
		if item.Name == name.RepoConn {
			if creating {
				return fmt.Errorf("%w: connection %q already exists", biz.ErrAlreadyExists, name.RepoConn)
			}
			current = item
			continue
		}
		if strings.EqualFold(stripGitSuffixURL(item.Spec.RepoURL), target) {
			return fmt.Errorf("%w: repo_url %q is already registered by connection %q", biz.ErrAlreadyExists, repoURL, item.Name)
		}
	}
	if !creating && current == nil {
		return biz.ErrNotFound
	}
	if current != nil && current.Spec.SecretRef != nil && current.Spec.SecretRef.Name != "" {
		return nil
	}
	var sec corev1.Secret
	err = cl.Get(ctx, types.NamespacedName{Namespace: ns, Name: managedRepoSecretName(name.RepoConn)}, &sec)
	if err == nil {
		return fmt.Errorf("%w: credential secret for connection %q already exists", biz.ErrAlreadyExists, name.RepoConn)
	}
	if !apierrors.IsNotFound(err) {
		return translateK8sError(err)
	}
	return nil
}

func (r *repoConnRepo) CreateRepoConn(
	ctx context.Context,
	name devopsv1.RepoConnName,
	input biz.RepoConnWriteInput,
) (*devopsv1.RepoConn, error) {
	ns, err := r.data.ensureProjectNamespace(ctx, name.Project)
	if err != nil {
		return nil, err
	}
	cl := r.data.client

	if err := r.CheckRepoConnWrite(ctx, name, input.RepoURL, true); err != nil {
		return nil, err
	}

	var secretRef *corev1.LocalObjectReference
	var createdSecret *corev1.Secret
	secretData := buildRepoSecretData(input.Username, input.Token, input.WebhookSecret)
	if len(secretData) > 0 {
		sec := newRepoSecret(ns, name.RepoConn, secretData)
		if err := cl.Create(ctx, sec); err != nil {
			return nil, translateK8sError(err)
		}
		createdSecret = sec
		secretRef = &corev1.LocalObjectReference{Name: sec.Name}
	}

	cr := &devopsv1alpha1.RepoConn{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name.RepoConn,
			Namespace: ns,
		},
		Spec: devopsv1alpha1.RepoConnSpec{
			DisplayName: input.DisplayName,
			RepoURL:     input.RepoURL,
			Provider:    input.Provider,
			ProviderURL: input.ProviderURL,
			SecretRef:   secretRef,
		},
	}
	if err := k8scrud.Create(ctx, cl, cr); err != nil {
		if createdSecret != nil {
			r.rollbackRepoSecret(ctx, createdSecret, nil)
		}
		return nil, translateK8sError(err)
	}

	return r.projectRepoConn(ctx, cl, name.Project, cr, createdSecret)
}

func (r *repoConnRepo) GetRepoConn(
	ctx context.Context,
	name devopsv1.RepoConnName,
) (*devopsv1.RepoConn, error) {
	ns, err := resolveProjectNamespace(name.Project)
	if err != nil {
		return nil, err
	}
	cl := r.data.client

	var cr devopsv1alpha1.RepoConn
	if err := k8scrud.Get(ctx, cl, types.NamespacedName{Namespace: ns, Name: name.RepoConn}, &cr); err != nil {
		return nil, translateK8sError(err)
	}
	return r.projectRepoConn(ctx, cl, name.Project, &cr, nil)
}

func (r *repoConnRepo) GetRepoConnCredentials(
	ctx context.Context,
	name devopsv1.RepoConnName,
) (*devopsv1.RepoConn, biz.GitEndpoint, string, error) {
	ns, err := resolveProjectNamespace(name.Project)
	if err != nil {
		return nil, biz.GitEndpoint{}, "", err
	}
	cl := r.data.client

	var cr devopsv1alpha1.RepoConn
	if err := k8scrud.Get(ctx, cl, types.NamespacedName{Namespace: ns, Name: name.RepoConn}, &cr); err != nil {
		return nil, biz.GitEndpoint{}, "", translateK8sError(err)
	}

	sec, err := loadRepoSecret(ctx, cl, &cr)
	if err != nil {
		return nil, biz.GitEndpoint{}, "", err
	}

	dto, err := r.projectRepoConn(ctx, cl, name.Project, &cr, sec)
	if err != nil {
		return nil, biz.GitEndpoint{}, "", err
	}
	ep := biz.GitEndpoint{
		Provider:    cr.Spec.Provider,
		ProviderURL: cr.Spec.ProviderURL,
		RepoURL:     cr.Spec.RepoURL,
	}
	webhookSecret := ""
	if sec != nil {
		ep.Username = strings.TrimSpace(string(sec.Data[secretKeyUsername]))
		ep.Token = strings.TrimSpace(string(sec.Data[secretKeyToken]))
		webhookSecret = strings.TrimSpace(string(sec.Data[secretKeyWebhookSecret]))
	}
	return dto, ep, webhookSecret, nil
}

func (r *repoConnRepo) EnsureWebhookSecret(
	ctx context.Context,
	name devopsv1.RepoConnName,
	expectedEtag, secret string,
) (*devopsv1.RepoConn, error) {
	return r.UpdateRepoConn(ctx, name, expectedEtag, biz.RepoConnPatch{WebhookSecret: &secret})
}

func (r *repoConnRepo) ListRepoConns(
	ctx context.Context,
	projectID string,
	query corecrud.ListQuery,
) (corecrud.ListResult[*devopsv1.RepoConn], error) {
	ns, err := resolveProjectNamespace(projectID)
	if err != nil {
		return corecrud.ListResult[*devopsv1.RepoConn]{}, err
	}
	cl := r.data.client

	var list devopsv1alpha1.RepoConnList
	result, err := k8scrud.ListNamespace(
		ctx,
		cl,
		ns,
		&list,
		func(l *devopsv1alpha1.RepoConnList) []devopsv1alpha1.RepoConn { return l.Items },
		query,
		r.listFields,
		[]byte("devops.repoConns.v1:"+projectID),
	)
	if err != nil {
		return corecrud.ListResult[*devopsv1.RepoConn]{}, translateK8sError(err)
	}

	rawItems := result.Items()
	dtos := make([]*devopsv1.RepoConn, 0, len(rawItems))
	for i := range rawItems {
		dto, projErr := r.projectRepoConn(ctx, cl, projectID, &rawItems[i], nil)
		if projErr != nil {
			return corecrud.ListResult[*devopsv1.RepoConn]{}, projErr
		}
		dtos = append(dtos, dto)
	}
	return corecrud.MapListResult(result, dtos), nil
}

func (r *repoConnRepo) UpdateRepoConn(
	ctx context.Context,
	name devopsv1.RepoConnName,
	expectedEtag string,
	patch biz.RepoConnPatch,
) (*devopsv1.RepoConn, error) {
	ns, err := resolveProjectNamespace(name.Project)
	if err != nil {
		return nil, err
	}
	cl := r.data.client

	var cr devopsv1alpha1.RepoConn
	if err := k8scrud.Get(ctx, cl, types.NamespacedName{Namespace: ns, Name: name.RepoConn}, &cr); err != nil {
		return nil, translateK8sError(err)
	}
	if expectedEtag != "" && cr.ResourceVersion != expectedEtag {
		return nil, biz.ErrEtagMismatch
	}

	if patch.RepoURL != nil && *patch.RepoURL != cr.Spec.RepoURL {
		if err := r.CheckRepoConnWrite(ctx, name, *patch.RepoURL, false); err != nil {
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

	var updatedSecret, removedSecret *corev1.Secret
	var previousData map[string][]byte
	if patch.Username != nil || patch.Token != nil || patch.WebhookSecret != nil {
		sec, err := loadRepoSecret(ctx, cl, &cr)
		if err != nil {
			return nil, err
		}
		if sec == nil {
			sec = newRepoSecret(ns, name.RepoConn, map[string][]byte{})
		} else {
			previousData = sec.Data
			if previousData == nil {
				previousData = map[string][]byte{}
			}
			sec.Data = maps.Clone(previousData)
		}
		applySecretKeyPatch(sec.Data, secretKeyUsername, patch.Username)
		applySecretKeyPatch(sec.Data, secretKeyToken, patch.Token)
		applySecretKeyPatch(sec.Data, secretKeyWebhookSecret, patch.WebhookSecret)
		if len(sec.Data) == 0 {
			if previousData != nil {
				removedSecret = sec
			}
			cr.Spec.SecretRef = nil
		} else {
			if previousData == nil {
				err = cl.Create(ctx, sec)
			} else {
				err = cl.Update(ctx, sec)
			}
			if err != nil {
				return nil, translateK8sError(err)
			}
			updatedSecret = sec
			cr.Spec.SecretRef = &corev1.LocalObjectReference{Name: sec.Name}
		}
	}

	if err := cl.Update(ctx, &cr); err != nil {
		if updatedSecret != nil {
			r.rollbackRepoSecret(ctx, updatedSecret, previousData)
		}
		return nil, translateK8sError(err)
	}
	if removedSecret != nil {
		if err := deleteRepoSecret(ctx, cl, removedSecret); err != nil {
			return nil, translateK8sError(err)
		}
	}
	return r.projectRepoConn(ctx, cl, name.Project, &cr, updatedSecret)
}

func (r *repoConnRepo) DeleteRepoConn(
	ctx context.Context,
	name devopsv1.RepoConnName,
	expectedEtag string,
	allowMissing bool,
) error {
	ns, err := resolveProjectNamespace(name.Project)
	if err != nil {
		return err
	}
	cl := r.data.client
	key := types.NamespacedName{Namespace: ns, Name: name.RepoConn}

	var cr devopsv1alpha1.RepoConn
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
		if appReferencesConn(app, name.RepoConn) {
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
		&devopsv1alpha1.RepoConn{},
		k8scrud.WithExpectedEtag(expectedEtag),
		k8scrud.WithAllowMissing(allowMissing),
	)
	return translateK8sError(err)
}

func (r *repoConnRepo) projectRepoConn(
	ctx context.Context,
	cl ctrlclient.Client,
	projectID string,
	cr *devopsv1alpha1.RepoConn,
	knownSecret *corev1.Secret,
) (*devopsv1.RepoConn, error) {
	out, err := r.readMapper.TryToDTO(cr)
	if err != nil {
		return nil, err
	}
	out.Name = devopsv1.NewRepoConnName(projectID, cr.Name).MustFormat()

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

func newRepoSecret(namespace, connName string, data map[string][]byte) *corev1.Secret {
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      managedRepoSecretName(connName),
			Namespace: namespace,
			Labels:    map[string]string{labelManagedBy: "plateau", labelConnName: connName},
		},
		Type: corev1.SecretTypeOpaque,
		Data: data,
	}
}

func loadRepoSecret(ctx context.Context, cl ctrlclient.Client, cr *devopsv1alpha1.RepoConn) (*corev1.Secret, error) {
	ref := cr.Spec.SecretRef
	if ref == nil || ref.Name == "" {
		return nil, nil
	}
	if ref.Name != managedRepoSecretName(cr.Name) {
		return nil, biz.ErrConflict
	}
	var sec corev1.Secret
	if err := cl.Get(ctx, types.NamespacedName{Namespace: cr.Namespace, Name: ref.Name}, &sec); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, nil
		}
		return nil, translateK8sError(err)
	}
	if sec.Labels[labelManagedBy] != "plateau" || sec.Labels[labelConnName] != cr.Name {
		return nil, biz.ErrConflict
	}
	return &sec, nil
}

func deleteRepoSecret(ctx context.Context, cl ctrlclient.Client, sec *corev1.Secret) error {
	return ctrlclient.IgnoreNotFound(cl.Delete(ctx, sec, ctrlclient.Preconditions{
		UID: &sec.UID, ResourceVersion: &sec.ResourceVersion,
	}))
}

// Only undo the Secret version written by this request. Another writer may
// already have updated or replaced it while the RepoConn write was in flight.
func (r *repoConnRepo) rollbackRepoSecret(ctx context.Context, sec *corev1.Secret, previousData map[string][]byte) {
	ctx = context.WithoutCancel(ctx)
	var err error
	if previousData == nil {
		err = deleteRepoSecret(ctx, r.data.client, sec)
	} else {
		sec.Data = previousData
		err = r.data.client.Update(ctx, sec)
	}
	if err != nil {
		r.data.log.WarnContext(ctx, "could not roll back repository credentials", "namespace", sec.Namespace, "name", sec.Name, "err", err)
	}
}

func appReferencesConn(app *devopsv1alpha1.Application, connName string) bool {
	if app.Spec.Source != nil && app.Spec.Source.ConnRef == connName {
		return true
	}
	if app.Spec.Delivery != nil {
		for _, t := range app.Spec.Delivery.Targets {
			if t.ConnRef == connName {
				return true
			}
		}
	}
	return false
}
