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
	"k8s.io/apimachinery/pkg/types"
)

const (
	// EnvFinalizer protects active environments and coordinates target Namespace cleanup.
	EnvFinalizer = "devops.plateau.dev/env"

	// MaxEnvIDLength bounds Env resource names so pdod-<16>-<env> stays at most 62 characters.
	MaxEnvIDLength = 40
)

// +kubebuilder:rbac:groups=devops.plateau.dev,resources=envs,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=devops.plateau.dev,resources=envs/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=devops.plateau.dev,resources=envs/finalizers,verbs=update

// EnvSpec defines the desired state of a project deployment Env.
type EnvSpec struct {
	// displayName is an optional human-readable name for the Env.
	// +kubebuilder:validation:MaxLength=64
	// +optional
	DisplayName string `json:"displayName,omitempty"`

	// location identifies the target cluster location registered in Plateau and is immutable after creation.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="spec.location is immutable"
	Location string `json:"location"`
}

// EnvStatus defines the observed state of Env.
type EnvStatus struct {
	// observedGeneration reflects the generation most recently observed by the controller.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// conditions represent the current state of the Env resource.
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// targetClusterUID records the bound physical cluster identity (kube-system UID).
	// +optional
	TargetClusterUID types.UID `json:"targetClusterUID,omitempty"`

	// targetNamespace is the verified workload Namespace on the target cluster.
	// +optional
	TargetNamespace string `json:"targetNamespace,omitempty"`

	// referencedBy lists same-namespace Applications referencing this Env.
	// +listType=set
	// +optional
	ReferencedBy []string `json:"referencedBy,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,categories=plateau

// Env is the Schema for the envs API.
type Env struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata.
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec defines the desired state of Env.
	// +optional
	Spec EnvSpec `json:"spec,omitzero"`

	// status defines the observed state of Env.
	// +optional
	Status EnvStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// EnvList contains a list of Env.
type EnvList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []Env `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &Env{}, &EnvList{})
		return nil
	})
}
