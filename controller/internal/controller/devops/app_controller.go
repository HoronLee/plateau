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
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

// AppReconciler reconciles Plateau Application CRs, project registry credentials, and Argo CD bindings.
type AppReconciler struct {
	client.Client
	Scheme          *runtime.Scheme
	Pool            *k8s.Pool
	ArgoCDNamespace string
	Registry        *ProjectRegistry
}

// Reconcile ensures project registry Secret self-healing, source readiness, and Argo CD delivery synchronization.
func (r *AppReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	if !strings.HasPrefix(req.Namespace, ns.DevOps.Prefix+"-") {
		return ctrl.Result{}, nil
	}
	space, err := verifyProjectSpace(ctx, r.Client, req.Namespace)
	if err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	projectID := space.Annotations[k8s.MetadataKeyProjectID]

	var app devopsv1alpha1.Application
	if err := r.Get(ctx, req.NamespacedName, &app); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if app.UID == "" {
		return ctrl.Result{}, fmt.Errorf("application %q is missing its UID", app.Name)
	}
	deleting := !app.DeletionTimestamp.IsZero()
	if !controllerutil.ContainsFinalizer(&app, devopsv1alpha1.ApplicationFinalizer) {
		if deleting {
			return ctrl.Result{}, nil
		}
		controllerutil.AddFinalizer(&app, devopsv1alpha1.ApplicationFinalizer)
		return ctrl.Result{}, r.Update(ctx, &app)
	}

	changed := app.Status.ObservedGeneration != app.Generation
	app.Status.ObservedGeneration = app.Generation
	ready := metav1.Condition{
		Type: "Ready", Status: metav1.ConditionTrue, ObservedGeneration: app.Generation,
		Reason: "AllReady", Message: "Application is reconciled and ready",
	}
	setCondition := func(cond metav1.Condition) {
		cond.ObservedGeneration = app.Generation
		changed = meta.SetStatusCondition(&app.Status.Conditions, cond) || changed
		if cond.Status != metav1.ConditionTrue {
			ready.Status = metav1.ConditionFalse
			ready.Reason = cond.Reason
			ready.Message = cond.Message
		}
	}

	var regErr, srcErr error
	if !deleting {
		registry := metav1.Condition{
			Type: "RegistrySecretReady", Status: metav1.ConditionTrue,
			Reason: "Reconciled", Message: "Project registry Secret is ready",
		}
		if _, err := r.Registry.ensure(ctx, r.Client, app.Namespace); err != nil {
			registry.Status = metav1.ConditionFalse
			registry.Reason = "ProvisionError"
			registry.Message = fmt.Sprintf("Cannot verify or provision registry Secret %q", RegistrySecretName)
			regErr = errors.New(registry.Message)
		}
		setCondition(registry)
		source, err := r.reconcileSource(ctx, &app)
		srcErr = err
		setCondition(source)
	}

	bindings, pending, deliveryErr := r.reconcileDelivery(ctx, projectID, &app)
	if deleting && !pending && deliveryErr == nil {
		controllerutil.RemoveFinalizer(&app, devopsv1alpha1.ApplicationFinalizer)
		return ctrl.Result{}, r.Update(ctx, &app)
	}
	delivery := metav1.Condition{Type: "DeliveryReady", Status: metav1.ConditionFalse}
	switch {
	case deliveryErr != nil:
		delivery.Reason = "ArgoSyncSetupError"
		delivery.Message = deliveryErr.Error()
		var dependency *appDependencyError
		if errors.As(deliveryErr, &dependency) {
			delivery.Reason = dependency.reason
			deliveryErr = nil
		}
	case pending:
		delivery.Reason = "WaitingForArgoApplication"
		delivery.Message = "Waiting for Argo Application removal"
	case len(bindings) == 0:
		delivery.Status = metav1.ConditionTrue
		delivery.Reason = "NotConfigured"
		delivery.Message = "Delivery targets are not configured (CI-only application)"
	default:
		delivery.Status = metav1.ConditionTrue
		delivery.Reason = "TargetsReconciled"
		delivery.Message = fmt.Sprintf("Reconciled %d Argo CD delivery target(s)", len(bindings))
	}
	setCondition(delivery)
	changed = meta.SetStatusCondition(&app.Status.Conditions, ready) || changed
	if !slices.Equal(app.Status.Targets, bindings) {
		app.Status.Targets = bindings
		changed = true
	}
	if changed {
		if err := r.Status().Update(ctx, &app); err != nil {
			return ctrl.Result{}, err
		}
	}
	if err := errors.Join(regErr, srcErr, deliveryErr); err != nil {
		return ctrl.Result{}, err
	}
	if pending {
		return ctrl.Result{RequeueAfter: 2 * time.Second}, nil
	}
	return ctrl.Result{}, nil
}

