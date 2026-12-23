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
	"context"
	"fmt"
	"slices"
	"strings"

	devopsv1alpha1 "github.com/HoronLee/plateau/controller/api/devops/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

// +kubebuilder:rbac:groups="",resources=secrets,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=pipelinesascode.tekton.dev,resources=repositories,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=tekton.dev,resources=pipelineruns,verbs=create

// RepoConnectionReconciler reconciles RepoConnection resources into PaC Repositories and Argo CD repo secrets.
type RepoConnectionReconciler struct {
	client.Client
	Scheme          *runtime.Scheme
	ArgoCDNamespace string
}

// Reconcile synchronizes credentials status, reference tracking, PaC Repository, and Argo CD repository Secret.
func (r *RepoConnectionReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var conn devopsv1alpha1.RepoConnection
	if err := r.Get(ctx, req.NamespacedName, &conn); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	referencedBy, usedBySource, usedByDelivery, err := r.collectReferences(ctx, conn.Namespace, conn.Name)
	if err != nil {
		return ctrl.Result{}, err
	}

	if !conn.DeletionTimestamp.IsZero() {
		return r.reconcileDelete(ctx, &conn, referencedBy)
	}

	if !controllerutil.ContainsFinalizer(&conn, RepoConnectionFinalizer) {
		controllerutil.AddFinalizer(&conn, RepoConnectionFinalizer)
		if err := r.Update(ctx, &conn); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{}, nil
	}

	username, token, hasToken, hasWebhook, credCond, err := r.evaluateCredentials(ctx, &conn)
	if err != nil {
		return ctrl.Result{}, err
	}

	pacName, pacCond, pacErr := r.reconcilePaCRepository(ctx, &conn, usedBySource, username, hasToken, hasWebhook, credCond.Status == metav1.ConditionTrue)
	argoCond, argoErr := r.reconcileArgoRepoSecret(ctx, &conn, usedByDelivery, username, token, hasToken, credCond.Status == metav1.ConditionTrue)

	readyCond := metav1.Condition{
		Type:               "Ready",
		ObservedGeneration: conn.Generation,
	}
	if credCond.Status == metav1.ConditionTrue &&
		pacCond.Status == metav1.ConditionTrue &&
		argoCond.Status == metav1.ConditionTrue {
		readyCond.Status = metav1.ConditionTrue
		readyCond.Reason = "AllReady"
		readyCond.Message = "RepoConnection is reconciled and ready"
	} else {
		readyCond.Status = metav1.ConditionFalse
		readyCond.Reason = "DependencyFailed"
		readyCond.Message = "One or more repository connection prerequisites failed"
	}

	conn.Status.ObservedGeneration = conn.Generation
	conn.Status.HasToken = hasToken
	conn.Status.HasWebhookSecret = hasWebhook
	conn.Status.PaCRepositoryName = pacName
	conn.Status.ReferencedBy = referencedBy
	meta.SetStatusCondition(&conn.Status.Conditions, credCond)
	meta.SetStatusCondition(&conn.Status.Conditions, pacCond)
	meta.SetStatusCondition(&conn.Status.Conditions, argoCond)
	meta.SetStatusCondition(&conn.Status.Conditions, readyCond)

	if err := r.Status().Update(ctx, &conn); err != nil {
		return ctrl.Result{}, err
	}
	if pacErr != nil {
		return ctrl.Result{}, pacErr
	}
	if argoErr != nil {
		return ctrl.Result{}, argoErr
	}
	return ctrl.Result{}, nil
}

func (r *RepoConnectionReconciler) reconcileDelete(
	ctx context.Context,
	conn *devopsv1alpha1.RepoConnection,
	referencedBy []string,
) (ctrl.Result, error) {
	if !controllerutil.ContainsFinalizer(conn, RepoConnectionFinalizer) {
		return ctrl.Result{}, nil
	}
	if len(referencedBy) > 0 {
		conn.Status.ObservedGeneration = conn.Generation
		conn.Status.ReferencedBy = referencedBy
		meta.SetStatusCondition(&conn.Status.Conditions, metav1.Condition{
			Type:               "Ready",
			Status:             metav1.ConditionFalse,
			ObservedGeneration: conn.Generation,
			Reason:             "DeletingBlockedInUse",
			Message:            fmt.Sprintf("RepoConnection is still referenced by applications: %s", strings.Join(referencedBy, ", ")),
		})
		if err := r.Status().Update(ctx, conn); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{}, nil
	}

	if err := r.deletePaCRepository(ctx, conn); err != nil {
		return ctrl.Result{}, err
	}
	if err := r.deleteArgoRepoSecret(ctx, conn); err != nil {
		return ctrl.Result{}, err
	}
	if err := r.deleteManagedCredentialSecret(ctx, conn); err != nil {
		return ctrl.Result{}, err
	}

	controllerutil.RemoveFinalizer(conn, RepoConnectionFinalizer)
	if err := r.Update(ctx, conn); err != nil {
		return ctrl.Result{}, err
	}
	return ctrl.Result{}, nil
}

