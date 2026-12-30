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
	"encoding/json"
	"fmt"
	"strings"

	"github.com/HoronLee/plateau/infra/k8s"
	"github.com/HoronLee/plateau/internal/ns"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
)

type argoClusterTLSConfig struct {
	Insecure   bool   `json:"insecure,omitempty"`
	ServerName string `json:"serverName,omitempty"`
	CAData     []byte `json:"caData,omitempty"`
	CertData   []byte `json:"certData,omitempty"`
	KeyData    []byte `json:"keyData,omitempty"`
}

type argoClusterConfig struct {
	BearerToken     string               `json:"bearerToken,omitempty"`
	Username        string               `json:"username,omitempty"`
	Password        string               `json:"password,omitempty"`
	TLSClientConfig argoClusterTLSConfig `json:"tlsClientConfig"`
}

// ClusterSecretReconciler projects Plateau Labeled Cluster Secrets enabled for DevOps
// into Argo CD cluster Secrets in the argocd namespace.
type ClusterSecretReconciler struct {
	client.Client
	Scheme            *runtime.Scheme
	PlatformNamespace string
	ArgoCDNamespace   string
}

// Reconcile projects or removes the matching Argo CD cluster Secret for one source Secret.
func (r *ClusterSecretReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	platformNS := platformNamespaceOrDefault(r.PlatformNamespace)
	if req.Namespace != platformNS {
		return ctrl.Result{}, nil
	}

	var src corev1.Secret
	if err := r.Get(ctx, req.NamespacedName, &src); err != nil {
		if apierrors.IsNotFound(err) {
			return ctrl.Result{}, r.cleanupProjectedSecrets(ctx, req.Name, "", "")
		}
		return ctrl.Result{}, err
	}

	if !src.DeletionTimestamp.IsZero() ||
		src.Labels[k8s.LabelSecretType] != k8s.SecretTypeCluster ||
		src.Labels[k8s.LabelInCluster] == "true" ||
		src.Labels[k8s.LabelCapabilityPrefix+ns.DevOps.Product] != "true" {
		return ctrl.Result{}, r.cleanupProjectedSecrets(ctx, src.Name, src.UID, "")
	}

	location := strings.TrimSpace(src.Labels[k8s.LabelLocation])
	if location == "" || len(validation.IsDNS1123Label(location)) > 0 {
		return ctrl.Result{}, r.cleanupProjectedSecrets(ctx, src.Name, src.UID, "")
	}

	rawKubeconfig := src.Data[k8s.SecretDataKubeconfig]
	if len(rawKubeconfig) == 0 {
		rawKubeconfig = src.Data[k8s.SecretDataClusterAPIValue]
	}
	if len(rawKubeconfig) == 0 {
		return ctrl.Result{}, r.cleanupProjectedSecrets(ctx, src.Name, src.UID, "")
	}

	rc, err := k8s.RESTConfigFromKubeconfig(rawKubeconfig)
	if err != nil {
		log.FromContext(ctx).Error(err, "skipping remote cluster Secret with invalid kubeconfig", "secret", src.Name, "location", location)
		return ctrl.Result{}, r.cleanupProjectedSecrets(ctx, src.Name, src.UID, "")
	}
	if err := validatePortableRESTConfig(rc); err != nil {
		log.FromContext(ctx).Error(err, "skipping remote cluster Secret with non-portable auth", "secret", src.Name, "location", location)
		return ctrl.Result{}, r.cleanupProjectedSecrets(ctx, src.Name, src.UID, "")
	}

	cfgBytes, err := json.Marshal(argoClusterConfig{
		BearerToken: rc.BearerToken,
		Username:    rc.Username,
		Password:    rc.Password,
		TLSClientConfig: argoClusterTLSConfig{
			Insecure:   rc.Insecure,
			ServerName: rc.ServerName,
			CAData:     rc.CAData,
			CertData:   rc.CertData,
			KeyData:    rc.KeyData,
		},
	})
	if err != nil {
		return ctrl.Result{}, err
	}

	targetName := ArgoClusterSecretName(location)
	desired := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      targetName,
			Namespace: argoNamespaceOrDefault(r.ArgoCDNamespace),
		},
	}
	_, err = controllerutil.CreateOrUpdate(ctx, r.Client, desired, func() error {
		if desired.ResourceVersion == "" {
			desired.Labels = map[string]string{
				ArgoCDSecretTypeLabel: "cluster",
				k8s.LabelManagedBy:    k8s.ManagedByPlateau,
				k8s.LabelLocation:     location,
				LabelSourceSecret:     src.Name,
			}
			desired.Annotations = map[string]string{
				k8s.AnnotationOwnerUID:         string(src.UID),
				"plateau.dev/source-namespace": src.Namespace,
			}
		} else if err := r.verifyClusterSecret(desired, src.Name, src.UID, location); err != nil {
			return err
		}
		desired.Type = corev1.SecretTypeOpaque
		desired.Data = map[string][]byte{
			"name":   []byte(location),
			"server": []byte(normalizeClusterServer(rc.Host)),
			"config": cfgBytes,
		}
		return nil
	})
	if err != nil {
		return ctrl.Result{}, err
	}

	return ctrl.Result{}, r.cleanupProjectedSecrets(ctx, src.Name, src.UID, targetName)
}

