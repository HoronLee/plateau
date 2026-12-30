package data

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	devopsv1 "github.com/HoronLee/plateau/api/gen/go/plateau/devops/v1"
	"github.com/HoronLee/plateau/app/devops/service/internal/biz"
	tektonv1 "github.com/tektoncd/pipeline/pkg/apis/pipeline/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"knative.dev/pkg/apis"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"
)

var (
	stepPrefixPattern = regexp.MustCompile(`\bstep-([A-Za-z0-9][A-Za-z0-9_-]*)`)
	platformReference = regexp.MustCompile(`(?i)\b(?:pods?|secrets?|serviceaccounts?|persistentvolumeclaims?|pvc|configmaps?)(?:\s+|[:=]\s*|/)["']?[a-z0-9_.:/-]+["']?`)
	platformLocator   = regexp.MustCompile(`\b(?:plateau-registry|devops-repo-[a-z0-9-]+|[a-z0-9-]+-pod(?:-[a-z0-9]+)?|plateau|argocd|tekton-pipelines)\b/?`)
)

func (r *pipelineRunRepo) attachPipelineRunDetail(
	ctx context.Context,
	ns string,
	pr *tektonv1.PipelineRun,
	source devopsv1.PipelineRunStorageSource,
	dto *devopsv1.PipelineRun,
) error {
	var taskRuns []tektonv1.TaskRun
	var podsByName map[string]*corev1.Pod

	switch source {
	case devopsv1.PipelineRunStorageSource_PIPELINE_RUN_STORAGE_SOURCE_LIVE:
		liveTRs, err := r.listLiveTaskRunsForPipelineRun(ctx, ns, pr)
		if err != nil {
			return err
		}
		taskRuns = liveTRs
		podsByName = r.loadLivePodsBestEffort(ctx, ns, pr, taskRuns)
	case devopsv1.PipelineRunStorageSource_PIPELINE_RUN_STORAGE_SOURCE_ARCHIVED:
		records, err := r.results.recordsForRun(ctx, ns, pr)
		if err != nil && !errors.Is(err, biz.ErrNotFound) {
			return err
		}
		if records != nil {
			if records.PipelineRun != nil {
				pr = records.PipelineRun
			}
			taskRuns = filterMatchingTaskRuns(pr, records.TaskRuns)
		}
	}

	dto.TopologyAvailable, dto.Tasks = assemblePipelineRunTasks(ns, pr, dto.GetState(), taskRuns, podsByName)
	if dto.GetState() == devopsv1.PipelineRunState_PIPELINE_RUN_STATE_SUCCEEDED && dto.GetImageDigest() == "" {
		imgURL, imgDigest := extractPipelineRunArtifact(pr)
		if imgDigest == "" {
			imgURL, imgDigest = extractTaskRunsArtifact(taskRuns)
		}
		if imgDigest != "" {
			dto.ImageUrl = imgURL
			dto.ImageDigest = imgDigest
		}
	}
	return nil
}

func (r *pipelineRunRepo) listLiveTaskRunsForPipelineRun(
	ctx context.Context,
	ns string,
	pr *tektonv1.PipelineRun,
) ([]tektonv1.TaskRun, error) {
	var list tektonv1.TaskRunList
	if err := r.data.client.List(
		ctx,
		&list,
		ctrlclient.InNamespace(ns),
		ctrlclient.MatchingLabels{"tekton.dev/pipelineRun": pr.Name},
	); err != nil {
		if apierrors.IsNotFound(err) || meta.IsNoMatchError(err) {
			return nil, nil
		}
		return nil, translateK8sError(err)
	}
	return filterMatchingTaskRuns(pr, list.Items), nil
}

func (r *pipelineRunRepo) loadLivePodsBestEffort(
	ctx context.Context,
	ns string,
	pr *tektonv1.PipelineRun,
	taskRuns []tektonv1.TaskRun,
) map[string]*corev1.Pod {
	if !slices.ContainsFunc(taskRuns, func(tr tektonv1.TaskRun) bool { return tr.Status.PodName != "" }) {
		return nil
	}
	var podList corev1.PodList
	if err := r.data.client.List(
		ctx,
		&podList,
		ctrlclient.InNamespace(ns),
		ctrlclient.MatchingLabels{"tekton.dev/pipelineRun": pr.Name},
	); err != nil {
		if !apierrors.IsNotFound(err) {
			r.data.log.Warn("load live pods for pipeline run diagnostics failed",
				"namespace", ns,
				"pipeline_run", pr.Name,
				"error", err,
			)
		}
		return nil
	}
	out := make(map[string]*corev1.Pod, len(podList.Items))
	for i := range podList.Items {
		pod := &podList.Items[i]
		out[pod.Name] = pod
	}
	for i := range taskRuns {
		tr := &taskRuns[i]
		if pod := out[tr.Status.PodName]; pod != nil && !podBelongsToTaskRun(pod, pr, tr) {
			delete(out, pod.Name)
		}
	}
	return out
}

