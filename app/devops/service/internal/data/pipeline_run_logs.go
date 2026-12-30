package data

import (
	"bufio"
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"time"

	devopsv1 "github.com/HoronLee/plateau/api/gen/go/plateau/devops/v1"
	"github.com/HoronLee/plateau/app/devops/service/internal/biz"
	tektonv1 "github.com/tektoncd/pipeline/pkg/apis/pipeline/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"knative.dev/pkg/apis"
)

const (
	maxStepLogBytes   = 8 << 20 // 8 MiB per step
	logBatchMaxLines  = 64
	logBatchFlushWait = 80 * time.Millisecond
	podWaitInterval   = time.Second
	keepAliveInterval = 20 * time.Second
)

var errLiveResourcePruned = errors.New("live tekton taskrun or pod pruned")

func (r *pipelineRunRepo) WatchPipelineRunLogs(
	ctx context.Context,
	name devopsv1.PipelineRunName,
	query biz.PipelineRunLogQuery,
	onWait func() error,
	send func(*devopsv1.WatchPipelineRunLogsResponse) error,
) error {
	ciNS, err := r.data.ciNamespace(ctx, name.Project)
	if err != nil {
		return err
	}
	if onWait == nil {
		onWait = func() error { return nil }
	}

	pr, source, err := r.resolvePipelineRunObject(ctx, ciNS, name.PipelineRun)
	if err != nil {
		return err
	}

	runState, _, _ := classifyPipelineRunState(pr.Status.GetCondition(apis.ConditionSucceeded), pr.Status.StartTime != nil)
	follow := source == devopsv1.PipelineRunStorageSource_PIPELINE_RUN_STORAGE_SOURCE_LIVE && isPipelineRunStateActive(runState)
	if query.Follow != nil {
		follow = *query.Follow
	}

	if source == devopsv1.PipelineRunStorageSource_PIPELINE_RUN_STORAGE_SOURCE_ARCHIVED {
		return r.streamArchivedTaskRunLogs(ctx, ciNS, pr, query, send)
	}

	if liveErr := r.watchLiveTaskRunLogs(ctx, ciNS, pr, query, follow, onWait, send); liveErr != nil {
		if errors.Is(liveErr, errLiveResourcePruned) {
			return r.streamArchivedTaskRunLogs(ctx, ciNS, pr, query, send)
		}
		return liveErr
	}
	return nil
}

func (r *pipelineRunRepo) watchLiveTaskRunLogs(
	ctx context.Context,
	ns string,
	pr *tektonv1.PipelineRun,
	query biz.PipelineRunLogQuery,
	follow bool,
	onWait func() error,
	send func(*devopsv1.WatchPipelineRunLogsResponse) error,
) error {
	coreClient := r.data.control

	tr, canonicalTaskName, skipped, err := r.waitForLiveTaskRun(ctx, ns, pr, query.TaskName, follow, onWait)
	if err != nil {
		return err
	}
	if skipped {
		return sendEOF(send, canonicalTaskName, query.StepName, devopsv1.PipelineRunStorageSource_PIPELINE_RUN_STORAGE_SOURCE_LIVE, false)
	}

	pod, err := r.waitForLiveTaskRunPod(ctx, coreClient, ns, pr, tr, follow, onWait)
	if err != nil {
		return err
	}
	if pod == nil {
		return sendEOF(send, canonicalTaskName, query.StepName, devopsv1.PipelineRunStorageSource_PIPELINE_RUN_STORAGE_SOURCE_LIVE, false)
	}

	steps, err := resolvePodStepNames(pod, query.StepName)
	if err != nil {
		return err
	}

	anySent, anyTruncated := false, false
	for _, stepName := range steps {
		containerName := "step-" + stepName
		ready, waitErr := waitForPodContainerReady(ctx, coreClient, pod, containerName, follow, onWait)
		if waitErr != nil {
			if errors.Is(waitErr, errLiveResourcePruned) {
				if !anySent {
					return errLiveResourcePruned
				}
				break
			}
			return waitErr
		}
		if !ready {
			continue
		}

		sent, truncated, streamErr := streamSinglePodContainerLog(
			ctx, coreClient, ns, pod.Name, containerName, canonicalTaskName, stepName, follow, query.TailLines, onWait, send,
		)
		anySent = anySent || sent
		anyTruncated = anyTruncated || truncated
		if streamErr != nil {
			if errors.Is(streamErr, errLiveResourcePruned) {
				if !anySent {
					return errLiveResourcePruned
				}
				break
			}
			return streamErr
		}
	}

	return sendEOF(send, canonicalTaskName, query.StepName, devopsv1.PipelineRunStorageSource_PIPELINE_RUN_STORAGE_SOURCE_LIVE, anyTruncated)
}

