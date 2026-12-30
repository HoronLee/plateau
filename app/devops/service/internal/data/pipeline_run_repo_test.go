package data

import (
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	devopsv1 "github.com/HoronLee/plateau/api/gen/go/plateau/devops/v1"
	k8spb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/k8s/v1"
	conf "github.com/HoronLee/plateau/app/devops/service/internal/conf/gen"
	devopsv1alpha1 "github.com/HoronLee/plateau/controller/api/devops/v1alpha1"
	"github.com/HoronLee/plateau/infra/k8s"
	projectns "github.com/HoronLee/plateau/internal/ns"
	"github.com/stretchr/testify/require"
	tektonv1 "github.com/tektoncd/pipeline/pkg/apis/pipeline/v1"
	"google.golang.org/protobuf/proto"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	"knative.dev/pkg/apis"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func newExecutionTestClient(t *testing.T, projectID string) *k8sfake.Clientset {
	t.Helper()
	cl := k8sfake.NewClientset()
	_, err := projectns.DevOps.Ensure(t.Context(), cl, projectID, "")
	require.NoError(t, err)
	_, err = projectns.DevOpsCI.Ensure(t.Context(), cl, projectID, "")
	require.NoError(t, err)
	return cl
}

func TestPipelineRunRepoDualSourceMerge(t *testing.T) {
	const projectID = "01a2643d-51fe-7d22-b818-23bddb9903a8"
	managementNS, err := projectns.DevOps.Name(projectID)
	require.NoError(t, err)
	ns, err := projectns.DevOpsCI.Name(projectID)
	require.NoError(t, err)

	// Archived record 1 shares UID with live CR (live must override); archived record 2 exists only in Results.
	archived1 := map[string]any{
		"apiVersion": "tekton.dev/v1",
		"kind":       "PipelineRun",
		"metadata": map[string]any{
			"name":              "api-push-11111",
			"namespace":         ns,
			"uid":               "uid-live-and-archived",
			"creationTimestamp": "2026-12-24T02:00:00Z",
			"labels": map[string]any{
				"devops.plateau.dev/application":        "api",
				"pipelinesascode.tekton.dev/repository": "monorepo",
			},
			"annotations": map[string]any{
				"pipelinesascode.tekton.dev/original-prname": "api-push",
				"pipelinesascode.tekton.dev/event-type":      "push",
				"pipelinesascode.tekton.dev/branch":          "main",
				"pipelinesascode.tekton.dev/sha":             "aaaa1111bbbb2222",
				"pipelinesascode.tekton.dev/sha-title":       "feat: live override test",
				"pipelinesascode.tekton.dev/sender":          "horonlee",
			},
		},
		"status": map[string]any{
			"startTime": "2026-12-24T02:00:01Z",
			"conditions": []any{
				map[string]any{"type": "Succeeded", "status": "Unknown", "reason": "Running"},
			},
		},
	}
	archived2 := map[string]any{
		"apiVersion": "tekton.dev/v1",
		"kind":       "PipelineRun",
		"metadata": map[string]any{
			"name":              "worker-push-22222",
			"namespace":         ns,
			"uid":               "uid-archived-only",
			"creationTimestamp": "2026-12-24T01:00:00Z",
			"labels": map[string]any{
				"pipelinesascode.tekton.dev/repository": "monorepo",
			},
			"annotations": map[string]any{
				"pipelinesascode.tekton.dev/original-prname": "worker-push",
				"pipelinesascode.tekton.dev/on-path-change":  "[apps/worker/***]",
				"pipelinesascode.tekton.dev/event-type":      "push",
				"pipelinesascode.tekton.dev/branch":          "main",
				"pipelinesascode.tekton.dev/sha":             "cccc3333dddd4444",
			},
		},
		"status": map[string]any{
			"startTime":      "2026-12-24T01:00:02Z",
			"completionTime": "2026-12-24T01:01:02Z",
			"conditions": []any{
				map[string]any{"type": "Succeeded", "status": "True", "reason": "Succeeded"},
			},
		},
	}

	b1, err := json.Marshal(archived1)
	require.NoError(t, err)
	b2, err := json.Marshal(archived2)
	require.NoError(t, err)

	resultsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/apis/results.tekton.dev/v1alpha2/parents/" + ns + "/results/-/records":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"records": []map[string]any{
					{
						"name": ns + "/results/uid-live-and-archived/records/uid-live-and-archived",
						"uid":  "uid-live-and-archived",
						"data": map[string]any{"type": "tekton.dev/v1.PipelineRun", "value": base64.StdEncoding.EncodeToString(b1)},
					},
					{
						"name": ns + "/results/uid-archived-only/records/uid-archived-only",
						"uid":  "uid-archived-only",
						"data": map[string]any{"type": "tekton.dev/v1.PipelineRun", "value": base64.StdEncoding.EncodeToString(b2)},
					},
				},
			})
		case "/apis/results.tekton.dev/v1alpha2/parents/" + ns + "/results/uid-archived-only/records/uid-archived-only":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"name": ns + "/results/uid-archived-only/records/uid-archived-only",
				"uid":  "uid-archived-only",
				"data": map[string]any{"type": "tekton.dev/v1.PipelineRun", "value": base64.StdEncoding.EncodeToString(b2)},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(resultsSrv.Close)

	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: resultsSrv.Certificate().Raw})

	pool, cleanup, err := k8s.NewPool(
		t.Context(),
		&k8spb.Cluster{Namespace: proto.String("plateau"), LocalFallback: proto.Bool(true)},
		nil,
		k8s.WithManagementClient(newExecutionTestClient(t, projectID)),
	)
	require.NoError(t, err)
	t.Cleanup(cleanup)

	scheme, err := NewScheme()
	require.NoError(t, err)

	// Live CR overrides uid-live-and-archived with SUCCEEDED state.
	tCreate, _ := time.Parse(time.RFC3339, "2026-12-24T02:00:00Z")
	tStart, _ := time.Parse(time.RFC3339, "2026-12-24T02:00:01Z")
	tDone, _ := time.Parse(time.RFC3339, "2026-12-24T02:00:31Z")
	livePR := &tektonv1.PipelineRun{
		ObjectMeta: metav1.ObjectMeta{
			Name:              "api-push-11111",
			Namespace:         ns,
			UID:               types.UID("uid-live-and-archived"),
			CreationTimestamp: metav1.NewTime(tCreate),
			Labels: map[string]string{
				"devops.plateau.dev/application":        "api",
				"pipelinesascode.tekton.dev/repository": "monorepo",
			},
			Annotations: map[string]string{
				"pipelinesascode.tekton.dev/original-prname": "api-push",
				"pipelinesascode.tekton.dev/event-type":      "push",
				"pipelinesascode.tekton.dev/branch":          "refs/heads/feature/api",
				"pipelinesascode.tekton.dev/sha":             "aaaa1111bbbb2222",
			},
		},
		Status: tektonv1.PipelineRunStatus{
			PipelineRunStatusFields: tektonv1.PipelineRunStatusFields{
				StartTime:      &metav1.Time{Time: tStart},
				CompletionTime: &metav1.Time{Time: tDone},
			},
		},
	}
	livePR.Status.SetCondition(&apis.Condition{
		Type:   apis.ConditionSucceeded,
		Status: corev1.ConditionTrue,
		Reason: "Succeeded",
	})

	conn := &devopsv1alpha1.RepoConn{
		ObjectMeta: metav1.ObjectMeta{Name: "monorepo", Namespace: managementNS},
		Spec: devopsv1alpha1.RepoConnSpec{
			RepoURL:  "https://git.plateau.localhost/demo/monorepo",
			Provider: "forgejo",
		},
	}
	appAPI := &devopsv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "api", Namespace: managementNS},
		Spec:       devopsv1alpha1.ApplicationSpec{Source: &devopsv1alpha1.SourceSpec{ConnRef: "monorepo", ContextDir: "apps/api"}},
	}
	appWorker := &devopsv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "worker", Namespace: managementNS},
		Spec:       devopsv1alpha1.ApplicationSpec{Source: &devopsv1alpha1.SourceSpec{ConnRef: "monorepo", ContextDir: "apps/worker"}},
	}
	tlsSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "tekton-results-tls", Namespace: "tekton-pipelines"},
		Data:       map[string][]byte{"tls.crt": certPEM},
	}

	// A same-project object in the wrong space must never enter the merge.
	misplaced := &tektonv1.PipelineRun{ObjectMeta: metav1.ObjectMeta{Name: "misplaced", Namespace: managementNS, UID: "not-a-ci-run"}}
	cl := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(conn, appAPI, appWorker, livePR, misplaced, tlsSecret).
		Build()

	cfg := &conf.Devops{TektonResultsUrl: proto.String(resultsSrv.URL)}
	d, err := NewData(pool, cl, cfg, nil)
	require.NoError(t, err)
	rcRepo, err := NewRepoConnRepo(d)
	require.NoError(t, err)
	appRepo, err := NewApplicationRepo(d)
	require.NoError(t, err)
	pipeRepo, err := NewPipelineRepo(d, rcRepo, appRepo)
	require.NoError(t, err)
	resultsClient, err := NewTektonResultsClient(d)
	require.NoError(t, err)
	runRepo, err := NewPipelineRunRepo(d, resultsClient, pipeRepo)
	require.NoError(t, err)

	// 1. Merged list has 2 distinct UIDs: live overrides archived for uid-live-and-archived; archived-only survives.
	listOut, err := runRepo.ListPipelineRuns(t.Context(), projectID)
	require.NoError(t, err)
	require.False(t, listOut.ResultsDegraded)
	require.Len(t, listOut.Items, 2)

	byUID := map[string]*devopsv1.PipelineRun{}
	for _, item := range listOut.Items {
		byUID[item.GetUid()] = item
	}
	require.Equal(t, devopsv1.PipelineRunStorageSource_PIPELINE_RUN_STORAGE_SOURCE_LIVE, byUID["uid-live-and-archived"].GetStorageSource())
	require.Equal(t, devopsv1.PipelineRunState_PIPELINE_RUN_STATE_SUCCEEDED, byUID["uid-live-and-archived"].GetState())
	require.Equal(t, int64(30000), byUID["uid-live-and-archived"].GetDurationMs())
	require.Equal(t, "api", byUID["uid-live-and-archived"].GetApplicationId())
	require.Equal(t, "feature/api", byUID["uid-live-and-archived"].GetTargetBranch())

	require.Equal(t, devopsv1.PipelineRunStorageSource_PIPELINE_RUN_STORAGE_SOURCE_ARCHIVED, byUID["uid-archived-only"].GetStorageSource())
	require.Equal(t, "worker", byUID["uid-archived-only"].GetApplicationId())
	require.Equal(t, int64(60000), byUID["uid-archived-only"].GetDurationMs())

	// 2. GetPipelineRun falls back to Tekton Results for pruned UID.
	archivedGot, err := runRepo.GetPipelineRun(t.Context(), devopsv1.NewPipelineRunName(projectID, "uid-archived-only"))
	require.NoError(t, err)
	require.Equal(t, devopsv1.PipelineRunStorageSource_PIPELINE_RUN_STORAGE_SOURCE_ARCHIVED, archivedGot.GetStorageSource())
	require.Equal(t, "worker-push", archivedGot.GetPipelineName())

	// An unavailable archive must not hide the live record or retain stale archived entries.
	resultsSrv.Close()
	liveOnly, err := runRepo.ListPipelineRuns(t.Context(), projectID)
	require.NoError(t, err)
	require.True(t, liveOnly.ResultsDegraded)
	require.Len(t, liveOnly.Items, 1)
	require.Equal(t, "uid-live-and-archived", liveOnly.Items[0].GetUid())
	require.Equal(t, devopsv1.PipelineRunStorageSource_PIPELINE_RUN_STORAGE_SOURCE_LIVE, liveOnly.Items[0].GetStorageSource())
	require.Equal(t, devopsv1.PipelineRunState_PIPELINE_RUN_STATE_SUCCEEDED, liveOnly.Items[0].GetState())
}