func filterMatchingTaskRuns(pr *tektonv1.PipelineRun, candidates []tektonv1.TaskRun) []tektonv1.TaskRun {
	childRefs := childRefTaskNames(pr)
	out := make([]tektonv1.TaskRun, 0, len(candidates))
	for i := range candidates {
		if taskRunBelongsToPipelineRun(pr, childRefs, &candidates[i]) {
			out = append(out, candidates[i])
		}
	}
	return out
}

func taskRunBelongsToPipelineRun(pr *tektonv1.PipelineRun, childRefs map[string]string, tr *tektonv1.TaskRun) bool {
	if tr.Namespace != pr.Namespace {
		return false
	}
	if pr.UID != "" {
		if labelUID := tr.Labels["tekton.dev/pipelineRunUid"]; labelUID != "" && labelUID != string(pr.UID) {
			return false
		}
		for _, ref := range tr.OwnerReferences {
			if ref.UID == pr.UID {
				return true
			}
		}
		if len(tr.OwnerReferences) != 0 {
			return false
		}
		if tr.Labels["tekton.dev/pipelineRunUid"] == string(pr.UID) {
			return true
		}
	}
	if _, ok := childRefs[tr.Name]; ok {
		return true
	}
	if len(childRefs) == 0 && len(tr.OwnerReferences) == 0 {
		return tr.Labels["tekton.dev/pipelineRun"] == pr.Name
	}
	return false
}

func assemblePipelineRunTasks(
	ns string,
	pr *tektonv1.PipelineRun,
	runState devopsv1.PipelineRunState,
	taskRuns []tektonv1.TaskRun,
	podsByName map[string]*corev1.Pod,
) (bool, []*devopsv1.PipelineTaskRun) {
	childRefs := childRefTaskNames(pr)
	trByTaskName := make(map[string]*tektonv1.TaskRun, len(taskRuns))
	for i := range taskRuns {
		taskName := resolveTaskRunPipelineTaskName(&taskRuns[i], childRefs)
		if taskName == "" {
			continue
		}
		if prev, exists := trByTaskName[taskName]; !exists || taskRuns[i].CreationTimestamp.After(prev.CreationTimestamp.Time) {
			tr := taskRuns[i]
			trByTaskName[taskName] = &tr
		}
	}

	spec := resolvePipelineSpec(pr)
	if spec == nil || (len(spec.Tasks) == 0 && len(spec.Finally) == 0) {
		flat := make([]*devopsv1.PipelineTaskRun, 0, len(trByTaskName))
		for taskName, tr := range trByTaskName {
			flat = append(flat, buildObservedTaskRunDTO(ns, taskName, "", false, nil, tr, podsByName))
		}
		slices.SortFunc(flat, compareObservedTaskRuns)
		return false, flat
	}

	skippedByName := make(map[string]tektonv1.SkippedTask, len(pr.Status.SkippedTasks))
	for _, s := range pr.Status.SkippedTasks {
		skippedByName[s.Name] = s
	}

	regularNames := make(map[string]struct{}, len(spec.Tasks))
	for _, pt := range spec.Tasks {
		regularNames[pt.Name] = struct{}{}
	}

	totalDecl := len(spec.Tasks) + len(spec.Finally)
	byName := make(map[string]*devopsv1.PipelineTaskRun, totalDecl)
	ordered := make([]*devopsv1.PipelineTaskRun, 0, totalDecl)
	seen := make(map[string]struct{}, totalDecl)

	appendDeclared := func(tasks []tektonv1.PipelineTask, isFinally bool) {
		for i := range tasks {
			pt := &tasks[i]
			if pt.Name == "" {
				continue
			}
			seen[pt.Name] = struct{}{}
			var runAfter []string
			if !isFinally {
				runAfter = collectTaskDependencies(pt, regularNames)
			}
			if tr, ok := trByTaskName[pt.Name]; ok {
				dto := buildObservedTaskRunDTO(ns, pt.Name, pt.DisplayName, isFinally, runAfter, tr, podsByName)
				byName[pt.Name] = dto
				ordered = append(ordered, dto)
				continue
			}
			dto := buildPendingOrSkippedTaskDTO(ns, pt, isFinally, runAfter, skippedByName[pt.Name])
			byName[pt.Name] = dto
			ordered = append(ordered, dto)
		}
	}
	appendDeclared(spec.Tasks, false)
	appendDeclared(spec.Finally, true)

	propagatePendingTaskStates(ordered, byName, runState)

	var extras []*devopsv1.PipelineTaskRun
	for taskName, tr := range trByTaskName {
		if _, ok := seen[taskName]; !ok {
			extras = append(extras, buildObservedTaskRunDTO(ns, taskName, "", false, nil, tr, podsByName))
		}
	}
	slices.SortFunc(extras, compareObservedTaskRuns)
	return true, append(ordered, extras...)
}

