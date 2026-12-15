package data

import (
	"testing"
	"time"

	v1 "github.com/HoronLee/plateau/api/gen/go/plateau/cloudrun/v1"
	"github.com/HoronLee/plateau/app/cloudrun/service/internal/biz"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"knative.dev/pkg/apis"
	duckv1 "knative.dev/pkg/apis/duck/v1"
	"knative.dev/serving/pkg/apis/serving"
	servingv1 "knative.dev/serving/pkg/apis/serving/v1"
)

func TestDeploymentStatusRequiresObservedReadinessAndIdle(t *testing.T) {
	t.Parallel()
	rev := &servingv1.Revision{}
	rev.Generation = 1
	rev.Status.ObservedGeneration = 1
	rev.Status.InitializeConditions()
	rev.Status.MarkActiveFalse("NoTraffic", "")
	snapshot := &v1.Revision{Name: v1.NewRevisionName("proj", "local", "web", "web-00002").MustFormat(), ReplicaCountsKnown: true}
	rev.Status.MarkResourcesAvailableUnknown(servingv1.ReasonResolvingDigests, "")
	d := deploymentStatus(rev, snapshot)
	require.Equal(t, snapshot.Name, d.Revision)
	require.Equal(t, v1.DeploymentPhase_DEPLOYMENT_PHASE_STARTING, d.Phase)
	require.Nil(t, d.Diagnostic)

	snapshot.DesiredReplicas = 1
	require.Equal(t, v1.DeploymentPhase_DEPLOYMENT_PHASE_STARTING, deploymentStatus(rev, snapshot).Phase)
	rev.Status.MarkResourcesAvailableTrue()
	require.Equal(t, v1.DeploymentPhase_DEPLOYMENT_PHASE_WAITING_FOR_READINESS, deploymentStatus(rev, snapshot).Phase)
	rev.Status.MarkContainerHealthyTrue()
	snapshot.DesiredReplicas = 0
	snapshot.ReplicaCountsKnown = false
	require.Equal(t, v1.DeploymentPhase_DEPLOYMENT_PHASE_READY, deploymentStatus(rev, snapshot).Phase)
	snapshot.ReplicaCountsKnown = true
	require.Equal(t, v1.DeploymentPhase_DEPLOYMENT_PHASE_SCALED_TO_ZERO, deploymentStatus(rev, snapshot).Phase)
	rev.Status.MarkActiveUnknown(servingv1.ReasonDeploying, "")
	require.Equal(t, v1.DeploymentPhase_DEPLOYMENT_PHASE_READY, deploymentStatus(rev, snapshot).Phase)
	rev.Status.MarkContainerHealthyFalse(servingv1.ReasonContainerMissing, "Unable to fetch image: unauthorized")
	rev.Status.MarkResourcesAvailableFalse(servingv1.ReasonProgressDeadlineExceeded, "Initial scale was never achieved")
	d = deploymentStatus(rev, snapshot)
	require.Equal(t, v1.DeploymentPhase_DEPLOYMENT_PHASE_FAILED, d.Phase)
	require.Equal(t, v1.DiagnosticReason_DIAGNOSTIC_REASON_IMAGE_PULL_FAILED, d.Diagnostic.GetReason())
	require.Equal(t, "registry_auth", d.Diagnostic.GetFieldPath())
	rev.Status.MarkContainerHealthyFalse(servingv1.ExitCodeReason(0), "Container failed with: private payload")
	d = deploymentStatus(rev, snapshot)
	require.Equal(t, v1.DiagnosticReason_DIAGNOSTIC_REASON_CONTAINER_EXITED, d.Diagnostic.GetReason())
	require.Equal(t, new(int32(0)), d.Diagnostic.ExitCode)
	require.Empty(t, d.Diagnostic.Message)
	rev.Generation++
	require.Equal(t, v1.DeploymentPhase_DEPLOYMENT_PHASE_STARTING, deploymentStatus(rev, snapshot).Phase)
}