func (r *RepoConnectionReconciler) collectReferences(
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
		if app.Spec.Source != nil && app.Spec.Source.ConnectionRef == connName {
			usedBySource = true
			referenced = true
		}
		if app.Spec.Delivery != nil {
			for _, t := range app.Spec.Delivery.Targets {
				if t.ConnectionRef == connName {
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

func (r *RepoConnectionReconciler) evaluateCredentials(
	ctx context.Context,
	conn *devopsv1alpha1.RepoConnection,
) (username, token string, hasToken, hasWebhook bool, cond metav1.Condition, err error) {
	cond = metav1.Condition{
		Type:               "CredentialsReady",
		ObservedGeneration: conn.Generation,
	}
	if conn.Spec.SecretRef == nil || strings.TrimSpace(conn.Spec.SecretRef.Name) == "" {
		cond.Status = metav1.ConditionTrue
		cond.Reason = "PublicRepository"
		cond.Message = "No credential Secret referenced; treating repository as public"
		return "", "", false, false, cond, nil
	}

	var sec corev1.Secret
	key := types.NamespacedName{Namespace: conn.Namespace, Name: conn.Spec.SecretRef.Name}
	if getErr := r.Get(ctx, key, &sec); getErr != nil {
		if apierrors.IsNotFound(getErr) {
			cond.Status = metav1.ConditionFalse
			cond.Reason = "SecretNotFound"
			cond.Message = fmt.Sprintf("Referenced Secret %q not found in namespace %q", key.Name, key.Namespace)
			return "", "", false, false, cond, nil
		}
		return "", "", false, false, cond, getErr
	}

	username = strings.TrimSpace(string(sec.Data[SecretKeyUsername]))
	token = strings.TrimSpace(string(sec.Data[SecretKeyToken]))
	webhook := strings.TrimSpace(string(sec.Data[SecretKeyWebhookSecret]))
	hasToken = token != ""
	hasWebhook = webhook != ""

	cond.Status = metav1.ConditionTrue
	cond.Reason = "SecretResolved"
	cond.Message = fmt.Sprintf("Resolved credential Secret %q", key.Name)
	return username, token, hasToken, hasWebhook, cond, nil
}

func (r *RepoConnectionReconciler) reconcilePaCRepository(
	ctx context.Context,
	conn *devopsv1alpha1.RepoConnection,
	usedBySource bool,
	username string,
	hasToken, hasWebhook, credsOK bool,
) (string, metav1.Condition, error) {
	cond := metav1.Condition{
		Type:               "PaCRepositoryReady",
		ObservedGeneration: conn.Generation,
	}

	needsPaC := (hasWebhook || usedBySource) && strings.ToLower(strings.TrimSpace(conn.Spec.Provider)) != "generic"
	if !needsPaC {
		if err := r.deletePaCRepository(ctx, conn); err != nil {
			cond.Status = metav1.ConditionFalse
			cond.Reason = "ReconcileError"
			cond.Message = err.Error()
			return "", cond, err
		}
		cond.Status = metav1.ConditionTrue
		cond.Reason = "NotRequired"
		cond.Message = "Pipelines-as-Code Repository is not required for this connection"
		return "", cond, nil
	}

	if !credsOK {
		cond.Status = metav1.ConditionFalse
		cond.Reason = "CredentialsNotReady"
		cond.Message = "Waiting for valid credentials before reconciling PaC Repository"
		return "", cond, nil
	}

	// Ensure no other PaC Repository in the same namespace claims the exact same URL.
	list := &unstructured.UnstructuredList{}
	list.SetGroupVersionKind(pacRepositoryListGVK)
	if err := r.List(ctx, list, client.InNamespace(conn.Namespace)); err != nil {
		cond.Status = metav1.ConditionFalse
		cond.Reason = "ReconcileError"
		cond.Message = err.Error()
		return "", cond, err
	}
	for i := range list.Items {
		existing := &list.Items[i]
		if existing.GetName() == conn.Name {
			continue
		}
		existingURL, _, _ := unstructured.NestedString(existing.Object, "spec", "url")
		if strings.EqualFold(strings.TrimRight(existingURL, "/"), strings.TrimRight(conn.Spec.RepoURL, "/")) {
			cond.Status = metav1.ConditionFalse
			cond.Reason = "URLConflict"
			cond.Message = fmt.Sprintf("Repository URL %q is already claimed by PaC Repository %q", conn.Spec.RepoURL, existing.GetName())
			return "", cond, nil
		}
	}

	desired := newPaCRepositoryObject(conn, username, hasToken, hasWebhook)
	existing := &unstructured.Unstructured{}
	existing.SetGroupVersionKind(pacRepositoryGVK)
	key := types.NamespacedName{Namespace: conn.Namespace, Name: conn.Name}
	if err := r.Get(ctx, key, existing); err != nil {
		if !apierrors.IsNotFound(err) {
			cond.Status = metav1.ConditionFalse
			cond.Reason = "ReconcileError"
			cond.Message = err.Error()
			return "", cond, err
		}
		if err := r.Create(ctx, desired); err != nil {
			cond.Status = metav1.ConditionFalse
			cond.Reason = "ReconcileError"
			cond.Message = err.Error()
			return "", cond, err
		}
	} else {
		existing.SetLabels(desired.GetLabels())
		existing.Object["spec"] = desired.Object["spec"]
		if err := r.Update(ctx, existing); err != nil {
			cond.Status = metav1.ConditionFalse
			cond.Reason = "ReconcileError"
			cond.Message = err.Error()
			return "", cond, err
		}
	}

	cond.Status = metav1.ConditionTrue
	cond.Reason = "Reconciled"
	cond.Message = fmt.Sprintf("Reconciled PaC Repository %q", conn.Name)
	return conn.Name, cond, nil
}

func (r *RepoConnectionReconciler) reconcileArgoRepoSecret(
	ctx context.Context,
	conn *devopsv1alpha1.RepoConnection,
	usedByDelivery bool,
	username, token string,
	hasToken, credsOK bool,
) (metav1.Condition, error) {
	cond := metav1.Condition{
		Type:               "ArgoRepositoryReady",
		ObservedGeneration: conn.Generation,
	}

	if !usedByDelivery || !hasToken {
		if err := r.deleteArgoRepoSecret(ctx, conn); err != nil {
			cond.Status = metav1.ConditionFalse
			cond.Reason = "ReconcileError"
			cond.Message = err.Error()
			return cond, err
		}
		cond.Status = metav1.ConditionTrue
		cond.Reason = "NotRequired"
		cond.Message = "Argo CD private repository Secret is not required"
		return cond, nil
	}

	if !credsOK {
		cond.Status = metav1.ConditionFalse
		cond.Reason = "CredentialsNotReady"
		cond.Message = "Waiting for valid credentials before syncing Argo CD repository Secret"
		return cond, nil
	}

	argoNS := r.argoNamespace()
	secretName := ArgoRepositorySecretName(conn.Namespace, conn.Name)
	effectiveUser := username
	if effectiveUser == "" {
		effectiveUser = "oauth2"
	}

	sec := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      secretName,
			Namespace: argoNS,
		},
	}
	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, sec, func() error {
		if sec.Labels == nil {
			sec.Labels = map[string]string{}
		}
		sec.Labels[ArgoCDSecretTypeLabel] = "repository"
		sec.Labels[LabelManagedBy] = "plateau"
		sec.Labels[LabelProjectNamespace] = conn.Namespace
		sec.Labels[LabelConnectionName] = conn.Name
		sec.Type = corev1.SecretTypeOpaque
		sec.Data = map[string][]byte{
			"type":     []byte("git"),
			"url":      []byte(conn.Spec.RepoURL),
			"username": []byte(effectiveUser),
			"password": []byte(token),
		}
		return nil
	})
	if err != nil {
		cond.Status = metav1.ConditionFalse
		cond.Reason = "ReconcileError"
		cond.Message = err.Error()
		return cond, err
	}

	cond.Status = metav1.ConditionTrue
	cond.Reason = "Reconciled"
	cond.Message = fmt.Sprintf("Synchronized Argo CD repository Secret %q", secretName)
	return cond, nil
}

func (r *RepoConnectionReconciler) deletePaCRepository(ctx context.Context, conn *devopsv1alpha1.RepoConnection) error {
	existing := &unstructured.Unstructured{}
	existing.SetGroupVersionKind(pacRepositoryGVK)
	err := r.Get(ctx, types.NamespacedName{Namespace: conn.Namespace, Name: conn.Name}, existing)
	if err != nil {
		if apierrors.IsNotFound(err) || meta.IsNoMatchError(err) {
			return nil
		}
		return err
	}
	if existing.GetLabels()[LabelConnectionName] != conn.Name {
		return nil
	}
	return client.IgnoreNotFound(r.Delete(ctx, existing))
}

func (r *RepoConnectionReconciler) deleteArgoRepoSecret(ctx context.Context, conn *devopsv1alpha1.RepoConnection) error {
	sec := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      ArgoRepositorySecretName(conn.Namespace, conn.Name),
			Namespace: r.argoNamespace(),
		},
	}
	return client.IgnoreNotFound(r.Delete(ctx, sec))
}

