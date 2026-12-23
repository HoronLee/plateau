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

// +kubebuilder:rbac:groups="",resources=namespaces,verbs=get;list;watch
// +kubebuilder:rbac:groups="",resources=secrets,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=argoproj.io,resources=appprojects;applications,verbs=get;list;watch;create;update;patch;delete

// ApplicationReconciler reconciles Plateau Application CRs, project registry credentials, and Argo CD bindings.
type ApplicationReconciler struct {
	client.Client
	Scheme              *runtime.Scheme
	ArgoCDNamespace     string
	RegistryHost        string
	RegistryProvisioner RegistryCredentialProvisioner
}

// Reconcile ensures project registry Secret self-healing, source readiness, and Argo CD delivery synchronization.
func (r *ApplicationReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var app devopsv1alpha1.Application
	if err := r.Get(ctx, req.NamespacedName, &app); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	if !app.DeletionTimestamp.IsZero() {
		return r.reconcileDelete(ctx, &app)
	}

	if !controllerutil.ContainsFinalizer(&app, ApplicationFinalizer) {
		controllerutil.AddFinalizer(&app, ApplicationFinalizer)
		if err := r.Update(ctx, &app); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{}, nil
	}

	regCond, regErr := r.reconcileRegistrySecret(ctx, &app)
	srcCond, srcErr := r.reconcileSource(ctx, &app)
	delCond, targetStatuses, delErr := r.reconcileDelivery(ctx, &app)

	readyCond := metav1.Condition{
		Type:               "Ready",
		ObservedGeneration: app.Generation,
	}
	if regCond.Status == metav1.ConditionTrue &&
		srcCond.Status == metav1.ConditionTrue &&
		delCond.Status == metav1.ConditionTrue {
		readyCond.Status = metav1.ConditionTrue
		readyCond.Reason = "AllReady"
		readyCond.Message = "Application is reconciled and ready"
	} else {
		readyCond.Status = metav1.ConditionFalse
		readyCond.Reason = "ReconcileIncomplete"
		readyCond.Message = "One or more Application dependencies are not ready"
	}

	app.Status.ObservedGeneration = app.Generation
	app.Status.Targets = targetStatuses
	meta.SetStatusCondition(&app.Status.Conditions, regCond)
	meta.SetStatusCondition(&app.Status.Conditions, srcCond)
	meta.SetStatusCondition(&app.Status.Conditions, delCond)
	meta.SetStatusCondition(&app.Status.Conditions, readyCond)

	if err := r.Status().Update(ctx, &app); err != nil {
		return ctrl.Result{}, err
	}
	if regErr != nil {
		return ctrl.Result{}, regErr
	}
	if srcErr != nil {
		return ctrl.Result{}, srcErr
	}
	if delErr != nil {
		return ctrl.Result{}, delErr
	}
	return ctrl.Result{}, nil
}

func (r *ApplicationReconciler) reconcileDelete(ctx context.Context, app *devopsv1alpha1.Application) (ctrl.Result, error) {
	if !controllerutil.ContainsFinalizer(app, ApplicationFinalizer) {
		return ctrl.Result{}, nil
	}

	cascade := strings.EqualFold(strings.TrimSpace(app.Annotations[AnnotationDeletePolicy]), DeletePolicyCascade)
	if err := r.deleteDerivedArgoApplications(ctx, app.Namespace, app.Name, nil, cascade); err != nil {
		return ctrl.Result{}, err
	}

	// Keep project-scoped AppProject intact while refreshing its sourceRepos from remaining active applications.
	if err := r.syncProjectAppProjectIfPresent(ctx, app.Namespace, app.Name); err != nil {
		return ctrl.Result{}, err
	}

	controllerutil.RemoveFinalizer(app, ApplicationFinalizer)
	if err := r.Update(ctx, app); err != nil {
		return ctrl.Result{}, err
	}
	return ctrl.Result{}, nil
}

