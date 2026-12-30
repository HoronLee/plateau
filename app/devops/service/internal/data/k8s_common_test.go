package data

import (
	"testing"

	devopsv1 "github.com/HoronLee/plateau/api/gen/go/plateau/devops/v1"
	k8spb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/k8s/v1"
	"github.com/HoronLee/plateau/app/devops/service/internal/biz"
	conf "github.com/HoronLee/plateau/app/devops/service/internal/conf/gen"
	devopsv1alpha1 "github.com/HoronLee/plateau/controller/api/devops/v1alpha1"
	"github.com/HoronLee/plateau/infra/k8s"
	"github.com/HoronLee/plateau/internal/ns"
	corecrud "github.com/Servora-Kit/servora/crud"
	"github.com/stretchr/testify/require"
	tektonv1 "github.com/tektoncd/pipeline/pkg/apis/pipeline/v1"
	"google.golang.org/protobuf/proto"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"
)

func TestDevOpsReadIsolationAndLazyInitialization(t *testing.T) {
	const projectID = "01a2643d-51fe-7d22-b818-23bddb9903a8"
	ctx := t.Context()
	managementNS, err := ns.DevOps.Name(projectID)
	require.NoError(t, err)
	ciNS, err := ns.DevOpsCI.Name(projectID)
	require.NoError(t, err)
	control := k8sfake.NewClientset()
	pool, cleanup, err := k8s.NewPool(ctx, &k8spb.Cluster{Namespace: proto.String("plateau"), LocalFallback: proto.Bool(true)}, nil, k8s.WithManagementClient(control))
	require.NoError(t, err)
	t.Cleanup(cleanup)
	// These objects are intentionally readable by the fake client even without
	// a Namespace. A name-only lookup would disclose them.
	cl := newTestDevOpsScheme(t).WithObjects(
		&devopsv1alpha1.RepoConn{ObjectMeta: metav1.ObjectMeta{Name: "source", Namespace: managementNS, UID: "conn"}},
		&devopsv1alpha1.Env{ObjectMeta: metav1.ObjectMeta{Name: "prod", Namespace: managementNS, UID: "env"}},
		&devopsv1alpha1.Application{ObjectMeta: metav1.ObjectMeta{Name: "api", Namespace: managementNS, UID: "app"}},
		&tektonv1.PipelineRun{ObjectMeta: metav1.ObjectMeta{Name: "build", Namespace: ciNS, UID: "run"}},
	).Build()
	d, err := NewData(pool, cl, &conf.Devops{}, nil)
	require.NoError(t, err)
	conns, err := NewRepoConnRepo(d)
	require.NoError(t, err)
	envs, err := NewEnvRepo(d)
	require.NoError(t, err)
	apps, err := NewApplicationRepo(d)
	require.NoError(t, err)
	pipelines, err := NewPipelineRepo(d, conns, apps)
	require.NoError(t, err)
	results, err := NewTektonResultsClient(d)
	require.NoError(t, err)
	runs, err := NewPipelineRunRepo(d, results, pipelines)
	require.NoError(t, err)
	conn := devopsv1.NewRepoConnName(projectID, "source")
	env := devopsv1.NewEnvName(projectID, "prod")
	app := devopsv1.NewApplicationName(projectID, "api")
	run := devopsv1.NewPipelineRunName(projectID, "build")
	watch := func() error {
		return runs.WatchPipelineRunLogs(ctx, run, biz.PipelineRunLogQuery{TaskName: "build"}, nil, func(*devopsv1.WatchPipelineRunLogsResponse) error {
			t.Fatal("unexpected log payload")
			return nil
		})
	}
	connQuery, err := corecrud.MustBuildResourcePlan[*devopsv1.RepoConn](devopsv1.RepoConnCRUDDescriptor()).PrepareList(corecrud.ListInput{Collection: "projects/" + projectID + "/repoConns"})
	require.NoError(t, err)
	envQuery, err := corecrud.MustBuildResourcePlan[*devopsv1.Env](devopsv1.EnvCRUDDescriptor()).PrepareList(corecrud.ListInput{Collection: "projects/" + projectID + "/envs"})
	require.NoError(t, err)
	appQuery, err := corecrud.MustBuildResourcePlan[*devopsv1.Application](devopsv1.ApplicationCRUDDescriptor()).PrepareList(corecrud.ListInput{Collection: "projects/" + projectID + "/applications"})
	require.NoError(t, err)
	connPage, err := conns.ListRepoConns(ctx, projectID, connQuery)
	require.NoError(t, err)
	require.Empty(t, connPage.Items())
	envPage, err := envs.ListEnvs(ctx, projectID, envQuery)
	require.NoError(t, err)
	require.Empty(t, envPage.Items())
	appPage, err := apps.ListApplications(ctx, projectID, appQuery)
	require.NoError(t, err)
	require.Empty(t, appPage.Items())
	_, err = conns.GetRepoConn(ctx, conn)
	require.ErrorIs(t, err, biz.ErrNotFound)
	_, err = envs.GetEnv(ctx, env)
	require.ErrorIs(t, err, biz.ErrNotFound)
	_, err = apps.GetApplication(ctx, app)
	require.ErrorIs(t, err, biz.ErrNotFound)
	require.NoError(t, conns.CheckRepoConnWrite(ctx, conn, "https://git.example/org/source", true))
	require.NoError(t, apps.DeleteApplication(ctx, app, "", true, true))
	require.NoError(t, envs.DeleteEnv(ctx, env, "", true))
	require.NoError(t, conns.DeleteRepoConn(ctx, conn, "", true))
	all, err := runs.ListPipelineRuns(ctx, projectID)
	require.NoError(t, err)
	require.Empty(t, all.Items)
	require.False(t, all.ResultsDegraded)
	_, err = runs.GetPipelineRun(ctx, run)
	require.ErrorIs(t, err, biz.ErrNotFound)
	require.ErrorIs(t, watch(), biz.ErrNotFound)
	for _, action := range control.Actions() {
		if action.GetResource().Resource == "namespaces" {
			require.Equal(t, "get", action.GetVerb())
		}
	}

	// A management namespace alone does not enable CI; a conflicting CI
	// namespace must not interfere with definition reads in management.
	management, err := ns.DevOps.Ensure(ctx, control, projectID, "")
	require.NoError(t, err)
	all, err = runs.ListPipelineRuns(ctx, projectID)
	require.NoError(t, err)
	require.Empty(t, all.Items)
	ci, err := ns.DevOpsCI.Ensure(ctx, control, projectID, "")
	require.NoError(t, err)
	delete(ci.Annotations, k8s.MetadataKeyProjectID)
	_, err = control.CoreV1().Namespaces().Update(ctx, ci, metav1.UpdateOptions{})
	require.NoError(t, err)
	_, err = runs.ListPipelineRuns(ctx, projectID)
	require.ErrorIs(t, err, biz.ErrConflict)
	_, err = runs.GetPipelineRun(ctx, run)
	require.ErrorIs(t, err, biz.ErrConflict)
	require.ErrorIs(t, watch(), biz.ErrConflict)
	contexts, err := pipelines.ListProjectRepoConnContexts(ctx, projectID)
	require.NoError(t, err)
	require.Len(t, contexts, 1)
	require.Equal(t, "source", contexts[0].ConnID)

	management.Annotations[k8s.MetadataKeyProjectID] = "different-project"
	_, err = control.CoreV1().Namespaces().Update(ctx, management, metav1.UpdateOptions{})
	require.NoError(t, err)
	_, err = conns.ListRepoConns(ctx, projectID, connQuery)
	require.ErrorIs(t, err, biz.ErrConflict)
	_, err = envs.ListEnvs(ctx, projectID, envQuery)
	require.ErrorIs(t, err, biz.ErrConflict)
	_, err = apps.ListApplications(ctx, projectID, appQuery)
	require.ErrorIs(t, err, biz.ErrConflict)
	_, err = pipelines.ListProjectRepoConnContexts(ctx, projectID)
	require.ErrorIs(t, err, biz.ErrConflict)
	require.ErrorIs(t, conns.CheckRepoConnWrite(ctx, conn, "https://git.example/org/source", true), biz.ErrConflict)
	_, err = conns.CreateRepoConn(ctx, conn, biz.RepoConnWriteInput{RepoURL: "https://git.example/org/source", Token: "do-not-send"})
	require.ErrorIs(t, err, biz.ErrConflict)
	require.ErrorIs(t, apps.DeleteApplication(ctx, app, "", true, true), biz.ErrConflict)
	require.ErrorIs(t, envs.DeleteEnv(ctx, env, "", true), biz.ErrConflict)
	require.ErrorIs(t, conns.DeleteRepoConn(ctx, conn, "", true), biz.ErrConflict)
	var unchanged devopsv1alpha1.Application
	require.NoError(t, cl.Get(ctx, ctrlclient.ObjectKey{Namespace: managementNS, Name: "api"}, &unchanged))
	require.Empty(t, unchanged.Annotations)
	require.Equal(t, "app", string(unchanged.UID))
}
