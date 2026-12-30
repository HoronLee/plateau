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
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

const (
	// ApplicationFinalizer ensures derived Argo CD Applications are cleaned up on deletion.
	ApplicationFinalizer = "devops.plateau.dev/application"

	// AnnotationDeletePolicy controls whether Application deletion cascades to deployed workloads.
	AnnotationDeletePolicy = "devops.plateau.dev/delete-policy"
	DeletePolicyCascade    = "cascade"
)

// +kubebuilder:rbac:groups=devops.plateau.dev,resources=applications,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=devops.plateau.dev,resources=applications/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=devops.plateau.dev,resources=applications/finalizers,verbs=update

// SourceSpec binds an Application to a same-namespace RepoConn and optional working directory.
type SourceSpec struct {
	// connRef names a RepoConn in the same namespace.
	// +kubebuilder:validation:MinLength=1
	ConnRef string `json:"connRef"`

	// contextDir is the optional relative directory inside the repository for monorepo isolation.
	// +optional
	ContextDir string `json:"contextDir,omitempty"`
}

// ArtifactSpec binds an Application to its OCI image repository path.
type ArtifactSpec struct {
	// repo is the OCI image repository path (for example, registry.plateau.localhost/<project_id>/sample-app).
	// +kubebuilder:validation:MinLength=1
	Repo string `json:"repo"`
}

// DeliveryTarget declares one GitOps deployment target referencing a same-namespace Env.
type DeliveryTarget struct {
	// env references a same-namespace Env resource by metadata.name.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=40
	Env string `json:"env"`

	// connRef names the same-namespace RepoConn holding deployment manifests.
	// +kubebuilder:validation:MinLength=1
	ConnRef string `json:"connRef"`

	// targetRevision is the optional branch, tag, or commit in the deployment repository.
	// +optional
	TargetRevision string `json:"targetRevision,omitempty"`

	// path is the directory or manifest path inside the deployment repository.
	// +kubebuilder:validation:MinLength=1
	Path string `json:"path"`

	// autoSync controls whether the derived Argo CD Application automatically syncs Git changes (defaults to true).
	// +kubebuilder:default=true
	// +optional
	AutoSync *bool `json:"autoSync,omitempty"`
}

// DeliverySpec groups GitOps deployment targets for the Application.
type DeliverySpec struct {
	// targets lists the deployment environments associated with this Application.
	// +listType=map
	// +listMapKey=env
	// +optional
	Targets []DeliveryTarget `json:"targets,omitempty"`
}

// ApplicationSpec defines the desired cross-component associations of a Plateau Application.
// CI-only applications omit delivery; CD-only applications omit source.
type ApplicationSpec struct {
	// displayName is an optional human-readable name for the Application.
	// +optional
	DisplayName string `json:"displayName,omitempty"`

	// source optionally configures source repository binding for CI.
	// +optional
	Source *SourceSpec `json:"source,omitempty"`

	// artifact optionally configures the OCI image repository binding.
	// +optional
	Artifact *ArtifactSpec `json:"artifact,omitempty"`

	// delivery optionally configures GitOps deployment environment targets.
	// +optional
	Delivery *DeliverySpec `json:"delivery,omitempty"`
}

// DeliveryTargetStatus records the controller-derived Argo CD Application association for one Env.
type DeliveryTargetStatus struct {
	// env matches DeliveryTarget.env.
	// +kubebuilder:validation:MinLength=1
	Env string `json:"env"`

	// location is the target cluster location resolved from the referenced Env.
	// +optional
	Location string `json:"location,omitempty"`

	// targetNamespace is the workload Namespace resolved from the referenced Env.
	// +optional
	TargetNamespace string `json:"targetNamespace,omitempty"`

	// argoApplication is the derived Argo CD Application name in the argocd namespace.
	// +optional
	ArgoApplication string `json:"argoApplication,omitempty"`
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

	// targets summarizes derived Argo CD Application bindings per environment.
	// +listType=map
	// +listMapKey=env
	// +optional
	Targets []DeliveryTargetStatus `json:"targets,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,categories=plateau

// Application is the Schema for the applications API.
type Application struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata.
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec defines the desired state of Application.
	// +optional
	Spec ApplicationSpec `json:"spec,omitzero"`

	// status defines the observed state of Application.
	// +optional
	Status ApplicationStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// ApplicationList contains a list of Application.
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