func (r *AppReconciler) reconcileSource(ctx context.Context, app *devopsv1alpha1.Application) (metav1.Condition, error) {
	cond := metav1.Condition{Type: "SourceReady", Status: metav1.ConditionTrue}
	if app.Spec.Source == nil {
		cond.Reason = "NotConfigured"
		cond.Message = "Source repository is not configured (CD-only application)"
		return cond, nil
	}
	var conn devopsv1alpha1.RepoConn
	key := types.NamespacedName{Namespace: app.Namespace, Name: app.Spec.Source.ConnRef}
	if err := r.Get(ctx, key, &conn); err != nil {
		cond.Status = metav1.ConditionFalse
		if apierrors.IsNotFound(err) {
			cond.Reason = "ConnNotFound"
			cond.Message = fmt.Sprintf("Source RepoConn %q not found", key.Name)
			return cond, nil
		}
		cond.Reason = "ReconcileError"
		cond.Message = fmt.Sprintf("Cannot read source RepoConn %q", key.Name)
		return cond, errors.New(cond.Message)
	}
	if !activeRepo(&conn) {
		cond.Status = metav1.ConditionFalse
		cond.Reason = "ConnNotReady"
		cond.Message = fmt.Sprintf("Source RepoConn %q is not ready", key.Name)
		return cond, nil
	}
	cond.Reason = "ConnReady"
	cond.Message = fmt.Sprintf("Source RepoConn %q is ready", key.Name)
	return cond, nil
}

type appDependencyError struct {
	reason, message string
}

func (e *appDependencyError) Error() string { return e.message }

type resolvedTarget struct {
	envName  string
	target   *devopsv1alpha1.DeliveryTarget
	binding  devopsv1alpha1.DeliveryTargetStatus
	env      *devopsv1alpha1.Env
	existing *unstructured.Unstructured
	desired  *unstructured.Unstructured
}

func (r *AppReconciler) reconcileDelivery(ctx context.Context, projectID string, app *devopsv1alpha1.Application) ([]devopsv1alpha1.DeliveryTargetStatus, bool, error) {
	deleting := !app.DeletionTimestamp.IsZero()
	cascade := deleting && strings.EqualFold(strings.TrimSpace(app.Annotations[devopsv1alpha1.AnnotationDeletePolicy]), devopsv1alpha1.DeletePolicyCascade)
	argoNS := argoNamespaceOrDefault(r.ArgoCDNamespace)

	plan, err := r.deliveryPlan(ctx, argoNS, projectID, app, cascade)
	if err != nil {
		return app.Status.Targets, false, err
	}
	bindings := func() []devopsv1alpha1.DeliveryTargetStatus {
		out := make([]devopsv1alpha1.DeliveryTargetStatus, 0, len(plan))
		for i := range plan {
			if plan[i].binding.ArgoApplication != "" {
				out = append(out, plan[i].binding)
			}
		}
		return out
	}

	createProject := !deleting && app.Spec.Delivery != nil && len(app.Spec.Delivery.Targets) > 0
	if createProject {
		if err := syncProjectAppProject(ctx, r.Client, r.Pool, argoNS, app.Namespace, appProjectSyncOptions{createIfMissing: true}); err != nil {
			if errors.Is(err, k8s.ErrNamespaceConflict) {
				return bindings(), false, fmt.Errorf("ownership conflict for Argo AppProject %q", app.Namespace)
			}
			return bindings(), false, fmt.Errorf("cannot verify or synchronize Argo AppProject %q", app.Namespace)
		}
	}

	for i := range plan {
		item := &plan[i]
		if item.target != nil {
			if err := r.upsertArgoApplication(ctx, argoNS, app, item); err != nil {
				return bindings(), false, err
			}
		}
	}

	pending := false
	for i := range plan {
		item := &plan[i]
		if item.target != nil || item.existing == nil {
			continue
		}
		gone, err := r.deleteArgoApplication(ctx, argoNS, projectID, app, item, cascade)
		if err != nil {
			return bindings(), false, err
		}
		if gone {
			item.binding = devopsv1alpha1.DeliveryTargetStatus{}
		} else {
			pending = true
		}
	}

	if !pending && !createProject {
		exclude := ""
		if deleting {
			exclude = app.Name
		}
		if err := syncProjectAppProject(ctx, r.Client, r.Pool, argoNS, app.Namespace, appProjectSyncOptions{excludeApp: exclude}); err != nil {
			return bindings(), false, fmt.Errorf("cannot refresh Argo AppProject %q", app.Namespace)
		}
	}
	return bindings(), pending, nil
}

