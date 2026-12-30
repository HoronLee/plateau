package data

import (
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	devopsv1 "github.com/HoronLee/plateau/api/gen/go/plateau/devops/v1"
	k8spb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/k8s/v1"
	"github.com/HoronLee/plateau/app/devops/service/internal/biz"
	conf "github.com/HoronLee/plateau/app/devops/service/internal/conf/gen"
	"github.com/HoronLee/plateau/infra/k8s"
	projectns "github.com/HoronLee/plateau/internal/ns"
	"github.com/stretchr/testify/require"
	tektonv1 "github.com/tektoncd/pipeline/pkg/apis/pipeline/v1"
	"google.golang.org/protobuf/proto"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"knative.dev/pkg/apis"
)

func TestWatchPipelineRunLogsLiveStreamingAndTruncation(t *testing.T) {
	const projectID = "01a2643d-51fe-7d22-b818-23bddb9903a8"
	space, err := projectns.DevOpsCI.Get(t.Context(), newExecutionTestClient(t, projectID), projectID, "")
	require.NoError(t, err)
	ns := space.Name

	podObj := &corev1.Pod{
		TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Pod"},
		ObjectMeta: metav1.ObjectMeta{
			Name:      "ci-run-build-pod",
			Namespace: ns,
			UID:       "pod-uid",
			Labels: map[string]string{
				"tekton.dev/pipelineRun": "ci-run-12345",
				"tekton.dev/taskRun":     "ci-run-12345-build",
			},
			OwnerReferences: []metav1.OwnerReference{{UID: types.UID("tr-build-uid")}},
		},
		Spec: corev1.PodSpec{
			Containers: []corev1.Container{
				{Name: "step-prepare"},
				{Name: "step-compile"},
			},
		},
		Status: corev1.PodStatus{
			Phase: corev1.PodRunning,
			ContainerStatuses: []corev1.ContainerStatus{
				{Name: "step-prepare", State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 0}}},
				{Name: "step-compile", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}},
			},
		},
	}

	var prunePod atomic.Bool
	// Serve real Kubernetes core/v1 Secrets (for k8s.Pool informer) + Pod Get + Pod Logs.
	k8sSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasPrefix(r.URL.Path, "/api/v1/namespaces/plateau/secrets"):
			if r.URL.Query().Get("watch") == "true" {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, `{"type":"BOOKMARK","object":{"apiVersion":"v1","kind":"Secret","metadata":{"resourceVersion":"1","annotations":{"k8s.io/initial-events-end":"true"}}}}`+"\n")
				if fl, ok := w.(http.Flusher); ok {
					fl.Flush()
				}
				return
			}
			_ = json.NewEncoder(w).Encode(corev1.SecretList{
				TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "SecretList"},
				ListMeta: metav1.ListMeta{ResourceVersion: "1"},
			})
		case r.URL.Path == "/api/v1/namespaces/"+ns:
			_ = json.NewEncoder(w).Encode(space)
		case r.URL.Path == "/api/v1/namespaces/"+ns+"/pods/ci-run-build-pod":
			if prunePod.Load() {
				w.WriteHeader(http.StatusNotFound)
				_ = json.NewEncoder(w).Encode(metav1.Status{Status: "Failure", Reason: metav1.StatusReasonNotFound, Code: 404})
				return
			}
			_ = json.NewEncoder(w).Encode(podObj)
		case r.URL.Path == "/api/v1/namespaces/"+ns+"/pods/ci-run-build-pod/log":
			if prunePod.Load() {
				w.WriteHeader(http.StatusNotFound)
				_ = json.NewEncoder(w).Encode(metav1.Status{Status: "Failure", Reason: metav1.StatusReasonNotFound, Code: 404})
				return
			}
			w.Header().Set("Content-Type", "text/plain")
			switch r.URL.Query().Get("container") {
			case "step-prepare":
				_, _ = w.Write([]byte("prep line 1\nprep line 2\n"))
			case "step-compile":
				if r.URL.Query().Get("tailLines") == "1" {
					_, _ = w.Write([]byte("compile tail line\n"))
					return
				}
				_, _ = w.Write([]byte("\x1b[32mcompile ok\x1b[0m\ndone\n"))
			default:
				http.NotFound(w, r)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(k8sSrv.Close)

	livePR := &tektonv1.PipelineRun{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "ci-run-12345",
			Namespace: ns,
			UID:       types.UID("pr-live-uid"),
			Annotations: map[string]string{
				"results.tekton.dev/result": ns + "/results/pr-live-uid",
			},
		},
		Status: tektonv1.PipelineRunStatus{
			PipelineRunStatusFields: tektonv1.PipelineRunStatusFields{
				StartTime: mustTestTimePtr(t, "2026-12-25T11:00:00Z"),
				ChildReferences: []tektonv1.ChildStatusReference{
					{Name: "ci-run-12345-build", PipelineTaskName: "build"},
				},
			},
		},
	}
	livePR.Status.SetCondition(&apis.Condition{Type: apis.ConditionSucceeded, Status: corev1.ConditionUnknown, Reason: "Running"})

	liveTR := &tektonv1.TaskRun{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "ci-run-12345-build",
			Namespace: ns,
			UID:       types.UID("tr-build-uid"),
			Labels: map[string]string{
				"tekton.dev/pipelineRun":  "ci-run-12345",
				"tekton.dev/pipelineTask": "build",
			},
			OwnerReferences: []metav1.OwnerReference{{UID: types.UID("pr-live-uid")}},
			Annotations: map[string]string{
				"results.tekton.dev/log": ns + "/results/pr-live-uid/logs/log-fallback-uid",
			},
		},
		Status: tektonv1.TaskRunStatus{
			TaskRunStatusFields: tektonv1.TaskRunStatusFields{
				PodName:   "ci-run-build-pod",
				StartTime: mustTestTimePtr(t, "2026-12-25T11:00:01Z"),
				Steps: []tektonv1.StepState{
					{Name: "prepare", Container: "step-prepare"},
					{Name: "compile", Container: "step-compile"},
				},
			},
		},
	}

	bPR, _ := json.Marshal(livePR)
	bTR, _ := json.Marshal(liveTR)
	resultsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/apis/results.tekton.dev/v1alpha2/parents/" + ns + "/results/pr-live-uid/records":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"records": []map[string]any{
					{"name": ns + "/results/pr-live-uid/records/pr-live-uid", "uid": "pr-live-uid", "data": map[string]any{"type": "tekton.dev/v1.PipelineRun", "value": base64.StdEncoding.EncodeToString(bPR)}},
					{"name": ns + "/results/pr-live-uid/records/tr-build-uid", "uid": "tr-build-uid", "data": map[string]any{"type": "tekton.dev/v1.TaskRun", "value": base64.StdEncoding.EncodeToString(bTR)}},
				},
			})
		case "/apis/results.tekton.dev/v1alpha2/parents/" + ns + "/results/pr-live-uid/logs/log-fallback-uid":
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte("[step-prepare] fallback prep\n[compile] fallback compile\n"))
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

	realClient, err := kubernetes.NewForConfig(&rest.Config{Host: k8sSrv.URL})
	require.NoError(t, err)
	pool, cleanup, err := k8s.NewPool(
		t.Context(),
		&k8spb.Cluster{Namespace: proto.String("plateau"), LocalFallback: proto.Bool(true)},
		nil,
		k8s.WithManagementClient(realClient),
	)
	require.NoError(t, err)
	t.Cleanup(cleanup)

	cl := newTestDevOpsScheme(t).WithObjects(livePR, liveTR, tlsSecret).Build()
	d, err := NewData(pool, cl, &conf.Devops{TektonResultsUrl: proto.String(resultsSrv.URL)}, nil)
	require.NoError(t, err)
	rcRepo, _ := NewRepoConnRepo(d)
	appRepo, _ := NewApplicationRepo(d)
	pipeRepo, _ := NewPipelineRepo(d, rcRepo, appRepo)
	resultsClient, _ := NewTektonResultsClient(d)
	runRepo, _ := NewPipelineRunRepo(d, resultsClient, pipeRepo)

	// 1. Live multi-step ordered stream.
	var chunks []*devopsv1.WatchPipelineRunLogsResponse
	err = runRepo.WatchPipelineRunLogs(
		t.Context(),
		devopsv1.NewPipelineRunName(projectID, "pr-live-uid"),
		biz.PipelineRunLogQuery{TaskName: "build"},
		nil,
		func(resp *devopsv1.WatchPipelineRunLogsResponse) error {
			chunks = append(chunks, resp)
			return nil
		},
	)
	require.NoError(t, err)
	require.NotEmpty(t, chunks)
	require.True(t, chunks[len(chunks)-1].GetEof())
	require.Equal(t, devopsv1.PipelineRunStorageSource_PIPELINE_RUN_STORAGE_SOURCE_LIVE, chunks[len(chunks)-1].GetStorageSource())

	byStep := map[string][]string{}
	for _, ch := range chunks {
		if len(ch.GetLines()) > 0 {
			byStep[ch.GetStepName()] = append(byStep[ch.GetStepName()], ch.GetLines()...)
		}
	}
	require.Equal(t, []string{"prep line 1", "prep line 2"}, byStep["prepare"])
	require.Equal(t, []string{"\x1b[32mcompile ok\x1b[0m", "done"}, byStep["compile"])

	// 2. Single-step stream using task_run_name + tail_lines.
	chunks = nil
	err = runRepo.WatchPipelineRunLogs(
		t.Context(),
		devopsv1.NewPipelineRunName(projectID, "ci-run-12345"),
		biz.PipelineRunLogQuery{TaskName: "ci-run-12345-build", StepName: "compile", TailLines: 1},
		nil,
		func(resp *devopsv1.WatchPipelineRunLogsResponse) error {
			chunks = append(chunks, resp)
			return nil
		},
	)
	require.NoError(t, err)
	var singleLines []string
	for _, ch := range chunks {
		singleLines = append(singleLines, ch.GetLines()...)
	}
	require.Equal(t, []string{"compile tail line"}, singleLines)

	// 3. When Pod is pruned (404), WatchPipelineRunLogs seamlessly falls back to Tekton Results / S3.
	prunePod.Store(true)
	chunks = nil
	err = runRepo.WatchPipelineRunLogs(
		t.Context(),
		devopsv1.NewPipelineRunName(projectID, "pr-live-uid"),
		biz.PipelineRunLogQuery{TaskName: "build"},
		nil,
		func(resp *devopsv1.WatchPipelineRunLogsResponse) error {
			chunks = append(chunks, resp)
			return nil
		},
	)
	require.NoError(t, err)
	require.NotEmpty(t, chunks)
	require.True(t, chunks[len(chunks)-1].GetEof())
	require.Equal(t, devopsv1.PipelineRunStorageSource_PIPELINE_RUN_STORAGE_SOURCE_ARCHIVED, chunks[len(chunks)-1].GetStorageSource())

	byStep = map[string][]string{}
	for _, ch := range chunks {
		if len(ch.GetLines()) > 0 {
			byStep[ch.GetStepName()] = append(byStep[ch.GetStepName()], ch.GetLines()...)
		}
	}
	require.Equal(t, []string{"fallback prep"}, byStep["prepare"])
	require.Equal(t, []string{"fallback compile"}, byStep["compile"])

	// The parent may still be live when the TaskRun itself has been removed.
	require.NoError(t, cl.Delete(t.Context(), liveTR))
	var archived []string
	err = runRepo.WatchPipelineRunLogs(t.Context(), devopsv1.NewPipelineRunName(projectID, "pr-live-uid"),
		biz.PipelineRunLogQuery{TaskName: "build", StepName: "compile"}, nil,
		func(resp *devopsv1.WatchPipelineRunLogsResponse) error {
			require.Equal(t, devopsv1.PipelineRunStorageSource_PIPELINE_RUN_STORAGE_SOURCE_ARCHIVED, resp.GetStorageSource())
			archived = append(archived, resp.GetLines()...)
			return nil
		})
	require.NoError(t, err)
	require.Equal(t, []string{"fallback compile"}, archived)
}