func (r *pipelineRunRepo) waitForLiveTaskRun(
	ctx context.Context,
	ns string,
	pr *tektonv1.PipelineRun,
	wantTask string,
	follow bool,
	onWait func() error,
) (*tektonv1.TaskRun, string, bool, error) {
	currentPR := pr
	for {
		taskRuns, err := r.listLiveTaskRunsForPipelineRun(ctx, ns, currentPR)
		if err != nil {
			return nil, "", false, err
		}
		children := childRefTaskNames(currentPR)
		if tr, canonical := matchTaskRunByQuery(taskRuns, children, wantTask); tr != nil {
			return tr, canonical, false, nil
		}
		// A recorded child with no remaining TaskRun is not a declaration
		// waiting to start. The Pruner may have removed it before the parent.
		for child, task := range children {
			if child == wantTask || task == wantTask {
				return nil, "", false, errLiveResourcePruned
			}
		}

		runState, _, _ := classifyPipelineRunState(currentPR.Status.GetCondition(apis.ConditionSucceeded), currentPR.Status.StartTime != nil)
		_, assembled := assemblePipelineRunTasks(ns, currentPR, runState, taskRuns, nil)
		idx := slices.IndexFunc(assembled, func(t *devopsv1.PipelineTaskRun) bool {
			return t.GetTaskName() == wantTask || (t.GetTaskRunName() != "" && t.GetTaskRunName() == wantTask)
		})
		if idx == -1 {
			return nil, "", false, biz.ErrNotFound
		}
		matchedDecl := assembled[idx]
		if matchedDecl.GetState() == devopsv1.PipelineTaskState_PIPELINE_TASK_STATE_SKIPPED || !follow || !isPipelineRunStateActive(runState) {
			return nil, matchedDecl.GetTaskName(), true, nil
		}

		if err := onWait(); err != nil {
			return nil, "", false, err
		}
		if err := sleepWithContext(ctx, podWaitInterval); err != nil {
			return nil, "", false, err
		}

		refreshed, source, err := r.resolvePipelineRunObject(ctx, ns, string(currentPR.UID))
		if err != nil {
			if errors.Is(err, biz.ErrNotFound) {
				return nil, "", false, errLiveResourcePruned
			}
			return nil, "", false, err
		}
		if source == devopsv1.PipelineRunStorageSource_PIPELINE_RUN_STORAGE_SOURCE_ARCHIVED {
			return nil, "", false, errLiveResourcePruned
		}
		currentPR = refreshed
	}
}

func (r *pipelineRunRepo) waitForLiveTaskRunPod(
	ctx context.Context,
	coreClient kubernetes.Interface,
	ns string,
	pr *tektonv1.PipelineRun,
	tr *tektonv1.TaskRun,
	follow bool,
	onWait func() error,
) (*corev1.Pod, error) {
	currentTR := tr
	for {
		if podName := currentTR.Status.PodName; podName != "" {
			pod, err := coreClient.CoreV1().Pods(ns).Get(ctx, podName, metav1.GetOptions{})
			if err == nil {
				if !podBelongsToTaskRun(pod, pr, currentTR) {
					return nil, biz.ErrNotFound
				}
				return pod, nil
			}
			if apierrors.IsNotFound(err) {
				return nil, errLiveResourcePruned
			}
			return nil, translateK8sError(err)
		}

		trState, _, _ := classifyTaskRunState(currentTR.Status.GetCondition(apis.ConditionSucceeded), currentTR.Status.StartTime != nil)
		if !follow || !isTaskStateActive(trState) {
			return nil, nil
		}
		if err := onWait(); err != nil {
			return nil, err
		}
		if err := sleepWithContext(ctx, podWaitInterval); err != nil {
			return nil, err
		}

		liveTRs, err := r.listLiveTaskRunsForPipelineRun(ctx, ns, pr)
		if err != nil {
			return nil, err
		}
		idx := slices.IndexFunc(liveTRs, func(item tektonv1.TaskRun) bool {
			return item.UID == currentTR.UID && item.Name == currentTR.Name
		})
		if idx == -1 {
			return nil, errLiveResourcePruned
		}
		next := liveTRs[idx]
		currentTR = &next
	}
}