func (r *AppReconciler) deliveryPlan(ctx context.Context, argoNS, projectID string, app *devopsv1alpha1.Application, cascade bool) ([]resolvedTarget, error) {
	var plan []resolvedTarget
	byEnv := make(map[string]int)
	add := func(envName string) *resolvedTarget {
		if i, ok := byEnv[envName]; ok {
			return &plan[i]
		}
		byEnv[envName] = len(plan)
		plan = append(plan, resolvedTarget{envName: envName})
		return &plan[len(plan)-1]
	}

	if app.Spec.Delivery != nil {
		for i := range app.Spec.Delivery.Targets {
			target := &app.Spec.Delivery.Targets[i]
			item := add(target.Env)
			if app.DeletionTimestamp.IsZero() {
				item.target = target
			}
		}
	}
	for _, binding := range app.Status.Targets {
		if binding.ArgoApplication != "" && binding.ArgoApplication != ArgoApplicationName(projectID, app.Name, binding.Env) {
			return nil, fmt.Errorf("invalid Argo Application binding for Env %q", binding.Env)
		}
		add(binding.Env).binding = binding
	}

	list := &unstructured.UnstructuredList{}
	list.SetGroupVersionKind(argoApplicationListGVK)
	if err := r.List(ctx, list, client.InNamespace(argoNS), client.MatchingLabels{
		LabelProjectNamespace: app.Namespace,
		LabelApplicationName:  app.Name,
	}); err != nil {
		return nil, fmt.Errorf("cannot list Argo Applications for Application %q", app.Name)
	}
	for i := range list.Items {
		obj := &list.Items[i]
		envName := obj.GetLabels()[LabelEnv]
		if envName == "" || obj.GetName() != ArgoApplicationName(projectID, app.Name, envName) {
			return nil, fmt.Errorf("target identity conflict for Argo Application %q", obj.GetName())
		}
		add(envName).existing = obj
	}

	conns := make(map[string]*devopsv1alpha1.RepoConn)
	for i := range plan {
		if err := r.resolveTarget(ctx, argoNS, projectID, app, &plan[i], conns, cascade); err != nil {
			return nil, err
		}
	}
	return plan, nil
}

