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
	"github.com/HoronLee/plateau/infra/k8s"
	"github.com/HoronLee/plateau/internal/ns"
	"github.com/stretchr/testify/require"
	tektonv1 "github.com/tektoncd/pipeline/pkg/apis/pipeline/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/selection"
	"k8s.io/apimachinery/pkg/types"
	"knative.dev/pkg/apis"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func newTestDevOpsScheme(t *testing.T) *fake.ClientBuilder {
	t.Helper()
	scheme, err := NewScheme()
	require.NoError(t, err)
	return fake.NewClientBuilder().WithScheme(scheme)
}

func mustTestTime(t *testing.T, raw string) metav1.Time {
	t.Helper()
	parsed, err := time.Parse(time.RFC3339, raw)
	require.NoError(t, err)
	return metav1.NewTime(parsed)
}

func mustTestTimePtr(t *testing.T, raw string) *metav1.Time {
	ts := mustTestTime(t, raw)
	return &ts
}

func TestPipelineRunDetailTopologyDiagnosticsAndSanitization(t *testing.T) {
	const projectID = "01a2643d-51fe-7d22-b818-23bddb9903a8"
	ns, err := ns.DevOpsCI.Name(projectID)
	require.NoError(t, err)

	livePR := &tektonv1.PipelineRun{
		ObjectMeta: metav1.ObjectMeta{
			Name:              "api-ci-abc12",
			Namespace:         ns,
			UID:               types.UID("uid-run-complex"),
			CreationTimestamp: mustTestTime(t, "2026-12-25T10:00:00Z"),
			Annotations: map[string]string{
				"pipelinesascode.tekton.dev/original-prname": "api-ci",
			},
		},
		Status: tektonv1.PipelineRunStatus{
			PipelineRunStatusFields: tektonv1.PipelineRunStatusFields{
				StartTime:      mustTestTimePtr(t, "2026-12-25T10:00:01Z"),
				CompletionTime: mustTestTimePtr(t, "2026-12-25T10:02:00Z"),
				ChildReferences: []tektonv1.ChildStatusReference{
					{Name: "api-ci-abc12-fetch", PipelineTaskName: "fetch"},
					{Name: "api-ci-abc12-lint", PipelineTaskName: "lint"},
					{Name: "api-ci-abc12-test", PipelineTaskName: "test"},
					{Name: "api-ci-abc12-notify", PipelineTaskName: "notify"},
				},
				SkippedTasks: []tektonv1.SkippedTask{
					{
						Name:   "tag-only",
						Reason: tektonv1.WhenExpressionsSkip,
						WhenExpressions: []tektonv1.WhenExpression{
							{Input: "main", Operator: selection.In, Values: []string{"tags/*"}},
						},
					},
					{
						Name:   "build",
						Reason: tektonv1.StoppingSkip,
					},
				},
				PipelineSpec: &tektonv1.PipelineSpec{
					Tasks: []tektonv1.PipelineTask{
						{Name: "fetch", DisplayName: "拉取代码"},
						{Name: "lint", RunAfter: []string{"fetch"}},
						{
							Name: "test",
							Params: tektonv1.Params{
								{Name: "sha", Value: tektonv1.ParamValue{Type: tektonv1.ParamTypeString, StringVal: "$(tasks.fetch.results.commit)"}},
							},
						},
						{Name: "tag-only", RunAfter: []string{"fetch"}},
						{Name: "build", RunAfter: []string{"lint", "test"}},
					},
					Finally: []tektonv1.PipelineTask{
						{Name: "notify"},
					},
				},
			},
		},
	}
	livePR.Status.SetCondition(&apis.Condition{
		Type:    apis.ConditionSucceeded,
		Status:  corev1.ConditionFalse,
		Reason:  "Failed",
		Message: "failed in " + ns + "/api-ci-abc12-test-pod using Secret devops-repo-build and ServiceAccount build-bot in plateau",
	})

	// Stale TaskRun from an older rerun with the same label but different ownerReference UID must be ignored.
	staleTR := &tektonv1.TaskRun{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "api-ci-abc12-stale-build",
			Namespace: ns,
			UID:       types.UID("tr-stale"),
			Labels: map[string]string{
				"tekton.dev/pipelineRun":  "api-ci-abc12",
				"tekton.dev/pipelineTask": "build",
			},
			OwnerReferences: []metav1.OwnerReference{{UID: types.UID("uid-older-run"), Name: "api-ci-abc12", Kind: "PipelineRun"}},
		},
	}
	staleTR.Status.SetCondition(&apis.Condition{Type: apis.ConditionSucceeded, Status: corev1.ConditionTrue, Reason: "Succeeded"})

	trFetch := &tektonv1.TaskRun{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "api-ci-abc12-fetch",
			Namespace: ns,
			UID:       types.UID("tr-fetch"),
			Labels: map[string]string{
				"tekton.dev/pipelineRun":  "api-ci-abc12",
				"tekton.dev/pipelineTask": "fetch",
			},
			OwnerReferences: []metav1.OwnerReference{{UID: types.UID("uid-run-complex")}},
		},
		Status: tektonv1.TaskRunStatus{
			TaskRunStatusFields: tektonv1.TaskRunStatusFields{
				StartTime:      mustTestTimePtr(t, "2026-12-25T10:00:02Z"),
				CompletionTime: mustTestTimePtr(t, "2026-12-25T10:00:10Z"),
				Steps: []tektonv1.StepState{
					{
						Name:      "clone",
						Container: "step-clone",
						ContainerState: corev1.ContainerState{
							Terminated: &corev1.ContainerStateTerminated{
								ExitCode:   0,
								Reason:     "Completed",
								StartedAt:  mustTestTime(t, "2026-12-25T10:00:02Z"),
								FinishedAt: mustTestTime(t, "2026-12-25T10:00:10Z"),
							},
						},
					},
				},
			},
		},
	}
	trFetch.Status.SetCondition(&apis.Condition{Type: apis.ConditionSucceeded, Status: corev1.ConditionTrue, Reason: "Succeeded"})

	// lint failed with OOMKilled (137).
	trLint := &tektonv1.TaskRun{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "api-ci-abc12-lint",
			Namespace: ns,
			UID:       types.UID("tr-lint"),
			Labels: map[string]string{
				"tekton.dev/pipelineRun":  "api-ci-abc12",
				"tekton.dev/pipelineTask": "lint",
			},
			OwnerReferences: []metav1.OwnerReference{{UID: types.UID("uid-run-complex")}},
		},
		Status: tektonv1.TaskRunStatus{
			TaskRunStatusFields: tektonv1.TaskRunStatusFields{
				StartTime:      mustTestTimePtr(t, "2026-12-25T10:00:11Z"),
				CompletionTime: mustTestTimePtr(t, "2026-12-25T10:00:25Z"),
				Steps: []tektonv1.StepState{
					{
						Name:      "golangci",
						Container: "step-golangci",
						ContainerState: corev1.ContainerState{
							Terminated: &corev1.ContainerStateTerminated{
								ExitCode:   137,
								Reason:     "OOMKilled",
								StartedAt:  mustTestTime(t, "2026-12-25T10:00:11Z"),
								FinishedAt: mustTestTime(t, "2026-12-25T10:00:25Z"),
							},
						},
					},
				},
			},
		},
	}
	trLint.Status.SetCondition(&apis.Condition{
		Type:    apis.ConditionSucceeded,
		Status:  corev1.ConditionFalse,
		Reason:  "Failed",
		Message: "step-golangci failed in " + ns + "/api-ci-abc12-lint-pod",
	})

	// test failed before start with ImagePullBackOff on Pod (and empty TaskRun.status.steps to test Pod fallback).
	trTest := &tektonv1.TaskRun{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "api-ci-abc12-test",
			Namespace: ns,
			UID:       types.UID("tr-test"),
			Labels: map[string]string{
				"tekton.dev/pipelineRun":  "api-ci-abc12",
				"tekton.dev/pipelineTask": "test",
			},
			OwnerReferences: []metav1.OwnerReference{{UID: types.UID("uid-run-complex")}},
		},
		Status: tektonv1.TaskRunStatus{
			TaskRunStatusFields: tektonv1.TaskRunStatusFields{
				PodName:   "api-ci-abc12-test-pod",
				StartTime: mustTestTimePtr(t, "2026-12-25T10:00:11Z"),
			},
		},
	}
	trTest.Status.SetCondition(&apis.Condition{
		Type:    apis.ConditionSucceeded,
		Status:  corev1.ConditionFalse,
		Reason:  "Failed",
		Message: "pod api-ci-abc12-test-pod using ServiceAccount default and PVC ws-1 failed",
	})
	podTest := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "api-ci-abc12-test-pod",
			Namespace: ns,
			Labels:    map[string]string{"tekton.dev/pipelineRun": "api-ci-abc12", "tekton.dev/taskRun": "api-ci-abc12-test"},
		},
		Spec: corev1.PodSpec{
			Containers: []corev1.Container{{Name: "step-go-test"}},
		},
		Status: corev1.PodStatus{
			ContainerStatuses: []corev1.ContainerStatus{{
				Name: "step-go-test",
				State: corev1.ContainerState{
					Waiting: &corev1.ContainerStateWaiting{
						Reason:  "ImagePullBackOff",
						Message: "Back-off pulling image bad.example/nope:latest",
					},
				},
			}},
		},
	}

	trNotify := &tektonv1.TaskRun{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "api-ci-abc12-notify",
			Namespace: ns,
			UID:       types.UID("tr-notify"),
			Labels: map[string]string{
				"tekton.dev/pipelineRun":  "api-ci-abc12",
				"tekton.dev/pipelineTask": "notify",
			},
			OwnerReferences: []metav1.OwnerReference{{UID: types.UID("uid-run-complex")}},
		},
		Status: tektonv1.TaskRunStatus{
			TaskRunStatusFields: tektonv1.TaskRunStatusFields{
				StartTime:      mustTestTimePtr(t, "2026-12-25T10:01:50Z"),
				CompletionTime: mustTestTimePtr(t, "2026-12-25T10:01:55Z"),
				Steps: []tektonv1.StepState{
					{
						Name:      "send",
						Container: "step-send",
						ContainerState: corev1.ContainerState{
							Terminated: &corev1.ContainerStateTerminated{
								ExitCode: 0,
								Reason:   "Completed",
							},
						},
					},
				},
			},
		},
	}
	trNotify.Status.SetCondition(&apis.Condition{Type: apis.ConditionSucceeded, Status: corev1.ConditionTrue, Reason: "Succeeded"})

	pool, cleanup, err := k8s.NewPool(
		t.Context(),
		&k8spb.Cluster{Namespace: proto.String("plateau"), LocalFallback: proto.Bool(true)},
		nil,
		k8s.WithManagementClient(newExecutionTestClient(t, projectID)),
	)
	require.NoError(t, err)
	t.Cleanup(cleanup)

	cl := newTestDevOpsScheme(t).
		WithObjects(livePR, staleTR, trFetch, trLint, trTest, trNotify, podTest).
		Build()

	d, err := NewData(pool, cl, &conf.Devops{}, nil)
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

	// ListPipelineRuns stays lightweight (no tasks populated).
	listOut, err := runRepo.ListPipelineRuns(t.Context(), projectID)
	require.NoError(t, err)
	require.Len(t, listOut.Items, 1)
	require.False(t, listOut.Items[0].GetTopologyAvailable())
	require.Empty(t, listOut.Items[0].GetTasks())
	require.NotContains(t, listOut.Items[0].GetStatusMessage(), ns)
	require.Contains(t, listOut.Items[0].GetStatusMessage(), "failed")

	// GetPipelineRun accepts Kubernetes name (Forgejo back-link) and canonicalizes Name to immutable UID.
	got, err := runRepo.GetPipelineRun(t.Context(), devopsv1.NewPipelineRunName(projectID, "api-ci-abc12"))
	require.NoError(t, err)
	require.Equal(t, "projects/"+projectID+"/pipelineRuns/uid-run-complex", got.GetName())
	require.Equal(t, "uid-run-complex", got.GetUid())
	require.True(t, got.GetTopologyAvailable())
	require.Len(t, got.GetTasks(), 6)

	byName := make(map[string]*devopsv1.PipelineTaskRun, len(got.GetTasks()))
	for _, task := range got.GetTasks() {
		byName[task.GetTaskName()] = task
	}

	// Implicit $(tasks.fetch.results.commit) dependency extracted for test.
	require.Equal(t, []string{"fetch"}, byName["test"].GetRunAfter())
	require.Equal(t, "ImagePullBackOff", byName["test"].GetStatusReason())
	require.Len(t, byName["test"].GetSteps(), 1)
	require.Equal(t, "go-test", byName["test"].GetSteps()[0].GetStepName())

	// OOMKilled exit_code 137 preserved on lint.
	require.Equal(t, devopsv1.PipelineTaskState_PIPELINE_TASK_STATE_FAILED, byName["lint"].GetState())
	require.Equal(t, "OOMKilled", byName["lint"].GetStatusReason())
	require.Len(t, byName["lint"].GetSteps(), 1)
	require.NotNil(t, byName["lint"].GetSteps()[0].ExitCode)
	require.Equal(t, int32(137), *byName["lint"].GetSteps()[0].ExitCode)
	require.Equal(t, "OOMKilled", byName["lint"].GetSteps()[0].GetTerminationReason())

	// WhenExpressions skipped task.
	require.Equal(t, devopsv1.PipelineTaskState_PIPELINE_TASK_STATE_SKIPPED, byName["tag-only"].GetState())
	require.Equal(t, "WhenExpressions", byName["tag-only"].GetStatusReason())

	// Build was never started (staleTR ignored!) and marked UpstreamFailed because lint & test failed.
	require.Equal(t, devopsv1.PipelineTaskState_PIPELINE_TASK_STATE_SKIPPED, byName["build"].GetState())
	require.Equal(t, "UpstreamFailed", byName["build"].GetStatusReason())
	require.Empty(t, byName["build"].GetTaskRunName())

	// Finally task recorded with is_finally=true.
	require.True(t, byName["notify"].GetIsFinally())
	require.Equal(t, devopsv1.PipelineTaskState_PIPELINE_TASK_STATE_SUCCEEDED, byName["notify"].GetState())

	// No execution namespace or credential locator leaks into the response.
	rawJSON, err := protojson.Marshal(got)
	require.NoError(t, err)
	serialized := string(rawJSON)
	require.NotContains(t, serialized, ns)
	require.NotContains(t, serialized, "api-ci-abc12-test-pod")
	require.NotContains(t, serialized, "ServiceAccount")
	require.NotContains(t, serialized, "devops-repo-build")
	require.NotContains(t, serialized, "build-bot")
	require.NotContains(t, serialized, "plateau")
	require.NotContains(t, serialized, "PVC")
	require.NotContains(t, serialized, `"step-`)
}

