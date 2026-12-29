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
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"

	devopsv1alpha1 "github.com/HoronLee/plateau/controller/api/devops/v1alpha1"
	"github.com/HoronLee/plateau/infra/k8s"
	"github.com/HoronLee/plateau/security/authz/openfga"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	// RepoConnFinalizer guards in-use repository connections and cross-namespace derived resources.
	RepoConnFinalizer = "devops.plateau.dev/repo-conn"
	// EnvFinalizer guards in-use environments and scoped workload Namespace cleanup.
	EnvFinalizer = "devops.plateau.dev/env"
	// ApplicationFinalizer guards cross-namespace Argo CD application cleanup.
	ApplicationFinalizer = "devops.plateau.dev/application"

	// AnnotationDeletePolicy controls whether Application deletion cascades workload removal ("cascade").
	AnnotationDeletePolicy = "devops.plateau.dev/delete-policy"
	// DeletePolicyCascade attaches Argo CD's native cascade finalizer before deleting derived Argo Applications.
	DeletePolicyCascade = "cascade"

	// AnnotationProjectID is written on managed pcp-* namespaces by infra/k8s.
	AnnotationProjectID = "plateau.dev/project-id"

	// LabelManagedBy identifies Plateau-managed derived Kubernetes objects.
	LabelManagedBy = "plateau.dev/managed-by"
	// LabelProjectNamespace records the owning tenant pcp-* namespace on cross-namespace Argo CD resources.
	LabelProjectNamespace = "plateau.dev/project-namespace"
	// LabelConnName records the owning RepoConn name on derived secrets/repositories.
	LabelConnName = "plateau.dev/conn-name"
	// LabelApplicationName records the owning Plateau Application name on derived Argo Applications.
	LabelApplicationName = "plateau.dev/application"
	// LabelEnv records the delivery target Env name on derived Argo Applications.
	LabelEnv = "plateau.dev/env"
	// LabelLocation records the cluster location on derived Argo CD cluster Secrets.
	LabelLocation = "plateau.dev/location"
	// LabelSourceSecret records the management-cluster source Secret name on projected Argo CD cluster Secrets.
	LabelSourceSecret = "plateau.dev/source-secret"

	// RegistrySecretName is the single project-scoped OCI pull/push secret maintained per workload namespace.
	RegistrySecretName = "plateau-registry"

	// ArgoCDResourceFinalizer is Argo CD's built-in finalizer that cascades deletion to deployed workloads.
	ArgoCDResourceFinalizer = "resources-finalizer.argocd.argoproj.io"
	// ArgoCDSecretTypeLabel marks a Secret in the argocd namespace as a repository or cluster credential.
	ArgoCDSecretTypeLabel = "argocd.argoproj.io/secret-type"

	// DefaultArgoCDNamespace is the namespace hosting the shared Argo CD control plane.
	DefaultArgoCDNamespace = "argocd"
	// DefaultPlatformNamespace is the management-cluster namespace storing Plateau cluster Secrets.
	DefaultPlatformNamespace = "plateau"
	// DefaultInClusterServer is the Kubernetes API server address used by local Argo CD destinations.
	DefaultInClusterServer = "https://kubernetes.default.svc"

	// ProductDevOps is the capability product key used in infra/k8s cluster lookups and scoped namespaces.
	ProductDevOps = "devops"

	// SecretKeyUsername is the optional HTTPS username key inside a Git credential Secret.
	SecretKeyUsername = "username"
	// SecretKeyToken is the HTTPS PAT / access token key inside a Git credential Secret.
	SecretKeyToken = "token"
	// SecretKeyWebhookSecret is the optional PaC webhook secret key inside a Git credential Secret.
	SecretKeyWebhookSecret = "webhookSecret"
)

var (
	errUnsupportedClusterAuth = errors.New("cluster auth is not portable to Argo CD")

	pacRepoGVK = schema.GroupVersionKind{
		Group:   "pipelinesascode.tekton.dev",
		Version: "v1alpha1",
		Kind:    "Repository",
	}
	pacRepoListGVK = schema.GroupVersionKind{
		Group:   "pipelinesascode.tekton.dev",
		Version: "v1alpha1",
		Kind:    "RepositoryList",
	}
	argoAppProjectGVK = schema.GroupVersionKind{
		Group:   "argoproj.io",
		Version: "v1alpha1",
		Kind:    "AppProject",
	}
	argoApplicationGVK = schema.GroupVersionKind{
		Group:   "argoproj.io",
		Version: "v1alpha1",
		Kind:    "Application",
	}
	argoApplicationListGVK = schema.GroupVersionKind{
		Group:   "argoproj.io",
		Version: "v1alpha1",
		Kind:    "ApplicationList",
	}
)