func (r *AppReconciler) resolveTarget(
	ctx context.Context,
	argoNS, projectID string,
	app *devopsv1alpha1.Application,
	item *resolvedTarget,
	conns map[string]*devopsv1alpha1.RepoConn,
	cascade bool,
) error {
	name := ArgoApplicationName(projectID, app.Name, item.envName)
	obj := item.existing
	if obj == nil {
		var err error
		obj, err = r.getArgoApplication(ctx, argoNS, name)
		if err != nil {
			return err
		}
		item.existing = obj
	}
	if obj == nil && item.target == nil {
		item.binding = devopsv1alpha1.DeliveryTargetStatus{}
		return nil
	}

	env := &devopsv1alpha1.Env{}
	envErr := r.Get(ctx, types.NamespacedName{Namespace: app.Namespace, Name: item.envName}, env)
	if envErr != nil {
		if apierrors.IsNotFound(envErr) {
			if item.target != nil {
				return &appDependencyError{"EnvNotFound", fmt.Sprintf("Delivery Env %q not found", item.envName)}
			}
			env = nil
		} else {
			return fmt.Errorf("cannot read Env %q for Argo Application %q", item.envName, name)
		}
	} else if env.UID == "" {
		return fmt.Errorf("environment %q lacks UID", item.envName)
	}
	item.env = env

	if obj != nil {
		var expectedEnvUID types.UID
		if env != nil {
			expectedEnvUID = env.UID
		}
		if err := r.verifyArgoApplication(argoNS, app, item.envName, expectedEnvUID, obj, name); err != nil {
			return err
		}
		if item.binding.ArgoApplication == "" {
			destNS, _, _ := unstructured.NestedString(obj.Object, "spec", "destination", "namespace")
			loc := ""
			if env != nil {
				loc = env.Spec.Location
			}
			item.binding = devopsv1alpha1.DeliveryTargetStatus{
				Env:             item.envName,
				Location:        loc,
				TargetNamespace: destNS,
				ArgoApplication: obj.GetName(),
			}
		}
	}

	if item.target == nil {
		if cascade && obj.GetDeletionTimestamp().IsZero() {
			if env == nil {
				return fmt.Errorf("cannot cascade delete Argo Application %q without Env %q", name, item.envName)
			}
			return r.verifyArgoDestination(ctx, projectID, env, obj)
		}
		return nil
	}

	if obj != nil && !obj.GetDeletionTimestamp().IsZero() {
		return fmt.Errorf("cannot update terminating Argo Application %q", name)
	}
	if !env.DeletionTimestamp.IsZero() || !currentReady(env.Generation, env.Status.ObservedGeneration, env.Status.Conditions) {
		return &appDependencyError{"EnvNotReady", fmt.Sprintf("Delivery Env %q is not ready", env.Name)}
	}
	connName := item.target.ConnRef
	conn := conns[connName]
	if conn == nil {
		conn = &devopsv1alpha1.RepoConn{}
		if err := r.Get(ctx, types.NamespacedName{Namespace: app.Namespace, Name: connName}, conn); err != nil {
			if apierrors.IsNotFound(err) {
				return &appDependencyError{"ConnNotFound", fmt.Sprintf("Delivery RepoConn %q not found", connName)}
			}
			return fmt.Errorf("cannot read delivery RepoConn %q", connName)
		}
		if !activeRepo(conn) {
			return &appDependencyError{"ConnNotReady", fmt.Sprintf("Delivery RepoConn %q is not ready", connName)}
		}
		conns[connName] = conn
	}
	server, err := verifiedEnvServer(ctx, r.Pool, projectID, env)
	if err != nil {
		return err
	}
	item.desired = newArgoApplicationObject(argoNS, projectID, app, env.UID, *item.target, conn.Spec.RepoURL, server, env.Status.TargetNamespace)
	return nil
}

func (r *AppReconciler) getArgoApplication(ctx context.Context, argoNS, name string) (*unstructured.Unstructured, error) {
	obj := &unstructured.Unstructured{}
	obj.SetGroupVersionKind(argoApplicationGVK)
	if err := r.Get(ctx, types.NamespacedName{Namespace: argoNS, Name: name}, obj); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("cannot read Argo Application %q", name)
	}
	return obj, nil
}

func (r *AppReconciler) verifyArgoApplication(
	argoNS string,
	app *devopsv1alpha1.Application,
	envName string,
	envUID types.UID,
	obj *unstructured.Unstructured,
	name string,
) error {
	if obj.GetNamespace() != argoNS || obj.GetName() != name || obj.GetUID() == "" ||
		(envUID != "" && obj.GetAnnotations()[annotationEnvUID] != string(envUID)) ||
		verifyOwner(obj, app.UID, map[string]string{
			LabelProjectNamespace: app.Namespace,
			LabelApplicationName:  app.Name,
			LabelEnv:              envName,
		}) != nil {
		return fmt.Errorf("ownership or UID conflict for Argo Application %q", name)
	}
	return nil
}