func buildPendingOrSkippedTaskDTO(
	ns string,
	pt *tektonv1.PipelineTask,
	isFinally bool,
	runAfter []string,
	skipped tektonv1.SkippedTask,
) *devopsv1.PipelineTaskRun {
	dto := &devopsv1.PipelineTaskRun{
		TaskName:    pt.Name,
		DisplayName: pt.DisplayName,
		IsFinally:   isFinally,
		RunAfter:    runAfter,
		State:       devopsv1.PipelineTaskState_PIPELINE_TASK_STATE_QUEUED,
	}
	if skipped.Name == "" {
		return dto
	}
	dto.State = devopsv1.PipelineTaskState_PIPELINE_TASK_STATE_SKIPPED
	switch {
	case len(skipped.WhenExpressions) > 0 || skipped.Reason == tektonv1.WhenExpressionsSkip:
		dto.StatusReason = "WhenExpressions"
		dto.StatusMessage = "条件表达式未满足，已跳过执行"
	case skipped.Reason == tektonv1.ParentTasksSkip:
		dto.StatusReason = "UpstreamSkipped"
		dto.StatusMessage = "前置任务已跳过，未启动执行"
	default:
		reason := sanitizeDevOpsMessage(string(skipped.Reason), ns, "")
		dto.StatusReason = firstNonEmpty(reason, "Skipped")
		dto.StatusMessage = firstNonEmpty(reason, "已跳过执行")
	}
	return dto
}

func propagatePendingTaskStates(
	ordered []*devopsv1.PipelineTaskRun,
	byName map[string]*devopsv1.PipelineTaskRun,
	runState devopsv1.PipelineRunState,
) {
	terminalRun := !isPipelineRunStateActive(runState)
	for range ordered {
		changed := false
		for _, task := range ordered {
			if task.GetTaskRunName() != "" {
				continue
			}
			// Normalize Tekton's StoppingSkip ("PipelineRun was stopping") when an upstream dependency failed.
			if task.GetState() == devopsv1.PipelineTaskState_PIPELINE_TASK_STATE_SKIPPED {
				if !task.GetIsFinally() && task.GetStatusReason() != "WhenExpressions" && task.GetStatusReason() != "UpstreamFailed" {
					if reason, msg, blocked := upstreamBlockingReason(task, byName); blocked && reason == "UpstreamFailed" {
						task.StatusReason = reason
						task.StatusMessage = msg
						changed = true
					}
				}
				continue
			}
			if task.GetState() != devopsv1.PipelineTaskState_PIPELINE_TASK_STATE_QUEUED {
				continue
			}
			if !task.GetIsFinally() {
				if reason, msg, blocked := upstreamBlockingReason(task, byName); blocked {
					task.State = devopsv1.PipelineTaskState_PIPELINE_TASK_STATE_SKIPPED
					task.StatusReason = reason
					task.StatusMessage = msg
					changed = true
					continue
				}
			}
			if terminalRun {
				task.State = devopsv1.PipelineTaskState_PIPELINE_TASK_STATE_SKIPPED
				switch runState {
				case devopsv1.PipelineRunState_PIPELINE_RUN_STATE_CANCELLED:
					task.StatusReason = "PipelineCancelled"
					task.StatusMessage = "运行已取消，未启动执行"
				case devopsv1.PipelineRunState_PIPELINE_RUN_STATE_TIMED_OUT:
					task.StatusReason = "PipelineTimedOut"
					task.StatusMessage = "运行已超时，未启动执行"
				default:
					task.StatusReason = "Skipped"
					task.StatusMessage = "运行已结束，未启动执行"
				}
				changed = true
			}
		}
		if !changed {
			break
		}
	}
}