func TestPipelineRunDetailArchivedK8sNameNewestAndNoTopologyFallback(t *testing.T) {
	const projectID = "01a2643d-51fe-7d22-b818-23bddb9903a8"
	ns, err := ns.DevOpsCI.Name(projectID)
	require.NoError(t, err)

	// Two archived PipelineRuns share the same k8s_name; newer creationTimestamp must win.
	olderPR := map[string]any{
		"apiVersion": "tekton.dev/v1",
		"kind":       "PipelineRun",
		"metadata": map[string]any{
			"name":              "same-name-run",
			"namespace":         ns,
			"uid":               "uid-old",
			"creationTimestamp": "2026-12-24T01:00:00Z",
		},
		"status": map[string]any{
			"conditions": []any{map[string]any{"type": "Succeeded", "status": "True", "reason": "Succeeded"}},
		},
	}
	newerPR := map[string]any{
		"apiVersion": "tekton.dev/v1",
		"kind":       "PipelineRun",
		"metadata": map[string]any{
			"name":              "same-name-run",
			"namespace":         ns,
			"uid":               "uid-new",
			"creationTimestamp": "2026-12-25T05:00:00Z",
			"annotations": map[string]any{
				"results.tekton.dev/result": ns + "/results/result-new",
			},
		},
		// No pipelineSpec -> topology_available must degrade cleanly to false with flat observed TaskRuns.
		"status": map[string]any{
			"conditions": []any{map[string]any{"type": "Succeeded", "status": "True", "reason": "Succeeded"}},
			"childReferences": []any{
				map[string]any{"name": "same-name-run-b", "pipelineTaskName": "step-b"},
				map[string]any{"name": "same-name-run-a", "pipelineTaskName": "step-a"},
			},
		},
	}
	trA := map[string]any{
		"apiVersion": "tekton.dev/v1",
		"kind":       "TaskRun",
		"metadata": map[string]any{
			"name":            "same-name-run-a",
			"namespace":       ns,
			"uid":             "tr-a",
			"ownerReferences": []any{map[string]any{"uid": "uid-new"}},
		},
		"status": map[string]any{
			"startTime":      "2026-12-25T05:00:02Z",
			"completionTime": "2026-12-25T05:00:05Z",
			"conditions":     []any{map[string]any{"type": "Succeeded", "status": "True", "reason": "Succeeded"}},
		},
	}
	trB := map[string]any{
		"apiVersion": "tekton.dev/v1",
		"kind":       "TaskRun",
		"metadata": map[string]any{
			"name":            "same-name-run-b",
			"namespace":       ns,
			"uid":             "tr-b",
			"ownerReferences": []any{map[string]any{"uid": "uid-new"}},
		},
		"status": map[string]any{
			"startTime":      "2026-12-25T05:00:06Z",
			"completionTime": "2026-12-25T05:00:10Z",
			"conditions":     []any{map[string]any{"type": "Succeeded", "status": "True", "reason": "Succeeded"}},
		},
	}

	bOld, _ := json.Marshal(olderPR)
	bNew, _ := json.Marshal(newerPR)
	bTrA, _ := json.Marshal(trA)
	bTrB, _ := json.Marshal(trB)

	resultsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/apis/results.tekton.dev/v1alpha2/parents/" + ns + "/results/-/records":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"records": []map[string]any{
					{"name": ns + "/results/uid-old/records/uid-old", "uid": "uid-old", "data": map[string]any{"type": "tekton.dev/v1.PipelineRun", "value": base64.StdEncoding.EncodeToString(bOld)}},
					{"name": ns + "/results/result-new/records/uid-new", "uid": "uid-new", "data": map[string]any{"type": "tekton.dev/v1.PipelineRun", "value": base64.StdEncoding.EncodeToString(bNew)}},
				},
			})
		case "/apis/results.tekton.dev/v1alpha2/parents/" + ns + "/results/result-new/records":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"records": []map[string]any{
					{"name": ns + "/results/result-new/records/uid-new", "uid": "uid-new", "data": map[string]any{"type": "tekton.dev/v1.PipelineRun", "value": base64.StdEncoding.EncodeToString(bNew)}},
					{"name": ns + "/results/result-new/records/tr-b", "uid": "tr-b", "data": map[string]any{"type": "tekton.dev/v1.TaskRun", "value": base64.StdEncoding.EncodeToString(bTrB)}},
					{"name": ns + "/results/result-new/records/tr-a", "uid": "tr-a", "data": map[string]any{"type": "tekton.dev/v1.TaskRun", "value": base64.StdEncoding.EncodeToString(bTrA)}},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(resultsSrv.Close)

	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: resultsSrv.Certificate().Raw})
	tlsSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "tekton-results-tls", Namespace: "tekton-pipelines"},
		Data:       map[string][]byte{"tls.crt": certPEM},
	}

	pool, cleanup, err := k8s.NewPool(
		t.Context(),
		&k8spb.Cluster{Namespace: proto.String("plateau"), LocalFallback: proto.Bool(true)},
		nil,
		k8s.WithManagementClient(newExecutionTestClient(t, projectID)),
	)
	require.NoError(t, err)
	t.Cleanup(cleanup)

	cl := newTestDevOpsScheme(t).WithObjects(tlsSecret).Build()
	d, err := NewData(pool, cl, &conf.Devops{TektonResultsUrl: proto.String(resultsSrv.URL)}, nil)
	require.NoError(t, err)
	rcRepo, _ := NewRepoConnRepo(d)
	appRepo, _ := NewApplicationRepo(d)
	pipeRepo, _ := NewPipelineRepo(d, rcRepo, appRepo)
	resultsClient, _ := NewTektonResultsClient(d)
	runRepo, _ := NewPipelineRunRepo(d, resultsClient, pipeRepo)

	got, err := runRepo.GetPipelineRun(t.Context(), devopsv1.NewPipelineRunName(projectID, "same-name-run"))
	require.NoError(t, err)
	require.Equal(t, "uid-new", got.GetUid())
	require.Equal(t, devopsv1.PipelineRunStorageSource_PIPELINE_RUN_STORAGE_SOURCE_ARCHIVED, got.GetStorageSource())
	require.False(t, got.GetTopologyAvailable())
	require.Len(t, got.GetTasks(), 2)
	// Sorted by startTime ascending when topology is unavailable.
	require.Equal(t, "step-a", got.GetTasks()[0].GetTaskName())
	require.Equal(t, "step-b", got.GetTasks()[1].GetTaskName())
}
