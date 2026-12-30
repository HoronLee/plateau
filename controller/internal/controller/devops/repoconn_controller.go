/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package devops

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	devopsv1alpha1 "github.com/HoronLee/plateau/controller/api/devops/v1alpha1"
	"github.com/HoronLee/plateau/infra/k8s"
	"github.com/HoronLee/plateau/internal/ns"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

// +kubebuilder:rbac:groups="",resources=secrets,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=pipelinesascode.tekton.dev,resources=repositories,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=tekton.dev,resources=pipelineruns,verbs=create

const repoSecretPrefix = "devops-repo-"

var (
	errPaCURLConflict = errors.New("repository URL already claimed in CI")
	errRepoDeleting   = errors.New("waiting for deletion")
)

// RepoConnReconciler reconciles RepoConn resources into PaC Repositories and Argo CD repo secrets.
type RepoConnReconciler struct {
	client.Client
	Scheme          *runtime.Scheme
	Pool            *k8s.Pool
	Registry        *ProjectRegistry
	ArgoCDNamespace string
}

// Reconcile synchronizes credentials status, reference tracking, PaC Repository, and Argo CD repository Secret.
func (r *RepoConnReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	if !strings.HasPrefix(req.Namespace, ns.DevOps.Prefix+"-") {
		return ctrl.Result{}, nil
	}
	project, err := verifyProjectSpace(ctx, r.Client, req.Namespace)
	if err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	var conn devopsv1alpha1.RepoConn
	if err := r.Get(ctx, req.NamespacedName, &conn); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if conn.UID == "" || project.UID == "" {
		return ctrl.Result{}, errors.New("RepoConn or project Namespace lacks a UID")
	}
	if !controllerutil.ContainsFinalizer(&conn, devopsv1alpha1.RepoConnFinalizer) {
		if !conn.DeletionTimestamp.IsZero() {
			return ctrl.Result{}, nil
		}
		controllerutil.AddFinalizer(&conn, devopsv1alpha1.RepoConnFinalizer)
		return ctrl.Result{}, r.Update(ctx, &conn)
	}

	status := conn.Status
	refs, source, delivery, err := r.collectReferences(ctx, conn.Namespace, conn.Name)
	if err != nil {
		return r.finishConn(ctx, &conn, status, repoAPIError("list referencing Applications", err),
			repoCondition("Ready", metav1.ConditionFalse, "ReferenceCheckFailed", "Unable to check Application references"))
	}
	status.ReferencedBy = refs
	if !conn.DeletionTimestamp.IsZero() {
		return r.reconcileDelete(ctx, &conn, project, status)
	}

	creds, credCond, err := r.evaluateCredentials(ctx, &conn)
	if credCond.Status != metav1.ConditionTrue {
		return r.finishConn(ctx, &conn, status, err, credCond,
			repoCondition("PaCRepoReady", metav1.ConditionFalse, "CredentialsNotReady", "Waiting for Git credentials"),
			repoCondition("ArgoRepoReady", metav1.ConditionFalse, "CredentialsNotReady", "Waiting for Git credentials"),
			repoCondition("Ready", metav1.ConditionFalse, "DependencyFailed", credCond.Message))
	}
	status.HasToken = len(creds.token) != 0
	status.HasWebhookSecret = len(creds.webhook) != 0

	privateDelivery := delivery && status.HasToken
	argoErr := r.reconcileArgoRepoSecret(ctx, &conn, privateDelivery, creds)
	needsPaC := (source || status.HasWebhookSecret) && supportsPaC(conn.Spec.Provider)
	pacErr := r.reconcilePaCRepo(ctx, &conn, project, needsPaC, creds)
	if pacErr == nil {
		status.PaCRepoName = ""
		if needsPaC {
			status.PaCRepoName = conn.Name
		}
	}
	ready := repoCondition("Ready", metav1.ConditionTrue, "AllReady", "RepoConn is reconciled and ready")
	if pacErr != nil || argoErr != nil {
		ready = repoCondition("Ready", metav1.ConditionFalse, "DependencyFailed", "Repository projection failed")
	}
	return r.finishConn(ctx, &conn, status, errors.Join(pacErr, argoErr), credCond,
		projectionCondition("PaCRepoReady", "PaC Repository", needsPaC, pacErr),
		projectionCondition("ArgoRepoReady", "Argo CD repository Secret", privateDelivery, argoErr), ready)
}