func TestProjectServingStatusSeparatesRouteAndLatestDeployment(t *testing.T) {
	t.Parallel()
	previous := v1.NewRevisionName("proj", "local", "web", "web-00001").MustFormat()
	latest := v1.NewRevisionName("proj", "local", "web", "web-00002").MustFormat()
	out := &v1.Service{
		LatestReadyRevision: previous, LatestCreatedRevision: latest,
		TrafficStatuses: []*v1.TrafficTargetStatus{{Revision: previous, Percent: 100}, {Revision: latest, Tag: "preview"}},
	}
	svc := &servingv1.Service{}
	svc.Generation = 2
	svc.Status.ObservedGeneration = 2
	svc.Status.Conditions = duckv1.Conditions{
		{Type: servingv1.ServiceConditionReady, Status: corev1.ConditionFalse},
		{Type: servingv1.ServiceConditionConfigurationsReady, Status: corev1.ConditionFalse, Reason: "RevisionFailed"},
		{Type: servingv1.ServiceConditionRoutesReady, Status: corev1.ConditionTrue},
	}
	projectServingStatus(out, svc)
	require.Equal(t, v1.ServingState_SERVING_STATE_SERVING, out.ServingState)
	require.Nil(t, out.RouteDiagnostic)
	require.Equal(t, latest, out.LatestDeployment.Revision)
	require.Equal(t, v1.DeploymentPhase_DEPLOYMENT_PHASE_FAILED, out.LatestDeployment.Phase)

	out.LatestCreatedRevision = previous
	svc.Status.Conditions[1].Message = "Revision creation failed with message: admission webhook denied the request."
	projectServingStatus(out, svc)
	require.Equal(t, v1.ServingState_SERVING_STATE_SERVING, out.ServingState)
	require.Empty(t, out.LatestDeployment.Revision)
	require.Equal(t, v1.DeploymentPhase_DEPLOYMENT_PHASE_STARTING, out.LatestDeployment.Phase)

	svc.Status.Conditions[1] = apis.Condition{Type: servingv1.ServiceConditionConfigurationsReady, Status: corev1.ConditionTrue}
	svc.Status.Conditions[2].Status = corev1.ConditionFalse
	projectServingStatus(out, svc)
	require.Equal(t, v1.ServingState_SERVING_STATE_UNAVAILABLE, out.ServingState)
	require.Equal(t, v1.DiagnosticReason_DIAGNOSTIC_REASON_ROUTE_NOT_READY, out.RouteDiagnostic.GetReason())
	require.Equal(t, v1.DeploymentPhase_DEPLOYMENT_PHASE_READY, out.LatestDeployment.Phase)
	require.Nil(t, out.LatestDeployment.Diagnostic)

	svc.Status.Conditions[2].Status = corev1.ConditionTrue
	out.TrafficStatuses = out.TrafficStatuses[1:]
	projectServingStatus(out, svc)
	require.Equal(t, v1.ServingState_SERVING_STATE_UNAVAILABLE, out.ServingState)
	require.Nil(t, out.RouteDiagnostic)
	out.TrafficStatuses = nil
	projectServingStatus(out, svc)
	require.Equal(t, v1.ServingState_SERVING_STATE_UNKNOWN, out.ServingState)
	out.LatestReadyRevision = ""
	projectServingStatus(out, svc)
	require.Equal(t, v1.ServingState_SERVING_STATE_UNAVAILABLE, out.ServingState)
}

