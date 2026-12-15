package data

import (
	"context"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"time"

	v1 "github.com/HoronLee/plateau/api/gen/go/plateau/cloudrun/v1"
	"github.com/HoronLee/plateau/app/cloudrun/service/internal/biz"
	conf "github.com/HoronLee/plateau/app/cloudrun/service/internal/conf/gen"
	"github.com/HoronLee/plateau/infra/k8s"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"knative.dev/pkg/apis"
	"knative.dev/serving/pkg/apis/serving"
	servingv1 "knative.dev/serving/pkg/apis/serving/v1"
)

const queueProxyContainer = "queue-proxy"

func readyPhase(phase v1.DeploymentPhase) bool {
	return phase == v1.DeploymentPhase_DEPLOYMENT_PHASE_READY || phase == v1.DeploymentPhase_DEPLOYMENT_PHASE_SCALED_TO_ZERO
}

func deploymentStatus(rev *servingv1.Revision, snapshot *v1.Revision) *v1.DeploymentStatus {
	status := &v1.DeploymentStatus{Revision: snapshot.GetName(), Phase: v1.DeploymentPhase_DEPLOYMENT_PHASE_STARTING}
	if rev.Status.ObservedGeneration != rev.Generation {
		return status
	}
	if rev.IsReady() {
		status.Phase = v1.DeploymentPhase_DEPLOYMENT_PHASE_READY
		if snapshot.GetReplicaCountsKnown() && snapshot.GetActualReplicas() == 0 && snapshot.GetDesiredReplicas() == 0 &&
			snapshot.GetMinInstanceCount() == 0 && rev.Status.GetCondition(servingv1.RevisionConditionActive).IsFalse() {
			status.Phase = v1.DeploymentPhase_DEPLOYMENT_PHASE_SCALED_TO_ZERO
		}
		return status
	}

	// The aggregate Ready condition can report a deadline while a component
	// still has the original failure. Active is independent of readiness.
	healthy := rev.Status.GetCondition(servingv1.RevisionConditionContainerHealthy)
	resources := rev.Status.GetCondition(servingv1.RevisionConditionResourcesAvailable)
	for _, condition := range []*apis.Condition{healthy, resources, rev.Status.GetCondition(servingv1.RevisionConditionReady)} {
		if condition == nil || condition.IsTrue() {
			continue
		}
		diagnostic := classifyFailure(condition.Reason, condition.Message, snapshot.GetContainer(), condition.LastTransitionTime.Inner.Time)
		if diagnosticStrength(diagnostic) > diagnosticStrength(status.Diagnostic) {
			status.Diagnostic = diagnostic
		}
	}
	switch {
	case rev.IsFailed():
		status.Phase = v1.DeploymentPhase_DEPLOYMENT_PHASE_FAILED
	case healthy.IsTrue() || resources.IsTrue() || isReadinessFailure(status.Diagnostic):
		status.Phase = v1.DeploymentPhase_DEPLOYMENT_PHASE_WAITING_FOR_READINESS
	}
	return status
}

func isReadinessFailure(d *v1.DeploymentDiagnostic) bool {
	return d.GetReason() == v1.DiagnosticReason_DIAGNOSTIC_REASON_HEALTH_CHECK_FAILED ||
		d.GetReason() == v1.DiagnosticReason_DIAGNOSTIC_REASON_CONNECTION_REFUSED
}

func diagnosticStrength(d *v1.DeploymentDiagnostic) int {
	switch d.GetReason() {
	case v1.DiagnosticReason_DIAGNOSTIC_REASON_UNSPECIFIED:
		return 0
	case v1.DiagnosticReason_DIAGNOSTIC_REASON_HEALTH_CHECK_FAILED:
		if d.Message == "" {
			return 1
		}
		return 2
	case v1.DiagnosticReason_DIAGNOSTIC_REASON_CONTAINER_EXITED:
		if d.ExitCode == nil && d.RestartCount == nil {
			return 2
		}
		if d.ExitCode != nil && d.RestartCount != nil {
			return 4
		}
	case v1.DiagnosticReason_DIAGNOSTIC_REASON_CONNECTION_REFUSED, v1.DiagnosticReason_DIAGNOSTIC_REASON_OUT_OF_MEMORY:
		return 5
	case v1.DiagnosticReason_DIAGNOSTIC_REASON_IMAGE_PULL_FAILED:
		if d.FieldPath == v1.ServiceFields.RegistryAuth.String() {
			return 4
		}
	}
	return 3
}