func repoCondition(kind string, status metav1.ConditionStatus, reason, message string) metav1.Condition {
	return metav1.Condition{Type: kind, Status: status, Reason: reason, Message: message}
}

func projectionCondition(kind, resource string, required bool, err error) metav1.Condition {
	if err != nil {
		reason := "ReconcileError"
		switch {
		case errors.Is(err, k8s.ErrNamespaceConflict):
			reason = "OwnershipConflict"
		case errors.Is(err, errPaCURLConflict):
			reason = "URLConflict"
		case errors.Is(err, errRepoDeleting):
			reason = "Deleting"
		}
		return repoCondition(kind, metav1.ConditionFalse, reason, resource+": "+err.Error())
	}
	if !required {
		return repoCondition(kind, metav1.ConditionTrue, "NotRequired", resource+" is not required")
	}
	return repoCondition(kind, metav1.ConditionTrue, "Reconciled", resource+" is synchronized")
}

func repoAPIError(action string, err error) error {
	if errors.Is(err, k8s.ErrNamespaceConflict) {
		return fmt.Errorf("%s: %w", action, k8s.ErrNamespaceConflict)
	}
	return fmt.Errorf("%s failed (%s)", action, apierrors.ReasonForError(err))
}

func (r *RepoConnReconciler) finishConn(
	ctx context.Context,
	conn *devopsv1alpha1.RepoConn,
	status devopsv1alpha1.RepoConnStatus,
	reconcileErr error,
	conditions ...metav1.Condition,
) (ctrl.Result, error) {
	status.ObservedGeneration = conn.Generation
	changed := status.ObservedGeneration != conn.Status.ObservedGeneration || status.HasToken != conn.Status.HasToken ||
		status.HasWebhookSecret != conn.Status.HasWebhookSecret || status.PaCRepoName != conn.Status.PaCRepoName ||
		!slices.Equal(status.ReferencedBy, conn.Status.ReferencedBy)
	for _, condition := range conditions {
		condition.ObservedGeneration = conn.Generation
		if meta.SetStatusCondition(&status.Conditions, condition) {
			changed = true
		}
	}
	if changed {
		conn.Status = status
		if err := r.Status().Update(ctx, conn); err != nil {
			return ctrl.Result{}, err
		}
	}
	if errors.Is(reconcileErr, errRepoDeleting) {
		return ctrl.Result{RequeueAfter: 3 * time.Second}, nil
	}
	return ctrl.Result{}, reconcileErr
}

func (r *RepoConnReconciler) reconcileDelete(
	ctx context.Context,
	conn *devopsv1alpha1.RepoConn,
	project *corev1.Namespace,
	status devopsv1alpha1.RepoConnStatus,
) (ctrl.Result, error) {
	if len(status.ReferencedBy) != 0 {
		return r.finishConn(ctx, conn, status, nil, repoCondition("Ready", metav1.ConditionFalse, "DeletingBlockedInUse",
			"RepoConn is still referenced by applications: "+strings.Join(status.ReferencedBy, ", ")))
	}
	kind, resource := "PaCRepoReady", "PaC Repository"
	err := r.reconcilePaCRepo(ctx, conn, project, false, repoCredentials{})
	if err == nil {
		status.PaCRepoName = ""
		kind, resource = "ArgoRepoReady", "Argo CD repository Secret"
		err = r.reconcileArgoRepoSecret(ctx, conn, false, repoCredentials{})
	}
	if err == nil {
		kind, resource = "CredentialsReady", "Git credential Secret"
		err = r.deleteManagedCredentialSecret(ctx, conn)
	}
	if err != nil {
		failed := projectionCondition(kind, resource, false, err)
		return r.finishConn(ctx, conn, status, err, failed, repoCondition("Ready", metav1.ConditionFalse, "CleanupBlocked", failed.Message))
	}
	controllerutil.RemoveFinalizer(conn, devopsv1alpha1.RepoConnFinalizer)
	return ctrl.Result{}, r.Update(ctx, conn)
}