func (r *ApplicationReconciler) reconcileRegistrySecret(ctx context.Context, app *devopsv1alpha1.Application) (metav1.Condition, error) {
	cond := metav1.Condition{
		Type:               "RegistrySecretReady",
		ObservedGeneration: app.Generation,
	}

	var existing corev1.Secret
	key := types.NamespacedName{Namespace: app.Namespace, Name: RegistrySecretName}
	if err := r.Get(ctx, key, &existing); err == nil {
		if len(existing.Data[corev1.DockerConfigJsonKey]) > 0 {
			cond.Status = metav1.ConditionTrue
			cond.Reason = "Reconciled"
			cond.Message = fmt.Sprintf("Project registry Secret %q is ready", RegistrySecretName)
			return cond, nil
		}
	} else if !apierrors.IsNotFound(err) {
		cond.Status = metav1.ConditionFalse
		cond.Reason = "ProvisionError"
		cond.Message = err.Error()
		return cond, err
	}

	if r.RegistryProvisioner == nil {
		cond.Status = metav1.ConditionFalse
		cond.Reason = "ProvisionerUnconfigured"
		cond.Message = "Registry credential provisioner is not configured on controller"
		return cond, nil
	}

	var ns corev1.Namespace
	if err := r.Get(ctx, types.NamespacedName{Name: app.Namespace}, &ns); err != nil {
		cond.Status = metav1.ConditionFalse
		cond.Reason = "ProvisionError"
		cond.Message = fmt.Sprintf("read project namespace %q: %v", app.Namespace, err)
		return cond, err
	}
	projectID := strings.TrimSpace(ns.Annotations[AnnotationProjectID])
	if projectID == "" {
		cond.Status = metav1.ConditionFalse
		cond.Reason = "MissingProjectAnnotation"
		cond.Message = fmt.Sprintf("namespace %q is missing annotation %q", app.Namespace, AnnotationProjectID)
		return cond, nil
	}

	dockerConfig, err := r.RegistryProvisioner.EnsureRegistryDockerConfig(ctx, projectID, r.registryHost())
	if err != nil {
		cond.Status = metav1.ConditionFalse
		cond.Reason = "ProvisionError"
		cond.Message = err.Error()
		return cond, err
	}

	sec := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      RegistrySecretName,
			Namespace: app.Namespace,
		},
	}
	_, err = controllerutil.CreateOrUpdate(ctx, r.Client, sec, func() error {
		if sec.Labels == nil {
			sec.Labels = map[string]string{}
		}
		sec.Labels[LabelManagedBy] = "plateau"
		sec.Type = corev1.SecretTypeDockerConfigJson
		sec.Data = map[string][]byte{
			corev1.DockerConfigJsonKey: dockerConfig,
		}
		return nil
	})
	if err != nil {
		cond.Status = metav1.ConditionFalse
		cond.Reason = "ProvisionError"
		cond.Message = err.Error()
		return cond, err
	}

	cond.Status = metav1.ConditionTrue
	cond.Reason = "Reconciled"
	cond.Message = fmt.Sprintf("Provisioned project registry Secret %q", RegistrySecretName)
	return cond, nil
}

func (r *ApplicationReconciler) reconcileSource(ctx context.Context, app *devopsv1alpha1.Application) (metav1.Condition, error) {
	cond := metav1.Condition{
		Type:               "SourceReady",
		ObservedGeneration: app.Generation,
	}
	if app.Spec.Source == nil {
		cond.Status = metav1.ConditionTrue
		cond.Reason = "NotConfigured"
		cond.Message = "Source repository is not configured (CD-only application)"
		return cond, nil
	}

	var conn devopsv1alpha1.RepoConnection
	key := types.NamespacedName{Namespace: app.Namespace, Name: app.Spec.Source.ConnectionRef}
	if err := r.Get(ctx, key, &conn); err != nil {
		if apierrors.IsNotFound(err) {
			cond.Status = metav1.ConditionFalse
			cond.Reason = "ConnectionNotFound"
			cond.Message = fmt.Sprintf("Source RepoConnection %q not found", key.Name)
			return cond, nil
		}
		cond.Status = metav1.ConditionFalse
		cond.Reason = "ReconcileError"
		cond.Message = err.Error()
		return cond, err
	}
	if !meta.IsStatusConditionTrue(conn.Status.Conditions, "Ready") {
		cond.Status = metav1.ConditionFalse
		cond.Reason = "ConnectionNotReady"
		cond.Message = fmt.Sprintf("Source RepoConnection %q is not ready", key.Name)
		return cond, nil
	}

	cond.Status = metav1.ConditionTrue
	cond.Reason = "ConnectionReady"
	cond.Message = fmt.Sprintf("Source RepoConnection %q is ready", key.Name)
	return cond, nil
}