func (r *AppReconciler) upsertArgoApplication(ctx context.Context, argoNS string, app *devopsv1alpha1.Application, item *resolvedTarget) error {
	obj, desired := item.existing, item.desired
	name := desired.GetName()
	bind := func(saved *unstructured.Unstructured) {
		item.binding = devopsv1alpha1.DeliveryTargetStatus{
			Env:             item.env.Name,
			Location:        item.env.Spec.Location,
			TargetNamespace: item.env.Status.TargetNamespace,
			ArgoApplication: saved.GetName(),
		}
	}
	if obj != nil && reflect.DeepEqual(obj.Object["spec"], desired.Object["spec"]) {
		bind(obj)
		return nil
	}
	if obj == nil {
		err := r.Create(ctx, desired)
		if err == nil {
			bind(desired)
			return nil
		}
		if !apierrors.IsAlreadyExists(err) {
			return fmt.Errorf("cannot create Argo Application %q", name)
		}
		obj, err = r.getArgoApplication(ctx, argoNS, name)
		if err != nil || obj == nil || !obj.GetDeletionTimestamp().IsZero() {
			return fmt.Errorf("cannot verify concurrent Argo Application %q creation", name)
		}
		if err := r.verifyArgoApplication(argoNS, app, item.env.Name, item.env.UID, obj, name); err != nil {
			return err
		}
		if reflect.DeepEqual(obj.Object["spec"], desired.Object["spec"]) {
			bind(obj)
			return nil
		}
	}
	obj.Object["spec"] = desired.Object["spec"]
	if err := r.Update(ctx, obj); err != nil {
		return fmt.Errorf("cannot update Argo Application %q", name)
	}
	bind(obj)
	return nil
}

func (r *AppReconciler) verifyArgoDestination(ctx context.Context, projectID string, env *devopsv1alpha1.Env, obj *unstructured.Unstructured) error {
	server, err := verifiedEnvServer(ctx, r.Pool, projectID, env)
	if err != nil {
		return err
	}
	project, _, _ := unstructured.NestedString(obj.Object, "spec", "project")
	destServer, _, _ := unstructured.NestedString(obj.Object, "spec", "destination", "server")
	destNS, _, _ := unstructured.NestedString(obj.Object, "spec", "destination", "namespace")
	if destName, _, _ := unstructured.NestedString(obj.Object, "spec", "destination", "name"); destName != "" {
		return fmt.Errorf("ambiguous destination for Argo Application %q", obj.GetName())
	}
	if project != env.Namespace || destServer != server || destNS != env.Status.TargetNamespace {
		return fmt.Errorf("destination conflict for Argo Application %q in environment %q", obj.GetName(), env.Name)
	}
	return nil
}

func (r *AppReconciler) deleteArgoApplication(
	ctx context.Context,
	argoNS, projectID string,
	app *devopsv1alpha1.Application,
	item *resolvedTarget,
	cascade bool,
) (bool, error) {
	obj := item.existing
	if !obj.GetDeletionTimestamp().IsZero() {
		return false, nil
	}
	isCascade := func(f string) bool {
		return f == ArgoCDResourceFinalizer || f == ArgoCDResourceFinalizer+"/background" || f == ArgoCDResourceFinalizer+"/foreground"
	}
	finalizers := obj.GetFinalizers()
	if cascade != slices.ContainsFunc(finalizers, isCascade) {
		if cascade {
			if err := r.verifyArgoDestination(ctx, projectID, item.env, obj); err != nil {
				return false, err
			}
			obj.SetFinalizers(append(finalizers, ArgoCDResourceFinalizer))
		} else {
			obj.SetFinalizers(slices.DeleteFunc(finalizers, isCascade))
		}
		if err := r.Update(ctx, obj); err != nil {
			return false, fmt.Errorf("cannot set deletion policy on Argo Application %q", obj.GetName())
		}
	}
	if err := deleteOwned(ctx, r.Client, obj); err != nil {
		return false, fmt.Errorf("cannot conditionally delete Argo Application %q", obj.GetName())
	}
	live, err := r.getArgoApplication(ctx, argoNS, obj.GetName())
	if err != nil {
		return false, err
	}
	if live == nil {
		return true, nil
	}
	var envUID types.UID
	if item.env != nil {
		envUID = item.env.UID
	}
	return false, r.verifyArgoApplication(argoNS, app, item.envName, envUID, live, obj.GetName())
}

