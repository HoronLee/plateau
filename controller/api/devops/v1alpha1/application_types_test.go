package v1alpha1_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"

	devopsv1alpha1 "github.com/HoronLee/plateau/controller/api/devops/v1alpha1"
)

func TestSchemeAndOptionalSections(t *testing.T) {
	scheme := runtime.NewScheme()
	require.NoError(t, devopsv1alpha1.AddToScheme(scheme))
	require.True(t, scheme.Recognizes(devopsv1alpha1.GroupVersion.WithKind("Application")))
	require.True(t, scheme.Recognizes(devopsv1alpha1.GroupVersion.WithKind("ApplicationList")))
	require.True(t, scheme.Recognizes(devopsv1alpha1.GroupVersion.WithKind("Env")))
	require.True(t, scheme.Recognizes(devopsv1alpha1.GroupVersion.WithKind("EnvList")))
	require.True(t, scheme.Recognizes(devopsv1alpha1.GroupVersion.WithKind("RepoConn")))
	require.True(t, scheme.Recognizes(devopsv1alpha1.GroupVersion.WithKind("RepoConnList")))

	t.Run("CI-only omits delivery and fake status", func(t *testing.T) {
		ciApp := &devopsv1alpha1.Application{
			TypeMeta: metav1.TypeMeta{
				APIVersion: devopsv1alpha1.GroupVersion.String(),
				Kind:       "Application",
			},
			ObjectMeta: metav1.ObjectMeta{
				Name:      "ci-only-demo",
				Namespace: "pdo-65erd6a6ooggqdrg",
			},
			Spec: devopsv1alpha1.ApplicationSpec{
				Source: &devopsv1alpha1.SourceSpec{
					ConnRef:    "main-repo",
					ContextDir: "services/api",
				},
				Artifact: &devopsv1alpha1.ArtifactSpec{
					Repo: "registry.plateau.localhost/01a2643d-51fe-7d22-b818-23bddb9903a8/sample-api",
				},
			},
		}

		cloned := ciApp.DeepCopy()
		require.Equal(t, ciApp, cloned)
		cloned.Spec.Source.ContextDir = "services/worker"
		require.Equal(t, "services/api", ciApp.Spec.Source.ContextDir)

		raw, err := json.Marshal(ciApp)
		require.NoError(t, err)

		var rawMap map[string]any
		require.NoError(t, json.Unmarshal(raw, &rawMap))
		specMap, ok := rawMap["spec"].(map[string]any)
		require.True(t, ok)
		require.Equal(t, map[string]any{"connRef": "main-repo", "contextDir": "services/api"}, specMap["source"])
		require.Equal(t, map[string]any{"repo": ciApp.Spec.Artifact.Repo}, specMap["artifact"])
		require.NotContains(t, specMap, "delivery")
		require.NotContains(t, rawMap, "status")
	})

	t.Run("CD-only omits source and preserves autoSync pointer", func(t *testing.T) {
		autoSyncFalse := false
		cdApp := &devopsv1alpha1.Application{
			TypeMeta: metav1.TypeMeta{
				APIVersion: devopsv1alpha1.GroupVersion.String(),
				Kind:       "Application",
			},
			ObjectMeta: metav1.ObjectMeta{
				Name:      "cd-only-demo",
				Namespace: "pdo-65erd6a6ooggqdrg",
			},
			Spec: devopsv1alpha1.ApplicationSpec{
				Delivery: &devopsv1alpha1.DeliverySpec{
					Targets: []devopsv1alpha1.DeliveryTarget{
						{
							Env:            "dev",
							ConnRef:        "deploy-repo",
							TargetRevision: "main",
							Path:           "apps/sample/overlays/dev",
							AutoSync:       &autoSyncFalse,
						},
					},
				},
			},
		}

		raw, err := json.Marshal(cdApp)
		require.NoError(t, err)

		var decoded devopsv1alpha1.Application
		require.NoError(t, json.Unmarshal(raw, &decoded))
		require.Nil(t, decoded.Spec.Source)
		require.Nil(t, decoded.Spec.Artifact)
		require.NotNil(t, decoded.Spec.Delivery)
		require.Len(t, decoded.Spec.Delivery.Targets, 1)
		require.Equal(t, "deploy-repo", decoded.Spec.Delivery.Targets[0].ConnRef)
		require.NotNil(t, decoded.Spec.Delivery.Targets[0].AutoSync)
		require.False(t, *decoded.Spec.Delivery.Targets[0].AutoSync)
		require.Empty(t, decoded.Status.Conditions)
	})

	t.Run("RepoConn deepcopy and JSON round-trip", func(t *testing.T) {
		conn := &devopsv1alpha1.RepoConn{
			TypeMeta: metav1.TypeMeta{
				APIVersion: devopsv1alpha1.GroupVersion.String(),
				Kind:       "RepoConn",
			},
			ObjectMeta: metav1.ObjectMeta{
				Name:      "sample-app",
				Namespace: "pdo-65erd6a6ooggqdrg",
			},
			Spec: devopsv1alpha1.RepoConnSpec{
				DisplayName: "Sample App",
				RepoURL:     "https://git.plateau.localhost/demo/sample-app",
				Provider:    "forgejo",
				ProviderURL: "https://git.plateau.localhost",
				SecretRef:   &corev1.LocalObjectReference{Name: "devops-repo-sample-app"},
			},
		}
		cloned := conn.DeepCopy()
		require.Equal(t, conn, cloned)
		cloned.Spec.SecretRef.Name = "changed"
		require.Equal(t, "devops-repo-sample-app", conn.Spec.SecretRef.Name)
	})

	t.Run("Env deepcopy and JSON round-trip", func(t *testing.T) {
		env := &devopsv1alpha1.Env{
			TypeMeta: metav1.TypeMeta{
				APIVersion: devopsv1alpha1.GroupVersion.String(),
				Kind:       "Env",
			},
			ObjectMeta: metav1.ObjectMeta{
				Name:      "prod",
				Namespace: "pdo-65erd6a6ooggqdrg",
			},
			Spec: devopsv1alpha1.EnvSpec{
				DisplayName: "Production",
				Location:    "local",
			},
		}
		cloned := env.DeepCopy()
		require.Equal(t, env, cloned)
		cloned.Spec.DisplayName = "Changed"
		require.Equal(t, "Production", env.Spec.DisplayName)
	})
}
