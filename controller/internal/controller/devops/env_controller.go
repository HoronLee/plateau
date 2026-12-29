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

	devopsv1alpha1 "github.com/HoronLee/plateau/controller/api/devops/v1alpha1"
	"github.com/HoronLee/plateau/infra/k8s"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

// +kubebuilder:rbac:groups="",resources=namespaces,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=secrets,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=argoproj.io,resources=appprojects;applications,verbs=get;list;watch;create;update;patch;delete

// EnvReconciler reconciles project Env CRs, target-cluster scoped workload Namespaces,
// per-environment registry pull Secrets, reference protection, and AppProject destinations.
type EnvReconciler struct {
	client.Client
	Scheme              *runtime.Scheme
	Pool                *k8s.Pool
	PlatformNamespace   string
	ArgoCDNamespace     string
	RegistryHost        string
	RegistryProvisioner RegistryCredentialProvisioner
}

// Reconcile converges one Env CR, its target workload Namespace, and shared AppProject state.
func (r *EnvReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var env devopsv1alpha1.Env
	if err := r.Get(ctx, req.NamespacedName, &env); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	referencedBy, err := r.findReferencingApps(ctx, env.Namespace, env.Name)
	if err != nil {
		return ctrl.Result{}, err
	}

	if !env.DeletionTimestamp.IsZero() {
		return r.reconcileDelete(ctx, &env, referencedBy)
	}

	if !controllerutil.ContainsFinalizer(&env, EnvFinalizer) {
		controllerutil.AddFinalizer(&env, EnvFinalizer)
		if err := r.Update(ctx, &env); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{}, nil
	}

	clusterCond := r.reconcileCluster(&env)
	nsCond, targetNS, nsErr := r.reconcileTargetNamespaceAndRegistry(ctx, &env, clusterCond.Status == metav1.ConditionTrue)

	readyCond := metav1.Condition{
		Type:               "Ready",
		ObservedGeneration: env.Generation,
	}
	if clusterCond.Status == metav1.ConditionTrue && nsCond.Status == metav1.ConditionTrue {
		readyCond.Status = metav1.ConditionTrue
		readyCond.Reason = "AllReady"
		readyCond.Message = "Environment workload namespace and registry credentials are ready"
	} else {
		readyCond.Status = metav1.ConditionFalse
		readyCond.Reason = "ReconcileIncomplete"
		readyCond.Message = "Environment target cluster or workload namespace is not ready"
	}

	env.Status.ObservedGeneration = env.Generation
	env.Status.TargetNamespace = targetNS
	env.Status.ReferencedBy = referencedBy
	meta.SetStatusCondition(&env.Status.Conditions, clusterCond)
	meta.SetStatusCondition(&env.Status.Conditions, nsCond)
	meta.SetStatusCondition(&env.Status.Conditions, readyCond)

	if err := r.Status().Update(ctx, &env); err != nil {
		return ctrl.Result{}, err
	}
	if err := syncProjectAppProject(
		ctx,
		r.Client,
		r.Pool,
		r.argoNamespace(),
		env.Namespace,
		"",
		"",
		&env,
		readyCond.Status == metav1.ConditionTrue,
	); err != nil {
		return ctrl.Result{}, err
	}
	if nsErr != nil {
		return ctrl.Result{}, nsErr
	}
	return ctrl.Result{}, nil
}

func (r *EnvReconciler) reconcileDelete(ctx context.Context, env *devopsv1alpha1.Env, referencedBy []string) (ctrl.Result, error) {
	if !controllerutil.ContainsFinalizer(env, EnvFinalizer) {
		return ctrl.Result{}, nil
	}
	if len(referencedBy) > 0 {
		env.Status.ObservedGeneration = env.Generation
		env.Status.ReferencedBy = referencedBy
		meta.SetStatusCondition(&env.Status.Conditions, metav1.Condition{
			Type:               "Ready",
			Status:             metav1.ConditionFalse,
			ObservedGeneration: env.Generation,
			Reason:             "DeletingBlockedInUse",
			Message:            fmt.Sprintf("Env is still referenced by application(s): %s", strings.Join(referencedBy, ", ")),
		})
		if err := r.Status().Update(ctx, env); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{}, nil
	}

	projectID, err := resolveProjectID(ctx, r.Client, env.Namespace)
	if err != nil && !apierrors.IsNotFound(err) {
		return ctrl.Result{}, err
	}
	if projectID != "" && r.Pool != nil {
		if delErr := r.Pool.DeleteScopedWorkloadNS(ctx, env.Spec.Location, ProductDevOps, projectID, env.Name); delErr != nil &&
			!errors.Is(delErr, k8s.ErrLocationNotFound) {
			return ctrl.Result{}, delErr
		}
	}

	if err := syncProjectAppProject(ctx, r.Client, r.Pool, r.argoNamespace(), env.Namespace, "", env.Name, nil, false); err != nil {
		return ctrl.Result{}, err
	}

	controllerutil.RemoveFinalizer(env, EnvFinalizer)
	if err := r.Update(ctx, env); err != nil {
		return ctrl.Result{}, err
	}
	return ctrl.Result{}, nil
}