func TestWatchPipelineRunLogsArchivedDemuxSkippedAndRecordLogLookup(t *testing.T) {
	const projectID = "01a2643d-51fe-7d22-b818-23bddb9903a8"
	ns, err := projectns.DevOpsCI.Name(projectID)
	require.NoError(t, err)

	archivedPR := map[string]any{
		"apiVersion": "tekton.dev/v1",
		"kind":       "PipelineRun",
		"metadata": map[string]any{
			"name":      "pr-arch-1",
			"namespace": ns,
			"uid":       "pr-arch-uid",
		},
		"status": map[string]any{
			"conditions": []any{map[string]any{"type": "Succeeded", "status": "False", "reason": "Failed"}},
			"skippedTasks": []any{
				map[string]any{"name": "skip-me", "reason": "When Expressions evaluated to false"},
			},
			"childReferences": []any{
				map[string]any{"name": "pr-arch-1-build", "pipelineTaskName": "build"},
			},
		},
	}
	// TaskRun deliberately has NO results.tekton.dev/log annotation to verify Log record fallback resolution.
	archivedTR := map[string]any{
		"apiVersion": "tekton.dev/v1",
		"kind":       "TaskRun",
		"metadata": map[string]any{
			"name":            "pr-arch-1-build",
			"namespace":       ns,
			"uid":             "tr-arch-uid",
			"ownerReferences": []any{map[string]any{"uid": "pr-arch-uid"}},
		},
		"status": map[string]any{
			"steps": []any{
				map[string]any{"name": "clone", "container": "step-clone"},
				map[string]any{"name": "compile", "container": "step-compile"},
			},
		},
	}
	logRecordPayload := map[string]any{
		"name": ns + "/results/pr-arch-uid/logs/log-record-uid",
		"uid":  "log-record-uid",
		"spec": map[string]any{
			"resource": map[string]any{
				"kind": "TaskRun",
				"name": "pr-arch-1-build",
				"uid":  "tr-arch-uid",
			},
		},
	}

	bPR, _ := json.Marshal(archivedPR)
	bTR, _ := json.Marshal(archivedTR)
	bLog, _ := json.Marshal(logRecordPayload)

	rawLogBody := strings.Join([]string{
		"[step-clone] cloning repository",
		"[2026-12-25] continuation line with date bracket",
		"[INFO] continuation line with uppercase bracket",
		"[compile] building binary",
		"[compile] exit code: 42",
	}, "\n") + "\n"

	resultsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/apis/results.tekton.dev/v1alpha2/parents/" + ns + "/results/pr-arch-uid/records/pr-arch-uid":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"name": ns + "/results/pr-arch-uid/records/pr-arch-uid",
				"uid":  "pr-arch-uid",
				"data": map[string]any{"type": "tekton.dev/v1.PipelineRun", "value": base64.StdEncoding.EncodeToString(bPR)},
			})
		case "/apis/results.tekton.dev/v1alpha2/parents/" + ns + "/results/pr-arch-uid/records":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"records": []map[string]any{
					{"name": ns + "/results/pr-arch-uid/records/pr-arch-uid", "uid": "pr-arch-uid", "data": map[string]any{"type": "tekton.dev/v1.PipelineRun", "value": base64.StdEncoding.EncodeToString(bPR)}},
					{"name": ns + "/results/pr-arch-uid/records/tr-arch-uid", "uid": "tr-arch-uid", "data": map[string]any{"type": "tekton.dev/v1.TaskRun", "value": base64.StdEncoding.EncodeToString(bTR)}},
					{"name": ns + "/results/pr-arch-uid/records/log-record-uid", "uid": "log-record-uid", "data": map[string]any{"type": "results.tekton.dev/v1alpha2.Log", "value": base64.StdEncoding.EncodeToString(bLog)}},
				},
			})
		case "/apis/results.tekton.dev/v1alpha2/parents/" + ns + "/results/pr-arch-uid/logs/log-record-uid":
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte(rawLogBody))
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

	// 1. Demux archived log lines across steps while preserving timestamp/level brackets inside step content.
	var chunks []*devopsv1.WatchPipelineRunLogsResponse
	err = runRepo.WatchPipelineRunLogs(
		t.Context(),
		devopsv1.NewPipelineRunName(projectID, "pr-arch-uid"),
		biz.PipelineRunLogQuery{TaskName: "build"},
		nil,
		func(resp *devopsv1.WatchPipelineRunLogsResponse) error {
			chunks = append(chunks, resp)
			return nil
		},
	)
	require.NoError(t, err)
	require.True(t, chunks[len(chunks)-1].GetEof())

	byStep := map[string][]string{}
	for _, ch := range chunks {
		if len(ch.GetLines()) > 0 {
			byStep[ch.GetStepName()] = append(byStep[ch.GetStepName()], ch.GetLines()...)
		}
	}
	require.Equal(t, []string{
		"cloning repository",
		"[2026-12-25] continuation line with date bracket",
		"[INFO] continuation line with uppercase bracket",
	}, byStep["clone"])
	require.Equal(t, []string{"building binary", "exit code: 42"}, byStep["compile"])

	// 2. TailLines on archived single step returns only the last N lines.
	chunks = nil
	err = runRepo.WatchPipelineRunLogs(
		t.Context(),
		devopsv1.NewPipelineRunName(projectID, "pr-arch-uid"),
		biz.PipelineRunLogQuery{TaskName: "build", StepName: "compile", TailLines: 1},
		nil,
		func(resp *devopsv1.WatchPipelineRunLogsResponse) error {
			chunks = append(chunks, resp)
			return nil
		},
	)
	require.NoError(t, err)
	var tailed []string
	for _, ch := range chunks {
		tailed = append(tailed, ch.GetLines()...)
	}
	require.Equal(t, []string{"exit code: 42"}, tailed)

	// 3. Skipped task emits clean EOF without 404.
	chunks = nil
	err = runRepo.WatchPipelineRunLogs(
		t.Context(),
		devopsv1.NewPipelineRunName(projectID, "pr-arch-uid"),
		biz.PipelineRunLogQuery{TaskName: "skip-me"},
		nil,
		func(resp *devopsv1.WatchPipelineRunLogsResponse) error {
			chunks = append(chunks, resp)
			return nil
		},
	)
	require.NoError(t, err)
	require.Len(t, chunks, 1)
	require.True(t, chunks[0].GetEof())
	require.Empty(t, chunks[0].GetLines())
}

func TestDemuxAndEmitArchivedLogTruncatesAtSafetyCap(t *testing.T) {
	// Generate a >8 MiB single-step log without prefixes and verify truncation flag is emitted cleanly.
	line := strings.Repeat("x", 1023) + "\n"
	oversized := strings.Repeat(line, (maxStepLogBytes/1024)+32)

	var chunks []*devopsv1.WatchPipelineRunLogsResponse
	err := demuxAndEmitArchivedLog(
		t.Context(),
		strings.NewReader(oversized),
		"build",
		"",
		0,
		[]string{"only-step"},
		func(resp *devopsv1.WatchPipelineRunLogsResponse) error {
			chunks = append(chunks, resp)
			return nil
		},
	)
	require.NoError(t, err)
	require.NotEmpty(t, chunks)
	last := chunks[len(chunks)-1]
	require.True(t, last.GetEof())
	require.True(t, last.GetTruncated())
	require.Equal(t, "only-step", chunks[0].GetStepName())
}
