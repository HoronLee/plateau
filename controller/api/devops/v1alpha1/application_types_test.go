package v1alpha1_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"

	devopsv1alpha1 "github.com/HoronLee/plateau/controller/api/devops/v1alpha1"
)

func TestSchemeAndOptionalSections(t *testing.T) {
	scheme := runtime.NewScheme()
	require.NoError(t, devopsv1alpha1.AddToScheme(scheme))
	require.True(t, scheme.Recognizes(devopsv1alpha1.GroupVersion.WithKind("Application")))
	require.True(t, scheme.Recognizes(devopsv1alpha1.GroupVersion.WithKind("ApplicationList")))

	t.Run("CI-only omits delivery and fake status", func(t *testing.T) {
		ciApp := &devopsv1alpha1.Application{
			TypeMeta: metav1.TypeMeta{
				APIVersion: devopsv1alpha1.GroupVersion.String(),
				Kind:       "Application",
			},
			ObjectMeta: metav1.ObjectMeta{
				Name:      "ci-only-demo",
				Namespace: "pcp-r6xx2dbd5vzbwpgt",
			},
			Spec: devopsv1alpha1.ApplicationSpec{
				Source: &devopsv1alpha1.SourceSpec{
					RepoURL:    "https://git.plateau.localhost/demo/sample.git",
					ContextDir: "services/api",
				},
				Artifact: &devopsv1alpha1.ArtifactSpec{
					Repository: "registry.plateau.localhost/demo/sample-api",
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
		require.Contains(t, specMap, "source")
		require.Contains(t, specMap, "artifact")
		require.NotContains(t, specMap, "build")
		require.NotContains(t, specMap, "delivery")
		require.NotContains(t, rawMap, "status")
	})

	t.Run("CD-only omits source and build", func(t *testing.T) {
		cdApp := &devopsv1alpha1.Application{
			TypeMeta: metav1.TypeMeta{
				APIVersion: devopsv1alpha1.GroupVersion.String(),
				Kind:       "Application",
			},
			ObjectMeta: metav1.ObjectMeta{
				Name:      "cd-only-demo",
				Namespace: "pcp-r6xx2dbd5vzbwpgt",
			},
			Spec: devopsv1alpha1.ApplicationSpec{
				Delivery: &devopsv1alpha1.DeliverySpec{
					Targets: []devopsv1alpha1.DeliveryTarget{
						{
							Environment:    "dev",
							Location:       "local",
							Namespace:      "pcp-r6xx2dbd5vzbwpgt",
							RepoURL:        "https://git.plateau.localhost/demo/deploy.git",
							TargetRevision: "main",
							Path:           "apps/sample/overlays/dev",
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
		require.Nil(t, decoded.Spec.Build)
		require.Nil(t, decoded.Spec.Artifact)
		require.NotNil(t, decoded.Spec.Delivery)
		require.Len(t, decoded.Spec.Delivery.Targets, 1)
		require.Empty(t, decoded.Status.Conditions)
	})
}