func upstreamBlockingReason(task *devopsv1.PipelineTaskRun, byName map[string]*devopsv1.PipelineTaskRun) (string, string, bool) {
	for _, dep := range task.GetRunAfter() {
		up, ok := byName[dep]
		if !ok {
			continue
		}
		switch up.GetState() {
		case devopsv1.PipelineTaskState_PIPELINE_TASK_STATE_FAILED,
			devopsv1.PipelineTaskState_PIPELINE_TASK_STATE_CANCELLED,
			devopsv1.PipelineTaskState_PIPELINE_TASK_STATE_TIMED_OUT:
			return "UpstreamFailed", "前置任务未通过，未启动执行", true
		case devopsv1.PipelineTaskState_PIPELINE_TASK_STATE_SKIPPED:
			if up.GetStatusReason() == "UpstreamFailed" {
				return "UpstreamFailed", "前置任务未通过，未启动执行", true
			}
			return "UpstreamSkipped", "前置任务已跳过，未启动执行", true
		}
	}
	return "", "", false
}

func resolvePipelineSpec(pr *tektonv1.PipelineRun) *tektonv1.PipelineSpec {
	if pr.Status.PipelineSpec != nil {
		return pr.Status.PipelineSpec
	}
	return pr.Spec.PipelineSpec
}

func collectTaskDependencies(pt *tektonv1.PipelineTask, regularNames map[string]struct{}) []string {
	deps := make([]string, 0, len(pt.RunAfter))
	for _, dep := range pt.RunAfter {
		if dep != "" && dep != pt.Name {
			deps = append(deps, dep)
		}
	}
	for _, ref := range tektonv1.PipelineTaskResultRefs(pt) {
		if ref.PipelineTask != "" && ref.PipelineTask != pt.Name {
			if _, ok := regularNames[ref.PipelineTask]; ok {
				deps = append(deps, ref.PipelineTask)
			}
		}
	}
	slices.Sort(deps)
	return slices.Compact(deps)
}

func childRefTaskNames(pr *tektonv1.PipelineRun) map[string]string {
	if len(pr.Status.ChildReferences) == 0 {
		return nil
	}
	out := make(map[string]string, len(pr.Status.ChildReferences))
	for _, ref := range pr.Status.ChildReferences {
		if ref.Name != "" && ref.PipelineTaskName != "" {
			out[ref.Name] = ref.PipelineTaskName
		}
	}
	return out
}

func resolveTaskRunPipelineTaskName(tr *tektonv1.TaskRun, childRefs map[string]string) string {
	return firstNonEmpty(childRefs[tr.Name], tr.Labels["tekton.dev/pipelineTask"], tr.Name)
}

func buildObservedTaskRunDTO(
	ns, taskName, displayName string,
	isFinally bool,
	runAfter []string,
	tr *tektonv1.TaskRun,
	podsByName map[string]*corev1.Pod,
) *devopsv1.PipelineTaskRun {
	podName := tr.Status.PodName
	pod := podsByName[podName]

	var startTime, completeTime time.Time
	if tr.Status.StartTime != nil {
		startTime = tr.Status.StartTime.Time
	}
	if tr.Status.CompletionTime != nil {
		completeTime = tr.Status.CompletionTime.Time
	}
	state, statusReason, statusMsg := classifyTaskRunState(tr.Status.GetCondition(apis.ConditionSucceeded), !startTime.IsZero())
	steps := extractTaskRunSteps(ns, tr.Status.Steps, state, pod, podName)

	if state != devopsv1.PipelineTaskState_PIPELINE_TASK_STATE_SUCCEEDED {
		if diagReason, diagMsg := extractPodDiagnostic(pod); diagReason != "" {
			statusReason, statusMsg = diagReason, diagMsg
		} else if oomStep := findOOMStep(steps); oomStep != nil {
			statusReason = "OOMKilled"
			statusMsg = "步骤 " + oomStep.GetStepName() + " 因内存超限被终止（OOMKilled）"
		} else {
			statusMsg = sanitizeDevOpsMessage(statusMsg, ns, podName)
		}
	} else {
		statusMsg = sanitizeDevOpsMessage(statusMsg, ns, podName)
	}

	dto := &devopsv1.PipelineTaskRun{
		TaskName:      taskName,
		TaskRunName:   tr.Name,
		TaskRunUid:    string(tr.UID),
		DisplayName:   displayName,
		IsFinally:     isFinally,
		RunAfter:      slices.Clone(runAfter),
		State:         state,
		StatusReason:  sanitizeDevOpsMessage(statusReason, ns, podName),
		StatusMessage: statusMsg,
		DurationMs:    computeDurationMs(startTime, completeTime, isTaskStateActive(state)),
		Steps:         steps,
	}
	if !startTime.IsZero() {
		dto.StartTime = timestamppb.New(startTime)
	}
	if !completeTime.IsZero() {
		dto.CompleteTime = timestamppb.New(completeTime)
	}
	return dto
}

