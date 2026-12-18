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

package v1alpha1

import (
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// +kubebuilder:rbac:groups=devops.plateau.dev,resources=applications,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=devops.plateau.dev,resources=applications/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=devops.plateau.dev,resources=applications/finalizers,verbs=update

// SourceSpec binds an Application to a source Git repository and working directory.
type SourceSpec struct {
	// repoURL is the normalized Git repository URL.
	// +kubebuilder:validation:MinLength=1
	RepoURL string `json:"repoURL"`

	// contextDir is the optional relative directory inside the repository.
	// +optional
	ContextDir string `json:"contextDir,omitempty"`

	// provider optionally identifies the Git provider type (for example, forgejo, github, gitlab).
	// +optional
	Provider string `json:"provider,omitempty"`

	// secretRef optionally references a Secret in the same namespace holding repository automation credentials.
	// +optional
	SecretRef *corev1.LocalObjectReference `json:"secretRef,omitempty"`
}

// BuildSpec optionally associates in-repository Tekton pipeline definitions with the Application.
// Event matching, branch filters, and pull-request rules remain owned by native .tekton/ definitions.
type BuildSpec struct {
	// pipelineDir optionally specifies the in-repository Tekton definition directory when different from .tekton.
	// +optional
	PipelineDir string `json:"pipelineDir,omitempty"`

	// pipelines optionally lists associated pipeline definition names in the repository.
	// +listType=set
	// +optional
	Pipelines []string `json:"pipelines,omitempty"`

	// serviceAccountName optionally names the trusted build ServiceAccount in the workload namespace.
	// +optional
	ServiceAccountName string `json:"serviceAccountName,omitempty"`
}

// ArtifactSpec binds an Application to its project OCI image repository path.
// Build cache repository paths are derived by trusted build tasks and are not duplicated here.
type ArtifactSpec struct {
	// repository is the OCI image repository path (for example, registry.plateau.localhost/demo/sample-app).
	// +kubebuilder:validation:MinLength=1
	Repository string `json:"repository"`

	// pushSecretRef optionally references a Secret in the same namespace for trusted image pushes.
	// +optional
	PushSecretRef *corev1.LocalObjectReference `json:"pushSecretRef,omitempty"`

	// pullSecretRef optionally references a Secret in the same namespace for workload image pulls.
	// +optional
	PullSecretRef *corev1.LocalObjectReference `json:"pullSecretRef,omitempty"`
}

// DeliveryTarget declares one deployment environment target reconciled via Argo CD.
type DeliveryTarget struct {
	// environment is the unique environment identifier within this Application (for example, dev, staging, prod).
	// +kubebuilder:validation:MinLength=1
	Environment string `json:"environment"`

	// location identifies the target cluster location registered in Plateau (for example, local).
	// +optional
	Location string `json:"location,omitempty"`

	// namespace optionally specifies the managed target workload namespace.
	// +optional
	Namespace string `json:"namespace,omitempty"`

	// repoURL is the Git repository URL containing deployment manifests.
	// +kubebuilder:validation:MinLength=1
	RepoURL string `json:"repoURL"`

	// targetRevision is the optional branch, tag, or commit in the deployment repository.
	// +optional
	TargetRevision string `json:"targetRevision,omitempty"`

	// path is the directory or manifest path inside the deployment repository.
	// +kubebuilder:validation:MinLength=1
	Path string `json:"path"`

	// argoApplicationName optionally links an existing Argo CD Application resource name.
	// +optional
	ArgoApplicationName string `json:"argoApplicationName,omitempty"`
}

// DeliverySpec groups GitOps deployment targets for the Application.
type DeliverySpec struct {
	// targets lists the deployment environments associated with this Application.
	// +listType=map
	// +listMapKey=environment
	// +optional
	Targets []DeliveryTarget `json:"targets,omitempty"`
}

// ApplicationSpec defines the desired cross-component associations of a Plateau Application.
// CI-only applications omit delivery; CD-only applications omit source and build.
type ApplicationSpec struct {
	// displayName is an optional human-readable name for the Application.
	// +optional
	DisplayName string `json:"displayName,omitempty"`

	// source optionally configures source repository binding for CI.
	// +optional
	Source *SourceSpec `json:"source,omitempty"`

	// build optionally configures in-repository Tekton pipeline association.
	// +optional
	Build *BuildSpec `json:"build,omitempty"`

	// artifact optionally configures the OCI image repository binding.
	// +optional
	Artifact *ArtifactSpec `json:"artifact,omitempty"`

	// delivery optionally configures GitOps deployment environment targets.
	// +optional
	Delivery *DeliverySpec `json:"delivery,omitempty"`
}

// BuildSummary records immutable references to the latest observed build without duplicating logs or specs.
type BuildSummary struct {
	// pipelineRunUID is the Kubernetes UID of the Tekton PipelineRun.
	// +optional
	PipelineRunUID string `json:"pipelineRunUID,omitempty"`

	// pipelineRunName is the name of the Tekton PipelineRun.
	// +optional
	PipelineRunName string `json:"pipelineRunName,omitempty"`

	// commitSHA is the full source Git commit SHA built by the run.
	// +optional
	CommitSHA string `json:"commitSHA,omitempty"`

	// imageDigest is the immutable OCI image digest produced by a trusted build.
	// +optional
	ImageDigest string `json:"imageDigest,omitempty"`
}

// DeliveryTargetStatus summarizes the observed sync and health state of one delivery environment.
type DeliveryTargetStatus struct {
	// environment matches DeliveryTarget.environment.
	// +kubebuilder:validation:MinLength=1
	Environment string `json:"environment"`

	// argoApplication is the associated Argo CD Application name.
	// +optional
	ArgoApplication string `json:"argoApplication,omitempty"`

	// syncStatus mirrors the observed Argo CD sync status (for example, Synced, OutOfSync).
	// +optional
	SyncStatus string `json:"syncStatus,omitempty"`

	// healthStatus mirrors the observed Argo CD health status (for example, Healthy, Progressing, Degraded).
	// +optional
	HealthStatus string `json:"healthStatus,omitempty"`

	// syncedRevision records the deployment Git commit SHA last synced by Argo CD.
	// +optional
	SyncedRevision string `json:"syncedRevision,omitempty"`

	// imageDigest records the observed running or synced OCI image digest for this target.
	// +optional
	ImageDigest string `json:"imageDigest,omitempty"`
}

// ApplicationStatus defines the observed summary state of Application.
type ApplicationStatus struct {
	// observedGeneration reflects the generation most recently observed by the controller.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// conditions represent the current state of the Application resource.
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// repositoryRef records the associated Pipelines-as-Code Repository name in the project namespace.
	// +optional
	RepositoryRef string `json:"repositoryRef,omitempty"`

	// lastBuild summarizes immutable identifiers of the latest observed CI run.
	// +optional
	LastBuild *BuildSummary `json:"lastBuild,omitempty"`

	// targets summarizes observed GitOps sync and health states per environment.
	// +listType=map
	// +listMapKey=environment
	// +optional
	Targets []DeliveryTargetStatus `json:"targets,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,categories=plateau

// Application is the Schema for the applications API
type Application struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec defines the desired state of Application
	// +optional
	Spec ApplicationSpec `json:"spec,omitzero"`

	// status defines the observed state of Application
	// +optional
	Status ApplicationStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// ApplicationList contains a list of Application
type ApplicationList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []Application `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &Application{}, &ApplicationList{})
		return nil
	})
}