func (r *RepoConnReconciler) collectReferences(
	ctx context.Context,
	namespace, connName string,
) (referencedBy []string, usedBySource bool, usedByDelivery bool, err error) {
	var apps devopsv1alpha1.ApplicationList
	if err := r.List(ctx, &apps, client.InNamespace(namespace)); err != nil {
		return nil, false, false, err
	}
	for i := range apps.Items {
		app := &apps.Items[i]
		if !app.DeletionTimestamp.IsZero() {
			continue
		}
		referenced := false
		if app.Spec.Source != nil && app.Spec.Source.ConnRef == connName {
			usedBySource = true
			referenced = true
		}
		if app.Spec.Delivery != nil {
			for _, t := range app.Spec.Delivery.Targets {
				if t.ConnRef == connName {
					usedByDelivery = true
					referenced = true
				}
			}
		}
		if referenced {
			referencedBy = append(referencedBy, app.Name)
		}
	}
	slices.Sort(referencedBy)
	return referencedBy, usedBySource, usedByDelivery, nil
}

type repoCredentials struct {
	username       string
	token, webhook []byte
}

func verifyGitOrigin(conn *devopsv1alpha1.RepoConn, sec *corev1.Secret) error {
	if err := verifyOwner(sec, conn.UID, map[string]string{devopsv1alpha1.LabelConnName: conn.Name}); err != nil {
		return err
	}
	if sec.Type != corev1.SecretTypeOpaque {
		return fmt.Errorf("%w: Git Secret %q has the wrong type", k8s.ErrNamespaceConflict, sec.Name)
	}
	if sec.Annotations[devopsv1alpha1.AnnotationRepoURL] != conn.Spec.RepoURL ||
		sec.Annotations[devopsv1alpha1.AnnotationProvider] != conn.Spec.Provider ||
		sec.Annotations[devopsv1alpha1.AnnotationProviderURL] != conn.Spec.ProviderURL {
		return fmt.Errorf("%w: Git Secret %q does not match the repository endpoint", k8s.ErrNamespaceConflict, sec.Name)
	}
	return nil
}

func (r *RepoConnReconciler) evaluateCredentials(ctx context.Context, conn *devopsv1alpha1.RepoConn) (repoCredentials, metav1.Condition, error) {
	const kind = "CredentialsReady"
	if conn.Spec.SecretRef == nil {
		return repoCredentials{}, repoCondition(kind, metav1.ConditionTrue, "PublicRepo", "No credential Secret referenced"), nil
	}
	key := client.ObjectKey{Namespace: conn.Namespace, Name: conn.Spec.SecretRef.Name}
	if key.Name != repoSecretPrefix+conn.Name {
		return repoCredentials{}, repoCondition(kind, metav1.ConditionFalse, "OwnershipConflict", "Git Secret name does not match RepoConn"), k8s.ErrNamespaceConflict
	}
	var sec corev1.Secret
	if err := r.Get(ctx, key, &sec); err != nil {
		reason := "SecretReadFailed"
		if apierrors.IsNotFound(err) {
			reason = "SecretNotFound"
		}
		failure := repoAPIError("read Git Secret "+key.Name, err)
		return repoCredentials{}, repoCondition(kind, metav1.ConditionFalse, reason, failure.Error()), failure
	}
	if !sec.DeletionTimestamp.IsZero() {
		return repoCredentials{}, repoCondition(kind, metav1.ConditionFalse, "SecretDeleting", "Git Secret is terminating"), errRepoDeleting
	}
	if err := verifyGitOrigin(conn, &sec); err != nil {
		return repoCredentials{}, repoCondition(kind, metav1.ConditionFalse, "OwnershipConflict", err.Error()), err
	}
	return repoCredentials{
		username: strings.TrimSpace(string(sec.Data[devopsv1alpha1.SecretKeyUsername])),
		token:    bytes.TrimSpace(sec.Data[devopsv1alpha1.SecretKeyToken]),
		webhook:  bytes.TrimSpace(sec.Data[devopsv1alpha1.SecretKeyWebhookSecret]),
	}, repoCondition(kind, metav1.ConditionTrue, "SecretResolved", "Resolved Git Secret "+key.Name), nil
}