func applyDiagnostic(rev *v1.Revision, diag *v1.DeploymentDiagnostic) {
	if diag == nil || readyPhase(rev.Deployment.GetPhase()) {
		return
	}
	current := rev.Deployment.GetDiagnostic()
	if current != nil {
		if current.TargetPort != nil && current.GetTargetPort() == diag.GetTargetPort() {
			if current.PreviousReadyPort == nil {
				current.PreviousReadyPort = diag.PreviousReadyPort
			} else if diag.PreviousReadyPort == nil {
				diag.PreviousReadyPort = current.PreviousReadyPort
			}
		}
		old, next := diagnosticStrength(current), diagnosticStrength(diag)
		if old > next || old == next && !current.ObservedTime.AsTime().Before(diag.ObservedTime.AsTime()) {
			return
		}
	}
	if isReadinessFailure(diag) && rev.Deployment.Phase == v1.DeploymentPhase_DEPLOYMENT_PHASE_STARTING {
		rev.Deployment.Phase = v1.DeploymentPhase_DEPLOYMENT_PHASE_WAITING_FOR_READINESS
	}
	rev.Deployment.Diagnostic = diag
}

// attachPortGuidance populates target_port and previous_ready_port on readiness diagnostics
// when no HTTP response code failure points to an application health-check path error.
func attachPortGuidance(d *v1.DeploymentDiagnostic, container *v1.Container, previousReadyPort *int32) {
	if d == nil || !isReadinessFailure(d) || strings.HasPrefix(d.Message, "HTTP ") {
		return
	}
	containerPortPath := v1.ServiceFields.TemplateContainerContainerPort.String()
	if d.Reason == v1.DiagnosticReason_DIAGNOSTIC_REASON_HEALTH_CHECK_FAILED {
		if d.FieldPath == "" {
			d.FieldPath = containerPortPath
		}
		if d.TargetPort == nil && d.FieldPath == containerPortPath {
			if port := container.GetContainerPort(); port > 0 {
				d.TargetPort = &port
			}
		}
	}
	if d.PreviousReadyPort == nil && previousReadyPort != nil && d.FieldPath == containerPortPath {
		if d.TargetPort == nil || *d.TargetPort != *previousReadyPort {
			port := *previousReadyPort
			d.PreviousReadyPort = &port
		}
	}
}

// precedesRevision reports whether candidate was created strictly earlier than target.
// When both carry Knative configurationGeneration labels, generation order must also hold
// so same-second timestamps or minor clock skew never classify a newer revision as older.
func precedesRevision(candidate, target *servingv1.Revision) bool {
	if candidate.UID == target.UID {
		return false
	}
	candGen, targetGen := revisionGeneration(candidate), revisionGeneration(target)
	if candGen > 0 && targetGen > 0 {
		if candGen >= targetGen {
			return false
		}
		if !candidate.CreationTimestamp.IsZero() && !target.CreationTimestamp.IsZero() {
			return !candidate.CreationTimestamp.After(target.CreationTimestamp.Time)
		}
		return true
	}
	if candidate.CreationTimestamp.IsZero() || target.CreationTimestamp.IsZero() {
		return false
	}
	return candidate.CreationTimestamp.Before(&target.CreationTimestamp)
}

func previousReadyPortFor(target *servingv1.Revision, revisions []servingv1.Revision, cfg *conf.Cloudrun) *int32 {
	var best *servingv1.Revision
	for i := range revisions {
		cand := &revisions[i]
		if !cand.IsReady() || !precedesRevision(cand, target) {
			continue
		}
		if best == nil || precedesRevision(best, cand) ||
			(cand.CreationTimestamp.Equal(&best.CreationTimestamp) && revisionGeneration(cand) == revisionGeneration(best) && cand.Name > best.Name) {
			best = cand
		}
	}
	if best == nil {
		return nil
	}
	port := projectContainer(best.Spec.Containers, cfg).GetContainerPort()
	if port <= 0 {
		return nil
	}
	return &port
}

