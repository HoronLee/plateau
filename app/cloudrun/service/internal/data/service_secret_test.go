package data_test

import (
	"slices"
	"strings"
	"testing"

	cloudrunv1 "github.com/HoronLee/plateau/api/gen/go/plateau/cloudrun/v1"
	"github.com/HoronLee/plateau/app/cloudrun/service/internal/biz"
	namespace "github.com/HoronLee/plateau/internal/ns"
	corecrud "github.com/Servora-Kit/servora/crud"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	coreclient "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/rest"
	"k8s.io/utils/ptr"
	"knative.dev/pkg/kmeta"
	servingv1 "knative.dev/serving/pkg/apis/serving/v1"
	servingclient "knative.dev/serving/pkg/client/clientset/versioned/typed/serving/v1"
)

func requireEnvSnapshotRef(t *testing.T, spec servingv1.RevisionSpec, key string) string {
	t.Helper()
	variables := spec.Containers[0].Env
	index := slices.IndexFunc(variables, func(variable corev1.EnvVar) bool { return variable.Name == key })
	require.GreaterOrEqual(t, index, 0, "missing environment variable %s", key)
	require.Empty(t, variables[index].Value)
	source := variables[index].ValueFrom
	require.NotNil(t, source)
	require.NotNil(t, source.SecretKeyRef)
	require.Equal(t, key, source.SecretKeyRef.Key)
	require.NotEmpty(t, source.SecretKeyRef.Name)
	return source.SecretKeyRef.Name
}

func requireSnapshotOwners(t *testing.T, snapshot *corev1.Secret, owners ...kmeta.OwnerRefable) {
	t.Helper()
	require.NotNil(t, snapshot)
	require.NotEmpty(t, snapshot.UID)
	require.True(t, ptr.Deref(snapshot.Immutable, false))
	want := make([]metav1.OwnerReference, len(owners))
	for index, owner := range owners {
		kind, meta := owner.GetGroupVersionKind(), owner.GetObjectMeta()
		want[index] = metav1.OwnerReference{
			APIVersion: kind.GroupVersion().String(), Kind: kind.Kind, Name: meta.GetName(), UID: meta.GetUID(),
		}
	}
	require.ElementsMatch(t, want, snapshot.OwnerReferences)
}

func TestDataCredentialSnapshotCreateFailures(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	usecase, _, cluster, _ := setupDataTestEnv(t)
	name := cloudrunv1.NewServiceName("proj-snapshots", "local", "worker")
	ns, err := namespace.CloudRun.Name(name.Project)
	require.NoError(t, err)
	plan := corecrud.MustBuildResourcePlan[*cloudrunv1.Service](cloudrunv1.ServiceCRUDDescriptor())
	input := &cloudrunv1.Service{
		RegistryAuth: &cloudrunv1.RegistryAuth{Username: proto.String("bot"), Password: proto.String("registry-canary")},
		Template: &cloudrunv1.RevisionTemplate{Container: &cloudrunv1.Container{
			Image: proto.String("ghcr.io/acme/worker:v1"),
			Env:   []*cloudrunv1.EnvVar{{Name: "TOKEN", ValueSource: &cloudrunv1.EnvVar_SecretValue{SecretValue: "env-canary"}}},
		}},
	}
	prepared, err := plan.PrepareCreate(input)
	require.NoError(t, err)
	cluster.rejectRegistry.Store(true)
	_, err = usecase.CreateService(ctx, name, prepared)
	require.ErrorIs(t, err, biz.ErrInvalidSpec)
	require.False(t, strings.Contains(err.Error(), input.RegistryAuth.GetPassword()), "registry credential leaked in failure")
	cluster.mu.Lock()
	remaining := len(cluster.secrets[ns])
	cluster.mu.Unlock()
	require.Zero(t, remaining)

	cluster.loseSecretReply.Store(true)
	cluster.loseServiceReply.Store(true)
	created, err := usecase.CreateService(ctx, name, prepared)
	require.NoError(t, err)
	require.True(t, created.GetHasRegistryAuth())
	cluster.mu.Lock()
	defer cluster.mu.Unlock()
	svc := cluster.services[ns][name.Service]
	require.NotNil(t, svc)
	require.Len(t, cluster.secrets[ns], 2)
	requireSnapshotOwners(t, cluster.secrets[ns][requireEnvSnapshotRef(t, svc.Spec.Template.Spec, "TOKEN")], svc)
	requireSnapshotOwners(t, cluster.secrets[ns][svc.Spec.Template.Spec.ImagePullSecrets[0].Name], svc)
}