func supportsPaC(provider string) bool {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "forgejo", "gitea", "github", "gitlab":
		return true
	}
	return false
}

func repoProjection(conn *devopsv1alpha1.RepoConn, namespace, name string) metav1.ObjectMeta {
	return metav1.ObjectMeta{
		Name:      name,
		Namespace: namespace,
		Labels: map[string]string{
			k8s.LabelManagedBy:           k8s.ManagedByPlateau,
			LabelProjectNamespace:        conn.Namespace,
			devopsv1alpha1.LabelConnName: conn.Name,
		},
		Annotations: map[string]string{k8s.AnnotationOwnerUID: string(conn.UID)},
	}
}

func (r *RepoConnReconciler) ciClient() (kubernetes.Interface, error) {
	if r.Pool == nil {
		return nil, errors.New("CI cluster pool is not configured")
	}
	cluster, err := r.Pool.ClientFor("local", ns.DevOpsCI.Product)
	if err != nil {
		return nil, repoAPIError("resolve CI cluster", err)
	}
	if local, err := r.Pool.IsInCluster("local", ns.DevOpsCI.Product); err != nil || !local {
		return nil, errors.New("CI must use the management cluster")
	}
	return cluster, nil
}

func (r *RepoConnReconciler) reconcilePaCRepo(
	ctx context.Context,
	conn *devopsv1alpha1.RepoConn,
	project *corev1.Namespace,
	required bool,
	creds repoCredentials,
) error {
	cluster, err := r.ciClient()
	if err != nil {
		return err
	}
	projectID := project.Annotations[k8s.MetadataKeyProjectID]
	if !required {
		ci, err := ns.DevOpsCI.Get(ctx, cluster, projectID, "")
		if apierrors.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return repoAPIError("verify CI Namespace for cleanup", err)
		}
		return r.deletePaCRepo(ctx, conn, ci.Name)
	}

	ci, err := ns.DevOpsCI.Ensure(ctx, cluster, projectID, "")
	if err != nil {
		return repoAPIError("ensure CI Namespace", err)
	}
	list := &unstructured.UnstructuredList{}
	list.SetGroupVersionKind(pacRepoListGVK)
	if err := r.List(ctx, list, client.InNamespace(ci.Name)); err != nil {
		return repoAPIError("list CI Repositories", err)
	}
	for i := range list.Items {
		other := &list.Items[i]
		if other.GetName() == conn.Name {
			if err := verifyOwner(other, conn.UID, map[string]string{LabelProjectNamespace: conn.Namespace, devopsv1alpha1.LabelConnName: conn.Name}); err != nil {
				return err
			}
			continue
		}
		url, _, _ := unstructured.NestedString(other.Object, "spec", "url")
		if strings.EqualFold(strings.TrimRight(url, "/"), strings.TrimRight(conn.Spec.RepoURL, "/")) {
			return fmt.Errorf("%w by Repository %q", errPaCURLConflict, other.GetName())
		}
	}

	registry, err := r.Registry.ensure(ctx, r.Client, conn.Namespace)
	if err != nil {
		return repoAPIError("obtain project registry Secret", err)
	}
	if err := syncRegistryCopy(ctx, cluster, ci.Name, registry, project.UID); err != nil {
		return repoAPIError("synchronize CI registry Secret", err)
	}
	return r.syncPaCRepo(ctx, conn, projectID, ci.Name, creds)
}