func TestPodDiagnosticUsesOnlyApplicationEvidence(t *testing.T) {
	t.Parallel()
	rev := &v1.Revision{Container: &v1.Container{Memory: new("384Mi")}}
	pod := &corev1.Pod{}
	pod.Status.Conditions = []corev1.PodCondition{{Type: corev1.PodScheduled, Status: corev1.ConditionFalse, Reason: "Unschedulable", Message: "Insufficient cpu"}}
	require.Equal(t, v1.DiagnosticReason_DIAGNOSTIC_REASON_SCHEDULING_FAILED, podDiagnostic(pod, rev).GetReason())
	pod.Status.Conditions = nil
	pod.Status.ContainerStatuses = []corev1.ContainerStatus{
		{Name: "queue-proxy", RestartCount: 5, State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{Reason: "OOMKilled"}}},
		{Name: biz.UserContainerName, RestartCount: 2},
	}
	app := &pod.Status.ContainerStatuses[1]
	require.Nil(t, podDiagnostic(pod, rev))
	for _, tc := range []struct {
		reason, message string
		want            v1.DiagnosticReason
		field           string
	}{
		{"CreateContainerConfigError", `secret "env-ref" not found`, v1.DiagnosticReason_DIAGNOSTIC_REASON_CONFIGURATION_ERROR, "template.container.env"},
		{"RunContainerError", "exec: executable file not found", v1.DiagnosticReason_DIAGNOSTIC_REASON_CONFIGURATION_ERROR, "template.container.command"},
		{"ErrImagePull", "manifest unknown", v1.DiagnosticReason_DIAGNOSTIC_REASON_IMAGE_PULL_FAILED, "template.container.image"},
		{"ImagePullBackOff", "no basic auth credentials", v1.DiagnosticReason_DIAGNOSTIC_REASON_IMAGE_PULL_FAILED, "registry_auth"},
	} {
		app.State.Waiting = &corev1.ContainerStateWaiting{Reason: tc.reason, Message: tc.message}
		d := podDiagnostic(pod, rev)
		require.Equal(t, tc.want, d.GetReason(), tc.reason)
		require.Equal(t, tc.field, d.GetFieldPath(), tc.reason)
	}
	app.State.Waiting.Reason = "CrashLoopBackOff"
	app.LastTerminationState.Terminated = &corev1.ContainerStateTerminated{Reason: "Error", ExitCode: 137, Message: "Readiness probe failed: dial tcp 127.0.0.1:9847: connect: connection refused"}
	d := podDiagnostic(pod, rev)
	require.Equal(t, v1.DiagnosticReason_DIAGNOSTIC_REASON_CONTAINER_EXITED, d.GetReason())
	require.Equal(t, int32(137), d.GetExitCode())
	require.Equal(t, int32(2), d.GetRestartCount())
	app.LastTerminationState.Terminated.Reason = "OOMKilled"
	d = podDiagnostic(pod, rev)
	require.Equal(t, v1.DiagnosticReason_DIAGNOSTIC_REASON_OUT_OF_MEMORY, d.GetReason())
	require.Equal(t, "384Mi", d.GetMemoryLimit())
	require.Equal(t, "template.container.memory", d.GetFieldPath())
	app.State = corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}
	require.Equal(t, v1.DiagnosticReason_DIAGNOSTIC_REASON_HEALTH_CHECK_FAILED, podDiagnostic(pod, rev).GetReason())
	app.Ready = true
	require.Nil(t, podDiagnostic(pod, rev))
}

