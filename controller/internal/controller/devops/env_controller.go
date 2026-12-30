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
	"errors"
	"fmt"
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
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

// +kubebuilder:rbac:groups="",resources=namespaces,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=secrets,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=argoproj.io,resources=appprojects;applications,verbs=get;list;watch;create;update;patch;delete

var errEnvClusterChanged = errors.New("environment location points to a different physical cluster")

// EnvReconciler reconciles project Env CRs, target-cluster scoped workload Namespaces,
// per-environment registry pull Secrets, reference protection, and AppProject destinations.
type EnvReconciler struct {
	client.Client
	Scheme            *runtime.Scheme
	Pool              *k8s.Pool
	PlatformNamespace string
	ArgoCDNamespace   string
	Registry          *ProjectRegistry
}

type envProgress struct {
	*devopsv1alpha1.Env
	changed bool
}

func (e *envProgress) condition(kind string, status metav1.ConditionStatus, reason, message string) {
	if meta.SetStatusCondition(&e.Status.Conditions, metav1.Condition{
		Type: kind, Status: status, Reason: reason, Message: message, ObservedGeneration: e.Generation,
	}) {
		e.changed = true
	}
}

func (r *EnvReconciler) saveStatus(ctx context.Context, e *envProgress) error {
	if !e.changed && e.Status.ObservedGeneration == e.Generation {
		return nil
	}
	e.Status.ObservedGeneration = e.Generation
	if err := r.Status().Update(ctx, e.Env); err != nil {
		return err
	}
	e.changed = false
	return nil
}

func (r *EnvReconciler) notReady(ctx context.Context, e *envProgress, dependency, reason, message string, cause error) (ctrl.Result, error) {
	e.condition(dependency, metav1.ConditionFalse, reason, message)
	e.condition("Ready", metav1.ConditionFalse, reason, message)
	if e.DeletionTimestamp.IsZero() && e.Status.TargetNamespace != "" {
		switch reason {
		case "ClusterIdentityConflict", "LocationNotFound", "UnsupportedClusterAuth", "NamespaceConflict":
			argoNS := argoNamespaceOrDefault(r.ArgoCDNamespace)
			if err := syncProjectAppProject(ctx, r.Client, r.Pool, argoNS, e.Namespace, appProjectSyncOptions{excludeEnv: e.Name}); err != nil {
				e.condition("AppProjectReady", metav1.ConditionFalse, "AppProjectSyncError", "Cannot withdraw unverified destination")
				cause = err
			} else {
				e.condition("AppProjectReady", metav1.ConditionFalse, "DestinationWithheld", "Target identity could not be verified")
			}
		}
	}
	if err := r.saveStatus(ctx, e); err != nil {
		return ctrl.Result{}, err
	}
	if cause != nil {
		return ctrl.Result{}, fmt.Errorf("environment %s/%s: %s: %s", e.Namespace, e.Name, reason, message)
	}
	return ctrl.Result{RequeueAfter: 15 * time.Second}, nil
}

// Reconcile converges one Env CR, its target workload Namespace, and shared AppProject state.
func (r *EnvReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	if !strings.HasPrefix(req.Namespace, ns.DevOps.Prefix+"-") {
		return ctrl.Result{}, nil
	}
	project, err := verifyProjectSpace(ctx, r.Client, req.Namespace)
	if err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	projectID := project.Annotations[k8s.MetadataKeyProjectID]
	var env devopsv1alpha1.Env
	if err := r.Get(ctx, req.NamespacedName, &env); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if env.UID == "" || project.UID == "" {
		return ctrl.Result{}, errors.New("environment or project namespace lacks a UID")
	}
	e := &envProgress{Env: &env}
	name, err := ns.DevOpsCD.Name(projectID, e.Name)
	if err != nil {
		return r.notReady(ctx, e, "NamespaceReady", "InvalidEnvIdentity", "Invalid Env name", nil)
	}
	deleting := !env.DeletionTimestamp.IsZero()
	if !controllerutil.ContainsFinalizer(&env, devopsv1alpha1.EnvFinalizer) {
		if deleting {
			return ctrl.Result{}, nil
		}
		controllerutil.AddFinalizer(&env, devopsv1alpha1.EnvFinalizer)
		return ctrl.Result{}, r.Update(ctx, &env)
	}

	if e.Status.TargetNamespace != "" && (e.Status.TargetNamespace != name || e.Status.TargetClusterUID == "") {
		return r.notReady(ctx, e, "NamespaceReady", "NamespaceConflict", "Inconsistent target Namespace binding for "+name, nil)
	}

	if result, err := r.checkEnvReferences(ctx, e, name); err != nil || !result.IsZero() {
		return result, err
	}

	if deleting && e.Status.TargetClusterUID == "" && e.Status.TargetNamespace == "" {
		return r.releaseEnv(ctx, e.Env)
	}

	cluster, _, uid, err := resolveEnvCluster(ctx, r.Pool, e.Env)
	if err != nil {
		reason := "ClusterResolveError"
		switch {
		case r.Pool == nil:
			reason, err = "PoolUnconfigured", nil
		case errors.Is(err, k8s.ErrLocationNotFound):
			reason, err = "LocationNotFound", nil
		case errors.Is(err, errUnsupportedClusterAuth):
			reason, err = "UnsupportedClusterAuth", nil
		case errors.Is(err, errEnvClusterChanged):
			reason = "ClusterIdentityConflict"
		}
		e.condition("NamespaceReady", metav1.ConditionFalse, "ClusterNotReady", "Cannot verify target Namespace "+name)
		return r.notReady(ctx, e, "ClusterReady", reason, "Cannot verify target cluster at location "+e.Spec.Location, err)
	}
	e.condition("ClusterReady", metav1.ConditionTrue, "ClusterResolved", "Verified target cluster at location "+e.Spec.Location)

	if deleting {
		return r.reconcileDelete(ctx, e, projectID, name, cluster)
	}
	return r.reconcileTarget(ctx, e, projectID, name, uid, cluster)
}