func (r *RepoConnReconciler) syncPaCRepo(
	ctx context.Context,
	conn *devopsv1alpha1.RepoConn,
	projectID, ciNS string,
	creds repoCredentials,
) error {
	identity := repoProjection(conn, ciNS, conn.Name)
	existing := &unstructured.Unstructured{}
	existing.SetGroupVersionKind(pacRepoGVK)
	found, err := r.getRepoProjection(ctx, conn, identity, existing)
	if err != nil {
		return err
	}

	copyMeta := repoProjection(conn, ciNS, repoSecretPrefix+conn.Name)
	var data map[string][]byte
	if len(creds.token) != 0 || len(creds.webhook) != 0 {
		data = make(map[string][]byte, 2)
		if len(creds.token) != 0 {
			data[devopsv1alpha1.SecretKeyToken] = creds.token
		}
		if len(creds.webhook) != 0 {
			data[devopsv1alpha1.SecretKeyWebhookSecret] = creds.webhook
		}
		if found {
			if err := r.detachOldEndpoint(ctx, existing, conn); err != nil {
				return err
			}
		}
		if err := r.syncRepoSecret(ctx, conn, copyMeta, data); err != nil {
			return err
		}
	}

	desired := newPaCRepoObject(conn, projectID, creds.username, len(creds.token) != 0, len(creds.webhook) != 0)
	desired.SetNamespace(ciNS)
	desired.SetLabels(identity.Labels)
	desired.SetAnnotations(identity.Annotations)
	if !found {
		if err := r.Create(ctx, desired); apierrors.IsAlreadyExists(err) {
			found, err = r.getRepoProjection(ctx, conn, identity, existing)
			if err != nil {
				return err
			}
			if !found {
				return errors.New("PaC Repository disappeared during creation")
			}
		} else if err != nil {
			return repoAPIError("create PaC Repository", err)
		}
	}
	if found {
		spec, _ := existing.Object["spec"].(map[string]any)
		if spec == nil {
			spec = make(map[string]any)
			existing.Object["spec"] = spec
		}
		changed := false
		for key, value := range desired.Object["spec"].(map[string]any) {
			if !reflect.DeepEqual(spec[key], value) {
				spec[key] = value
				changed = true
			}
		}
		if changed {
			if err := r.Update(ctx, existing); err != nil {
				return repoAPIError("update PaC Repository", err)
			}
		}
	}
	if len(data) == 0 {
		return r.syncRepoSecret(ctx, conn, copyMeta, nil)
	}
	return nil
}

func (r *RepoConnReconciler) detachOldEndpoint(ctx context.Context, repo *unstructured.Unstructured, conn *devopsv1alpha1.RepoConn) error {
	url, _, _ := unstructured.NestedString(repo.Object, "spec", "url")
	provider, _, _ := unstructured.NestedString(repo.Object, "spec", "git_provider", "type")
	providerURL, _, _ := unstructured.NestedString(repo.Object, "spec", "git_provider", "url")
	if url == conn.Spec.RepoURL && provider == conn.Spec.Provider && providerURL == conn.Spec.ProviderURL {
		return nil
	}
	git, _, _ := unstructured.NestedFieldNoCopy(repo.Object, "spec", "git_provider")
	refs, _ := git.(map[string]any)
	if refs["secret"] == nil && refs["webhook_secret"] == nil {
		return nil
	}
	delete(refs, "secret")
	delete(refs, "webhook_secret")
	if err := r.Update(ctx, repo); err != nil {
		return repoAPIError("detach previous PaC credentials", err)
	}
	return nil
}

func (r *RepoConnReconciler) reconcileArgoRepoSecret(ctx context.Context, conn *devopsv1alpha1.RepoConn, required bool, creds repoCredentials) error {
	identity := repoProjection(conn, argoNamespaceOrDefault(r.ArgoCDNamespace), ArgoRepoSecretName(conn.Namespace, conn.Name))
	identity.Labels[ArgoCDSecretTypeLabel] = "repository"
	if !required {
		return r.syncRepoSecret(ctx, conn, identity, nil)
	}
	user := creds.username
	if user == "" {
		user = "oauth2"
	}
	return r.syncRepoSecret(ctx, conn, identity, map[string][]byte{
		"type": []byte("git"), "url": []byte(conn.Spec.RepoURL), "username": []byte(user), "password": creds.token,
	})
}