func (r *EnvReconciler) reconcileCluster(env *devopsv1alpha1.Env) metav1.Condition {
	cond := metav1.Condition{
		Type:               "ClusterReady",
		ObservedGeneration: env.Generation,
	}
	server, err := resolveClusterServer(r.Pool, env.Spec.Location)
	if err != nil {
		cond.Status = metav1.ConditionFalse
		switch {
		case r.Pool == nil:
			cond.Reason = "PoolUnconfigured"
		case errors.Is(err, k8s.ErrLocationNotFound):
			cond.Reason = "LocationNotFound"
		case errors.Is(err, errUnsupportedClusterAuth):
			cond.Reason = "UnsupportedClusterAuth"
		default:
			cond.Reason = "ClusterResolveError"
		}
		cond.Message = err.Error()
		return cond
	}
	cond.Status = metav1.ConditionTrue
	cond.Reason = "ClusterResolved"
	cond.Message = fmt.Sprintf("Target cluster %q (%s) is enabled for devops", env.Spec.Location, server)
	return cond
}

func (r *EnvReconciler) reconcileTargetNamespaceAndRegistry(
	ctx context.Context,
	env *devopsv1alpha1.Env,
	clusterReady bool,
) (metav1.Condition, string, error) {
	cond := metav1.Condition{
		Type:               "NamespaceReady",
		ObservedGeneration: env.Generation,
	}
	if !clusterReady {
		cond.Status = metav1.ConditionFalse
		cond.Reason = "ClusterNotReady"
		cond.Message = fmt.Sprintf("Target cluster location %q is not ready", env.Spec.Location)
		return cond, "", nil
	}

	projectID, err := resolveProjectID(ctx, r.Client, env.Namespace)
	if err != nil {
		cond.Status = metav1.ConditionFalse
		cond.Reason = "NamespaceError"
		cond.Message = fmt.Sprintf("read project namespace %q: %v", env.Namespace, err)
		return cond, "", err
	}
	if projectID == "" {
		cond.Status = metav1.ConditionFalse
		cond.Reason = "MissingProjectAnnotation"
		cond.Message = fmt.Sprintf("namespace %q is missing annotation %q", env.Namespace, AnnotationProjectID)
		return cond, "", nil
	}

	targetNS, err := r.Pool.EnsureScopedWorkloadNS(ctx, env.Spec.Location, ProductDevOps, projectID, env.Name)
	if err != nil {
		cond.Status = metav1.ConditionFalse
		cond.Reason = "NamespaceError"
		cond.Message = err.Error()
		if errors.Is(err, k8s.ErrNamespaceConflict) {
			return cond, "", nil
		}
		return cond, "", err
	}

	if err := r.ensureTargetRegistrySecret(ctx, env, projectID, targetNS); err != nil {
		cond.Status = metav1.ConditionFalse
		if errors.Is(err, errProvisionerUnconfigured) {
			cond.Reason = "ProvisionerUnconfigured"
			cond.Message = err.Error()
			return cond, targetNS, nil
		}
		cond.Reason = "RegistrySecretError"
		cond.Message = err.Error()
		return cond, targetNS, err
	}

	cond.Status = metav1.ConditionTrue
	cond.Reason = "Reconciled"
	cond.Message = fmt.Sprintf("Scoped workload namespace %q and registry Secret are ready", targetNS)
	return cond, targetNS, nil
}

var errProvisionerUnconfigured = errors.New("registry credential provisioner is not configured on controller")