func resolveEnvCluster(ctx context.Context, pool *k8s.Pool, env *devopsv1alpha1.Env) (kubernetes.Interface, string, types.UID, error) {
	if pool == nil {
		return nil, "", "", errors.New("cluster pool is not configured")
	}
	loc := env.Spec.Location
	cluster, err := pool.ClientFor(loc, ns.DevOpsCD.Product)
	if err != nil {
		return nil, "", "", err
	}
	server, err := resolveClusterServer(pool, loc)
	if err != nil {
		return nil, "", "", err
	}
	uid, err := pool.ClusterUID(ctx, loc, ns.DevOpsCD.Product)
	if err != nil {
		return nil, "", "", err
	}
	if bound := env.Status.TargetClusterUID; bound != "" && bound != types.UID(uid) {
		return nil, "", "", errEnvClusterChanged
	}
	return cluster, server, types.UID(uid), nil
}

func verifyEnvNamespaceBinding(ctx context.Context, cluster kubernetes.Interface, projectID string, env *devopsv1alpha1.Env) (string, error) {
	name, err := ns.DevOpsCD.Name(projectID, env.Name)
	if err != nil || env.UID == "" || env.Status.TargetClusterUID == "" {
		return "", fmt.Errorf("environment %q lacks a valid target binding", env.Name)
	}
	if _, err := ns.DevOpsCD.Get(ctx, cluster, projectID, env.Name, env.Spec.Location, env.UID); err != nil {
		return "", fmt.Errorf("cannot verify target Namespace %q for Env %q: %w", name, env.Name, err)
	}
	return name, nil
}

func (r *EnvReconciler) reconcileTarget(
	ctx context.Context,
	e *envProgress,
	projectID, name string,
	clusterUID types.UID,
	cluster kubernetes.Interface,
) (ctrl.Result, error) {
	target, err := ns.DevOpsCD.Ensure(ctx, cluster, projectID, e.Name, e.Spec.Location, e.UID)
	if err != nil {
		return r.namespaceError(ctx, e, name, err)
	}
	if e.Status.TargetClusterUID != clusterUID || e.Status.TargetNamespace != target.Name {
		e.Status.TargetClusterUID = clusterUID
		e.Status.TargetNamespace = target.Name
		e.changed = true
	}
	e.condition("NamespaceReady", metav1.ConditionTrue, "NamespaceVerified", "Verified target Namespace "+name)

	source, err := r.Registry.ensure(ctx, r.Client, e.Namespace)
	if err != nil {
		return r.notReady(ctx, e, "RegistrySecretReady", "RegistrySourceError", "Cannot obtain project Secret "+RegistrySecretName, err)
	}
	if err := syncRegistryCopy(ctx, cluster, name, source, e.UID); err != nil {
		return r.notReady(ctx, e, "RegistrySecretReady", "RegistryCopyError", "Cannot synchronize Secret "+name+"/"+RegistrySecretName, err)
	}
	e.condition("RegistrySecretReady", metav1.ConditionTrue, "Reconciled", "Registry Secret synchronized")

	argoNS := argoNamespaceOrDefault(r.ArgoCDNamespace)
	if err := syncProjectAppProject(ctx, r.Client, r.Pool, argoNS, e.Namespace, appProjectSyncOptions{readyEnv: e.Env}); err != nil {
		return r.notReady(ctx, e, "AppProjectReady", "AppProjectSyncError", "Cannot synchronize Argo AppProject "+e.Namespace, err)
	}
	e.condition("AppProjectReady", metav1.ConditionTrue, "Reconciled", "AppProject destination synchronized")
	e.condition("Ready", metav1.ConditionTrue, "AllReady", "Environment workload namespace and registry credentials are ready")
	if err := r.saveStatus(ctx, e); err != nil {
		return ctrl.Result{}, err
	}
	return ctrl.Result{RequeueAfter: 5 * time.Minute}, nil
}