func TestClassifyPipelineRunState(t *testing.T) {
	cases := []struct {
		name     string
		status   string
		reason   string
		started  bool
		expected devopsv1.PipelineRunState
	}{
		{"succeeded", "True", "Succeeded", true, devopsv1.PipelineRunState_PIPELINE_RUN_STATE_SUCCEEDED},
		{"failed", "False", "Failed", true, devopsv1.PipelineRunState_PIPELINE_RUN_STATE_FAILED},
		{"cancelled", "False", "PipelineRunCancelled", true, devopsv1.PipelineRunState_PIPELINE_RUN_STATE_CANCELLED},
		{"timed_out", "False", "PipelineRunTimeout", true, devopsv1.PipelineRunState_PIPELINE_RUN_STATE_TIMED_OUT},
		{"queued", "Unknown", "Pending", false, devopsv1.PipelineRunState_PIPELINE_RUN_STATE_QUEUED},
		{"running", "Unknown", "Running", true, devopsv1.PipelineRunState_PIPELINE_RUN_STATE_RUNNING},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cond := &apis.Condition{
				Type:   apis.ConditionSucceeded,
				Status: corev1.ConditionStatus(tc.status),
				Reason: tc.reason,
			}
			got, _, _ := classifyPipelineRunState(cond, tc.started)
			require.Equal(t, tc.expected, got)
		})
	}
}