func (r *ApplicationReconciler) reconcileDelivery(
	ctx context.Context,
	app *devopsv1alpha1.Application,
) (metav1.Condition, []devopsv1alpha1.DeliveryTargetStatus, error) {
	cond := metav1.Condition{
		Type:               "DeliveryReady",
		ObservedGeneration: app.Generation,
	}
	if app.Spec.Delivery == nil || len(app.Spec.Delivery.Targets) == 0 {
		if err := r.deleteDerivedArgoApplications(ctx, app.Namespace, app.Name, nil, false); err != nil {
			cond.Status = metav1.ConditionFalse
			cond.Reason = "ArgoSyncSetupError"
			cond.Message = err.Error()
			return cond, nil, err
		}
		if err := r.syncProjectAppProjectIfPresent(ctx, app.Namespace, ""); err != nil {
			cond.Status = metav1.ConditionFalse
			cond.Reason = "ArgoSyncSetupError"
			cond.Message = err.Error()
			return cond, nil, err
		}
		cond.Status = metav1.ConditionTrue
		cond.Reason = "NotConfigured"
		cond.Message = "Delivery targets are not configured (CI-only application)"
		return cond, nil, nil
	}

	repoURLs := make(map[string]string, len(app.Spec.Delivery.Targets))
	for _, target := range app.Spec.Delivery.Targets {
		if _, loaded := repoURLs[target.ConnectionRef]; loaded {
			continue
		}
		var conn devopsv1alpha1.RepoConnection
		key := types.NamespacedName{Namespace: app.Namespace, Name: target.ConnectionRef}
		if err := r.Get(ctx, key, &conn); err != nil {
			if apierrors.IsNotFound(err) {
				cond.Status = metav1.ConditionFalse
				cond.Reason = "ConnectionNotFound"
				cond.Message = fmt.Sprintf("Delivery RepoConnection %q not found", key.Name)
				return cond, nil, nil
			}
			cond.Status = metav1.ConditionFalse
			cond.Reason = "ArgoSyncSetupError"
			cond.Message = err.Error()
			return cond, nil, err
		}
		if !meta.IsStatusConditionTrue(conn.Status.Conditions, "Ready") {
			cond.Status = metav1.ConditionFalse
			cond.Reason = "ConnectionNotReady"
			cond.Message = fmt.Sprintf("Delivery RepoConnection %q is not ready", key.Name)
			return cond, nil, nil
		}
		repoURLs[target.ConnectionRef] = conn.Spec.RepoURL
	}

	sourceRepos, err := r.collectProjectDeliverySourceRepos(ctx, app.Namespace, "")
	if err != nil {
		cond.Status = metav1.ConditionFalse
		cond.Reason = "ArgoSyncSetupError"
		cond.Message = err.Error()
		return cond, nil, err
	}
	if err := r.upsertAppProject(ctx, app.Namespace, sourceRepos); err != nil {
		cond.Status = metav1.ConditionFalse
		cond.Reason = "ArgoSyncSetupError"
		cond.Message = err.Error()
		return cond, nil, err
	}

	keepNames := make(map[string]struct{}, len(app.Spec.Delivery.Targets))
	statuses := make([]devopsv1alpha1.DeliveryTargetStatus, 0, len(app.Spec.Delivery.Targets))
	for _, target := range app.Spec.Delivery.Targets {
		repoURL := repoURLs[target.ConnectionRef]
		desired := newArgoApplicationObject(r.argoNamespace(), app.Namespace, app.Name, target, repoURL)
		if err := r.upsertArgoApplication(ctx, desired); err != nil {
			cond.Status = metav1.ConditionFalse
			cond.Reason = "ArgoSyncSetupError"
			cond.Message = err.Error()
			return cond, nil, err
		}
		keepNames[desired.GetName()] = struct{}{}
		statuses = append(statuses, devopsv1alpha1.DeliveryTargetStatus{
			Environment:     target.Environment,
			ArgoApplication: desired.GetName(),
		})
	}

	if err := r.deleteDerivedArgoApplications(ctx, app.Namespace, app.Name, keepNames, false); err != nil {
		cond.Status = metav1.ConditionFalse
		cond.Reason = "ArgoSyncSetupError"
		cond.Message = err.Error()
		return cond, statuses, err
	}

	cond.Status = metav1.ConditionTrue
	cond.Reason = "TargetsReconciled"
	cond.Message = fmt.Sprintf("Reconciled %d Argo CD delivery target(s)", len(statuses))
	return cond, statuses, nil
}