func waitForPodContainerReady(
	ctx context.Context,
	coreClient kubernetes.Interface,
	target *corev1.Pod,
	containerName string,
	follow bool,
	onWait func() error,
) (bool, error) {
	for {
		pod, err := coreClient.CoreV1().Pods(target.Namespace).Get(ctx, target.Name, metav1.GetOptions{})
		if err != nil {
			if apierrors.IsNotFound(err) {
				return false, errLiveResourcePruned
			}
			return false, translateK8sError(err)
		}
		if pod.UID != target.UID {
			return false, errLiveResourcePruned
		}
		for _, cs := range pod.Status.ContainerStatuses {
			if cs.Name != containerName {
				continue
			}
			if cs.State.Running != nil || cs.State.Terminated != nil {
				return true, nil
			}
			if cs.State.Waiting != nil && isFatalContainerWaitingReason(cs.State.Waiting.Reason) {
				return false, nil
			}
		}
		for _, initCS := range pod.Status.InitContainerStatuses {
			if initCS.State.Waiting != nil && isFatalContainerWaitingReason(initCS.State.Waiting.Reason) {
				return false, nil
			}
		}
		if pod.Status.Phase == corev1.PodSucceeded || pod.Status.Phase == corev1.PodFailed || !follow {
			return false, nil
		}
		if err := onWait(); err != nil {
			return false, err
		}
		if err := sleepWithContext(ctx, podWaitInterval); err != nil {
			return false, err
		}
	}
}

type logLineEvent struct {
	line string
	err  error
}