func (r *EnvReconciler) ensureTargetRegistrySecret(
	ctx context.Context,
	env *devopsv1alpha1.Env,
	projectID, targetNS string,
) error {
	targetClient, err := r.Pool.ClientFor(env.Spec.Location, ProductDevOps)
	if err != nil {
		return err
	}

	secClient := targetClient.CoreV1().Secrets(targetNS)
	existing, err := secClient.Get(ctx, RegistrySecretName, metav1.GetOptions{})
	if err == nil && len(existing.Data[corev1.DockerConfigJsonKey]) > 0 {
		return nil
	}
	notFound := apierrors.IsNotFound(err)
	if err != nil && !notFound {
		return fmt.Errorf("get target registry secret %s/%s: %w", targetNS, RegistrySecretName, err)
	}

	var dockerConfig []byte
	var mgmtSec corev1.Secret
	if mgmtErr := r.Get(ctx, types.NamespacedName{Namespace: env.Namespace, Name: RegistrySecretName}, &mgmtSec); mgmtErr == nil &&
		len(mgmtSec.Data[corev1.DockerConfigJsonKey]) > 0 {
		dockerConfig = slices.Clone(mgmtSec.Data[corev1.DockerConfigJsonKey])
	} else {
		if r.RegistryProvisioner == nil {
			return errProvisionerUnconfigured
		}
		dockerConfig, err = r.RegistryProvisioner.EnsureRegistryDockerConfig(ctx, projectID, r.registryHost())
		if err != nil {
			return err
		}
	}

	if notFound {
		desired := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Name:      RegistrySecretName,
				Namespace: targetNS,
				Labels: map[string]string{
					LabelManagedBy: "plateau",
				},
			},
			Type: corev1.SecretTypeDockerConfigJson,
			Data: map[string][]byte{
				corev1.DockerConfigJsonKey: dockerConfig,
			},
		}
		if _, createErr := secClient.Create(ctx, desired, metav1.CreateOptions{}); createErr == nil {
			return nil
		} else if !apierrors.IsAlreadyExists(createErr) {
			return fmt.Errorf("create target registry secret %s/%s: %w", targetNS, RegistrySecretName, createErr)
		}
		existing, err = secClient.Get(ctx, RegistrySecretName, metav1.GetOptions{})
		if err != nil {
			return fmt.Errorf("reload target registry secret %s/%s: %w", targetNS, RegistrySecretName, err)
		}
	}

	patched := existing.DeepCopy()
	if patched.Labels == nil {
		patched.Labels = map[string]string{}
	}
	patched.Labels[LabelManagedBy] = "plateau"
	patched.Type = corev1.SecretTypeDockerConfigJson
	patched.Data = map[string][]byte{
		corev1.DockerConfigJsonKey: dockerConfig,
	}
	if _, updateErr := secClient.Update(ctx, patched, metav1.UpdateOptions{}); updateErr != nil {
		return fmt.Errorf("update target registry secret %s/%s: %w", targetNS, RegistrySecretName, updateErr)
	}
	return nil
}

func (r *EnvReconciler) findReferencingApps(ctx context.Context, namespace, envName string) ([]string, error) {
	var apps devopsv1alpha1.ApplicationList
	if err := r.List(ctx, &apps, client.InNamespace(namespace)); err != nil {
		return nil, err
	}
	var refs []string
	for i := range apps.Items {
		app := &apps.Items[i]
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
	return refs, nil
}

func (r *EnvReconciler) argoNamespace() string {
	if ns := strings.TrimSpace(r.ArgoCDNamespace); ns != "" {
		return ns
	}
	return DefaultArgoCDNamespace
}

func (r *EnvReconciler) platformNamespace() string {
	if ns := strings.TrimSpace(r.PlatformNamespace); ns != "" {
		return ns
	}
	return DefaultPlatformNamespace
}

func (r *EnvReconciler) registryHost() string {
	if h := normalizeRegistryHost(r.RegistryHost); h != "" {
		return h
	}
	return "registry.plateau.localhost"
}

// SetupWithManager registers EnvReconciler watching Envs, same-namespace Applications, and cluster Secrets.
func (r *EnvReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&devopsv1alpha1.Env{}).
		Watches(
			&devopsv1alpha1.Application{},
			handler.EnqueueRequestsFromMapFunc(r.mapAppToEnvs),
		).
		Watches(
			&corev1.Secret{},
			handler.EnqueueRequestsFromMapFunc(r.mapClusterSecretToEnvs),
		).
		Named("devops-env").
		Complete(r)
}

func (r *EnvReconciler) mapAppToEnvs(ctx context.Context, obj client.Object) []reconcile.Request {
	var envs devopsv1alpha1.EnvList
	if err := r.List(ctx, &envs, client.InNamespace(obj.GetNamespace())); err != nil {
		return nil
	}
	reqs := make([]reconcile.Request, 0, len(envs.Items))
	for i := range envs.Items {
		reqs = append(reqs, reconcile.Request{
			NamespacedName: types.NamespacedName{Namespace: envs.Items[i].Namespace, Name: envs.Items[i].Name},
		})
	}
	return reqs
}

func (r *EnvReconciler) mapClusterSecretToEnvs(ctx context.Context, obj client.Object) []reconcile.Request {
	if obj.GetNamespace() != r.platformNamespace() {
		return nil
	}
	if obj.GetLabels()[k8s.LabelSecretType] != k8s.SecretTypeCluster {
		return nil
	}
	loc := strings.TrimSpace(obj.GetLabels()[k8s.LabelLocation])

	var envs devopsv1alpha1.EnvList
	if err := r.List(ctx, &envs); err != nil {
		return nil
	}
	var reqs []reconcile.Request
	for i := range envs.Items {
		if loc == "" || envs.Items[i].Spec.Location == loc {
			reqs = append(reqs, reconcile.Request{
				NamespacedName: types.NamespacedName{Namespace: envs.Items[i].Namespace, Name: envs.Items[i].Name},
			})
		}
	}
	return reqs
}