func (d *Data) enrichNonReadyRevision(
	ctx context.Context,
	coreClient kubernetes.Interface,
	svc *servingv1.Service,
	knRev *servingv1.Revision,
	out *v1.Revision,
	allRevs []servingv1.Revision,
) {
	if readyPhase(out.Deployment.GetPhase()) {
		return
	}
	if coreClient != nil {
		pods, err := coreClient.CoreV1().Pods(svc.Namespace).List(ctx, metav1.ListOptions{
			LabelSelector: serving.RevisionUID + "=" + string(knRev.UID),
		})
		if err == nil && pods != nil {
			for i := range pods.Items {
				pod := &pods.Items[i]
				if ownedRevisionPod(svc, knRev, pod) {
					applyDiagnostic(out, podDiagnostic(pod, out))
				}
			}
		}
	}
	attachPortGuidance(out.Deployment.GetDiagnostic(), out.GetContainer(), previousReadyPortFor(knRev, allRevs, d.cfg))
}

func (d *Data) enrichDeployments(ctx context.Context, items []*v1.Service) error {
	for _, item := range items {
		revFullName := item.LatestDeployment.GetRevision()
		if revFullName == "" || readyPhase(item.LatestDeployment.GetPhase()) {
			continue
		}
		revName, err := v1.ParseRevisionName(revFullName)
		if err != nil {
			return err
		}
		ns, err := k8s.WorkloadNamespaceName(revName.Project)
		if err != nil {
			continue
		}
		coreClient, servingClient, err := d.clientsFor(revName.Location)
		if err != nil {
			continue
		}
		svc, err := servingClient.ServingV1().Services(ns).Get(ctx, revName.Service, metav1.GetOptions{})
		if apierrors.IsNotFound(err) || err != nil || !ownedService(svc, ns, revName.ServiceName(), item.GetUid()) {
			continue
		}
		allRevs, err := ownedServiceRevisions(ctx, servingClient, svc)
		if err != nil {
			continue
		}
		var target *servingv1.Revision
		for i := range allRevs {
			if allRevs[i].Name == revName.Revision {
				target = &allRevs[i]
				break
			}
		}
		if target == nil {
			continue
		}
		revOut := projectKnativeRevision(revName, target, d.cfg)
		d.enrichNonReadyRevision(ctx, coreClient, svc, target, revOut, allRevs)
		current := item.LatestDeployment
		if readyPhase(revOut.Deployment.GetPhase()) {
			continue
		}
		if current.Phase != v1.DeploymentPhase_DEPLOYMENT_PHASE_FAILED && revOut.Deployment.GetPhase() != v1.DeploymentPhase_DEPLOYMENT_PHASE_STARTING {
			current.Phase = revOut.Deployment.GetPhase()
		}
		applyDiagnostic(&v1.Revision{Deployment: current}, revOut.Deployment.GetDiagnostic())
	}
	return nil
}