func streamSinglePodContainerLog(
	ctx context.Context,
	coreClient kubernetes.Interface,
	ns, podName, containerName, taskName, stepName string,
	follow bool,
	tailLines int32,
	onWait func() error,
	send func(*devopsv1.WatchPipelineRunLogsResponse) error,
) (sent bool, truncated bool, err error) {
	opts := &corev1.PodLogOptions{Container: containerName, Follow: follow}
	if tailLines > 0 {
		tl := int64(tailLines)
		opts.TailLines = &tl
	}

	rc, openErr := coreClient.CoreV1().Pods(ns).GetLogs(podName, opts).Stream(ctx)
	if openErr != nil {
		switch {
		case apierrors.IsNotFound(openErr):
			return false, false, errLiveResourcePruned
		case apierrors.IsBadRequest(openErr):
			return false, false, nil
		case ctx.Err() != nil:
			return false, false, ctx.Err()
		default:
			return false, false, translateK8sError(openErr)
		}
	}
	defer func() { _ = rc.Close() }()

	lineCh := make(chan logLineEvent, logBatchMaxLines)
	go func() {
		defer close(lineCh)
		reader := bufio.NewReaderSize(rc, 32*1024)
		for {
			line, readErr := readLineUnbounded(reader)
			if line != "" || readErr == nil {
				select {
				case lineCh <- logLineEvent{line: line}:
				case <-ctx.Done():
					return
				}
			}
			if readErr != nil {
				if !errors.Is(readErr, io.EOF) {
					select {
					case lineCh <- logLineEvent{err: readErr}:
					case <-ctx.Done():
					}
				}
				return
			}
		}
	}()

	flushTicker := time.NewTicker(logBatchFlushWait)
	defer flushTicker.Stop()
	pingTicker := time.NewTicker(keepAliveInterval)
	defer pingTicker.Stop()

	batch := make([]string, 0, logBatchMaxLines)
	var totalBytes int64
	flush := func(isTruncated bool) error {
		if len(batch) == 0 && !isTruncated {
			return nil
		}
		chunk := &devopsv1.WatchPipelineRunLogsResponse{
			TaskName:      taskName,
			StepName:      stepName,
			Lines:         slices.Clone(batch),
			StorageSource: devopsv1.PipelineRunStorageSource_PIPELINE_RUN_STORAGE_SOURCE_LIVE,
			Truncated:     isTruncated,
		}
		batch = batch[:0]
		sent = true
		return send(chunk)
	}

	for {
		select {
		case <-ctx.Done():
			_ = rc.Close()
			return sent, truncated, ctx.Err()
		case <-flushTicker.C:
			if err := flush(false); err != nil {
				_ = rc.Close()
				return sent, truncated, err
			}
		case <-pingTicker.C:
			if err := onWait(); err != nil {
				_ = rc.Close()
				return sent, truncated, err
			}
		case ev, ok := <-lineCh:
			if !ok {
				return sent, truncated, flush(false)
			}
			if ev.err != nil {
				if err := flush(false); err != nil {
					return sent, truncated, err
				}
				if ctx.Err() != nil {
					return sent, truncated, ctx.Err()
				}
				return sent, truncated, translateK8sError(ev.err)
			}
			totalBytes += int64(len(ev.line)) + 1
			if totalBytes > maxStepLogBytes {
				truncated = true
				_ = rc.Close()
				return sent, truncated, flush(true)
			}
			batch = append(batch, ev.line)
			if len(batch) >= logBatchMaxLines {
				if err := flush(false); err != nil {
					_ = rc.Close()
					return sent, truncated, err
				}
			}
		}
	}
}

func (r *pipelineRunRepo) streamArchivedTaskRunLogs(
	ctx context.Context,
	ns string,
	pr *tektonv1.PipelineRun,
	query biz.PipelineRunLogQuery,
	send func(*devopsv1.WatchPipelineRunLogsResponse) error,
) error {
	records, err := r.results.recordsForRun(ctx, ns, pr)
	if err != nil {
		return err
	}
	if records.PipelineRun != nil {
		pr = records.PipelineRun
	}

	taskRuns := filterMatchingTaskRuns(pr, records.TaskRuns)
	tr, canonicalTaskName := matchTaskRunByQuery(taskRuns, childRefTaskNames(pr), query.TaskName)
	if tr == nil {
		if isDeclaredOrSkippedTask(pr, query.TaskName) {
			return sendEOF(send, query.TaskName, query.StepName, devopsv1.PipelineRunStorageSource_PIPELINE_RUN_STORAGE_SOURCE_ARCHIVED, false)
		}
		return biz.ErrNotFound
	}

	knownSteps := extractStepNames(tr.Status.Steps)
	if query.StepName != "" && len(knownSteps) > 0 && !slices.Contains(knownSteps, query.StepName) {
		return biz.ErrNotFound
	}

	logResultUID, logUID := resolveTaskRunLogTarget(pr, tr, records.LogRecords)
	if logUID == "" {
		return sendEOF(send, canonicalTaskName, query.StepName, devopsv1.PipelineRunStorageSource_PIPELINE_RUN_STORAGE_SOURCE_ARCHIVED, false)
	}

	rc, err := r.results.OpenLogStream(ctx, ns, logResultUID, logUID)
	if err != nil {
		if errors.Is(err, biz.ErrNotFound) {
			return sendEOF(send, canonicalTaskName, query.StepName, devopsv1.PipelineRunStorageSource_PIPELINE_RUN_STORAGE_SOURCE_ARCHIVED, false)
		}
		return err
	}
	defer func() { _ = rc.Close() }()

	return demuxAndEmitArchivedLog(ctx, rc, canonicalTaskName, query.StepName, query.TailLines, knownSteps, send)
}