func (r *ApplicationReconciler) collectProjectDeliverySourceRepos(
	ctx context.Context,
	projectNS, excludeApp string,
) ([]string, error) {
	var apps devopsv1alpha1.ApplicationList
	if err := r.List(ctx, &apps, client.InNamespace(projectNS)); err != nil {
		return nil, err
	}
	var conns devopsv1alpha1.RepoConnectionList
	if err := r.List(ctx, &conns, client.InNamespace(projectNS)); err != nil {
		return nil, err
	}
	connURLs := make(map[string]string, len(conns.Items))
	for i := range conns.Items {
		connURLs[conns.Items[i].Name] = conns.Items[i].Spec.RepoURL
	}

	repoSet := map[string]struct{}{}
	for i := range apps.Items {
		item := &apps.Items[i]
		if !item.DeletionTimestamp.IsZero() || item.Name == excludeApp || item.Spec.Delivery == nil {
			continue
		}
		for _, target := range item.Spec.Delivery.Targets {
			rawURL := strings.TrimRight(connURLs[target.ConnectionRef], "/")
			if rawURL == "" {
				continue
			}
			repoSet[rawURL] = struct{}{}
			if !strings.HasSuffix(rawURL, ".git") {
				repoSet[rawURL+".git"] = struct{}{}
			}
		}
	}
	out := make([]string, 0, len(repoSet))
	for u := range repoSet {
		out = append(out, u)
	}
	slices.Sort(out)
	return out, nil
}

func (r *ApplicationReconciler) syncProjectAppProjectIfPresent(ctx context.Context, projectNS, excludeApp string) error {
	existing := &unstructured.Unstructured{}
	existing.SetGroupVersionKind(argoAppProjectGVK)
	err := r.Get(ctx, types.NamespacedName{Namespace: r.argoNamespace(), Name: projectNS}, existing)
	if err != nil {
		if apierrors.IsNotFound(err) || meta.IsNoMatchError(err) {
			return nil
		}
		return err
	}
	repos, err := r.collectProjectDeliverySourceRepos(ctx, projectNS, excludeApp)
	if err != nil {
		return err
	}
	return r.upsertAppProject(ctx, projectNS, repos)
}

func (r *ApplicationReconciler) upsertAppProject(ctx context.Context, projectNS string, sourceRepos []string) error {
	desired := newArgoAppProjectObject(r.argoNamespace(), projectNS, sourceRepos)
	existing := &unstructured.Unstructured{}
	existing.SetGroupVersionKind(argoAppProjectGVK)
	err := r.Get(ctx, types.NamespacedName{Namespace: r.argoNamespace(), Name: projectNS}, existing)
	if err != nil {
		if !apierrors.IsNotFound(err) {
			return err
		}
		return r.Create(ctx, desired)
	}
	existing.SetLabels(desired.GetLabels())
	existing.Object["spec"] = desired.Object["spec"]
	return r.Update(ctx, existing)
}

func (r *ApplicationReconciler) upsertArgoApplication(ctx context.Context, desired *unstructured.Unstructured) error {
	existing := &unstructured.Unstructured{}
	existing.SetGroupVersionKind(argoApplicationGVK)
	err := r.Get(ctx, types.NamespacedName{Namespace: desired.GetNamespace(), Name: desired.GetName()}, existing)
	if err != nil {
		if !apierrors.IsNotFound(err) {
			return err
		}
		return r.Create(ctx, desired)
	}
	existing.SetLabels(desired.GetLabels())
	existing.Object["spec"] = desired.Object["spec"]
	return r.Update(ctx, existing)
}