func projectServingStatus(out *v1.Service, svc *servingv1.Service) {
	route := svc.Status.GetCondition(servingv1.ServiceConditionRoutesReady)
	ready := svc.Status.GetCondition(servingv1.ServiceConditionReady)
	config := svc.Status.GetCondition(servingv1.ServiceConditionConfigurationsReady)
	current := svc.Status.ObservedGeneration == svc.Generation
	out.RouteDiagnostic = nil
	out.ServingState = v1.ServingState_SERVING_STATE_UNKNOWN
	// A tag-only preview never counts as a primary target. A ready route can
	// also point at a pinned revision older than LatestReadyRevisionName.
	var assigned, readyTarget bool
	for _, target := range out.GetTrafficStatuses() {
		if target.GetPercent() > 0 && target.GetRevision() != "" {
			assigned = true
			readyTarget = readyTarget || target.GetRevision() == out.GetLatestReadyRevision()
		}
	}
	// Knative also reports RoutesReady=Unknown while migrating an active route.
	migrating := route.GetReason() == "TrafficNotMigrated" || route.GetReason() == "RolloutInProgress"
	switch {
	case route.IsFalse():
		out.ServingState = v1.ServingState_SERVING_STATE_UNAVAILABLE
	case assigned && (route.IsTrue() || ready.IsTrue() || migrating || route == nil && readyTarget):
		out.ServingState = v1.ServingState_SERVING_STATE_SERVING
	case !assigned && current && (len(out.GetTrafficStatuses()) > 0 || out.GetLatestReadyRevision() == "" && (config != nil || ready != nil || route != nil)):
		out.ServingState = v1.ServingState_SERVING_STATE_UNAVAILABLE
	}
	if route != nil && !route.IsTrue() && (out.GetLatestReadyRevision() != "" || assigned) {
		out.RouteDiagnostic = &v1.DeploymentDiagnostic{
			Reason:       v1.DiagnosticReason_DIAGNOSTIC_REASON_ROUTE_NOT_READY,
			ObservedTime: k8s.ProtoTimestamp(route.LastTransitionTime.Inner.Time),
		}
	}

	latest := &v1.DeploymentStatus{Phase: v1.DeploymentPhase_DEPLOYMENT_PHASE_STARTING}
	out.LatestDeployment = latest
	if !current || config.GetReason() == "OutOfDate" {
		return
	}
	if config == nil && (ready.GetReason() == "RevisionFailed" || ready.GetReason() == "CreationFailed") {
		config = ready
	}
	if config != nil && !config.IsTrue() {
		latest.Diagnostic = classifyFailure(config.Reason, config.Message, out.GetTemplate().GetContainer(), config.LastTransitionTime.Inner.Time)
		// Knative uses RevisionFailed both before and after a Revision exists.
		if config.Reason == "CreationFailed" || strings.HasPrefix(config.Message, "Revision creation failed") {
			return
		}
	}
	latest.Revision = out.GetLatestCreatedRevision()
	if latest.Revision == "" {
		return
	}
	switch {
	case config.IsFalse():
		latest.Phase = v1.DeploymentPhase_DEPLOYMENT_PHASE_FAILED
	case latest.Revision == out.GetLatestReadyRevision():
		latest.Phase = v1.DeploymentPhase_DEPLOYMENT_PHASE_READY
		latest.Diagnostic = nil
	case isReadinessFailure(latest.Diagnostic):
		latest.Phase = v1.DeploymentPhase_DEPLOYMENT_PHASE_WAITING_FOR_READINESS
	}
}

func userContainerStatus(pod *corev1.Pod) *corev1.ContainerStatus {
	for i := range pod.Status.ContainerStatuses {
		if pod.Status.ContainerStatuses[i].Name == biz.UserContainerName {
			return &pod.Status.ContainerStatuses[i]
		}
	}
	return nil
}

func proxyUnready(pod *corev1.Pod) bool {
	for i := range pod.Status.ContainerStatuses {
		proxy := &pod.Status.ContainerStatuses[i]
		if proxy.Name == queueProxyContainer {
			return proxy.State.Running != nil && !proxy.Ready
		}
	}
	return false
}

