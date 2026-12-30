package data_test

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	devopsv1 "github.com/HoronLee/plateau/api/gen/go/plateau/devops/v1"
	k8spb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/k8s/v1"
	"github.com/HoronLee/plateau/app/devops/service/internal/biz"
	conf "github.com/HoronLee/plateau/app/devops/service/internal/conf/gen"
	"github.com/HoronLee/plateau/app/devops/service/internal/data"
	devopsv1alpha1 "github.com/HoronLee/plateau/controller/api/devops/v1alpha1"
	"github.com/HoronLee/plateau/infra/k8s"
	projectns "github.com/HoronLee/plateau/internal/ns"
	corecrud "github.com/Servora-Kit/servora/crud"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

func TestRepoConnAndApplicationEndToEndWithFakeK8s(t *testing.T) {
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
		WithInterceptorFuncs(withObjectUIDs(interceptor.Funcs{})).
		WithStatusSubresource(&devopsv1alpha1.RepoConn{}, &devopsv1alpha1.Env{}, &devopsv1alpha1.Application{}).
		Build()

	cfg := &conf.Devops{}
	d, err := data.NewData(pool, cl, cfg, nil)
	require.NoError(t, err)

	rcRepo, err := data.NewRepoConnRepo(d)
	require.NoError(t, err)
	gitProv, err := data.NewGitProvider(d)
	require.NoError(t, err)
	rcUC, err := biz.NewRepoConnUsecase(rcRepo, gitProv, cfg)
	require.NoError(t, err)

	envRepo, err := data.NewEnvRepo(d)
	require.NoError(t, err)
	envUC, err := biz.NewEnvUsecase(envRepo)
	require.NoError(t, err)

	appRepo, err := data.NewApplicationRepo(d)
	require.NoError(t, err)
	appUC, err := biz.NewApplicationUsecase(appRepo, cfg)
	require.NoError(t, err)

	rcPlan := corecrud.MustBuildResourcePlan[*devopsv1.RepoConn](devopsv1.RepoConnCRUDDescriptor())
	envPlan := corecrud.MustBuildResourcePlan[*devopsv1.Env](devopsv1.EnvCRUDDescriptor())
	appPlan := corecrud.MustBuildResourcePlan[*devopsv1.Application](devopsv1.ApplicationCRUDDescriptor())

	const projectID = "01a2643d-51fe-7d22-b818-23bddb9903a8"
	ns, err := projectns.DevOps.Name(projectID)
	require.NoError(t, err)

	// 1. Create RepoConn using built-in Forgejo owner/repo shorthand.
	rcName := devopsv1.NewRepoConnName(projectID, "sample-repo")
	prepCreateRC, err := rcPlan.PrepareCreate(&devopsv1.RepoConn{
		DisplayName: proto.String("Sample Repo"),
		RepoUrl:     proto.String("demo/sample-app.git"),
		Credentials: &devopsv1.RepoCredentials{
			Username: proto.String("gitadmin"),
			Token:    proto.String("secret-pat"),
		},
		WebhookSecret: proto.String("wh-123"),
	})
	require.NoError(t, err)
	createdRC, err := rcUC.CreateRepoConn(t.Context(), rcName, prepCreateRC, false)
	require.NoError(t, err)
	require.Equal(t, "https://git.plateau.localhost/demo/sample-app", createdRC.GetRepoUrl())
	require.Equal(t, "forgejo", createdRC.GetProvider())
	require.True(t, createdRC.GetHasToken())
	require.True(t, createdRC.GetHasWebhookSecret())
	require.Nil(t, createdRC.GetCredentials())
	require.Empty(t, createdRC.GetWebhookSecret())

	// Reject duplicate repo_url in the same project.
	dupName := devopsv1.NewRepoConnName(projectID, "sample-repo-2")
	_, err = rcUC.CreateRepoConn(t.Context(), dupName, prepCreateRC, false)
	require.ErrorIs(t, err, biz.ErrAlreadyExists)

	// Reject SSH repo URL.
	sshPrep, err := rcPlan.PrepareCreate(&devopsv1.RepoConn{
		RepoUrl: proto.String("git@github.com:org/repo.git"),
	})
	require.NoError(t, err)
	_, err = rcUC.CreateRepoConn(t.Context(), dupName, sshPrep, false)
	require.ErrorIs(t, err, biz.ErrInvalidSpec)

	// Derive connection ID automatically when repo_conn_id is omitted.
	autoPrep, err := rcPlan.PrepareCreate(&devopsv1.RepoConn{
		RepoUrl: proto.String("horonlee/Hello_App.git"),
	})
	require.NoError(t, err)
	autoCreated, err := rcUC.CreateRepoConn(
		t.Context(),
		devopsv1.NewRepoConnName(projectID, ""),
		autoPrep,
		false,
	)
	require.NoError(t, err)
	require.Equal(
		t,
		devopsv1.NewRepoConnName(projectID, "horonlee-hello-app").MustFormat(),
		autoCreated.GetName(),
	)

	t.Run("one_inaccessible_repo_does_not_hide_other_definitions", func(t *testing.T) {
		git := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/v1/repos/demo/sample-app":
				_, _ = w.Write([]byte(`{"default_branch":"main"}`))
			case "/api/v1/repos/demo/sample-app/contents/.tekton":
				_, _ = w.Write([]byte(`[{"name":"build.yaml","type":"file"}]`))
			case "/api/v1/repos/demo/sample-app/contents/.tekton/build.yaml":
				raw := "kind: PipelineRun\nmetadata:\n  name: web-build\n"
				_ = json.NewEncoder(w).Encode(map[string]string{"content": base64.StdEncoding.EncodeToString([]byte(raw))})
			default:
				http.Error(w, "internal git endpoint", http.StatusForbidden)
			}
		}))
		t.Cleanup(git.Close)
		local, err := data.NewData(pool, cl, &conf.Devops{ForgejoInternalUrl: proto.String(git.URL)}, nil)
		require.NoError(t, err)
		provider, err := data.NewGitProvider(local)
		require.NoError(t, err)
		repo, err := data.NewPipelineRepo(local, rcRepo, appRepo)
		require.NoError(t, err)
		pipelines, err := biz.NewPipelineUsecase(repo, provider, cfg)
		require.NoError(t, err)
		out, err := pipelines.ListPipelines(t.Context(), devopsv1.NewRepoConnName(projectID, "-"), "", "", false)
		require.NoError(t, err)
		require.Len(t, out.Pipelines, 1)
		require.Equal(t, "web-build", out.Pipelines[0].GetPipelineName())
		require.Len(t, out.RepoRefs, 2)
		for _, ref := range out.RepoRefs {
			if ref.GetRepoConnId() == "sample-repo" {
				require.Equal(t, devopsv1.TektonDirectoryState_TEKTON_DIRECTORY_STATE_PRESENT, ref.GetTektonDirState())
				continue
			}
			require.Equal(t, "horonlee-hello-app", ref.GetRepoConnId())
			require.Equal(t, devopsv1.TektonDirectoryState_TEKTON_DIRECTORY_STATE_UNREACHABLE, ref.GetTektonDirState())
			require.Contains(t, ref.GetTektonDirMessage(), "权限")
			require.NotContains(t, ref.GetTektonDirMessage(), "internal git endpoint")
		}
	})

	// 2. Partial update rotates webhook_secret while preserving token.
	prepUpdRC, err := rcPlan.PrepareUpdate(
		&devopsv1.RepoConn{
			Name:          createdRC.GetName(),
			WebhookSecret: proto.String(""),
			Etag:          createdRC.GetEtag(),
		},
		&fieldmaskpb.FieldMask{Paths: []string{"webhook_secret"}},
	)
	require.NoError(t, err)
	updatedRC, err := rcUC.UpdateRepoConn(t.Context(), rcName, prepUpdRC, false)
	require.NoError(t, err)
	require.True(t, updatedRC.GetHasToken())
	require.False(t, updatedRC.GetHasWebhookSecret())

	var sec corev1.Secret
	require.NoError(t, cl.Get(t.Context(), types.NamespacedName{Namespace: ns, Name: "devops-repo-sample-repo"}, &sec))
	require.Equal(t, "sample-repo", sec.Labels["plateau.dev/conn-name"])
	require.NotEmpty(t, createdRC.GetUid())
	require.Equal(t, createdRC.GetUid(), sec.Annotations[k8s.AnnotationOwnerUID])
	require.Equal(t, createdRC.GetRepoUrl(), sec.Annotations["devops.plateau.dev/repo-url"])
	require.Equal(t, createdRC.GetProvider(), sec.Annotations["devops.plateau.dev/provider"])
	require.Equal(t, createdRC.GetProviderUrl(), sec.Annotations["devops.plateau.dev/provider-url"])
	require.Equal(t, "gitadmin", string(sec.Data["username"]))
	require.Equal(t, "secret-pat", string(sec.Data["token"]))
	require.NotContains(t, sec.Data, "webhookSecret")

	// 2.5 Create project Envs, verify immutable location, and reject unknown Env on Application.
	devEnvName := devopsv1.NewEnvName(projectID, "dev")
	prepCreateEnv, err := envPlan.PrepareCreate(&devopsv1.Env{
		DisplayName: proto.String("Development"),
		Location:    proto.String("local"),
	})
	require.NoError(t, err)
	createdEnv, err := envUC.CreateEnv(t.Context(), devEnvName, prepCreateEnv)
	require.NoError(t, err)
	expectedDevTargetNS, err := projectns.DevOpsCD.Name(projectID, "dev")
	require.NoError(t, err)
	require.Equal(t, expectedDevTargetNS, createdEnv.GetTargetNamespace())
	require.Equal(t, "local", createdEnv.GetLocation())

	// Update display_name succeeds.
	prepUpdEnv, err := envPlan.PrepareUpdate(
		&devopsv1.Env{
			Name:        createdEnv.GetName(),
			DisplayName: proto.String("Dev Cluster"),
			Etag:        createdEnv.GetEtag(),
		},
		&fieldmaskpb.FieldMask{Paths: []string{"display_name"}},
	)
	require.NoError(t, err)
	updatedEnv, err := envUC.UpdateEnv(t.Context(), devEnvName, prepUpdEnv)
	require.NoError(t, err)
	require.Equal(t, "Dev Cluster", updatedEnv.GetDisplayName())

	// Mutating immutable location is rejected.
	prepMutateLoc, err := envPlan.PrepareUpdate(
		&devopsv1.Env{
			Name:     updatedEnv.GetName(),
			Location: proto.String("other-region"),
			Etag:     updatedEnv.GetEtag(),
		},
		&fieldmaskpb.FieldMask{Paths: []string{"location"}},
	)
	if err == nil {
		_, err = envUC.UpdateEnv(t.Context(), devEnvName, prepMutateLoc)
	}
	require.Error(t, err)

	// Application referencing a non-existent Env fails with ErrEnvNotFound.
	missingEnvApp, err := appPlan.PrepareCreate(&devopsv1.Application{
		Delivery: &devopsv1.DeliveryConfig{
			Targets: []*devopsv1.DeliveryTarget{
				{
					Env:     proto.String("missing-env"),
					ConnRef: proto.String("sample-repo"),
					Path:    proto.String("deploy/missing"),
				},
			},
		},
	})
	require.NoError(t, err)
	_, err = appUC.CreateApplication(t.Context(), devopsv1.NewApplicationName(projectID, "bad-app"), missingEnvApp)
	require.ErrorIs(t, err, biz.ErrEnvNotFound)

	// 3. Create CI+CD Application referencing the connection and Env; verify enriched target status.
	appName := devopsv1.NewApplicationName(projectID, "web-api")
	prepCreateApp, err := appPlan.PrepareCreate(&devopsv1.Application{
		DisplayName: proto.String("Web API"),
		Source: &devopsv1.SourceConfig{
			ConnRef:    proto.String("sample-repo"),
			ContextDir: proto.String("services/api"),
		},
		Delivery: &devopsv1.DeliveryConfig{
			Targets: []*devopsv1.DeliveryTarget{
				{
					Env:     proto.String("dev"),
					ConnRef: proto.String("sample-repo"),
					Path:    proto.String("deploy/dev"),
				},
			},
		},
	})
	require.NoError(t, err)
	createdApp, err := appUC.CreateApplication(t.Context(), appName, prepCreateApp)
	require.NoError(t, err)
	require.Equal(t, "registry.plateau.localhost/"+projectID+"/web-api", createdApp.GetArtifact().GetRepo())
	require.Equal(t, "https://registry.plateau.localhost", createdApp.GetRegistryUrl())
	require.Len(t, createdApp.GetDelivery().GetTargets(), 1)
	require.True(t, createdApp.GetDelivery().GetTargets()[0].GetAutoSync())
	require.Len(t, createdApp.GetTargetStatuses(), 1)
	require.Equal(t, "dev", createdApp.GetTargetStatuses()[0].GetEnv())
	require.Equal(t, "Dev Cluster", createdApp.GetTargetStatuses()[0].GetEnvDisplayName())
	require.Equal(t, "local", createdApp.GetTargetStatuses()[0].GetLocation())
	require.Equal(t, expectedDevTargetNS, createdApp.GetTargetStatuses()[0].GetTargetNamespace())

	// Env reports live reference count and blocks deletion with ErrInUse while referenced.
	gotEnvInUse, err := envUC.GetEnv(t.Context(), devEnvName)
	require.NoError(t, err)
	require.Equal(t, []string{"web-api"}, gotEnvInUse.GetReferencedBy())
	err = envUC.DeleteEnv(t.Context(), devEnvName, "", false)
	require.ErrorIs(t, err, biz.ErrInUse)

	// 4. Partial leaf update on source.context_dir preserves source.conn_ref.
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
	require.Equal(t, "sample-repo", patchedApp.GetSource().GetConnRef())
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
	require.Equal(t, "sample-repo", cdOnlyApp.GetDelivery().GetTargets()[0].GetConnRef())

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

	// 7. Reject deleting RepoConn while referenced by live Application.
	err = rcUC.DeleteRepoConn(t.Context(), rcName, "", false)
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

	// Now that the Application is deleting, RepoConn and Env can be deleted cleanly.
	require.NoError(t, rcUC.DeleteRepoConn(t.Context(), rcName, "", false))
	require.NoError(t, envUC.DeleteEnv(t.Context(), devEnvName, "", false))
}