func (r *ClusterSecretReconciler) verifyClusterSecret(secret *corev1.Secret, source string, uid types.UID, location string) error {
	if location == "" || secret.Name != ArgoClusterSecretName(location) ||
		secret.Annotations["plateau.dev/source-namespace"] != platformNamespaceOrDefault(r.PlatformNamespace) ||
		secret.Type != corev1.SecretTypeOpaque {
		return fmt.Errorf("%w: invalid cluster projection %s/%s", k8s.ErrNamespaceConflict, secret.Namespace, secret.Name)
	}
	return verifyOwner(secret, uid, map[string]string{ArgoCDSecretTypeLabel: "cluster", LabelSourceSecret: source, k8s.LabelLocation: location})
}

func (r *ClusterSecretReconciler) cleanupProjectedSecrets(ctx context.Context, sourceSecret string, owner types.UID, keepName string) error {
	var list corev1.SecretList
	if err := r.List(ctx, &list,
		client.InNamespace(argoNamespaceOrDefault(r.ArgoCDNamespace)),
		client.MatchingLabels{
			k8s.LabelManagedBy: k8s.ManagedByPlateau,
			LabelSourceSecret:  sourceSecret,
		},
	); err != nil {
		return err
	}
	for i := range list.Items {
		projected := &list.Items[i]
		if projected.Name == keepName {
			continue
		}
		uid := owner
		if uid == "" {
			uid = types.UID(projected.Annotations[k8s.AnnotationOwnerUID])
		}
		if err := r.verifyClusterSecret(projected, sourceSecret, uid, projected.Labels[k8s.LabelLocation]); err != nil {
			return err
		}
		if err := deleteOwned(ctx, r.Client, projected); err != nil {
			return err
		}
	}
	return nil
}

// SetupWithManager watches cluster Secrets inside the platform namespace.
func (r *ClusterSecretReconciler) SetupWithManager(mgr ctrl.Manager) error {
	isClusterSecret := predicate.NewPredicateFuncs(func(obj client.Object) bool {
		return obj.GetNamespace() == platformNamespaceOrDefault(r.PlatformNamespace) &&
			obj.GetLabels()[k8s.LabelSecretType] == k8s.SecretTypeCluster
	})
	return ctrl.NewControllerManagedBy(mgr).
		For(&corev1.Secret{}, builder.WithPredicates(predicate.Funcs{
			CreateFunc:  func(e event.CreateEvent) bool { return isClusterSecret.Create(e) },
			DeleteFunc:  func(e event.DeleteEvent) bool { return isClusterSecret.Delete(e) },
			GenericFunc: func(e event.GenericEvent) bool { return isClusterSecret.Generic(e) },
			UpdateFunc: func(e event.UpdateEvent) bool {
				return (e.ObjectOld != nil && isClusterSecret.Generic(event.GenericEvent{Object: e.ObjectOld})) ||
					(e.ObjectNew != nil && isClusterSecret.Generic(event.GenericEvent{Object: e.ObjectNew}))
			},
		})).
		Named("devops-cluster-secret").
		Complete(r)
}