func podDiagnostic(pod *corev1.Pod, rev *v1.Revision) *v1.DeploymentDiagnostic {
	if pod.DeletionTimestamp != nil {
		return nil
	}
	for i := range pod.Status.Conditions {
		c := &pod.Status.Conditions[i]
		if c.Type == corev1.PodScheduled && c.Status == corev1.ConditionFalse && c.Reason == corev1.PodReasonUnschedulable {
			return classifyFailure(c.Reason, c.Message, rev.GetContainer(), c.LastTransitionTime.Time)
		}
	}
	app := userContainerStatus(pod)
	if app == nil {
		return nil
	}
	if app.State.Running != nil {
		if !app.Ready || proxyUnready(pod) {
			return &v1.DeploymentDiagnostic{Reason: v1.DiagnosticReason_DIAGNOSTIC_REASON_HEALTH_CHECK_FAILED}
		}
		return nil
	}
	waiting := app.State.Waiting
	if waiting != nil && waiting.Reason != "CrashLoopBackOff" {
		return classifyFailure(waiting.Reason, waiting.Message, rev.GetContainer(), time.Time{})
	}
	terminated := app.State.Terminated
	if terminated == nil {
		terminated = app.LastTerminationState.Terminated
	}
	if terminated == nil {
		if waiting != nil {
			return &v1.DeploymentDiagnostic{Reason: v1.DiagnosticReason_DIAGNOSTIC_REASON_CONTAINER_EXITED, RestartCount: new(app.RestartCount)}
		}
		return nil
	}
	// The application can write the termination message itself. Only trust
	// the runtime's reason and exit status, including an explicit exit zero.
	d := classifyFailure(terminated.Reason, "", rev.GetContainer(), terminated.FinishedAt.Time)
	if d == nil {
		d = &v1.DeploymentDiagnostic{
			Reason:       v1.DiagnosticReason_DIAGNOSTIC_REASON_CONTAINER_EXITED,
			ObservedTime: k8s.ProtoTimestamp(terminated.FinishedAt.Time),
		}
	}
	d.RestartCount = new(app.RestartCount)
	d.ExitCode = new(terminated.ExitCode)
	return d
}

func eventDiagnostic(ev *corev1.Event, rev *v1.Revision) (*v1.DeploymentDiagnostic, bool) {
	if ev.Type == corev1.EventTypeNormal {
		return nil, false
	}
	field := ev.InvolvedObject.FieldPath
	proxy := strings.Contains(field, "{"+queueProxyContainer+"}")
	if !proxy && strings.HasPrefix(field, "spec.") && field != "spec.containers{"+biz.UserContainerName+"}" {
		return nil, false
	}
	_, observed := extractEventTimestamps(ev)
	if ev.Reason == "Unhealthy" || ev.Reason == "ProbeError" || probeFailure.MatchString(ev.Message) {
		internal := proxy || internalPort.MatchString(ev.Message) ||
			field == "" && strings.HasPrefix(ev.Message, "Readiness probe failed: HTTP probe failed")
		return healthDiagnostic(ev.Message, rev.GetContainer(), internal, observed), internal
	}
	if proxy || strings.Contains(ev.Message, queueProxyContainer) {
		return nil, false
	}
	if ev.InvolvedObject.Kind == "Route" || strings.HasPrefix(ev.Message, "Failed to create Route ") {
		return &v1.DeploymentDiagnostic{Reason: v1.DiagnosticReason_DIAGNOSTIC_REASON_ROUTE_NOT_READY, ObservedTime: k8s.ProtoTimestamp(observed)}, false
	}
	return classifyFailure(ev.Reason, ev.Message, rev.GetContainer(), observed), false
}