func TestEventDiagnosticVerifiesProbeTargets(t *testing.T) {
	t.Parallel()
	rev := &v1.Revision{Container: &v1.Container{
		ContainerPort: new(int32(9847)),
		StartupProbe:  &v1.Probe{ProbeType: &v1.Probe_HttpGet{HttpGet: &v1.HTTPGetAction{Port: new(int32(8090))}}},
		LivenessProbe: &v1.Probe{ProbeType: &v1.Probe_TcpSocket{TcpSocket: &v1.TCPSocketAction{Port: new(int32(8091))}}},
	}}
	ev := &corev1.Event{Reason: "Unhealthy", LastTimestamp: metav1.NewTime(time.Unix(1234, 0))}
	for _, tc := range []struct {
		message, detail string
		internal        bool
	}{
		{`Readiness probe failed: Get "http://192.168.194.61:8012/": context deadline exceeded`, "timeout", true},
		{`Readiness probe failed: Get "http://192.168.194.61:8013/": i/o timeout`, "timeout", true},
		{"Readiness probe failed: HTTP probe failed with statuscode: 503", "HTTP 503", true},
		{"Readiness probe failed: dial tcp 10.1.2.3:8012: connect: connection refused", "", true},
		{"Readiness probe failed: dial tcp 10.1.2.3:98470: connect: connection refused", "", false},
		{"Startup probe failed: dial tcp 10.1.2.3:9847: connect: connection refused", "", false},
		{"Liveness probe failed: dial tcp 10.1.2.3:8090: connect: connection refused", "", false},
		{`Readiness probe failed: Get "http://10.1.2.3:9080/health": dial tcp 10.1.2.3:9847: connect: connection refused`, "", false},
	} {
		ev.Message = tc.message
		d, internal := eventDiagnostic(ev, rev)
		require.Equal(t, tc.internal, internal, tc.message)
		require.Equal(t, v1.DiagnosticReason_DIAGNOSTIC_REASON_HEALTH_CHECK_FAILED, d.GetReason(), tc.message)
		require.Nil(t, d.TargetPort)
		require.Equal(t, tc.detail, d.GetMessage())
		require.Equal(t, tc.message, sanitizedMessage(tc.message))
		require.Equal(t, int64(1234), d.GetObservedTime().GetSeconds())
	}
	for _, tc := range []struct {
		message, field string
		port           int32
	}{
		{"Readiness probe failed: dial tcp 10.1.2.3:9847: connect: connection refused", "template.container.container_port", 9847},
		{`Startup probe failed: Get "http://10.1.2.3:8090/health": dial tcp 10.1.2.3:8090: connect: connection refused`, "template.container.startup_probe.http_get.port", 8090},
		{"Liveness probe failed: dial tcp [fd00::1]:8091: connect: connection refused", "template.container.liveness_probe.tcp_socket.port", 8091},
	} {
		ev.Message = tc.message
		d, internal := eventDiagnostic(ev, rev)
		require.False(t, internal)
		require.Equal(t, v1.DiagnosticReason_DIAGNOSTIC_REASON_CONNECTION_REFUSED, d.GetReason())
		require.Equal(t, tc.port, d.GetTargetPort())
		require.Equal(t, tc.field, d.GetFieldPath())
		d, _ = eventDiagnostic(ev, nil)
		require.Equal(t, v1.DiagnosticReason_DIAGNOSTIC_REASON_HEALTH_CHECK_FAILED, d.GetReason())
	}
	ev.InvolvedObject.FieldPath = "spec.containers{queue-proxy}"
	ev.Reason, ev.Message = "BackOff", "Back-off restarting failed container"
	d, internal := eventDiagnostic(ev, rev)
	require.False(t, internal)
	require.Nil(t, d)
	ev.InvolvedObject.FieldPath = "spec.containers{user-container}"
	ev.Message = "Back-off pulling image registry.example/app:3"
	d, _ = eventDiagnostic(ev, rev)
	require.Equal(t, v1.DiagnosticReason_DIAGNOSTIC_REASON_IMAGE_PULL_FAILED, d.GetReason())
}

func TestSanitizedMessageRejectsCredentialAndProxyPayloads(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{
		`Failed to pull image: Get "https://alice:` + `private@registry.example/"`,
		`Failed to create Revision: {"registry_auth":{"password":"private"}}`,
		`{"secret_value":"private"}`, `Authorization: Bearer private`, `access_token=private`,
		`{\"accessToken\":\"private\"}`, `Container arguments: --api-key private`, `registry credential: private`,
		`Get "https://host/?signature=private"`, `Container failed with: private`,
		`queue-proxy private`, `aggressive probe error (failed 201 times): dial tcp 127.0.0.1:9847: connect: connection refused`,
		"plain text\nprivate", "\x1b]0;private\a",
	} {
		require.Equal(t, "[REDACTED]", sanitizedMessage(raw))
	}
	for _, raw := range []string{`secret "env-ref" not found`, "0/2 nodes are available: 2 Insufficient cpu", "Revision created"} {
		require.Equal(t, raw, sanitizedMessage(raw))
	}
}

