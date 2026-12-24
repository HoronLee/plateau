package data_test

import (
	"context"
	"testing"

	devopsv1 "github.com/HoronLee/plateau/api/gen/go/plateau/devops/v1"
	k8spb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/k8s/v1"
	"github.com/HoronLee/plateau/app/devops/service/internal/biz"
	conf "github.com/HoronLee/plateau/app/devops/service/internal/conf/gen"
	"github.com/HoronLee/plateau/app/devops/service/internal/data"
	devopsv1alpha1 "github.com/HoronLee/plateau/controller/api/devops/v1alpha1"
	"github.com/HoronLee/plateau/infra/k8s"
	corecrud "github.com/Servora-Kit/servora/crud"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

type repoHookCounter struct {
	biz.GitProvider
	calls    int
	onEnsure func()
}

func (g *repoHookCounter) EnsureWebhook(context.Context, biz.GitEndpoint, string, string) error {
	g.calls++
	if g.onEnsure != nil {
		g.onEnsure()
	}
	return nil
}

func newRepoConnFixture(t *testing.T, hooks interceptor.Funcs) (*biz.RepoConnUsecase, ctrlclient.Client, *repoHookCounter) {
	t.Helper()
	pool, cleanup, err := k8s.NewPool(t.Context(), &k8spb.Cluster{
		Namespace: proto.String("plateau"), LocalFallback: proto.Bool(true),
	}, nil, k8s.WithManagementClient(k8sfake.NewClientset()))
	require.NoError(t, err)
	t.Cleanup(cleanup)
	scheme, err := data.NewScheme()
	require.NoError(t, err)
	cl := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&devopsv1alpha1.RepoConn{}).WithInterceptorFuncs(hooks).Build()
	cfg := &conf.Devops{}
	d, err := data.NewData(pool, cl, cfg, nil)
	require.NoError(t, err)
	repo, err := data.NewRepoConnRepo(d)
	require.NoError(t, err)
	git := &repoHookCounter{}
	uc, err := biz.NewRepoConnUsecase(repo, git, cfg)
	require.NoError(t, err)
	return uc, cl, git
}

func TestRepoConnConflictPreservesSecretsAndRemoteWebhook(t *testing.T) {
	const projectID = "01a2643d-51fe-7d22-b818-23bddb9903a8"
	ns, err := k8s.WorkloadNamespaceName(projectID)
	require.NoError(t, err)
	uc, cl, git := newRepoConnFixture(t, interceptor.Funcs{})
	plan := corecrud.MustBuildResourcePlan[*devopsv1.RepoConn](devopsv1.RepoConnCRUDDescriptor())
	create := func(id, repoURL, token string, auto bool) (*devopsv1.RepoConn, error) {
		t.Helper()
		prepared, err := plan.PrepareCreate(&devopsv1.RepoConn{
			RepoUrl: proto.String(repoURL), Credentials: &devopsv1.RepoCredentials{Token: proto.String(token)},
		})
		require.NoError(t, err)
		return uc.CreateRepoConn(t.Context(), devopsv1.NewRepoConnName(projectID, id), prepared, auto)
	}
	_, err = create("one", "org/one", "first-token", true)
	require.NoError(t, err)
	two, err := create("two", "org/two", "second-token", true)
	require.NoError(t, err)
	require.Equal(t, 2, git.calls)

	orphan := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "devops-repo-taken"}, Data: map[string][]byte{"token": []byte("unrelated")}}
	require.NoError(t, cl.Create(t.Context(), orphan))
	var before corev1.SecretList
	require.NoError(t, cl.List(t.Context(), &before, ctrlclient.InNamespace(ns)))
	for _, auto := range []bool{false, true} {
		_, err = create("one", "org/other", "replacement", auto)
		require.ErrorIs(t, err, biz.ErrAlreadyExists)
		_, err = create("other", "ORG/one.git", "replacement", auto)
		require.ErrorIs(t, err, biz.ErrAlreadyExists)
		_, err = create("taken", "org/available", "replacement", auto)
		require.ErrorIs(t, err, biz.ErrAlreadyExists)

		patch, err := plan.PrepareUpdate(&devopsv1.RepoConn{
			Name: two.GetName(), Etag: two.GetEtag(), RepoUrl: proto.String("org/one.git"),
			Credentials: &devopsv1.RepoCredentials{Token: proto.String("replacement")},
		}, &fieldmaskpb.FieldMask{Paths: []string{"repo_url", "credentials.token"}})
		require.NoError(t, err)
		_, err = uc.UpdateRepoConn(t.Context(), devopsv1.NewRepoConnName(projectID, "two"), patch, auto)
		require.ErrorIs(t, err, biz.ErrAlreadyExists)
	}
	require.Equal(t, 2, git.calls)
	var after corev1.SecretList
	require.NoError(t, cl.List(t.Context(), &after, ctrlclient.InNamespace(ns)))
	require.ElementsMatch(t, before.Items, after.Items)
}

