package data_test

import (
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
	"k8s.io/apimachinery/pkg/types"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestRepoConnectionAndApplicationEndToEndWithFakeK8s(t *testing.T) {
	pool, cleanup, err := k8s.NewPool(
		t.Context(),
		&k8spb.Cluster{
			Namespace:     proto.String("plateau"),
			LocalFallback: proto.Bool(true),
		},
		nil,
		k8s.WithManagementClient(k8sfake.NewClientset()),
	)
	require.NoError(t, err)
	t.Cleanup(cleanup)

	scheme, err := data.NewScheme()
	require.NoError(t, err)
	cl := fake.NewClientBuilder().
		WithScheme(scheme).
		WithStatusSubresource(&devopsv1alpha1.RepoConnection{}, &devopsv1alpha1.Application{}).
		Build()

	cfg := &conf.Devops{}
	d, err := data.NewData(pool, cl, cfg, nil)
	require.NoError(t, err)

	rcRepo, err := data.NewRepoConnectionRepo(d)
	require.NoError(t, err)
	rcUC, err := biz.NewRepoConnectionUsecase(rcRepo, cfg)
	require.NoError(t, err)

	appRepo, err := data.NewApplicationRepo(d)
	require.NoError(t, err)
	appUC, err := biz.NewApplicationUsecase(appRepo, cfg)
	require.NoError(t, err)

	rcPlan := corecrud.MustBuildResourcePlan[*devopsv1.RepoConnection](devopsv1.RepoConnectionCRUDDescriptor())
	appPlan := corecrud.MustBuildResourcePlan[*devopsv1.Application](devopsv1.ApplicationCRUDDescriptor())

	const projectID = "01a2643d-51fe-7d22-b818-23bddb9903a8"
	ns, err := k8s.WorkloadNamespaceName(projectID)
	require.NoError(t, err)

	// 1. Create RepoConnection using built-in Forgejo owner/repo shorthand.
	rcName := devopsv1.NewRepoConnectionName(projectID, "sample-repo")
	prepCreateRC, err := rcPlan.PrepareCreate(&devopsv1.RepoConnection{
		DisplayName: proto.String("Sample Repo"),
		RepoUrl:     proto.String("demo/sample-app.git"),
		Credentials: &devopsv1.RepoCredentials{
			Username: proto.String("gitadmin"),
			Token:    proto.String("secret-pat"),
		},
		WebhookSecret: proto.String("wh-123"),
	})
	require.NoError(t, err)
	createdRC, err := rcUC.CreateRepoConnection(t.Context(), rcName, prepCreateRC)
	require.NoError(t, err)
	require.Equal(t, "https://git.plateau.localhost/demo/sample-app", createdRC.GetRepoUrl())
	require.Equal(t, "forgejo", createdRC.GetProvider())
	require.True(t, createdRC.GetHasToken())
	require.True(t, createdRC.GetHasWebhookSecret())
	require.Nil(t, createdRC.GetCredentials())
	require.Empty(t, createdRC.GetWebhookSecret())

	// Reject duplicate repo_url in the same project.
	dupName := devopsv1.NewRepoConnectionName(projectID, "sample-repo-2")
	_, err = rcUC.CreateRepoConnection(t.Context(), dupName, prepCreateRC)
	require.ErrorIs(t, err, biz.ErrAlreadyExists)

	// Reject SSH repo URL.
	sshPrep, err := rcPlan.PrepareCreate(&devopsv1.RepoConnection{
		RepoUrl: proto.String("git@github.com:org/repo.git"),
	})
	require.NoError(t, err)
	_, err = rcUC.CreateRepoConnection(t.Context(), dupName, sshPrep)
	require.ErrorIs(t, err, biz.ErrInvalidSpec)

	// Derive connection ID automatically when repo_connection_id is omitted.
	autoPrep, err := rcPlan.PrepareCreate(&devopsv1.RepoConnection{
		RepoUrl: proto.String("horonlee/Hello_App.git"),
	})
	require.NoError(t, err)
	autoCreated, err := rcUC.CreateRepoConnection(
		t.Context(),
		devopsv1.NewRepoConnectionName(projectID, ""),
		autoPrep,
	)
	require.NoError(t, err)
	require.Equal(
		t,
		devopsv1.NewRepoConnectionName(projectID, "horonlee-hello-app").MustFormat(),
		autoCreated.GetName(),
	)

	// 2. Partial update rotates webhook_secret while preserving token.
	prepUpdRC, err := rcPlan.PrepareUpdate(
		&devopsv1.RepoConnection{
			Name:          createdRC.GetName(),
			WebhookSecret: proto.String(""),
			Etag:          createdRC.GetEtag(),
		},
		&fieldmaskpb.FieldMask{Paths: []string{"webhook_secret"}},
	)
	require.NoError(t, err)
	updatedRC, err := rcUC.UpdateRepoConnection(t.Context(), rcName, prepUpdRC)
	require.NoError(t, err)
	require.True(t, updatedRC.GetHasToken())
	require.False(t, updatedRC.GetHasWebhookSecret())

	var sec corev1.Secret
	require.NoError(t, cl.Get(t.Context(), types.NamespacedName{Namespace: ns, Name: "devops-repo-sample-repo"}, &sec))
	require.Equal(t, "secret-pat", string(sec.Data["token"]))
	require.NotContains(t, sec.Data, "webhookSecret")

	// 3. Create CI+CD Application referencing the connection; verify default artifact repository.
	appName := devopsv1.NewApplicationName(projectID, "web-api")
	prepCreateApp, err := appPlan.PrepareCreate(&devopsv1.Application{
		DisplayName: proto.String("Web API"),
		Source: &devopsv1.SourceConfig{
			ConnectionRef: proto.String("sample-repo"),
			ContextDir:    proto.String("services/api"),
		},
		Delivery: &devopsv1.DeliveryConfig{
			Targets: []*devopsv1.DeliveryTarget{
				{
					Environment:   proto.String("dev"),
					ConnectionRef: proto.String("sample-repo"),
					Path:          proto.String("deploy/dev"),
				},
			},
		},
	})
	require.NoError(t, err)
	createdApp, err := appUC.CreateApplication(t.Context(), appName, prepCreateApp)
	require.NoError(t, err)
	require.Equal(t, "registry.plateau.localhost/"+projectID+"/web-api", createdApp.GetArtifact().GetRepository())
	require.Equal(t, "https://registry.plateau.localhost", createdApp.GetRegistryUrl())
	require.Len(t, createdApp.GetDelivery().GetTargets(), 1)
	require.True(t, createdApp.GetDelivery().GetTargets()[0].GetAutoSync())

	// 4. Partial leaf update on source.context_dir preserves source.connection_ref.
	prepLeafApp, err := appPlan.PrepareUpdate(
		&devopsv1.Application{
			Name: createdApp.GetName(),
			Source: &devopsv1.SourceConfig{
				ContextDir: proto.String("services/gateway"),
			},
			Etag: createdApp.GetEtag(),
		},
		&fieldmaskpb.FieldMask{Paths: []string{"source.context_dir"}},
	)
	require.NoError(t, err)
	patchedApp, err := appUC.UpdateApplication(t.Context(), appName, prepLeafApp)
	require.NoError(t, err)
	require.Equal(t, "sample-repo", patchedApp.GetSource().GetConnectionRef())
	require.Equal(t, "services/gateway", patchedApp.GetSource().GetContextDir())

	// 5. Clearing optional submessage source turns CI+CD application into CD-only.
	prepClearSource, err := appPlan.PrepareUpdate(
		&devopsv1.Application{
			Name: patchedApp.GetName(),
			Etag: patchedApp.GetEtag(),
		},
		&fieldmaskpb.FieldMask{Paths: []string{"source"}},
	)
	require.NoError(t, err)
	cdOnlyApp, err := appUC.UpdateApplication(t.Context(), appName, prepClearSource)
	require.NoError(t, err)
	require.Nil(t, cdOnlyApp.GetSource())
	require.Len(t, cdOnlyApp.GetDelivery().GetTargets(), 1)

	// 6. ListApplications supports AIP-160 filter and fingerprinted keyset pagination.
	listQ, err := appPlan.PrepareList(corecrud.ListInput{
		Collection: "projects/" + projectID + "/applications",
		Filter:     `display_name = "*Web*"`,
		PageSize:   10,
	})
	require.NoError(t, err)
	listRes, err := appUC.ListApplications(t.Context(), projectID, listQ)
	require.NoError(t, err)
	require.Len(t, listRes.Items(), 1)
	require.Equal(t, createdApp.GetName(), listRes.Items()[0].GetName())

	// 7. Reject deleting RepoConnection while referenced by live Application.
	err = rcUC.DeleteRepoConnection(t.Context(), rcName, "", false)
	require.ErrorIs(t, err, biz.ErrInUse)

	// 8. Delete Application with cascade=true writes annotation before deleting.
	var crApp devopsv1alpha1.Application
	require.NoError(t, cl.Get(t.Context(), types.NamespacedName{Namespace: ns, Name: "web-api"}, &crApp))
	crApp.Finalizers = []string{"devops.plateau.dev/application"}
	require.NoError(t, cl.Update(t.Context(), &crApp))

	require.NoError(t, appUC.DeleteApplication(t.Context(), appName, "", false, true))
	require.NoError(t, cl.Get(t.Context(), types.NamespacedName{Namespace: ns, Name: "web-api"}, &crApp))
	require.Equal(t, "cascade", crApp.Annotations["devops.plateau.dev/delete-policy"])
	require.False(t, crApp.DeletionTimestamp.IsZero())

	// Now that the Application is deleting, RepoConnection can be deleted cleanly.
	require.NoError(t, rcUC.DeleteRepoConnection(t.Context(), rcName, "", false))
}