type argoDestination struct {
	Server    string
	Namespace string
}

// ArgoClusterSecretName deterministically names the argocd namespace cluster Secret projected for one location.
func ArgoClusterSecretName(location string) string {
	return truncateDNS1123Name("cluster-"+location, 63)
}

// ArgoRepoSecretName deterministically names the argocd namespace Secret derived for one connection.
func ArgoRepoSecretName(projectNamespace, connName string) string {
	return truncateDNS1123Name("plateau-repo-"+projectNamespace+"-"+connName, 63)
}

// ArgoApplicationName deterministically names the argocd namespace Application for one delivery target.
func ArgoApplicationName(projectNamespace, appName, envName string) string {
	return truncateDNS1123Name(projectNamespace+"-"+appName+"-"+envName, 63)
}

func truncateDNS1123Name(raw string, maxLen int) string {
	normalized := strings.ToLower(strings.Trim(raw, "-"))
	if len(normalized) <= maxLen {
		return normalized
	}
	sum := sha256.Sum256([]byte(normalized))
	suffix := hex.EncodeToString(sum[:4]) // 8 hex chars
	prefixLen := maxLen - len(suffix) - 1
	prefix := strings.TrimRight(normalized[:prefixLen], "-")
	return prefix + "-" + suffix
}

func normalizeClusterServer(host string) string {
	return strings.TrimRight(strings.TrimSpace(host), "/")
}

func validatePortableRESTConfig(rc *rest.Config) error {
	if rc == nil || normalizeClusterServer(rc.Host) == "" {
		return fmt.Errorf("%w: empty Kubernetes API server host", errUnsupportedClusterAuth)
	}
	if rc.ExecProvider != nil || rc.AuthProvider != nil {
		return fmt.Errorf("%w: exec and external authProvider plugins are not portable", errUnsupportedClusterAuth)
	}
	if rc.CAFile != "" && len(rc.CAData) == 0 {
		return fmt.Errorf("%w: certificate-authority file path requires inline certificate-authority-data", errUnsupportedClusterAuth)
	}
	if rc.CertFile != "" && len(rc.CertData) == 0 {
		return fmt.Errorf("%w: client-certificate file path requires inline client-certificate-data", errUnsupportedClusterAuth)
	}
	if rc.KeyFile != "" && len(rc.KeyData) == 0 {
		return fmt.Errorf("%w: client-key file path requires inline client-key-data", errUnsupportedClusterAuth)
	}
	if rc.BearerTokenFile != "" && strings.TrimSpace(rc.BearerToken) == "" {
		return fmt.Errorf("%w: bearer token file path requires inline token", errUnsupportedClusterAuth)
	}
	return nil
}

func resolveProjectID(ctx context.Context, c client.Client, projectNS string) (string, error) {
	var ns corev1.Namespace
	if err := c.Get(ctx, types.NamespacedName{Name: projectNS}, &ns); err != nil {
		return "", err
	}
	if projectID := strings.TrimSpace(ns.Annotations[AnnotationProjectID]); projectID != "" {
		return projectID, nil
	}
	return strings.TrimSpace(ns.Labels[AnnotationProjectID]), nil
}

func resolveClusterServer(pool *k8s.Pool, location string) (string, error) {
	if pool == nil {
		return "", fmt.Errorf("multi-cluster pool is not configured")
	}
	inCluster, err := pool.IsInCluster(location, ProductDevOps)
	if err != nil {
		return "", err
	}
	if inCluster {
		return DefaultInClusterServer, nil
	}
	rc, err := pool.RESTConfigFor(location, ProductDevOps)
	if err != nil {
		return "", err
	}
	if err := validatePortableRESTConfig(rc); err != nil {
		return "", err
	}
	return normalizeClusterServer(rc.Host), nil
}

// syncProjectAppProject reconciles the shared project-level Argo CD AppProject aggregating active
// sourceRepos, ready Env destinations, and fixed viewer/editor OIDC group roles.
func syncProjectAppProject(
	ctx context.Context,
	c client.Client,
	pool *k8s.Pool,
	argoNS, projectNS, excludeApp, excludeEnv string,
	envOverride *devopsv1alpha1.Env,
	createIfMissing bool,
) error {
	existing := &unstructured.Unstructured{}
	existing.SetGroupVersionKind(argoAppProjectGVK)
	getErr := c.Get(ctx, types.NamespacedName{Namespace: argoNS, Name: projectNS}, existing)
	if getErr != nil {
		if meta.IsNoMatchError(getErr) {
			return nil
		}
		if !apierrors.IsNotFound(getErr) {
			return getErr
		}
		if !createIfMissing {
			return nil
		}
	}

	projectID, err := resolveProjectID(ctx, c, projectNS)
	if err != nil && !apierrors.IsNotFound(err) {
		return err
	}

	sourceRepos, err := collectProjectDeliverySourceRepos(ctx, c, projectNS, excludeApp)
	if err != nil {
		return err
	}
	destinations, err := collectProjectDestinations(ctx, c, pool, projectNS, excludeEnv, envOverride)
	if err != nil {
		return err
	}

	desired := newArgoAppProjectObject(argoNS, projectNS, projectID, sourceRepos, destinations)
	if apierrors.IsNotFound(getErr) {
		return c.Create(ctx, desired)
	}
	existing.SetLabels(desired.GetLabels())
	existing.Object["spec"] = desired.Object["spec"]
	return c.Update(ctx, existing)
}