// Conditions, waiting reasons and events share the same failure vocabulary.
// Only structured observations leave this function, never the source message.
func classifyFailure(reason, message string, c *v1.Container, observed time.Time) *v1.DeploymentDiagnostic {
	var d v1.DeploymentDiagnostic
	lower := strings.ToLower(message)
	switch {
	case reason == "OOMKilled":
		d.Reason = v1.DiagnosticReason_DIAGNOSTIC_REASON_OUT_OF_MEMORY
		d.FieldPath = v1.ServiceFields.TemplateContainerMemory.String()
		d.MemoryLimit = c.GetMemory()
	case strings.HasPrefix(reason, "ExitCode"):
		code, err := strconv.ParseInt(strings.TrimPrefix(reason, "ExitCode"), 10, 32)
		if err != nil {
			return nil
		}
		d.Reason = v1.DiagnosticReason_DIAGNOSTIC_REASON_CONTAINER_EXITED
		d.ExitCode = new(int32(code))
	case reason == "FailedScheduling" || reason == corev1.PodReasonUnschedulable:
		d.Reason = v1.DiagnosticReason_DIAGNOSTIC_REASON_SCHEDULING_FAILED
		switch {
		case strings.Contains(lower, "insufficient memory"):
			d.FieldPath = v1.ServiceFields.TemplateContainerMemory.String()
		case strings.Contains(lower, "insufficient cpu"):
			d.FieldPath = v1.ServiceFields.TemplateContainerCpu.String()
		}
	case reason == servingv1.ReasonContainerMissing || reason == "ErrImagePull" || reason == "ImagePullBackOff" ||
		reason == "InvalidImageName" || reason == "ErrImageNeverPull" || reason == "FailedToRetrieveImagePullSecret" ||
		strings.Contains(lower, "failed to pull image") || strings.Contains(lower, "back-off pulling image") ||
		strings.Contains(lower, "unable to fetch image") || strings.Contains(lower, "failed to resolve digest") ||
		strings.Contains(lower, "errimagepull") || strings.Contains(lower, "imagepullbackoff"):
		d.Reason = v1.DiagnosticReason_DIAGNOSTIC_REASON_IMAGE_PULL_FAILED
		d.FieldPath = v1.ServiceFields.TemplateContainerImage.String()
		if reason == "FailedToRetrieveImagePullSecret" || strings.Contains(lower, "unauthorized") ||
			strings.Contains(lower, "authentication required") || strings.Contains(lower, "no basic auth") || strings.Contains(lower, "pull access denied") {
			d.FieldPath = v1.ServiceFields.RegistryAuth.String()
		}
	case reason == "CreateContainerConfigError" || strings.Contains(lower, "createcontainerconfigerror") ||
		(strings.Contains(lower, "secret") || strings.Contains(lower, "configmap")) &&
			(strings.Contains(lower, "not found") || strings.Contains(lower, "couldn't find key") || strings.Contains(lower, "non-existent")):
		d.Reason = v1.DiagnosticReason_DIAGNOSTIC_REASON_CONFIGURATION_ERROR
		d.FieldPath = v1.ServiceFields.TemplateContainerEnv.String()
	case reason == "StartError" || reason == "RunContainerError" || reason == "CreateContainerError" || reason == "ContainerCannotRun" ||
		strings.Contains(lower, "executable file not found") || strings.Contains(lower, "exec format error") ||
		strings.Contains(lower, "exec:") && (strings.Contains(lower, "no such file") || strings.Contains(lower, "permission denied")):
		d.Reason = v1.DiagnosticReason_DIAGNOSTIC_REASON_CONFIGURATION_ERROR
		d.FieldPath = v1.ServiceFields.TemplateContainerCommand.String()
	case reason == "CrashLoopBackOff" || reason == "ContainerExited" || strings.Contains(lower, "back-off restarting") || strings.Contains(lower, "container failed with:"):
		d.Reason = v1.DiagnosticReason_DIAGNOSTIC_REASON_CONTAINER_EXITED
	case reason == servingv1.ReasonProgressDeadlineExceeded:
		d.Reason = v1.DiagnosticReason_DIAGNOSTIC_REASON_HEALTH_CHECK_FAILED
		d.FieldPath = v1.ServiceFields.TemplateContainerContainerPort.String()
		d.Message = "timeout"
		if port := c.GetContainerPort(); port > 0 {
			d.TargetPort = &port
		}
	case reason == "HealthCheckFailed" || reason == "ReadinessProbeFailed" || probeFailure.MatchString(message):
		return healthDiagnostic(message, c, internalPort.MatchString(message), observed)
	case reason == "CreationFailed" || strings.HasPrefix(message, "Revision creation failed"):
		d.Reason = v1.DiagnosticReason_DIAGNOSTIC_REASON_CONFIGURATION_ERROR
	default:
		return nil
	}
	d.ObservedTime = k8s.ProtoTimestamp(observed)
	return &d
}

var (
	probeFailure = regexp.MustCompile(`(?i)^(readiness|startup|liveness) probe (failed|errored): `)
	internalPort = regexp.MustCompile(`:80(?:12|13)(?:\D|$)`)
	httpFailure  = regexp.MustCompile(`(?i)status ?code:?\s*([45]\d\d)\b`)
	refusal      = regexp.MustCompile(`^(?:aggressive probe error \(failed \d+ times\): )?(?:Get "https?://([^/"]+)[^"]*": )?dial tcp[46]? ([^ ]+): (?:connect: )?connection refused$`)
)

