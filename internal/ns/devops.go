// Package ns declares the namespace rules and shared cross-component naming contracts
// used by Plateau services and controllers.
package ns

import (
	"strings"

	"github.com/HoronLee/plateau/infra/k8s"
)

const (
	// DefaultArgoCDNamespace is the namespace hosting the shared Argo CD control plane.
	DefaultArgoCDNamespace = "argocd"

	// LabelProjectNamespace records the source management namespace across derived resources.
	LabelProjectNamespace = "plateau.dev/project-namespace"
	// LabelApplicationName records the owning Plateau Application name on derived Argo Applications.
	LabelApplicationName = "plateau.dev/application"
	// LabelEnv records the delivery target Env name on derived Argo Applications.
	LabelEnv = "plateau.dev/env"

	// AnnotationEnvUID binds a derived Argo Application to the exact UID of its target Env CR.
	AnnotationEnvUID = "plateau.dev/env-uid"
)

var (
	DevOps   = k8s.ProjectNsRule{Product: "devops", Prefix: "pdo"}
	DevOpsCI = k8s.ProjectNsRule{Product: "devops", Prefix: "pdoi"}
	DevOpsCD = k8s.ScopedNsRule{Product: "devops", Prefix: "pdod"}
)

// ArgoApplicationName derives the deterministic Argo CD Application resource name
// from the immutable project ID, Plateau Application name, and Env name.
func ArgoApplicationName(projectID, appName, envName string) string {
	readable := appName + "-" + envName
	readable = strings.TrimRight(readable[:min(len(readable), 42)], "-")
	return "pdo-" + readable + "-" + k8s.IdentityCode(projectID, appName, envName)
}