func TestPreviousReadyPortNeverSelectsNewerReadyRevision(t *testing.T) {
	t.Parallel()

	base := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	makeRev := func(name string, uid types.UID, gen string, created time.Time, port int32, ready bool) servingv1.Revision {
		rev := servingv1.Revision{
			ObjectMeta: metav1.ObjectMeta{
				Name:              name,
				Namespace:         "pcp-proj",
				UID:               uid,
				Generation:        1,
				CreationTimestamp: metav1.NewTime(created),
				Labels: map[string]string{
					serving.ServiceLabelKey:                 "web",
					serving.ServiceUIDLabelKey:              "svc-uid",
					serving.ConfigurationGenerationLabelKey: gen,
				},
			},
			Spec: servingv1.RevisionSpec{
				PodSpec: corev1.PodSpec{
					Containers: []corev1.Container{{
						Name:  biz.UserContainerName,
						Image: "ghcr.io/acme/web:v1",
						Ports: []corev1.ContainerPort{{ContainerPort: port}},
					}},
				},
			},
		}
		rev.Status.ObservedGeneration = 1
		rev.Status.InitializeConditions()
		if ready {
			rev.Status.MarkResourcesAvailableTrue()
			rev.Status.MarkContainerHealthyTrue()
			rev.Status.MarkActiveTrue()
		} else {
			rev.Status.MarkResourcesAvailableFalse(servingv1.ReasonProgressDeadlineExceeded, "Initial scale was never achieved")
			rev.Status.MarkActiveFalse(servingv1.ReasonProgressDeadlineExceeded, "Initial scale was never achieved")
		}
		return rev
	}

	rev1 := makeRev("web-00001", "uid-1", "1", base, 9898, true)
	rev2 := makeRev("web-00002", "uid-2", "2", base.Add(time.Minute), 9847, false)
	rev3 := makeRev("web-00003", "uid-3", "3", base.Add(2*time.Minute), 8080, true)
	rev4 := makeRev("web-00004", "uid-4", "4", base.Add(3*time.Minute), 7070, false)
	all := []servingv1.Revision{rev1, rev2, rev3, rev4}

	svc := &servingv1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "pcp-proj", UID: "svc-uid"},
	}
	normCfg, err := biz.NormalizeConfig(nil)
	require.NoError(t, err)
	d := &Data{cfg: normCfg}

	// Viewing historical failed 00002 after 00003 (8080) succeeded must still point to 00001 (9898), never 8080.
	out2 := projectKnativeRevision(v1.NewRevisionName("proj", "local", "web", "web-00002"), &rev2, d.cfg)
	d.enrichNonReadyRevision(t.Context(), nil, svc, &rev2, out2, all)
	diag2 := out2.GetDeployment().GetDiagnostic()
	require.Equal(t, v1.DeploymentPhase_DEPLOYMENT_PHASE_FAILED, out2.GetDeployment().GetPhase())
	require.Equal(t, v1.DiagnosticReason_DIAGNOSTIC_REASON_HEALTH_CHECK_FAILED, diag2.GetReason())
	require.Equal(t, "timeout", diag2.GetMessage())
	require.Equal(t, "template.container.container_port", diag2.GetFieldPath())
	require.Equal(t, int32(9847), diag2.GetTargetPort())
	require.NotNil(t, diag2.PreviousReadyPort)
	require.Equal(t, int32(9898), diag2.GetPreviousReadyPort())

	// Viewing 00004 after 00003 succeeded must compare against 00003 (8080).
	out4 := projectKnativeRevision(v1.NewRevisionName("proj", "local", "web", "web-00004"), &rev4, d.cfg)
	d.enrichNonReadyRevision(t.Context(), nil, svc, &rev4, out4, all)
	diag4 := out4.GetDeployment().GetDiagnostic()
	require.Equal(t, int32(7070), diag4.GetTargetPort())
	require.NotNil(t, diag4.PreviousReadyPort)
	require.Equal(t, int32(8080), diag4.GetPreviousReadyPort())

	// Once 00001 is garbage-collected, 00002 has no older surviving ready revision and must omit previous_ready_port.
	out2NoOlder := projectKnativeRevision(v1.NewRevisionName("proj", "local", "web", "web-00002"), &rev2, d.cfg)
	d.enrichNonReadyRevision(t.Context(), nil, svc, &rev2, out2NoOlder, []servingv1.Revision{rev2, rev3, rev4})
	require.Equal(t, int32(9847), out2NoOlder.GetDeployment().GetDiagnostic().GetTargetPort())
	require.Nil(t, out2NoOlder.GetDeployment().GetDiagnostic().PreviousReadyPort)

	// HTTP 5xx readiness failures indicate an application status failure rather than a port mismatch.
	httpDiag := &v1.DeploymentDiagnostic{
		Reason:  v1.DiagnosticReason_DIAGNOSTIC_REASON_HEALTH_CHECK_FAILED,
		Message: "HTTP 503",
	}
	attachPortGuidance(httpDiag, out2.GetContainer(), new(int32(9898)))
	require.Nil(t, httpDiag.TargetPort)
	require.Nil(t, httpDiag.PreviousReadyPort)
}