// Keep the destination and refusal in the same dial error. A URL mentioned
// elsewhere in the event (including a redirect) does not identify that dial.
func refusedTarget(message string) netip.AddrPort {
	match := refusal.FindStringSubmatch(message)
	if match == nil || match[1] != "" && match[1] != match[2] {
		return netip.AddrPort{}
	}
	addr, err := netip.ParseAddrPort(match[2])
	if err != nil || addr.Port() == 8012 || addr.Port() == 8013 {
		return netip.AddrPort{}
	}
	return addr
}

func healthDiagnostic(message string, c *v1.Container, internal bool, observed time.Time) *v1.DeploymentDiagnostic {
	d := &v1.DeploymentDiagnostic{Reason: v1.DiagnosticReason_DIAGNOSTIC_REASON_HEALTH_CHECK_FAILED, ObservedTime: k8s.ProtoTimestamp(observed)}
	lower := strings.ToLower(message)
	if strings.Contains(lower, "deadline exceeded") || strings.Contains(lower, "timeout") || strings.Contains(lower, "timed out") {
		d.Message = "timeout"
	} else if code := httpFailure.FindStringSubmatch(message); code != nil {
		d.Message = "HTTP " + code[1]
	}
	if internal {
		return d
	}
	port, path := c.GetContainerPort(), v1.ServiceFields.TemplateContainerContainerPort
	var probe *v1.Probe
	var httpPort, tcpPort v1.ServiceFieldPath
	switch {
	case strings.HasPrefix(lower, "startup probe "):
		probe = c.GetStartupProbe()
		d.FieldPath = v1.ServiceFields.TemplateContainerStartupProbe.String()
		httpPort, tcpPort = v1.ServiceFields.TemplateContainerStartupProbeHttpGetPort, v1.ServiceFields.TemplateContainerStartupProbeTcpSocketPort
	case strings.HasPrefix(lower, "liveness probe "):
		probe = c.GetLivenessProbe()
		d.FieldPath = v1.ServiceFields.TemplateContainerLivenessProbe.String()
		httpPort, tcpPort = v1.ServiceFields.TemplateContainerLivenessProbeHttpGetPort, v1.ServiceFields.TemplateContainerLivenessProbeTcpSocketPort
	}
	if d.FieldPath != "" {
		switch {
		case probe.GetHttpGet() != nil:
			port, path = probe.GetHttpGet().GetPort(), httpPort
		case probe.GetTcpSocket() != nil:
			port, path = probe.GetTcpSocket().GetPort(), tcpPort
		default:
			d.FieldPath = ""
			return d
		}
	}
	if prefix := probeFailure.FindString(message); prefix != "" && port > 0 && int32(refusedTarget(message[len(prefix):]).Port()) == port {
		d.Reason = v1.DiagnosticReason_DIAGNOSTIC_REASON_CONNECTION_REFUSED
		d.FieldPath = path.String()
		d.TargetPort = &port
	}
	return d
}

// Cluster messages may embed a full registry response, termination log or
// credential object. Redact the whole unsafe message, including continuations.
var sensitiveMessage = regexp.MustCompile(`(?i)queue-proxy|aggressive probe error|http probe did not respond ready|container failed with:|dial tcp[46]? (?:127\.0\.0\.1|\[::1\]):|` +
	`(?:[a-z]+://|\b)[^\s/"']+:[^\s/"']*@|://[^\s"']*\?|authorization\b|\b(?:bearer|basic)\s+\S+|` +
	`(?:password|passwd|passphrase|token|api[_-]?key|access[_-]?key|secret[_-]?value|credential|cookie|private[_-]?key|signature)\b|` +
	`(?:secret|auth|username|data|stringData)[\\"']*\s*[:=]|dockerconfigjson|-----BEGIN |[\p{Cc}\p{Cf}]`)

func sanitizedMessage(raw string) string {
	if sensitiveMessage.MatchString(raw) {
		return "[REDACTED]"
	}
	return raw
}