func classifyTaskRunState(cond *apis.Condition, hasStartTime bool) (devopsv1.PipelineTaskState, string, string) {
	if cond == nil {
		if hasStartTime {
			return devopsv1.PipelineTaskState_PIPELINE_TASK_STATE_RUNNING, "Running", ""
		}
		return devopsv1.PipelineTaskState_PIPELINE_TASK_STATE_QUEUED, "Queued", ""
	}
	lowerReason := strings.ToLower(cond.Reason)
	switch {
	case cond.IsTrue():
		return devopsv1.PipelineTaskState_PIPELINE_TASK_STATE_SUCCEEDED, cond.Reason, cond.Message
	case cond.IsFalse():
		switch {
		case strings.Contains(lowerReason, "cancel"):
			return devopsv1.PipelineTaskState_PIPELINE_TASK_STATE_CANCELLED, cond.Reason, cond.Message
		case strings.Contains(lowerReason, "timeout") || strings.Contains(lowerReason, "timedout"):
			return devopsv1.PipelineTaskState_PIPELINE_TASK_STATE_TIMED_OUT, cond.Reason, cond.Message
		default:
			return devopsv1.PipelineTaskState_PIPELINE_TASK_STATE_FAILED, cond.Reason, cond.Message
		}
	case !hasStartTime || strings.Contains(lowerReason, "pending") || strings.Contains(lowerReason, "queued") || strings.Contains(lowerReason, "podinitializing"):
		return devopsv1.PipelineTaskState_PIPELINE_TASK_STATE_QUEUED, cond.Reason, cond.Message
	default:
		return devopsv1.PipelineTaskState_PIPELINE_TASK_STATE_RUNNING, cond.Reason, cond.Message
	}
}