// SetupWithManager watches both inputs and derived resources.
func (r *AppReconciler) SetupWithManager(mgr ctrl.Manager) error {
	argoApp := &unstructured.Unstructured{}
	argoApp.SetGroupVersionKind(argoApplicationGVK)
	project := &unstructured.Unstructured{}
	project.SetGroupVersionKind(argoAppProjectGVK)
	changes := builder.WithPredicates(predicate.Funcs{UpdateFunc: func(e event.UpdateEvent) bool {
		old, cur := e.ObjectOld, e.ObjectNew
		return old.GetGeneration() != cur.GetGeneration() || old.GetUID() != cur.GetUID() ||
			old.GetDeletionTimestamp().IsZero() != cur.GetDeletionTimestamp().IsZero() ||
			!maps.Equal(old.GetLabels(), cur.GetLabels()) || !maps.Equal(old.GetAnnotations(), cur.GetAnnotations()) ||
			!slices.Equal(old.GetFinalizers(), cur.GetFinalizers())
	}})
	return ctrl.NewControllerManagedBy(mgr).
		For(&devopsv1alpha1.Application{}).
		Watches(&devopsv1alpha1.RepoConn{}, handler.EnqueueRequestsFromMapFunc(r.mapConnToApplications)).
		Watches(&devopsv1alpha1.Env{}, handler.EnqueueRequestsFromMapFunc(r.mapEnvToApplications)).
		Watches(&corev1.Secret{}, handler.EnqueueRequestsFromMapFunc(r.mapRegistrySecretToApplications)).
		Watches(argoApp, handler.EnqueueRequestsFromMapFunc(r.mapArgoToApplications), changes).
		Watches(project, handler.EnqueueRequestsFromMapFunc(r.mapArgoToApplications), changes).
		Named("devops-app").
		Complete(r)
}

func (r *AppReconciler) projectApplications(ctx context.Context, projectNS string, match func(*devopsv1alpha1.Application) bool) []reconcile.Request {
	if !strings.HasPrefix(projectNS, ns.DevOps.Prefix+"-") {
		return nil
	}
	if _, err := verifyProjectSpace(ctx, r.Client, projectNS); err != nil {
		return nil
	}
	var apps devopsv1alpha1.ApplicationList
	if err := r.List(ctx, &apps, client.InNamespace(projectNS)); err != nil {
		return nil
	}
	var reqs []reconcile.Request
	for i := range apps.Items {
		app := &apps.Items[i]
		if match == nil || match(app) {
			reqs = append(reqs, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(app)})
		}
	}
	return reqs
}

func (r *AppReconciler) mapConnToApplications(ctx context.Context, obj client.Object) []reconcile.Request {
	return r.projectApplications(ctx, obj.GetNamespace(), func(app *devopsv1alpha1.Application) bool {
		if app.Spec.Source != nil && app.Spec.Source.ConnRef == obj.GetName() {
			return true
		}
		return app.Spec.Delivery != nil && slices.ContainsFunc(app.Spec.Delivery.Targets, func(t devopsv1alpha1.DeliveryTarget) bool {
			return t.ConnRef == obj.GetName()
		})
	})
}

func (r *AppReconciler) mapEnvToApplications(ctx context.Context, obj client.Object) []reconcile.Request {
	return r.projectApplications(ctx, obj.GetNamespace(), func(app *devopsv1alpha1.Application) bool {
		if slices.ContainsFunc(app.Status.Targets, func(t devopsv1alpha1.DeliveryTargetStatus) bool { return t.Env == obj.GetName() }) {
			return true
		}
		return app.Spec.Delivery != nil && slices.ContainsFunc(app.Spec.Delivery.Targets, func(t devopsv1alpha1.DeliveryTarget) bool {
			return t.Env == obj.GetName()
		})
	})
}

func (r *AppReconciler) mapRegistrySecretToApplications(ctx context.Context, obj client.Object) []reconcile.Request {
	if obj.GetName() != RegistrySecretName {
		return nil
	}
	return r.projectApplications(ctx, obj.GetNamespace(), func(app *devopsv1alpha1.Application) bool {
		return app.DeletionTimestamp.IsZero()
	})
}

func (r *AppReconciler) mapArgoToApplications(ctx context.Context, obj client.Object) []reconcile.Request {
	if obj.GetNamespace() != argoNamespaceOrDefault(r.ArgoCDNamespace) {
		return nil
	}
	if obj.GetObjectKind().GroupVersionKind() == argoAppProjectGVK {
		return r.projectApplications(ctx, obj.GetName(), nil)
	}
	labels := obj.GetLabels()
	projectNS, name := labels[LabelProjectNamespace], labels[LabelApplicationName]
	if projectNS == "" || name == "" {
		return nil
	}
	return []reconcile.Request{{NamespacedName: types.NamespacedName{Namespace: projectNS, Name: name}}}
}
