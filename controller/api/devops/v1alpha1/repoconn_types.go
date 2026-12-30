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

const (
	// RepoConnFinalizer coordinates PaC, Argo CD, and managed Git Secret cleanup on deletion.
	RepoConnFinalizer = "devops.plateau.dev/repo-conn"

	// LabelConnName tags managed Secrets and PaC Repositories owned by one RepoConn.
	LabelConnName = "plateau.dev/conn-name"

	// AnnotationRepoURL, AnnotationProvider, and AnnotationProviderURL bind a managed Git Secret to its endpoint.
	AnnotationRepoURL     = "devops.plateau.dev/repo-url"
	AnnotationProvider    = "devops.plateau.dev/provider"
	AnnotationProviderURL = "devops.plateau.dev/provider-url"

	// SecretKeyUsername, SecretKeyToken, and SecretKeyWebhookSecret name the fields inside a RepoConn Secret.
	SecretKeyUsername      = "username"
	SecretKeyToken         = "token"
	SecretKeyWebhookSecret = "webhookSecret"
)

// +kubebuilder:rbac:groups=devops.plateau.dev,resources=repoconns,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=devops.plateau.dev,resources=repoconns/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=devops.plateau.dev,resources=repoconns/finalizers,verbs=update

// RepoConnSpec defines a project-scoped Git repository binding shared by applications.
type RepoConnSpec struct {
	// displayName is an optional human-readable label for this repository connection.
	// +optional
	DisplayName string `json:"displayName,omitempty"`

	// repoURL is the normalized HTTP/HTTPS Git repository URL without trailing slash or .git suffix.
	// +kubebuilder:validation:MinLength=1
	RepoURL string `json:"repoURL"`

	// provider optionally identifies the Git provider (forgejo, github, gitlab, gitea, generic).
	// +optional
	Provider string `json:"provider,omitempty"`

	// providerURL optionally specifies the self-hosted Git provider base URL for PaC API calls.
	// +optional
	ProviderURL string `json:"providerURL,omitempty"`

	// secretRef optionally references a same-namespace Secret holding username, token, and webhookSecret keys.
	// +optional
	SecretRef *corev1.LocalObjectReference `json:"secretRef,omitempty"`
}

// RepoConnStatus defines the observed reconciliation state of RepoConn.
type RepoConnStatus struct {
	// observedGeneration reflects the generation most recently observed by the controller.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// conditions represent the current state of the RepoConn resource.
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// hasToken reports whether the referenced Secret currently contains a non-empty token.
	// +optional
	HasToken bool `json:"hasToken,omitempty"`

	// hasWebhookSecret reports whether the referenced Secret currently contains a non-empty webhookSecret.
	// +optional
	HasWebhookSecret bool `json:"hasWebhookSecret,omitempty"`

	// pacRepoName records the derived Pipelines-as-Code Repository name when reconciled.
	// +optional
	PaCRepoName string `json:"pacRepoName,omitempty"`

	// referencedBy lists same-namespace Applications currently referencing this connection.
	// +listType=set
	// +optional
	ReferencedBy []string `json:"referencedBy,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,categories=plateau

// RepoConn is the Schema for the repoconns API.
type RepoConn struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata.
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec defines the desired state of RepoConn.
	// +optional
	Spec RepoConnSpec `json:"spec,omitzero"`

	// status defines the observed state of RepoConn.
	// +optional
	Status RepoConnStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// RepoConnList contains a list of RepoConn.
type RepoConnList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []RepoConn `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &RepoConn{}, &RepoConnList{})
		return nil
	})
}