func (r *EnvReconciler) reconcileDelete(ctx context.Context, e *envProgress, projectID, name string, cluster kubernetes.Interface) (ctrl.Result, error) {
	argoNS := argoNamespaceOrDefault(r.ArgoCDNamespace)
	if err := syncProjectAppProject(ctx, r.Client, r.Pool, argoNS, e.Namespace, appProjectSyncOptions{excludeEnv: e.Name}); err != nil {
		return r.notReady(ctx, e, "AppProjectReady", "AppProjectSyncError", "Cannot withdraw destination from Argo AppProject "+e.Namespace, err)
	}
	e.condition("AppProjectReady", metav1.ConditionTrue, "DestinationRemoved", "AppProject destination removed")

	gone, err := ns.DevOpsCD.Delete(ctx, cluster, projectID, e.Name, e.Spec.Location, e.UID)
	if err != nil {
		return r.namespaceError(ctx, e, name, err)
	}
	if !gone {
		return r.notReady(ctx, e, "NamespaceReady", "NamespaceTerminating", "Waiting for target Namespace "+name+" to disappear", nil)
	}
	return r.releaseEnv(ctx, e.Env)
}

func (r *EnvReconciler) namespaceError(ctx context.Context, e *envProgress, name string, err error) (ctrl.Result, error) {
	reason := "NamespaceError"
	if errors.Is(err, k8s.ErrNamespaceConflict) || apierrors.IsConflict(err) {
		reason = "NamespaceConflict"
	}
	return r.notReady(ctx, e, "NamespaceReady", reason, "Cannot reconcile target Namespace "+name, err)
}

func (r *EnvReconciler) releaseEnv(ctx context.Context, env *devopsv1alpha1.Env) (ctrl.Result, error) {
	controllerutil.RemoveFinalizer(env, devopsv1alpha1.EnvFinalizer)
	return ctrl.Result{}, r.Update(ctx, env)
}

func (r *EnvReconciler) checkEnvReferences(ctx context.Context, e *envProgress, name string) (ctrl.Result, error) {
	var apps devopsv1alpha1.ApplicationList
	if err := r.List(ctx, &apps, client.InNamespace(e.Namespace)); err != nil {
		return r.notReady(ctx, e, "ReferencesReady", "ApplicationReadFailed", "Cannot check Application references", err)
	}
	refs := findReferencingApps(apps.Items, e.Name)
	if !slices.Equal(e.Status.ReferencedBy, refs) {
		e.Status.ReferencedBy = refs
		e.changed = true
	}
	if !e.DeletionTimestamp.IsZero() {
		if len(refs) > 0 {
			return r.notReady(ctx, e, "ReferencesReady", "DeletingBlockedInUse", "Env is still referenced by application(s): "+strings.Join(refs, ", "), nil)
		}
		pending, err := r.pendingArgoTarget(ctx, e.Env, name, apps.Items)
		if err != nil {
			return r.notReady(ctx, e, "ReferencesReady", "ArgoReadFailed", "Cannot check Argo Application references", err)
		}
		if pending {
			return r.notReady(ctx, e, "ReferencesReady", "DeletingBlockedByArgo", "Waiting for Argo Application cleanup for "+name, nil)
		}
	}
	e.condition("ReferencesReady", metav1.ConditionTrue, "ReferencesChecked", "Application references checked")
	return ctrl.Result{}, nil
}

func findReferencingApps(apps []devopsv1alpha1.Application, envName string) []string {
	var refs []string
	for i := range apps {
		app := &apps[i]
		if !app.DeletionTimestamp.IsZero() || app.Spec.Delivery == nil {
			continue
		}
		for _, t := range app.Spec.Delivery.Targets {
			if t.Env == envName {
				refs = append(refs, app.Name)
				break
			}
		}
	}
	slices.Sort(refs)
	return refs
}