func demuxAndEmitArchivedLog(
	ctx context.Context,
	rc io.Reader,
	taskName, wantStep string,
	tailLines int32,
	knownSteps []string,
	send func(*devopsv1.WatchPipelineRunLogsResponse) error,
) error {
	lastStep := ""
	if len(knownSteps) == 1 {
		lastStep = knownSteps[0]
	} else if wantStep != "" && len(knownSteps) == 0 {
		lastStep = wantStep
	}

	bytesByStep := make(map[string]int64)
	truncatedByStep := make(map[string]bool)
	anyTruncated := false

	// When tailLines > 0, keep a sliding per-step tail buffer; otherwise stream 64-line batches directly.
	var (
		stepOrder   []string
		tailByStep  = make(map[string][]string)
		curStep     string
		streamBatch = make([]string, 0, logBatchMaxLines)
	)
	flushStream := func(isTruncated bool) error {
		if len(streamBatch) == 0 && !isTruncated {
			return nil
		}
		chunk := &devopsv1.WatchPipelineRunLogsResponse{
			TaskName:      taskName,
			StepName:      curStep,
			Lines:         slices.Clone(streamBatch),
			StorageSource: devopsv1.PipelineRunStorageSource_PIPELINE_RUN_STORAGE_SOURCE_ARCHIVED,
			Truncated:     isTruncated,
		}
		streamBatch = streamBatch[:0]
		return send(chunk)
	}

	reader := bufio.NewReaderSize(rc, 32*1024)
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		rawLine, readErr := readLineUnbounded(reader)
		if rawLine != "" || readErr == nil {
			step, content := parseArchivedLogLine(rawLine, knownSteps, lastStep)
			if step != "" {
				lastStep = step
			}
			if (wantStep == "" || step == wantStep) && !truncatedByStep[step] {
				bytesByStep[step] += int64(len(content)) + 1
				exceeded := bytesByStep[step] > maxStepLogBytes
				if exceeded {
					truncatedByStep[step] = true
					anyTruncated = true
				}
				if tailLines > 0 {
					if !exceeded {
						if _, ok := tailByStep[step]; !ok {
							stepOrder = append(stepOrder, step)
						}
						buf := append(tailByStep[step], content)
						if len(buf) > int(tailLines) {
							buf = buf[len(buf)-int(tailLines):]
						}
						tailByStep[step] = buf
					}
				} else {
					if step != curStep && len(streamBatch) > 0 {
						if err := flushStream(false); err != nil {
							return err
						}
					}
					curStep = step
					if exceeded {
						if err := flushStream(true); err != nil {
							return err
						}
					} else {
						streamBatch = append(streamBatch, content)
						if len(streamBatch) >= logBatchMaxLines {
							if err := flushStream(false); err != nil {
								return err
							}
						}
					}
				}
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			return readErr
		}
	}

	if tailLines > 0 {
		for _, step := range stepOrder {
			lines := tailByStep[step]
			for start := 0; start < len(lines); start += logBatchMaxLines {
				end := min(start+logBatchMaxLines, len(lines))
				if err := send(&devopsv1.WatchPipelineRunLogsResponse{
					TaskName:      taskName,
					StepName:      step,
					Lines:         lines[start:end],
					StorageSource: devopsv1.PipelineRunStorageSource_PIPELINE_RUN_STORAGE_SOURCE_ARCHIVED,
					Truncated:     end == len(lines) && truncatedByStep[step],
				}); err != nil {
					return err
				}
			}
		}
	} else if err := flushStream(false); err != nil {
		return err
	}

	return sendEOF(send, taskName, wantStep, devopsv1.PipelineRunStorageSource_PIPELINE_RUN_STORAGE_SOURCE_ARCHIVED, anyTruncated)
}

func sendEOF(
	send func(*devopsv1.WatchPipelineRunLogsResponse) error,
	taskName, stepName string,
	source devopsv1.PipelineRunStorageSource,
	truncated bool,
) error {
	return send(&devopsv1.WatchPipelineRunLogsResponse{
		TaskName:      taskName,
		StepName:      stepName,
		StorageSource: source,
		Eof:           true,
		Truncated:     truncated,
	})
}