func (r *RepoConnectionReconciler) deleteManagedCredentialSecret(ctx context.Context, conn *devopsv1alpha1.RepoConnection) error {
	if conn.Spec.SecretRef == nil || strings.TrimSpace(conn.Spec.SecretRef.Name) == "" {
		return nil
	}
	var sec corev1.Secret
	key := types.NamespacedName{Namespace: conn.Namespace, Name: conn.Spec.SecretRef.Name}
	if err := r.Get(ctx, key, &sec); err != nil {
		return client.IgnoreNotFound(err)
	}
	if sec.Labels[LabelManagedBy] != "plateau" || sec.Labels[LabelConnectionName] != conn.Name {
		return nil
	}
	return client.IgnoreNotFound(r.Delete(ctx, &sec))
}

func (r *RepoConnectionReconciler) argoNamespace() string {
	if ns := strings.TrimSpace(r.ArgoCDNamespace); ns != "" {
		return ns
	}
	return DefaultArgoCDNamespace
}

// SetupWithManager registers RepoConnectionReconciler and bidirectional Watches.
func (r *RepoConnectionReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&devopsv1alpha1.RepoConnection{}).
		Watches(
			&devopsv1alpha1.Application{},
			handler.EnqueueRequestsFromMapFunc(r.mapNamespaceConnections),
		).
		Watches(
			&corev1.Secret{},
			handler.EnqueueRequestsFromMapFunc(r.mapSecretToConnections),
		).
		Named("devops-repoconnection").
		Complete(r)
}