func extractTaskRunSteps(
	ns string,
	rawSteps []tektonv1.StepState,
	taskState devopsv1.PipelineTaskState,
	pod *corev1.Pod,
	podName string,
) []*devopsv1.PipelineStep {
	if len(rawSteps) == 0 {
		return extractStepsFromPodFallback(pod, taskState)
	}

	podStatusByContainer := make(map[string]corev1.ContainerStatus)
	if pod != nil {
		for _, cs := range pod.Status.ContainerStatuses {
			podStatusByContainer[cs.Name] = cs
		}
	}

	taskTerminal := !isTaskStateActive(taskState)
	out := make([]*devopsv1.PipelineStep, 0, len(rawSteps))
	for _, s := range rawSteps {
		stepName := strings.TrimPrefix(firstNonEmpty(s.Name, s.Container), "step-")
		if stepName == "" {
			continue
		}
		containerName := firstNonEmpty(s.Container, "step-"+stepName)
		step := &devopsv1.PipelineStep{
			StepName: stepName,
			State:    devopsv1.PipelineStepState_PIPELINE_STEP_STATE_WAITING,
		}

		switch {
		case s.Terminated != nil:
			exitCode := s.Terminated.ExitCode
			step.ExitCode = &exitCode
			applyStepTimes(step, s.Terminated.StartedAt.Time, s.Terminated.FinishedAt.Time, false)
			switch {
			case strings.EqualFold(s.Terminated.Reason, "OOMKilled"):
				step.State = devopsv1.PipelineStepState_PIPELINE_STEP_STATE_FAILED
				step.TerminationReason = "OOMKilled"
				step.StatusMessage = "步骤容器因内存超限被终止（OOMKilled）"
			case exitCode == 0:
				step.State = devopsv1.PipelineStepState_PIPELINE_STEP_STATE_SUCCEEDED
				step.TerminationReason = firstNonEmpty(s.Terminated.Reason, "Completed")
				step.StatusMessage = sanitizeDevOpsMessage(s.Terminated.Message, ns, podName)
			default:
				step.State = devopsv1.PipelineStepState_PIPELINE_STEP_STATE_FAILED
				step.TerminationReason = firstNonEmpty(s.Terminated.Reason, "Error")
				step.StatusMessage = sanitizeDevOpsMessage(s.Terminated.Message, ns, podName)
			}
		case s.Running != nil:
			step.State = devopsv1.PipelineStepState_PIPELINE_STEP_STATE_RUNNING
			applyStepTimes(step, s.Running.StartedAt.Time, time.Time{}, true)
		default:
			var waitReason, waitMsg string
			if s.Waiting != nil {
				waitReason, waitMsg = s.Waiting.Reason, s.Waiting.Message
			}
			if cs, ok := podStatusByContainer[containerName]; ok && cs.State.Waiting != nil {
				if isFatalContainerWaitingReason(cs.State.Waiting.Reason) || waitReason == "" {
					waitReason, waitMsg = cs.State.Waiting.Reason, cs.State.Waiting.Message
				}
			}
			if isFatalContainerWaitingReason(waitReason) {
				step.TerminationReason = waitReason
				step.StatusMessage = formatContainerDiagnostic(waitReason)
				if taskTerminal {
					step.State = devopsv1.PipelineStepState_PIPELINE_STEP_STATE_FAILED
				}
			} else if taskTerminal {
				step.State = devopsv1.PipelineStepState_PIPELINE_STEP_STATE_SKIPPED
				step.TerminationReason = waitReason
				step.StatusMessage = sanitizeDevOpsMessage(waitMsg, ns, podName)
			} else {
				step.TerminationReason = waitReason
				step.StatusMessage = sanitizeDevOpsMessage(waitMsg, ns, podName)
			}
		}
		step.TerminationReason = sanitizeDevOpsMessage(step.TerminationReason, ns, podName)
		out = append(out, step)
	}
	return out
}

func extractStepsFromPodFallback(pod *corev1.Pod, taskState devopsv1.PipelineTaskState) []*devopsv1.PipelineStep {
	if pod == nil {
		return nil
	}
	statusByName := make(map[string]corev1.ContainerStatus, len(pod.Status.ContainerStatuses))
	for _, cs := range pod.Status.ContainerStatuses {
		statusByName[cs.Name] = cs
	}
	taskTerminal := !isTaskStateActive(taskState)
	var out []*devopsv1.PipelineStep
	for _, c := range pod.Spec.Containers {
		if !strings.HasPrefix(c.Name, "step-") {
			continue
		}
		step := &devopsv1.PipelineStep{
			StepName: strings.TrimPrefix(c.Name, "step-"),
			State:    devopsv1.PipelineStepState_PIPELINE_STEP_STATE_WAITING,
		}
		if cs, ok := statusByName[c.Name]; ok && cs.State.Waiting != nil {
			step.TerminationReason = sanitizeDevOpsMessage(cs.State.Waiting.Reason, pod.Namespace, pod.Name)
			if isFatalContainerWaitingReason(cs.State.Waiting.Reason) {
				step.StatusMessage = formatContainerDiagnostic(cs.State.Waiting.Reason)
				if taskTerminal {
					step.State = devopsv1.PipelineStepState_PIPELINE_STEP_STATE_FAILED
				}
			}
		} else if taskTerminal {
			step.State = devopsv1.PipelineStepState_PIPELINE_STEP_STATE_SKIPPED
		}
		out = append(out, step)
	}
	return out
}

func extractPodDiagnostic(pod *corev1.Pod) (string, string) {
	if pod == nil {
		return "", ""
	}
	for _, group := range [][]corev1.ContainerStatus{pod.Status.InitContainerStatuses, pod.Status.ContainerStatuses} {
		for _, cs := range group {
			if cs.State.Waiting != nil && isFatalContainerWaitingReason(cs.State.Waiting.Reason) {
				return cs.State.Waiting.Reason, formatContainerDiagnostic(cs.State.Waiting.Reason)
			}
			if cs.State.Terminated != nil && strings.EqualFold(cs.State.Terminated.Reason, "OOMKilled") {
				return "OOMKilled", formatContainerDiagnostic("OOMKilled")
			}
		}
	}
	for _, cond := range pod.Status.Conditions {
		if cond.Type == corev1.PodScheduled && cond.Status == corev1.ConditionFalse && cond.Reason == corev1.PodReasonUnschedulable {
			return corev1.PodReasonUnschedulable, formatContainerDiagnostic(corev1.PodReasonUnschedulable)
		}
	}
	return "", ""
}