func (r *RepoConnReconciler) getRepoProjection(ctx context.Context, conn *devopsv1alpha1.RepoConn, identity metav1.ObjectMeta, obj client.Object) (bool, error) {
	key := client.ObjectKey{Namespace: identity.Namespace, Name: identity.Name}
	if err := r.Get(ctx, key, obj); err != nil {
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		return false, repoAPIError("read projection "+key.String(), err)
	}
	if err := verifyOwner(obj, conn.UID, identity.Labels); err != nil {
		return false, err
	}
	if !obj.GetDeletionTimestamp().IsZero() {
		return false, fmt.Errorf("%w of %s", errRepoDeleting, key)
	}
	return true, nil
}

func (r *RepoConnReconciler) syncRepoSecret(ctx context.Context, conn *devopsv1alpha1.RepoConn, identity metav1.ObjectMeta, data map[string][]byte) error {
	var sec corev1.Secret
	found, err := r.getRepoProjection(ctx, conn, identity, &sec)
	if err != nil {
		return err
	}
	if !found {
		if len(data) == 0 {
			return nil
		}
		desired := &corev1.Secret{ObjectMeta: identity, Type: corev1.SecretTypeOpaque, Data: data}
		if err := r.Create(ctx, desired); !apierrors.IsAlreadyExists(err) {
			if err != nil {
				return repoAPIError("create Secret "+identity.Name, err)
			}
			return nil
		}
		found, err = r.getRepoProjection(ctx, conn, identity, &sec)
		if err != nil {
			return err
		}
		if !found {
			return errors.New("projected Secret disappeared during creation")
		}
	}
	if sec.Type != corev1.SecretTypeOpaque {
		return fmt.Errorf("%w: Secret %q has the wrong type", k8s.ErrNamespaceConflict, sec.Name)
	}
	if len(data) == 0 {
		return r.removeRepoObject(ctx, &sec)
	}
	if maps.EqualFunc(sec.Data, data, bytes.Equal) {
		return nil
	}
	sec.Data = data
	if err := r.Update(ctx, &sec); err != nil {
		return repoAPIError("update Secret "+identity.Name, err)
	}
	return nil
}

func (r *RepoConnReconciler) deletePaCRepo(ctx context.Context, conn *devopsv1alpha1.RepoConn, ciNS string) error {
	repo := &unstructured.Unstructured{}
	repo.SetGroupVersionKind(pacRepoGVK)
	found, err := r.getRepoProjection(ctx, conn, repoProjection(conn, ciNS, conn.Name), repo)
	if err != nil {
		return err
	}
	if found {
		if err := r.removeRepoObject(ctx, repo); err != nil {
			return err
		}
	}
	return r.syncRepoSecret(ctx, conn, repoProjection(conn, ciNS, repoSecretPrefix+conn.Name), nil)
}

func (r *RepoConnReconciler) deleteManagedCredentialSecret(ctx context.Context, conn *devopsv1alpha1.RepoConn) error {
	if conn.Spec.SecretRef == nil {
		return nil
	}
	var sec corev1.Secret
	key := client.ObjectKey{Namespace: conn.Namespace, Name: conn.Spec.SecretRef.Name}
	if key.Name != repoSecretPrefix+conn.Name {
		return fmt.Errorf("%w: Git Secret name does not match RepoConn", k8s.ErrNamespaceConflict)
	}
	if err := r.Get(ctx, key, &sec); err != nil {
		if apierrors.IsNotFound(err) {
			return nil
		}
		return repoAPIError("read Git Secret "+key.Name, err)
	}
	if err := verifyGitOrigin(conn, &sec); err != nil {
		return err
	}
	if !sec.DeletionTimestamp.IsZero() {
		return fmt.Errorf("%w of Git Secret %q", errRepoDeleting, sec.Name)
	}
	return r.removeRepoObject(ctx, &sec)
}

