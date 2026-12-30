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
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	devopsv1alpha1 "github.com/HoronLee/plateau/controller/api/devops/v1alpha1"
	"github.com/HoronLee/plateau/infra/k8s"
	"github.com/HoronLee/plateau/internal/ns"
	"github.com/HoronLee/plateau/security/authz/openfga"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/rest"
)

const (
	// LabelProjectNamespace records the source management namespace across namespaces.
	LabelProjectNamespace = "plateau.dev/project-namespace"
	// LabelApplicationName records the owning Plateau Application name on derived Argo Applications.
	LabelApplicationName = "plateau.dev/application"
	// LabelEnv records the delivery target Env name on derived Argo Applications.
	LabelEnv = "plateau.dev/env"
	// LabelSourceSecret records the management-cluster source Secret name on projected Argo CD cluster Secrets.
	LabelSourceSecret = "plateau.dev/source-secret"

	annotationEnvUID = "plateau.dev/env-uid"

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

// ArgoClusterSecretName deterministically names the argocd namespace cluster Secret projected for one location.
func ArgoClusterSecretName(location string) string {
	return truncateDNS1123Name("cluster-"+location, 63)
}

// ArgoRepoSecretName deterministically names the argocd namespace Secret derived for one connection.
func ArgoRepoSecretName(projectNamespace, connName string) string {
	return truncateDNS1123Name("plateau-repo-"+projectNamespace+"-"+connName, 63)
}

// ArgoApplicationName derives a readable name from the raw project ID and the two target IDs.
func ArgoApplicationName(projectID, appName, envName string) string {
	readable := appName + "-" + envName
	readable = strings.TrimRight(readable[:min(len(readable), 42)], "-")
	return "pdo-" + readable + "-" + k8s.IdentityCode(projectID, appName, envName)
}

func truncateDNS1123Name(raw string, maxLen int) string {
	normalized := strings.ToLower(strings.Trim(raw, "-"))
	if len(normalized) <= maxLen {
		return normalized
	}
	sum := sha256.Sum256([]byte(normalized))
	suffix := hex.EncodeToString(sum[:4])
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

func resolveClusterServer(pool *k8s.Pool, location string) (string, error) {
	if pool == nil {
		return "", fmt.Errorf("multi-cluster pool is not configured")
	}
	inCluster, err := pool.IsInCluster(location, ns.DevOps.Product)
	if err != nil {
		return "", err
	}
	if inCluster {
		return DefaultInClusterServer, nil
	}
	rc, err := pool.RESTConfigFor(location, ns.DevOps.Product)
	if err != nil {
		return "", err
	}
	if err := validatePortableRESTConfig(rc); err != nil {
		return "", err
	}
	return normalizeClusterServer(rc.Host), nil
}

func newPaCRepoObject(conn *devopsv1alpha1.RepoConn, projectID, username string, hasToken, hasWebhook bool) *unstructured.Unstructured {
	obj := &unstructured.Unstructured{}
	obj.SetGroupVersionKind(pacRepoGVK)
	obj.SetName(conn.Name)
	obj.SetNamespace(conn.Namespace)
	obj.SetLabels(map[string]string{
		k8s.LabelManagedBy:           k8s.ManagedByPlateau,
		devopsv1alpha1.LabelConnName: conn.Name,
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
				"key":  devopsv1alpha1.SecretKeyToken,
			}
		}
		if hasWebhook {
			gitProvider["webhook_secret"] = map[string]any{
				"name": conn.Spec.SecretRef.Name,
				"key":  devopsv1alpha1.SecretKeyWebhookSecret,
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
		k8s.LabelManagedBy:    k8s.ManagedByPlateau,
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
	argoNS, projectID string,
	app *devopsv1alpha1.Application,
	envUID types.UID,
	target devopsv1alpha1.DeliveryTarget,
	repoURL, destServer, destNamespace string,
) *unstructured.Unstructured {
	argoName := ArgoApplicationName(projectID, app.Name, target.Env)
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
		k8s.LabelManagedBy:    k8s.ManagedByPlateau,
		LabelProjectNamespace: app.Namespace,
		LabelApplicationName:  app.Name,
		LabelEnv:              target.Env,
	})
	obj.SetAnnotations(map[string]string{
		k8s.AnnotationOwnerUID: string(app.UID),
		annotationEnvUID:       string(envUID),
	})
	obj.Object["spec"] = map[string]any{
		"project": app.Namespace,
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