func parseArchivedLogLine(rawLine string, knownSteps []string, fallbackStep string) (string, string) {
	if strings.HasPrefix(rawLine, "[") {
		if closeIdx := strings.IndexByte(rawLine, ']'); closeIdx > 1 {
			candidate := strings.TrimPrefix(strings.TrimSpace(rawLine[1:closeIdx]), "step-")
			rest := rawLine[closeIdx+1:]
			if (rest == "" || strings.HasPrefix(rest, " ")) && candidate != "" {
				if slices.Contains(knownSteps, candidate) || (len(knownSteps) == 0 && isValidStepToken(candidate)) {
					return candidate, strings.TrimPrefix(rest, " ")
				}
			}
		}
	}
	return fallbackStep, rawLine
}

func isValidStepToken(token string) bool {
	if len(token) == 0 || len(token) > 63 || token[0] < 'a' || token[0] > 'z' {
		return false
	}
	for i := 1; i < len(token); i++ {
		c := token[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' && c != '_' {
			return false
		}
	}
	return true
}

func matchTaskRunByQuery(taskRuns []tektonv1.TaskRun, childRefs map[string]string, want string) (*tektonv1.TaskRun, string) {
	var best *tektonv1.TaskRun
	var bestName string
	for i := range taskRuns {
		taskName := resolveTaskRunPipelineTaskName(&taskRuns[i], childRefs)
		if taskName == want || taskRuns[i].Name == want {
			if best == nil || taskRuns[i].CreationTimestamp.After(best.CreationTimestamp.Time) {
				tr := taskRuns[i]
				best = &tr
				bestName = firstNonEmpty(taskName, tr.Name)
			}
		}
	}
	return best, bestName
}

func isDeclaredOrSkippedTask(pr *tektonv1.PipelineRun, taskName string) bool {
	if slices.ContainsFunc(pr.Status.SkippedTasks, func(s tektonv1.SkippedTask) bool { return s.Name == taskName }) {
		return true
	}
	if spec := resolvePipelineSpec(pr); spec != nil {
		for _, pt := range spec.Tasks {
			if pt.Name == taskName {
				return true
			}
		}
		for _, pt := range spec.Finally {
			if pt.Name == taskName {
				return true
			}
		}
	}
	return false
}

func resolvePodStepNames(pod *corev1.Pod, wantStep string) ([]string, error) {
	steps := make([]string, 0, len(pod.Spec.Containers))
	for _, c := range pod.Spec.Containers {
		if name, ok := strings.CutPrefix(c.Name, "step-"); ok {
			steps = append(steps, name)
		}
	}
	if wantStep != "" {
		if !slices.Contains(steps, wantStep) {
			return nil, biz.ErrNotFound
		}
		return []string{wantStep}, nil
	}
	return steps, nil
}

func extractStepNames(rawSteps []tektonv1.StepState) []string {
	out := make([]string, 0, len(rawSteps))
	for _, s := range rawSteps {
		name := strings.TrimPrefix(firstNonEmpty(s.Name, s.Container), "step-")
		if name != "" && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

func podBelongsToTaskRun(pod *corev1.Pod, pr *tektonv1.PipelineRun, tr *tektonv1.TaskRun) bool {
	if pod.Namespace != tr.Namespace || pod.Namespace != pr.Namespace {
		return false
	}
	for _, ref := range pod.OwnerReferences {
		if tr.UID != "" && ref.UID == tr.UID {
			return true
		}
	}
	if len(pod.OwnerReferences) != 0 {
		return false
	}
	if task := pod.Labels["tekton.dev/taskRun"]; task != "" {
		return task == tr.Name
	}
	return pod.Labels["tekton.dev/pipelineRun"] == pr.Name
}

func readLineUnbounded(r *bufio.Reader) (string, error) {
	line, err := r.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	line = strings.TrimRight(line, "\r\n")
	if errors.Is(err, io.EOF) && line == "" {
		return "", io.EOF
	}
	return line, err
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