func TestDataCredentialSnapshotRotationAndCollection(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	usecase, _, cluster, _ := setupDataTestEnv(t)
	name := cloudrunv1.NewServiceName("proj-snapshots", "local", "worker")
	ns, err := namespace.CloudRun.Name(name.Project)
	require.NoError(t, err)
	config := &rest.Config{Host: cluster.srv.URL, QPS: -1}
	revisions := servingclient.NewForConfigOrDie(config).Revisions(ns)
	secrets := coreclient.NewForConfigOrDie(config).Secrets(ns)
	plan := corecrud.MustBuildResourcePlan[*cloudrunv1.Service](cloudrunv1.ServiceCRUDDescriptor())
	fields := cloudrunv1.ServiceUpdateFields

	withEnv := func(variables ...*cloudrunv1.EnvVar) *cloudrunv1.Service {
		return &cloudrunv1.Service{Template: &cloudrunv1.RevisionTemplate{Container: &cloudrunv1.Container{Env: variables}}}
	}
	retainToken := &cloudrunv1.EnvVar{Name: "TOKEN", ValueSource: &cloudrunv1.EnvVar_RetainSecret{RetainSecret: true}}
	retainKey := &cloudrunv1.EnvVar{Name: "KEY", ValueSource: &cloudrunv1.EnvVar_RetainSecret{RetainSecret: true}}
	mode := &cloudrunv1.EnvVar{Name: "MODE", ValueSource: &cloudrunv1.EnvVar_Value{Value: "verbose"}}
	input := withEnv(
		&cloudrunv1.EnvVar{Name: "TOKEN", ValueSource: &cloudrunv1.EnvVar_SecretValue{SecretValue: "token-a"}},
		&cloudrunv1.EnvVar{Name: "KEY", ValueSource: &cloudrunv1.EnvVar_SecretValue{SecretValue: "key-a"}},
	)
	input.Template.Container.Image = proto.String("ghcr.io/acme/worker:v1")
	input.RegistryAuth = &cloudrunv1.RegistryAuth{Server: proto.String("ghcr.io"), Username: proto.String("bot"), Password: proto.String("pull-a")}
	prepared, err := plan.PrepareCreate(input)
	require.NoError(t, err)
	service, err := usecase.CreateService(ctx, name, prepared)
	require.NoError(t, err)
	initial := service.GetLatestCreatedRevision()

	getSecret := func(ref string) *corev1.Secret {
		t.Helper()
		secret, getErr := secrets.Get(ctx, ref, metav1.GetOptions{})
		require.NoError(t, getErr)
		require.Equal(t, service.GetUid(), secret.Annotations["plateau.dev/service-uid"])
		return secret
	}
	update := func(patch *cloudrunv1.Service, paths ...cloudrunv1.ServiceFieldPath) *servingv1.Revision {
		t.Helper()
		patch.Name, patch.Etag = name.MustFormat(), service.GetEtag()
		mask := &fieldmaskpb.FieldMask{}
		for _, path := range paths {
			mask.Paths = append(mask.Paths, path.String())
		}
		change, prepareErr := plan.PrepareUpdate(patch, mask)
		require.NoError(t, prepareErr)
		updated, updateErr := usecase.UpdateService(ctx, name, change)
		require.NoError(t, updateErr)
		service = updated
		require.Nil(t, service.GetRegistryAuth())
		for _, variable := range service.GetTemplate().GetContainer().GetEnv() {
			require.Empty(t, variable.GetSecretValue())
			if variable.GetName() != "MODE" {
				require.True(t, variable.GetHasSecret())
				require.Empty(t, variable.GetValue())
			}
		}
		latest, parseErr := cloudrunv1.ParseRevisionName(service.GetLatestCreatedRevision())
		require.NoError(t, parseErr)
		revision, getErr := revisions.Get(ctx, latest.Revision, metav1.GetOptions{})
		require.NoError(t, getErr)
		return revision
	}

	first := update(proto.CloneOf(input), fields.TemplateContainerEnv, fields.RegistryAuth)
	require.Equal(t, initial, service.GetLatestCreatedRevision())
	envA := requireEnvSnapshotRef(t, first.Spec, "TOKEN")
	pullA := first.Spec.ImagePullSecrets[0].Name
	second := update(withEnv(retainToken, retainKey, mode), fields.TemplateContainerEnv)
	require.NotEqual(t, first.UID, second.UID)
	require.Equal(t, envA, requireEnvSnapshotRef(t, second.Spec, "TOKEN"))
	require.Equal(t, pullA, second.Spec.ImagePullSecrets[0].Name)

	cluster.conflictOnBind.Store(true)
	rotated := update(withEnv(
		&cloudrunv1.EnvVar{Name: "TOKEN", ValueSource: &cloudrunv1.EnvVar_SecretValue{SecretValue: "token-b"}}, retainKey, mode,
	), fields.TemplateContainerEnv)
	envB := requireEnvSnapshotRef(t, rotated.Spec, "TOKEN")
	require.NotEqual(t, second.UID, rotated.UID)
	require.NotEqual(t, envA, envB)
	require.Equal(t, pullA, rotated.Spec.ImagePullSecrets[0].Name)
	retiredA := getSecret(envA)
	requireSnapshotOwners(t, retiredA, first, second)
	require.Equal(t, "true", retiredA.Annotations["test.example/updated"])

	scaled := update(&cloudrunv1.Service{Template: &cloudrunv1.RevisionTemplate{
		Container: &cloudrunv1.Container{Cpu: proto.String("1")},
	}}, fields.TemplateContainerCpu)
	require.NotEqual(t, rotated.UID, scaled.UID)
	require.Equal(t, envB, requireEnvSnapshotRef(t, scaled.Spec, "TOKEN"))
	require.Equal(t, pullA, scaled.Spec.ImagePullSecrets[0].Name)

	newAuth := proto.CloneOf(input.RegistryAuth)
	newAuth.Password = proto.String("pull-b")
	private := update(&cloudrunv1.Service{RegistryAuth: newAuth}, fields.RegistryAuth)
	pullB := private.Spec.ImagePullSecrets[0].Name
	require.NotEqual(t, scaled.UID, private.UID)
	require.NotEqual(t, pullA, pullB)
	require.True(t, service.GetHasRegistryAuth())
	require.Equal(t, envB, requireEnvSnapshotRef(t, private.Spec, "TOKEN"))
	public := update(&cloudrunv1.Service{}, fields.RegistryAuth)
	require.False(t, service.GetHasRegistryAuth())
	require.Empty(t, public.Spec.ImagePullSecrets)
	require.Equal(t, envB, requireEnvSnapshotRef(t, public.Spec, "TOKEN"))
	registryA, registryB := getSecret(pullA), getSecret(pullB)
	requireSnapshotOwners(t, registryA, first, second, rotated, scaled)
	requireSnapshotOwners(t, registryB, private)
	require.Contains(t, string(registryA.Data[corev1.DockerConfigJsonKey]), "pull-a")
	require.Contains(t, string(registryB.Data[corev1.DockerConfigJsonKey]), "pull-b")

	partial := update(withEnv(retainToken, mode), fields.TemplateContainerEnv)
	envC := requireEnvSnapshotRef(t, partial.Spec, "TOKEN")
	require.NotEqual(t, envB, envC)
	require.Equal(t, map[string][]byte{"TOKEN": []byte("token-b")}, getSecret(envC).Data)
	cleared := update(withEnv(mode), fields.TemplateContainerEnv)
	require.Equal(t, []corev1.EnvVar{{Name: "MODE", Value: "verbose"}}, cleared.Spec.Containers[0].Env)
	requireSnapshotOwners(t, getSecret(envC), partial)
	retired := getSecret(envB)
	requireSnapshotOwners(t, retired, rotated, scaled, private, public)
	require.Equal(t, map[string][]byte{"TOKEN": []byte("token-b"), "KEY": []byte("key-a")}, retired.Data)

	cluster.mu.Lock()
	requests, count := len(cluster.secretRequests), len(cluster.revisions[ns])
	cluster.mu.Unlock()
	routed := update(&cloudrunv1.Service{Traffic: []*cloudrunv1.TrafficTarget{
		{Target: &cloudrunv1.TrafficTarget_Revision{Revision: initial}, Percent: proto.Int32(50)},
		{Target: &cloudrunv1.TrafficTarget_LatestRevision{LatestRevision: true}, Percent: proto.Int32(50), Tag: proto.String("preview")},
	}}, fields.Traffic)
	require.Equal(t, cleared.UID, routed.UID)
	require.Len(t, service.GetTrafficStatuses(), 2)
	require.Equal(t, initial, service.GetTrafficStatuses()[0].GetRevision())
	require.Equal(t, "https://preview--"+strings.TrimPrefix(service.GetUri(), "https://"), service.GetTrafficStatuses()[1].GetUri())
	update(&cloudrunv1.Service{}, fields.Traffic)
	cluster.mu.Lock()
	requestsAfter, countAfter := len(cluster.secretRequests), len(cluster.revisions[ns])
	cluster.mu.Unlock()
	require.Equal(t, requests, requestsAfter)
	require.Equal(t, count, countAfter)

	require.NoError(t, revisions.Delete(ctx, first.Name, *metav1.NewPreconditionDeleteOptions(string(first.UID))))
	shared := getSecret(envA)
	requireSnapshotOwners(t, shared, second)
	require.Equal(t, map[string][]byte{"TOKEN": []byte("token-a"), "KEY": []byte("key-a")}, shared.Data)
	require.NoError(t, revisions.Delete(ctx, second.Name, *metav1.NewPreconditionDeleteOptions(string(second.UID))))
	_, err = secrets.Get(ctx, envA, metav1.GetOptions{})
	require.True(t, apierrors.IsNotFound(err))
	requireSnapshotOwners(t, getSecret(pullA), rotated, scaled)
}