func TestPipelineRunArtifactDualLevelExtraction(t *testing.T) {
	const (
		projectID = "01a2643d-51fe-7d22-b818-23bddb9903a8"
		digestL1  = "sha256:1111111111111111111111111111111111111111111111111111111111111111"
		digestL2  = "sha256:2222222222222222222222222222222222222222222222222222222222222222"
	)
	ns, err := projectns.DevOpsCI.Name(projectID)
	require.NoError(t, err)

	// 1. Live run with top-level PipelineRun.Status.Results (Level 1).
	prL1 := &tektonv1.PipelineRun{
		ObjectMeta: metav1.ObjectMeta{Name: "app-l1", Namespace: ns, UID: "uid-l1"},
		Status: tektonv1.PipelineRunStatus{
			PipelineRunStatusFields: tektonv1.PipelineRunStatusFields{
				Results: []tektonv1.PipelineRunResult{
					{Name: "IMAGE_URL", Value: tektonv1.ParamValue{Type: tektonv1.ParamTypeString, StringVal: "registry.plateau.localhost/" + projectID + "/app:v1"}},
					{Name: "IMAGE_DIGEST", Value: tektonv1.ParamValue{Type: tektonv1.ParamTypeString, StringVal: digestL1}},
				},
			},
		},
	}
	prL1.Status.SetCondition(&apis.Condition{Type: apis.ConditionSucceeded, Status: corev1.ConditionTrue, Reason: "Succeeded"})

	// 2. Live run without top-level results -> Level 2 TaskRun fallback.
	prL2 := &tektonv1.PipelineRun{
		ObjectMeta: metav1.ObjectMeta{Name: "app-l2", Namespace: ns, UID: "uid-l2"},
	}
	prL2.Status.SetCondition(&apis.Condition{Type: apis.ConditionSucceeded, Status: corev1.ConditionTrue, Reason: "Succeeded"})
	trL2 := &tektonv1.TaskRun{
		ObjectMeta: metav1.ObjectMeta{
			Name:            "app-l2-build",
			Namespace:       ns,
			UID:             "tr-l2",
			Labels:          map[string]string{"tekton.dev/pipelineRun": "app-l2", "tekton.dev/pipelineTask": "build-and-push"},
			OwnerReferences: []metav1.OwnerReference{{UID: "uid-l2"}},
		},
		Status: tektonv1.TaskRunStatus{
			TaskRunStatusFields: tektonv1.TaskRunStatusFields{
				Results: []tektonv1.TaskRunResult{
					{Name: "CACHE_REF", Value: tektonv1.ParamValue{Type: tektonv1.ParamTypeString, StringVal: "registry.plateau.localhost/" + projectID + "/buildcache/app:main"}},
					{Name: "IMAGE_URL", Value: tektonv1.ParamValue{Type: tektonv1.ParamTypeString, StringVal: "registry.plateau.localhost/" + projectID + "/app:v2"}},
					{Name: "IMAGE_DIGEST", Value: tektonv1.ParamValue{Type: tektonv1.ParamTypeString, StringVal: digestL2 + "\n"}},
				},
			},
		},
	}
	trL2.Status.SetCondition(&apis.Condition{Type: apis.ConditionSucceeded, Status: corev1.ConditionTrue, Reason: "Succeeded"})

	// 3. Failed run must never populate image_url or image_digest.
	prFailed := &tektonv1.PipelineRun{
		ObjectMeta: metav1.ObjectMeta{Name: "app-failed", Namespace: ns, UID: "uid-failed"},
		Status: tektonv1.PipelineRunStatus{
			PipelineRunStatusFields: tektonv1.PipelineRunStatusFields{
				Results: []tektonv1.PipelineRunResult{
					{Name: "IMAGE_URL", Value: tektonv1.ParamValue{Type: tektonv1.ParamTypeString, StringVal: "registry.plateau.localhost/" + projectID + "/app:bad"}},
					{Name: "IMAGE_DIGEST", Value: tektonv1.ParamValue{Type: tektonv1.ParamTypeString, StringVal: digestL1}},
				},
			},
		},
	}
	prFailed.Status.SetCondition(&apis.Condition{Type: apis.ConditionSucceeded, Status: corev1.ConditionFalse, Reason: "Failed"})

	pool, cleanup, err := k8s.NewPool(
		t.Context(),
		&k8spb.Cluster{Namespace: proto.String("plateau"), LocalFallback: proto.Bool(true)},
		nil,
		k8s.WithManagementClient(newExecutionTestClient(t, projectID)),
	)
	require.NoError(t, err)
	t.Cleanup(cleanup)

	scheme, err := NewScheme()
	require.NoError(t, err)
	cl := fake.NewClientBuilder().WithScheme(scheme).WithObjects(prL1, prL2, trL2, prFailed).Build()
	d, err := NewData(pool, cl, &conf.Devops{TektonResultsUrl: proto.String("")}, nil)
	require.NoError(t, err)
	rcRepo, _ := NewRepoConnRepo(d)
	appRepo, _ := NewApplicationRepo(d)
	pipeRepo, _ := NewPipelineRepo(d, rcRepo, appRepo)
	resultsClient, _ := NewTektonResultsClient(d)
	runRepo, _ := NewPipelineRunRepo(d, resultsClient, pipeRepo)

	out, err := runRepo.ListPipelineRuns(t.Context(), projectID)
	require.NoError(t, err)
	byUID := map[string]*devopsv1.PipelineRun{}
	for _, item := range out.Items {
		byUID[item.GetUid()] = item
	}
	require.Equal(t, digestL1, byUID["uid-l1"].GetImageDigest())
	require.Equal(t, "registry.plateau.localhost/"+projectID+"/app:v1", byUID["uid-l1"].GetImageUrl())
	require.Equal(t, digestL2, byUID["uid-l2"].GetImageDigest())
	require.Equal(t, "registry.plateau.localhost/"+projectID+"/app:v2", byUID["uid-l2"].GetImageUrl())
	require.Empty(t, byUID["uid-failed"].GetImageDigest())
	require.Empty(t, byUID["uid-failed"].GetImageUrl())

	gotL2, err := runRepo.GetPipelineRun(t.Context(), devopsv1.NewPipelineRunName(projectID, "uid-l2"))
	require.NoError(t, err)
	require.Equal(t, digestL2, gotL2.GetImageDigest())
}
