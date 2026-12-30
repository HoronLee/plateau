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
	"github.com/HoronLee/plateau/infra/k8s"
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
func (r *repoConnRepo) CheckRepoConnWrite(ctx context.Context, name devopsv1.RepoConnName, repoURL string, creating bool) error {
	ns, err := r.data.resolveProjectNamespace(ctx, name.Project)
	if creating && errors.Is(err, biz.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return r.checkRepoConnWrite(ctx, ns, name, repoURL, creating)
}

func (r *repoConnRepo) checkRepoConnWrite(ctx context.Context, ns string, name devopsv1.RepoConnName, repoURL string, creating bool) error {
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
	if current != nil {
		if !current.DeletionTimestamp.IsZero() {
			return biz.ErrConflict
		}
		if current.Spec.SecretRef != nil {
			_, err := loadRepoSecret(ctx, cl, current)
			return err
		}
	}
	var sec corev1.Secret
	err := cl.Get(ctx, types.NamespacedName{Namespace: ns, Name: managedRepoSecretName(name.RepoConn)}, &sec)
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

	if err := r.checkRepoConnWrite(ctx, ns, name, input.RepoURL, true); err != nil {
		return nil, err
	}

	secretData := buildRepoSecretData(input.Username, input.Token, input.WebhookSecret)
	cr := &devopsv1alpha1.RepoConn{
		ObjectMeta: metav1.ObjectMeta{
			Name:       name.RepoConn,
			Namespace:  ns,
			Finalizers: []string{devopsv1alpha1.RepoConnFinalizer},
		},
		Spec: devopsv1alpha1.RepoConnSpec{
			DisplayName: input.DisplayName,
			RepoURL:     input.RepoURL,
			Provider:    input.Provider,
			ProviderURL: input.ProviderURL,
		},
	}
	if len(secretData) > 0 {
		cr.Spec.SecretRef = &corev1.LocalObjectReference{Name: managedRepoSecretName(name.RepoConn)}
	}
	if err := k8scrud.Create(ctx, cl, cr); err != nil {
		return nil, translateK8sError(err)
	}

	var createdSecret *corev1.Secret
	if len(secretData) > 0 {
		if cr.UID == "" {
			return nil, biz.ErrConflict
		}
		createdSecret = newRepoSecret(cr)
		createdSecret.Data = secretData
		if err := cl.Create(ctx, createdSecret); err != nil {
			r.rollbackCreatedRepoConn(ctx, cr)
			return nil, translateK8sError(err)
		}
	}
	return r.projectRepoConn(ctx, cl, name.Project, cr, createdSecret)
}

func (r *repoConnRepo) GetRepoConn(
	ctx context.Context,
	name devopsv1.RepoConnName,
) (*devopsv1.RepoConn, error) {
	ns, err := r.data.resolveProjectNamespace(ctx, name.Project)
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
	ns, err := r.data.resolveProjectNamespace(ctx, name.Project)
	if err != nil {
		return nil, biz.GitEndpoint{}, "", err
	}
	var cr devopsv1alpha1.RepoConn
	if err := k8scrud.Get(ctx, r.data.client, types.NamespacedName{Namespace: ns, Name: name.RepoConn}, &cr); err != nil {
		return nil, biz.GitEndpoint{}, "", translateK8sError(err)
	}
	return r.projectRepoConnCredentials(ctx, name.Project, &cr)
}

func (r *repoConnRepo) ListRepoConns(
	ctx context.Context,
	projectID string,
	query corecrud.ListQuery,
) (corecrud.ListResult[*devopsv1.RepoConn], error) {
	ns, err := r.data.resolveProjectNamespace(ctx, projectID)
	if errors.Is(err, biz.ErrNotFound) {
		return emptyListResult[devopsv1alpha1.RepoConn, devopsv1.RepoConn](query, r.listFields, "devops.repoConns.v1:"+projectID)
	}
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
	ns, err := r.data.resolveProjectNamespace(ctx, name.Project)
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
	if cr.UID == "" || !cr.DeletionTimestamp.IsZero() {
		return nil, biz.ErrConflict
	}
	previous, err := loadRepoSecret(ctx, cl, &cr)
	if err != nil {
		return nil, err
	}

	if patch.RepoURL != nil && *patch.RepoURL != cr.Spec.RepoURL {
		if err := r.checkRepoConnWrite(ctx, ns, name, *patch.RepoURL, false); err != nil {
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
	if patch.Username != nil || patch.Token != nil || patch.WebhookSecret != nil ||
		(previous != nil && !repoSecretMatchesEndpoint(previous, &cr)) {
		var sec *corev1.Secret
		if previous == nil {
			sec = newRepoSecret(&cr)
		} else {
			next := *previous
			next.Annotations = maps.Clone(previous.Annotations)
			next.Data = maps.Clone(previous.Data)
			sec = &next
			bindRepoEndpoint(sec, &cr)
		}
		if sec.Data == nil {
			sec.Data = make(map[string][]byte)
		}
		applySecretKeyPatch(sec.Data, devopsv1alpha1.SecretKeyUsername, patch.Username)
		applySecretKeyPatch(sec.Data, devopsv1alpha1.SecretKeyToken, patch.Token)
		applySecretKeyPatch(sec.Data, devopsv1alpha1.SecretKeyWebhookSecret, patch.WebhookSecret)
		if len(sec.Data) == 0 {
			removedSecret = previous
			cr.Spec.SecretRef = nil
		} else {
			if previous == nil {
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
			r.rollbackRepoSecret(ctx, updatedSecret, previous)
		}
		return nil, translateK8sError(err)
	}
	if removedSecret != nil {
		if err := deleteVerified(ctx, cl, removedSecret, true); err != nil {
			return nil, err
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
	ns, err := r.data.resolveProjectNamespace(ctx, name.Project)
	if allowMissing && errors.Is(err, biz.ErrNotFound) {
		return nil
	}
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
	if cr.Spec.SecretRef != nil {
		if _, err := loadRepoSecret(ctx, cl, &cr); err != nil && !apierrors.IsNotFound(err) {
			return err
		}
	}

	return deleteVerified(ctx, cl, &cr, allowMissing)
}

func (r *repoConnRepo) projectRepoConnCredentials(
	ctx context.Context,
	projectID string,
	cr *devopsv1alpha1.RepoConn,
) (*devopsv1.RepoConn, biz.GitEndpoint, string, error) {
	if !cr.DeletionTimestamp.IsZero() {
		return nil, biz.GitEndpoint{}, "", biz.ErrConflict
	}
	sec, err := loadRepoSecret(ctx, r.data.client, cr)
	if err != nil {
		return nil, biz.GitEndpoint{}, "", err
	}
	dto, err := r.projectRepoConn(ctx, r.data.client, projectID, cr, sec)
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
		ep.Username = strings.TrimSpace(string(sec.Data[devopsv1alpha1.SecretKeyUsername]))
		ep.Token = strings.TrimSpace(string(sec.Data[devopsv1alpha1.SecretKeyToken]))
		webhookSecret = strings.TrimSpace(string(sec.Data[devopsv1alpha1.SecretKeyWebhookSecret]))
	}
	return dto, ep, webhookSecret, nil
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

	if knownSecret == nil && cr.Spec.SecretRef != nil {
		knownSecret, err = loadRepoSecret(ctx, cl, cr)
		if err != nil {
			return nil, err
		}
	}
	out.HasToken = knownSecret != nil && strings.TrimSpace(string(knownSecret.Data[devopsv1alpha1.SecretKeyToken])) != ""
	out.HasWebhookSecret = knownSecret != nil && strings.TrimSpace(string(knownSecret.Data[devopsv1alpha1.SecretKeyWebhookSecret])) != ""
	return out, nil
}

func buildRepoSecretData(username, token, webhookSecret string) map[string][]byte {
	data := map[string][]byte{}
	if username != "" {
		data[devopsv1alpha1.SecretKeyUsername] = []byte(username)
	}
	if token != "" {
		data[devopsv1alpha1.SecretKeyToken] = []byte(token)
	}
	if webhookSecret != "" {
		data[devopsv1alpha1.SecretKeyWebhookSecret] = []byte(webhookSecret)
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

func newRepoSecret(cr *devopsv1alpha1.RepoConn) *corev1.Secret {
	sec := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:        managedRepoSecretName(cr.Name),
			Namespace:   cr.Namespace,
			Labels:      map[string]string{k8s.LabelManagedBy: k8s.ManagedByPlateau, devopsv1alpha1.LabelConnName: cr.Name},
			Annotations: make(map[string]string, 4),
		},
		Type: corev1.SecretTypeOpaque,
	}
	bindRepoEndpoint(sec, cr)
	if cr.UID != "" {
		sec.Annotations[k8s.AnnotationOwnerUID] = string(cr.UID)
	}
	return sec
}

func bindRepoEndpoint(sec *corev1.Secret, cr *devopsv1alpha1.RepoConn) {
	sec.Annotations[devopsv1alpha1.AnnotationRepoURL] = cr.Spec.RepoURL
	sec.Annotations[devopsv1alpha1.AnnotationProvider] = cr.Spec.Provider
	sec.Annotations[devopsv1alpha1.AnnotationProviderURL] = cr.Spec.ProviderURL
}

func repoSecretMatchesEndpoint(sec *corev1.Secret, cr *devopsv1alpha1.RepoConn) bool {
	return sec.Annotations[devopsv1alpha1.AnnotationRepoURL] == cr.Spec.RepoURL &&
		sec.Annotations[devopsv1alpha1.AnnotationProvider] == cr.Spec.Provider &&
		sec.Annotations[devopsv1alpha1.AnnotationProviderURL] == cr.Spec.ProviderURL
}

func repoSecretMatchesSource(sec *corev1.Secret, cr *devopsv1alpha1.RepoConn) bool {
	return sec.DeletionTimestamp.IsZero() && sec.Type == corev1.SecretTypeOpaque &&
		sec.Labels[k8s.LabelManagedBy] == k8s.ManagedByPlateau && sec.Labels[devopsv1alpha1.LabelConnName] == cr.Name &&
		repoSecretMatchesEndpoint(sec, cr)
}

func loadRepoSecret(ctx context.Context, cl ctrlclient.Client, cr *devopsv1alpha1.RepoConn) (*corev1.Secret, error) {
	ref := cr.Spec.SecretRef
	if ref == nil {
		return nil, nil
	}
	if cr.UID == "" || ref.Name != managedRepoSecretName(cr.Name) {
		return nil, biz.ErrConflict
	}
	var sec corev1.Secret
	if err := cl.Get(ctx, types.NamespacedName{Namespace: cr.Namespace, Name: ref.Name}, &sec); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, errors.Join(biz.ErrConflict, err)
		}
		return nil, translateK8sError(err)
	}
	if !repoSecretMatchesSource(&sec, cr) || sec.Annotations[k8s.AnnotationOwnerUID] != string(cr.UID) {
		return nil, biz.ErrConflict
	}
	return &sec, nil
}

func (r *repoConnRepo) rollbackCreatedRepoConn(ctx context.Context, cr *devopsv1alpha1.RepoConn) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	cr.Finalizers = nil
	_ = r.data.client.Update(ctx, cr)
	_ = deleteVerified(ctx, r.data.client, cr, true)
}

func (r *repoConnRepo) rollbackRepoSecret(ctx context.Context, sec, previous *corev1.Secret) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	var err error
	if previous == nil {
		err = deleteVerified(ctx, r.data.client, sec, true)
	} else {
		previous.ResourceVersion = sec.ResourceVersion
		err = r.data.client.Update(ctx, previous)
	}
	if err != nil {
		r.data.log.WarnContext(ctx, "could not roll back repository credentials", "namespace", sec.Namespace, "name", sec.Name, "reason", apierrors.ReasonForError(err))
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