func (r *RepoConnReconciler) removeRepoObject(ctx context.Context, obj client.Object) error {
	key, uid := client.ObjectKeyFromObject(obj), obj.GetUID()
	if err := deleteOwned(ctx, r.Client, obj); err != nil {
		return repoAPIError("delete "+key.String(), err)
	}
	if err := r.Get(ctx, key, obj); err != nil {
		if apierrors.IsNotFound(err) {
			return nil
		}
		return repoAPIError("confirm deletion of "+key.String(), err)
	}
	if obj.GetUID() != uid {
		return fmt.Errorf("%w: %s replaced during deletion", k8s.ErrNamespaceConflict, key)
	}
	return fmt.Errorf("%w of %s", errRepoDeleting, key)
}

// SetupWithManager registers RepoConnReconciler and bidirectional Watches.
func (r *RepoConnReconciler) SetupWithManager(mgr ctrl.Manager) error {
	repo := &unstructured.Unstructured{}
	repo.SetGroupVersionKind(pacRepoGVK)
	return ctrl.NewControllerManagedBy(mgr).
		For(&devopsv1alpha1.RepoConn{}).
		Watches(&devopsv1alpha1.Application{}, handler.EnqueueRequestsFromMapFunc(mapApplicationConns)).
		Watches(&corev1.Secret{}, handler.EnqueueRequestsFromMapFunc(r.mapSecretToConns)).
		Watches(repo, handler.EnqueueRequestsFromMapFunc(mapRepoProjection)).
		Named("devops-repoconn").
		Complete(r)
}

func mapApplicationConns(_ context.Context, obj client.Object) []reconcile.Request {
	app := obj.(*devopsv1alpha1.Application)
	var requests []reconcile.Request
	add := func(name string) {
		if name != "" {
			requests = append(requests, reconcile.Request{NamespacedName: client.ObjectKey{Namespace: app.Namespace, Name: name}})
		}
	}
	if app.Spec.Source != nil {
		add(app.Spec.Source.ConnRef)
	}
	if app.Spec.Delivery != nil {
		for _, target := range app.Spec.Delivery.Targets {
			add(target.ConnRef)
		}
	}
	return requests
}

func mapRepoProjection(_ context.Context, obj client.Object) []reconcile.Request {
	labels := obj.GetLabels()
	project, name := labels[LabelProjectNamespace], labels[devopsv1alpha1.LabelConnName]
	if project == "" || name == "" {
		return nil
	}
	return []reconcile.Request{{NamespacedName: client.ObjectKey{Namespace: project, Name: name}}}
}

func (r *RepoConnReconciler) mapSecretToConns(ctx context.Context, obj client.Object) []reconcile.Request {
	space := obj.GetNamespace()
	management := strings.HasPrefix(space, ns.DevOps.Prefix+"-")
	ci := strings.HasPrefix(space, ns.DevOpsCI.Prefix+"-")
	if obj.GetName() == RegistrySecretName && (management || ci) {
		if ci {
			var ciSpace corev1.Namespace
			if err := r.Get(ctx, client.ObjectKey{Name: space}, &ciSpace); err == nil {
				space, _ = ns.DevOps.Name(ciSpace.Annotations[k8s.MetadataKeyProjectID])
			} else {
				space = obj.GetLabels()[LabelProjectNamespace]
			}
		}
		if space == "" {
			return nil
		}
		if _, err := verifyProjectSpace(ctx, r.Client, space); err != nil {
			return nil
		}
		var list devopsv1alpha1.RepoConnList
		if err := r.List(ctx, &list, client.InNamespace(space)); err != nil {
			return nil
		}
		requests := make([]reconcile.Request, 0, len(list.Items))
		for i := range list.Items {
			requests = append(requests, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(&list.Items[i])})
		}
		return requests
	}
	if ci || space == argoNamespaceOrDefault(r.ArgoCDNamespace) {
		return mapRepoProjection(ctx, obj)
	}
	if name, ok := strings.CutPrefix(obj.GetName(), repoSecretPrefix); management && ok && name != "" {
		return []reconcile.Request{{NamespacedName: client.ObjectKey{Namespace: space, Name: name}}}
	}
	return nil
}
