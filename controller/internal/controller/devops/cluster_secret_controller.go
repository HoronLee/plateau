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
	"strings"

	"github.com/HoronLee/plateau/infra/k8s"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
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
	Insecure   bool   `json:"insecure"`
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

// ClusterSecretReconciler performs 1:1 unidirectional projection of DevOps-enabled remote
// Plateau Cluster Secrets into argocd/Secret/cluster-<location>.
type ClusterSecretReconciler struct {
	client.Client
	Scheme            *runtime.Scheme
	PlatformNamespace string
	ArgoCDNamespace   string
}

// Reconcile projects or removes the matching Argo CD cluster Secret for one source Secret.
func (r *ClusterSecretReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	if req.Namespace != r.platformNamespace() {
		return ctrl.Result{}, nil
	}

	var src corev1.Secret
	if err := r.Get(ctx, req.NamespacedName, &src); err != nil {
		if apierrors.IsNotFound(err) {
			return ctrl.Result{}, r.cleanupProjectedSecrets(ctx, req.Name, "")
		}
		return ctrl.Result{}, err
	}

	if !src.DeletionTimestamp.IsZero() ||
		src.Labels[k8s.LabelSecretType] != k8s.SecretTypeCluster ||
		src.Labels[k8s.LabelInCluster] == "true" ||
		src.Labels[k8s.LabelCapabilityPrefix+ProductDevOps] != "true" {
		return ctrl.Result{}, r.cleanupProjectedSecrets(ctx, src.Name, "")
	}

	location := strings.TrimSpace(src.Labels[k8s.LabelLocation])
	if location == "" || len(validation.IsDNS1123Label(location)) > 0 {
		return ctrl.Result{}, r.cleanupProjectedSecrets(ctx, src.Name, "")
	}

	rawKubeconfig := src.Data[k8s.SecretDataKubeconfig]
	if len(rawKubeconfig) == 0 {
		rawKubeconfig = src.Data[k8s.SecretDataClusterAPIValue]
	}
	if len(rawKubeconfig) == 0 {
		return ctrl.Result{}, r.cleanupProjectedSecrets(ctx, src.Name, "")
	}

	rc, err := k8s.RESTConfigFromKubeconfig(rawKubeconfig)
	if err != nil {
		log.FromContext(ctx).Error(err, "skipping remote cluster Secret with invalid kubeconfig", "secret", src.Name, "location", location)
		return ctrl.Result{}, r.cleanupProjectedSecrets(ctx, src.Name, "")
	}
	if err := validatePortableRESTConfig(rc); err != nil {
		log.FromContext(ctx).Error(err, "skipping remote cluster Secret with non-portable auth", "secret", src.Name, "location", location)
		return ctrl.Result{}, r.cleanupProjectedSecrets(ctx, src.Name, "")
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
			Namespace: r.argoNamespace(),
		},
	}
	_, err = controllerutil.CreateOrUpdate(ctx, r.Client, desired, func() error {
		if desired.Labels == nil {
			desired.Labels = map[string]string{}
		}
		desired.Labels[ArgoCDSecretTypeLabel] = "cluster"
		desired.Labels[LabelManagedBy] = "plateau"
		desired.Labels[LabelLocation] = location
		desired.Labels[LabelSourceSecret] = src.Name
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

	return ctrl.Result{}, r.cleanupProjectedSecrets(ctx, src.Name, targetName)
}

func (r *ClusterSecretReconciler) cleanupProjectedSecrets(ctx context.Context, sourceSecret, keepName string) error {
	var list corev1.SecretList
	if err := r.List(ctx, &list,
		client.InNamespace(r.argoNamespace()),
		client.MatchingLabels{
			LabelManagedBy:    "plateau",
			LabelSourceSecret: sourceSecret,
		},
	); err != nil {
		return err
	}
	for i := range list.Items {
		if list.Items[i].Name == keepName {
			continue
		}
		if err := r.Delete(ctx, &list.Items[i]); err != nil && !apierrors.IsNotFound(err) {
			return err
		}
	}
	return nil
}

func (r *ClusterSecretReconciler) platformNamespace() string {
	if ns := strings.TrimSpace(r.PlatformNamespace); ns != "" {
		return ns
	}
	return DefaultPlatformNamespace
}

func (r *ClusterSecretReconciler) argoNamespace() string {
	if ns := strings.TrimSpace(r.ArgoCDNamespace); ns != "" {
		return ns
	}
	return DefaultArgoCDNamespace
}

// SetupWithManager registers ClusterSecretReconciler watching Plateau cluster Secrets.
func (r *ClusterSecretReconciler) SetupWithManager(mgr ctrl.Manager) error {
	platformNS := r.platformNamespace()
	isClusterSecret := func(obj client.Object) bool {
		return obj != nil &&
			obj.GetNamespace() == platformNS &&
			obj.GetLabels()[k8s.LabelSecretType] == k8s.SecretTypeCluster
	}
	pred := predicate.Funcs{
		CreateFunc:  func(e event.CreateEvent) bool { return isClusterSecret(e.Object) },
		DeleteFunc:  func(e event.DeleteEvent) bool { return isClusterSecret(e.Object) },
		UpdateFunc:  func(e event.UpdateEvent) bool { return isClusterSecret(e.ObjectOld) || isClusterSecret(e.ObjectNew) },
		GenericFunc: func(e event.GenericEvent) bool { return isClusterSecret(e.Object) },
	}
	return ctrl.NewControllerManagedBy(mgr).
		For(&corev1.Secret{}, builder.WithPredicates(pred)).
		Named("devops-cluster-secret").
		Complete(r)
}