func TestRepoConnCreateRollbackOnlyDeletesItsOwnSecretVersion(t *testing.T) {
	name := devopsv1.NewRepoConnName("01a2643d-51fe-7d22-b818-23bddb9903a8", "source")
	ns, err := k8s.WorkloadNamespaceName(name.Project)
	require.NoError(t, err)
	key := ctrlclient.ObjectKey{Namespace: ns, Name: "devops-repo-source"}
	plan := corecrud.MustBuildResourcePlan[*devopsv1.RepoConn](devopsv1.RepoConnCRUDDescriptor())
	prepared, err := plan.PrepareCreate(&devopsv1.RepoConn{
		RepoUrl: proto.String("org/source"), Credentials: &devopsv1.RepoCredentials{Token: proto.String("first")},
	})
	require.NoError(t, err)
	for _, modified := range []bool{false, true} {
		uc, cl, _ := newRepoConnFixture(t, interceptor.Funcs{
			Create: func(ctx context.Context, client ctrlclient.WithWatch, obj ctrlclient.Object, opts ...ctrlclient.CreateOption) error {
				if _, ok := obj.(*devopsv1alpha1.RepoConn); !ok {
					return client.Create(ctx, obj, opts...)
				}
				if modified {
					var sec corev1.Secret
					require.NoError(t, client.Get(ctx, key, &sec))
					sec.Data["token"] = []byte("other-writer")
					require.NoError(t, client.Update(ctx, &sec))
				}
				return apierrors.NewAlreadyExists(devopsv1alpha1.GroupVersion.WithResource("repoconns").GroupResource(), name.RepoConn)
			},
		})
		_, err := uc.CreateRepoConn(t.Context(), name, prepared, false)
		require.ErrorIs(t, err, biz.ErrAlreadyExists)
		var sec corev1.Secret
		err = cl.Get(t.Context(), key, &sec)
		if modified {
			require.NoError(t, err)
			require.Equal(t, "other-writer", string(sec.Data["token"]))
		} else {
			require.True(t, apierrors.IsNotFound(err))
		}
	}
}

func TestSetupRepoWebhookRejectsStaleConnectionVersion(t *testing.T) {
	name := devopsv1.NewRepoConnName("01a2643d-51fe-7d22-b818-23bddb9903a8", "source")
	ns, err := k8s.WorkloadNamespaceName(name.Project)
	require.NoError(t, err)
	uc, cl, git := newRepoConnFixture(t, interceptor.Funcs{})
	plan := corecrud.MustBuildResourcePlan[*devopsv1.RepoConn](devopsv1.RepoConnCRUDDescriptor())
	prepared, err := plan.PrepareCreate(&devopsv1.RepoConn{
		RepoUrl: proto.String("org/source"), Credentials: &devopsv1.RepoCredentials{Token: proto.String("token")},
	})
	require.NoError(t, err)
	_, err = uc.CreateRepoConn(t.Context(), name, prepared, false)
	require.NoError(t, err)

	git.onEnsure = func() {
		var cr devopsv1alpha1.RepoConn
		require.NoError(t, cl.Get(t.Context(), ctrlclient.ObjectKey{Namespace: ns, Name: name.RepoConn}, &cr))
		cr.Status.HasToken = true
		require.NoError(t, cl.Status().Update(t.Context(), &cr))
	}
	_, err = uc.SetupRepoWebhook(t.Context(), name)
	require.ErrorIs(t, err, biz.ErrEtagMismatch)
	current, err := uc.GetRepoConn(t.Context(), name)
	require.NoError(t, err)
	require.False(t, current.GetHasWebhookSecret())

	git.onEnsure = nil
	updated, err := uc.SetupRepoWebhook(t.Context(), name)
	require.NoError(t, err)
	require.True(t, updated.GetHasWebhookSecret())
	require.True(t, updated.GetHasToken())
}