func isFatalContainerWaitingReason(reason string) bool {
	switch reason {
	case "ErrImagePull", "ImagePullBackOff", "InvalidImageName",
		"CreateContainerConfigError", "CreateContainerError", "RunContainerError", "CrashLoopBackOff":
		return true
	default:
		return false
	}
}

func formatContainerDiagnostic(reason string) string {
	switch reason {
	case "ErrImagePull", "ImagePullBackOff", "InvalidImageName":
		return "步骤镜像拉取失败，请检查镜像地址与拉取凭据配置"
	case "CreateContainerConfigError", "CreateContainerError", "RunContainerError":
		return "步骤容器启动配置异常，请检查引用的密钥、工作区或命令配置"
	case "CrashLoopBackOff":
		return "步骤容器反复异常退出，请查看步骤输出定位故障"
	case "OOMKilled":
		return "步骤容器因内存超限被终止（OOMKilled）"
	case corev1.PodReasonUnschedulable:
		return "当前集群可用计算资源不足，任务等待调度中"
	default:
		return ""
	}
}

func sanitizeDevOpsMessage(msg, ns, podName string) string {
	s := strings.TrimSpace(msg)
	if s == "" {
		return ""
	}
	if ns != "" {
		s = strings.ReplaceAll(s, ns+"/", "")
		s = strings.ReplaceAll(s, ns, "")
	}
	if podName != "" {
		s = strings.ReplaceAll(s, podName, "任务容器")
	}
	s = platformReference.ReplaceAllString(s, "运行资源")
	s = platformLocator.ReplaceAllString(s, "")
	s = stepPrefixPattern.ReplaceAllString(s, "$1")
	s = strings.ReplaceAll(s, "ServiceAccount", "运行身份")
	s = strings.ReplaceAll(s, "PersistentVolumeClaim", "工作区存储")
	s = strings.ReplaceAll(s, "PVC", "工作区存储")
	return strings.TrimSpace(s)
}

func findOOMStep(steps []*devopsv1.PipelineStep) *devopsv1.PipelineStep {
	for _, s := range steps {
		if strings.EqualFold(s.GetTerminationReason(), "OOMKilled") {
			return s
		}
	}
	return nil
}

func applyStepTimes(step *devopsv1.PipelineStep, start, finish time.Time, running bool) {
	if !start.IsZero() {
		step.StartTime = timestamppb.New(start)
	}
	if !finish.IsZero() {
		step.CompleteTime = timestamppb.New(finish)
	}
	step.DurationMs = computeDurationMs(start, finish, running)
}

func compareObservedTaskRuns(a, b *devopsv1.PipelineTaskRun) int {
	var ta, tb time.Time
	if a.GetStartTime() != nil {
		ta = a.GetStartTime().AsTime()
	}
	if b.GetStartTime() != nil {
		tb = b.GetStartTime().AsTime()
	}
	if !ta.Equal(tb) {
		if ta.IsZero() {
			return 1
		}
		if tb.IsZero() {
			return -1
		}
		if ta.Before(tb) {
			return -1
		}
		return 1
	}
	if c := strings.Compare(a.GetTaskName(), b.GetTaskName()); c != 0 {
		return c
	}
	return strings.Compare(a.GetTaskRunName(), b.GetTaskRunName())
}

func isPipelineRunStateActive(state devopsv1.PipelineRunState) bool {
	return state == devopsv1.PipelineRunState_PIPELINE_RUN_STATE_QUEUED ||
		state == devopsv1.PipelineRunState_PIPELINE_RUN_STATE_RUNNING
}

func isTaskStateActive(state devopsv1.PipelineTaskState) bool {
	return state == devopsv1.PipelineTaskState_PIPELINE_TASK_STATE_QUEUED ||
		state == devopsv1.PipelineTaskState_PIPELINE_TASK_STATE_RUNNING
}