func (r *EnvReconciler) pendingArgoTarget(ctx context.Context, env *devopsv1alpha1.Env, destination string, apps []devopsv1alpha1.Application) (bool, error) {
	argoNS := argoNamespaceOrDefault(r.ArgoCDNamespace)
	for i := range apps {
		for _, target := range apps[i].Status.Targets {
			if target.Env != env.Name || target.ArgoApplication == "" {
				continue
			}
			var argo unstructured.Unstructured
			argo.SetGroupVersionKind(argoApplicationGVK)
			if err := r.Get(ctx, client.ObjectKey{Namespace: argoNS, Name: target.ArgoApplication}, &argo); !apierrors.IsNotFound(err) {
				return err == nil, err
			}
		}
	}
	var targets unstructured.UnstructuredList
	targets.SetGroupVersionKind(argoApplicationListGVK)
	if err := r.List(ctx, &targets, client.InNamespace(argoNS)); err != nil {
		return false, err
	}
	for i := range targets.Items {
		obj := &targets.Items[i]
		labels := obj.GetLabels()
		if (labels[LabelProjectNamespace] == env.Namespace && labels[LabelEnv] == env.Name) || obj.GetAnnotations()[annotationEnvUID] == string(env.UID) {
			return true, nil
		}
		if dest, _, _ := unstructured.NestedString(obj.Object, "spec", "destination", "namespace"); dest == destination {
			return true, nil
		}
	}
	return false, nil
}

// SetupWithManager watches both sides of local bindings and management credentials.
func (r *EnvReconciler) SetupWithManager(mgr ctrl.Manager) error {
	argo := &unstructured.Unstructured{}
	argo.SetGroupVersionKind(argoApplicationGVK)
	return ctrl.NewControllerManagedBy(mgr).
		For(&devopsv1alpha1.Env{}).
		Watches(&devopsv1alpha1.Application{}, handler.EnqueueRequestsFromMapFunc(r.mapAppToEnvs)).
		Watches(argo, handler.EnqueueRequestsFromMapFunc(r.mapArgoToEnv)).
		Watches(&corev1.Secret{}, handler.EnqueueRequestsFromMapFunc(r.mapSecretToEnvs)).
		Named("devops-env").
		Complete(r)
}

func (r *EnvReconciler) mapAppToEnvs(_ context.Context, obj client.Object) []reconcile.Request {
	if !strings.HasPrefix(obj.GetNamespace(), ns.DevOps.Prefix+"-") {
		return nil
	}
	app := obj.(*devopsv1alpha1.Application)
	var reqs []reconcile.Request
	if app.Spec.Delivery != nil {
		for _, t := range app.Spec.Delivery.Targets {
			reqs = append(reqs, reconcile.Request{NamespacedName: types.NamespacedName{Namespace: app.Namespace, Name: t.Env}})
		}
	}
	for _, t := range app.Status.Targets {
		reqs = append(reqs, reconcile.Request{NamespacedName: types.NamespacedName{Namespace: app.Namespace, Name: t.Env}})
	}
	return reqs
}

func (r *EnvReconciler) mapArgoToEnv(_ context.Context, obj client.Object) []reconcile.Request {
	labels := obj.GetLabels()
	if obj.GetNamespace() != argoNamespaceOrDefault(r.ArgoCDNamespace) ||
		!strings.HasPrefix(labels[LabelProjectNamespace], ns.DevOps.Prefix+"-") || labels[LabelEnv] == "" {
		return nil
	}
	return []reconcile.Request{{NamespacedName: types.NamespacedName{Namespace: labels[LabelProjectNamespace], Name: labels[LabelEnv]}}}
}

func (r *EnvReconciler) mapSecretToEnvs(ctx context.Context, obj client.Object) []reconcile.Request {
	space := obj.GetNamespace()
	var loc string
	var opts []client.ListOption
	switch {
	case space == platformNamespaceOrDefault(r.PlatformNamespace) && obj.GetLabels()[k8s.LabelSecretType] == k8s.SecretTypeCluster:
		loc = strings.TrimSpace(obj.GetLabels()[k8s.LabelLocation])
	case obj.GetName() == RegistrySecretName && strings.HasPrefix(space, ns.DevOps.Prefix+"-"):
		if _, err := verifyProjectSpace(ctx, r.Client, space); err != nil {
			return nil
		}
		opts = append(opts, client.InNamespace(space))
	case obj.GetName() == RegistrySecretName && strings.HasPrefix(space, ns.DevOpsCD.Prefix+"-"):
		var target corev1.Namespace
		if err := r.Get(ctx, client.ObjectKey{Name: space}, &target); err != nil {
			return nil
		}
		projectNS, err := ns.DevOps.Name(target.Annotations[k8s.MetadataKeyProjectID])
		if err != nil || target.Labels[k8s.MetadataKeyScope] == "" {
			return nil
		}
		return []reconcile.Request{{NamespacedName: types.NamespacedName{Namespace: projectNS, Name: target.Labels[k8s.MetadataKeyScope]}}}
	default:
		return nil
	}
	var envs devopsv1alpha1.EnvList
	if err := r.List(ctx, &envs, opts...); err != nil {
		return nil
	}
	var reqs []reconcile.Request
	for i := range envs.Items {
		if strings.HasPrefix(envs.Items[i].Namespace, ns.DevOps.Prefix+"-") && (loc == "" || envs.Items[i].Spec.Location == loc) {
			reqs = append(reqs, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(&envs.Items[i])})
		}
	}
	return reqs
}