func (r *RepoConnectionReconciler) mapNamespaceConnections(ctx context.Context, obj client.Object) []reconcile.Request {
	var list devopsv1alpha1.RepoConnectionList
	if err := r.List(ctx, &list, client.InNamespace(obj.GetNamespace())); err != nil {
		return nil
	}
	reqs := make([]reconcile.Request, 0, len(list.Items))
	for i := range list.Items {
		reqs = append(reqs, reconcile.Request{
			NamespacedName: types.NamespacedName{
				Namespace: list.Items[i].Namespace,
				Name:      list.Items[i].Name,
			},
		})
	}
	return reqs
}

func (r *RepoConnectionReconciler) mapSecretToConnections(ctx context.Context, obj client.Object) []reconcile.Request {
	if obj.GetNamespace() == r.argoNamespace() {
		return nil
	}
	var list devopsv1alpha1.RepoConnectionList
	if err := r.List(ctx, &list, client.InNamespace(obj.GetNamespace())); err != nil {
		return nil
	}
	var reqs []reconcile.Request
	for i := range list.Items {
		item := &list.Items[i]
		if item.Spec.SecretRef != nil && item.Spec.SecretRef.Name == obj.GetName() {
			reqs = append(reqs, reconcile.Request{
				NamespacedName: types.NamespacedName{
					Namespace: item.Namespace,
					Name:      item.Name,
				},
			})
		}
	}
	return reqs
}