func collectProjectDeliverySourceRepos(
	ctx context.Context,
	c client.Client,
	projectNS, excludeApp string,
) ([]string, error) {
	var apps devopsv1alpha1.ApplicationList
	if err := c.List(ctx, &apps, client.InNamespace(projectNS)); err != nil {
		return nil, err
	}
	var conns devopsv1alpha1.RepoConnList
	if err := c.List(ctx, &conns, client.InNamespace(projectNS)); err != nil {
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
			rawURL := strings.TrimRight(connURLs[target.ConnRef], "/")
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

func collectProjectDestinations(
	ctx context.Context,
	c client.Client,
	pool *k8s.Pool,
	projectNS, excludeEnv string,
	envOverride *devopsv1alpha1.Env,
) ([]argoDestination, error) {
	var envs devopsv1alpha1.EnvList
	if err := c.List(ctx, &envs, client.InNamespace(projectNS)); err != nil {
		return nil, err
	}
	envMap := make(map[string]*devopsv1alpha1.Env, len(envs.Items)+1)
	for i := range envs.Items {
		envMap[envs.Items[i].Name] = &envs.Items[i]
	}
	if envOverride != nil && envOverride.Namespace == projectNS {
		envMap[envOverride.Name] = envOverride
	}

	destSet := map[argoDestination]struct{}{}
	for name, env := range envMap {
		if !env.DeletionTimestamp.IsZero() || name == excludeEnv {
			continue
		}
		if env.Status.TargetNamespace == "" || !meta.IsStatusConditionTrue(env.Status.Conditions, "Ready") {
			continue
		}
		server, err := resolveClusterServer(pool, env.Spec.Location)
		if err != nil {
			continue
		}
		destSet[argoDestination{
			Server:    server,
			Namespace: env.Status.TargetNamespace,
		}] = struct{}{}
	}

	out := make([]argoDestination, 0, len(destSet))
	for d := range destSet {
		out = append(out, d)
	}
	slices.SortFunc(out, func(a, b argoDestination) int {
		if a.Server != b.Server {
			return strings.Compare(a.Server, b.Server)
		}
		return strings.Compare(a.Namespace, b.Namespace)
	})
	return out, nil
}

func newPaCRepoObject(conn *devopsv1alpha1.RepoConn, projectID, username string, hasToken, hasWebhook bool) *unstructured.Unstructured {
	obj := &unstructured.Unstructured{}
	obj.SetGroupVersionKind(pacRepoGVK)
	obj.SetName(conn.Name)
	obj.SetNamespace(conn.Namespace)
	obj.SetLabels(map[string]string{
		LabelManagedBy: "plateau",
		LabelConnName:  conn.Name,
	})

	spec := map[string]any{
		"url": conn.Spec.RepoURL,
	}
	if projectID != "" {
		spec["params"] = []any{
			map[string]any{
				"name":  "plateau_project_id",
				"value": projectID,
			},
		}
	}

	gitProvider := map[string]any{}
	if provider := strings.TrimSpace(conn.Spec.Provider); provider != "" && provider != "generic" {
		gitProvider["type"] = provider
	}
	if providerURL := strings.TrimSpace(conn.Spec.ProviderURL); providerURL != "" {
		gitProvider["url"] = providerURL
	}
	if username != "" {
		gitProvider["user"] = username
	}
	if conn.Spec.SecretRef != nil && conn.Spec.SecretRef.Name != "" {
		if hasToken {
			gitProvider["secret"] = map[string]any{
				"name": conn.Spec.SecretRef.Name,
				"key":  SecretKeyToken,
			}
		}
		if hasWebhook {
			gitProvider["webhook_secret"] = map[string]any{
				"name": conn.Spec.SecretRef.Name,
				"key":  SecretKeyWebhookSecret,
			}
		}
	}
	if len(gitProvider) > 0 {
		spec["git_provider"] = gitProvider
	}

	obj.Object["spec"] = spec
	return obj
}

func newArgoAppProjectObject(
	argoNS, projectNS, projectID string,
	sourceRepos []string,
	destinations []argoDestination,
) *unstructured.Unstructured {
	obj := &unstructured.Unstructured{}
	obj.SetGroupVersionKind(argoAppProjectGVK)
	obj.SetName(projectNS)
	obj.SetNamespace(argoNS)
	obj.SetLabels(map[string]string{
		LabelManagedBy:        "plateau",
		LabelProjectNamespace: projectNS,
	})

	repos := make([]any, 0, len(sourceRepos))
	for _, r := range sourceRepos {
		repos = append(repos, r)
	}

	dests := make([]any, 0, len(destinations))
	for _, d := range destinations {
		dests = append(dests, map[string]any{
			"namespace": d.Namespace,
			"server":    d.Server,
		})
	}

	spec := map[string]any{
		"description":              "Plateau managed project GitOps isolation for " + projectNS,
		"sourceRepos":              repos,
		"destinations":             dests,
		"clusterResourceWhitelist": []any{},
		"namespaceResourceBlacklist": []any{
			map[string]any{"group": "", "kind": "ResourceQuota"},
			map[string]any{"group": "", "kind": "LimitRange"},
			map[string]any{"group": "", "kind": "ServiceAccount"},
			map[string]any{"group": "rbac.authorization.k8s.io", "kind": "Role"},
			map[string]any{"group": "rbac.authorization.k8s.io", "kind": "RoleBinding"},
		},
	}

	if projectID != "" {
		viewerPrefix := fmt.Sprintf("p, proj:%s:viewer", projectNS)
		editorPrefix := fmt.Sprintf("p, proj:%s:editor", projectNS)
		scope := projectNS + "/*"
		spec["roles"] = []any{
			map[string]any{
				"name":        "viewer",
				"description": "Read-only access to project Argo CD applications and pod logs",
				"groups":      []any{openfga.RelationGroup("project", projectID, "can_view_devops")},
				"policies": []any{
					fmt.Sprintf("%s, applications, get, %s, allow", viewerPrefix, scope),
					fmt.Sprintf("%s, logs, get, %s, allow", viewerPrefix, scope),
				},
			},
			map[string]any{
				"name":        "editor",
				"description": "Sync and sub-resource troubleshooting access without top-level Application mutation",
				"groups":      []any{openfga.RelationGroup("project", projectID, "can_manage_devops")},
				"policies": []any{
					fmt.Sprintf("%s, applications, get, %s, allow", editorPrefix, scope),
					fmt.Sprintf("%s, logs, get, %s, allow", editorPrefix, scope),
					fmt.Sprintf("%s, applications, sync, %s, allow", editorPrefix, scope),
					fmt.Sprintf("%s, applications, action/*, %s, allow", editorPrefix, scope),
					fmt.Sprintf("%s, applications, override, %s, allow", editorPrefix, scope),
					fmt.Sprintf("%s, applications, update/*, %s, allow", editorPrefix, scope),
					fmt.Sprintf("%s, applications, delete/*, %s, allow", editorPrefix, scope),
				},
			},
		}
	}

	obj.Object["spec"] = spec
	return obj
}

func newArgoApplicationObject(
	argoNS, projectNS, appName string,
	target devopsv1alpha1.DeliveryTarget,
	repoURL, destServer, destNamespace string,
) *unstructured.Unstructured {
	argoName := ArgoApplicationName(projectNS, appName, target.Env)
	revision := strings.TrimSpace(target.TargetRevision)
	if revision == "" {
		revision = "HEAD"
	}

	autoSync := true
	if target.AutoSync != nil {
		autoSync = *target.AutoSync
	}

	syncPolicy := map[string]any{}
	if autoSync {
		syncPolicy["automated"] = map[string]any{
			"prune":    true,
			"selfHeal": true,
		}
	}

	obj := &unstructured.Unstructured{}
	obj.SetGroupVersionKind(argoApplicationGVK)
	obj.SetName(argoName)
	obj.SetNamespace(argoNS)
	obj.SetLabels(map[string]string{
		LabelManagedBy:        "plateau",
		LabelProjectNamespace: projectNS,
		LabelApplicationName:  appName,
		LabelEnv:              target.Env,
	})
	obj.Object["spec"] = map[string]any{
		"project": projectNS,
		"source": map[string]any{
			"repoURL":        repoURL,
			"targetRevision": revision,
			"path":           target.Path,
		},
		"destination": map[string]any{
			"server":    destServer,
			"namespace": destNamespace,
		},
		"syncPolicy": syncPolicy,
	}
	return obj
}