func (r *ApplicationReconciler) deleteDerivedArgoApplications(
	ctx context.Context,
	projectNS, appName string,
	keepNames map[string]struct{},
	cascade bool,
) error {
	list := &unstructured.UnstructuredList{}
	list.SetGroupVersionKind(argoApplicationListGVK)
	err := r.List(ctx, list,
		client.InNamespace(r.argoNamespace()),
		client.MatchingLabels{
			LabelProjectNamespace: projectNS,
			LabelApplicationName:  appName,
		},
	)
	if err != nil {
		if apierrors.IsNotFound(err) || meta.IsNoMatchError(err) {
			return nil
		}
		return err
	}

	for i := range list.Items {
		item := &list.Items[i]
		if _, keep := keepNames[item.GetName()]; keep {
			continue
		}
		finalizers := item.GetFinalizers()
		hasCascade := slices.Contains(finalizers, ArgoCDResourceFinalizer)
		if cascade && !hasCascade {
			item.SetFinalizers(append(finalizers, ArgoCDResourceFinalizer))
			if err := r.Update(ctx, item); err != nil && !apierrors.IsNotFound(err) {
				return err
			}
		} else if !cascade && hasCascade {
			filtered := make([]string, 0, len(finalizers)-1)
			for _, f := range finalizers {
				if f != ArgoCDResourceFinalizer {
					filtered = append(filtered, f)
				}
			}
			item.SetFinalizers(filtered)
			if err := r.Update(ctx, item); err != nil && !apierrors.IsNotFound(err) {
				return err
			}
		}
		if err := r.Delete(ctx, item); err != nil && !apierrors.IsNotFound(err) {
			return err
		}
	}
	return nil
}

func (r *ApplicationReconciler) argoNamespace() string {
	if ns := strings.TrimSpace(r.ArgoCDNamespace); ns != "" {
		return ns
	}
	return DefaultArgoCDNamespace
}

func (r *ApplicationReconciler) registryHost() string {
	if h := normalizeRegistryHost(r.RegistryHost); h != "" {
		return h
	}
	return "registry.plateau.localhost"
}

// SetupWithManager registers ApplicationReconciler with Watches on RepoConnection and plateau-registry Secret.
func (r *ApplicationReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&devopsv1alpha1.Application{}).
		Watches(
			&devopsv1alpha1.RepoConnection{},
			handler.EnqueueRequestsFromMapFunc(r.mapConnectionToApplications),
		).
		Watches(
			&corev1.Secret{},
			handler.EnqueueRequestsFromMapFunc(r.mapRegistrySecretToApplications),
		).
		Named("devops-application").
		Complete(r)
}

func (r *ApplicationReconciler) mapConnectionToApplications(ctx context.Context, obj client.Object) []reconcile.Request {
	var apps devopsv1alpha1.ApplicationList
	if err := r.List(ctx, &apps, client.InNamespace(obj.GetNamespace())); err != nil {
		return nil
	}
	var reqs []reconcile.Request
	for i := range apps.Items {
		app := &apps.Items[i]
		matched := app.Spec.Source != nil && app.Spec.Source.ConnectionRef == obj.GetName()
		if !matched && app.Spec.Delivery != nil {
			for _, t := range app.Spec.Delivery.Targets {
				if t.ConnectionRef == obj.GetName() {
					matched = true
					break
				}
			}
		}
		if matched {
			reqs = append(reqs, reconcile.Request{
				NamespacedName: types.NamespacedName{Namespace: app.Namespace, Name: app.Name},
			})
		}
	}
	return reqs
}

func (r *ApplicationReconciler) mapRegistrySecretToApplications(ctx context.Context, obj client.Object) []reconcile.Request {
	if obj.GetName() != RegistrySecretName {
		return nil
	}
	var apps devopsv1alpha1.ApplicationList
	if err := r.List(ctx, &apps, client.InNamespace(obj.GetNamespace())); err != nil {
		return nil
	}
	reqs := make([]reconcile.Request, 0, len(apps.Items))
	for i := range apps.Items {
		if !apps.Items[i].DeletionTimestamp.IsZero() {
			continue
		}
		reqs = append(reqs, reconcile.Request{
			NamespacedName: types.NamespacedName{Namespace: apps.Items[i].Namespace, Name: apps.Items[i].Name},
		})
		break
	}
	return reqs
}
