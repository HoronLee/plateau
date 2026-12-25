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
	"strings"

	devopsv1alpha1 "github.com/HoronLee/plateau/controller/api/devops/v1alpha1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

const (
	// RepoConnFinalizer guards in-use repository connections and cross-namespace derived resources.
	RepoConnFinalizer = "devops.plateau.dev/repo-conn"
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
	// LabelEnvironment records the delivery target environment on derived Argo Applications.
	LabelEnvironment = "plateau.dev/environment"

	// RegistrySecretName is the single project-scoped OCI pull/push secret maintained per pcp-* namespace.
	RegistrySecretName = "plateau-registry"

	// ArgoCDResourceFinalizer is Argo CD's built-in finalizer that cascades deletion to deployed workloads.
	ArgoCDResourceFinalizer = "resources-finalizer.argocd.argoproj.io"
	// ArgoCDSecretTypeLabel marks a Secret in the argocd namespace as a repository credential.
	ArgoCDSecretTypeLabel = "argocd.argoproj.io/secret-type"

	// DefaultArgoCDNamespace is the namespace hosting the shared Argo CD control plane.
	DefaultArgoCDNamespace = "argocd"
	// DefaultInClusterServer is the Kubernetes API server address used by local Argo CD destinations.
	DefaultInClusterServer = "https://kubernetes.default.svc"

	// SecretKeyUsername is the optional HTTPS username key inside a Git credential Secret.
	SecretKeyUsername = "username"
	// SecretKeyToken is the HTTPS PAT / access token key inside a Git credential Secret.
	SecretKeyToken = "token"
	// SecretKeyWebhookSecret is the optional PaC webhook secret key inside a Git credential Secret.
	SecretKeyWebhookSecret = "webhookSecret"
)

var (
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

// ArgoRepoSecretName deterministically names the argocd namespace Secret derived for one connection.
func ArgoRepoSecretName(projectNamespace, connName string) string {
	return truncateDNS1123Name("plateau-repo-"+projectNamespace+"-"+connName, 63)
}

// ArgoApplicationName deterministically names the argocd namespace Application for one delivery target.
func ArgoApplicationName(projectNamespace, appName, environment string) string {
	return truncateDNS1123Name(projectNamespace+"-"+appName+"-"+environment, 63)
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

func newArgoAppProjectObject(argoNS, projectNS string, sourceRepos []string) *unstructured.Unstructured {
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

	obj.Object["spec"] = map[string]any{
		"description": "Plateau managed project GitOps isolation for " + projectNS,
		"sourceRepos": repos,
		"destinations": []any{
			map[string]any{
				"namespace": projectNS,
				"server":    DefaultInClusterServer,
			},
		},
		"clusterResourceWhitelist": []any{},
		"namespaceResourceBlacklist": []any{
			map[string]any{"group": "", "kind": "ResourceQuota"},
			map[string]any{"group": "", "kind": "LimitRange"},
			map[string]any{"group": "", "kind": "ServiceAccount"},
			map[string]any{"group": "rbac.authorization.k8s.io", "kind": "Role"},
			map[string]any{"group": "rbac.authorization.k8s.io", "kind": "RoleBinding"},
		},
	}
	return obj
}

func newArgoApplicationObject(
	argoNS, projectNS, appName string,
	target devopsv1alpha1.DeliveryTarget,
	repoURL string,
) *unstructured.Unstructured {
	argoName := ArgoApplicationName(projectNS, appName, target.Environment)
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
		LabelEnvironment:      target.Environment,
	})
	obj.Object["spec"] = map[string]any{
		"project": projectNS,
		"source": map[string]any{
			"repoURL":        repoURL,
			"targetRevision": revision,
			"path":           target.Path,
		},
		"destination": map[string]any{
			"server":    DefaultInClusterServer,
			"namespace": projectNS,
		},
		"syncPolicy": syncPolicy,
	}
	return obj
}
