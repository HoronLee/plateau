package data

import (
	"errors"
	"slices"
	"strconv"
	"strings"

	cloudrunv1 "github.com/HoronLee/plateau/api/gen/go/plateau/cloudrun/v1"
	"github.com/HoronLee/plateau/app/cloudrun/service/internal/biz"
	conf "github.com/HoronLee/plateau/app/cloudrun/service/internal/conf/gen"
	"github.com/HoronLee/plateau/infra/k8s"
	"google.golang.org/protobuf/proto"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"knative.dev/networking/pkg/apis/networking"
	"knative.dev/pkg/apis"
	duckv1 "knative.dev/pkg/apis/duck/v1"
	"knative.dev/serving/pkg/apis/autoscaling"
	"knative.dev/serving/pkg/apis/serving"
	servingv1 "knative.dev/serving/pkg/apis/serving/v1"
)

const (
	annotationServiceUID = "plateau.dev/service-uid"
	annotationRouteCode  = "plateau.dev/route-code"
)

func matchesProject(m metav1.Object, project string) bool {
	label, hasLabel := m.GetLabels()[k8s.MetadataKeyProjectID]
	annotation, hasAnnotation := m.GetAnnotations()[k8s.MetadataKeyProjectID]
	return (!hasLabel || label == project) && (!hasAnnotation || annotation == project)
}

func ownedService(svc *servingv1.Service, ns string, name cloudrunv1.ServiceName, uid string) bool {
	return uid != "" && svc.UID != "" && svc.Namespace == ns && svc.Name == name.Service &&
		svc.Annotations[annotationServiceUID] == uid && svc.Annotations[k8s.MetadataKeyProjectID] == name.Project &&
		svc.Annotations[annotationRouteCode] == RouteCode(name.Project, name.Location) &&
		svc.Labels[k8s.LabelManagedBy] == k8s.ManagedByPlateau && svc.Labels[labelCloudRunService] == name.Service && matchesProject(svc, name.Project)
}

func buildKnativeService(
	ns string,
	name cloudrunv1.ServiceName,
	catalogUID string,
	spec *cloudrunv1.Service,
	refs credentialRefs,
) (*servingv1.Service, error) {
	labels := managedObjectLabels(name.Project, name.Service)
	applyIngressVisibilityLabel(labels, spec.GetIngress())

	annotations := managedObjectAnnotations(name.Project)
	annotations[annotationServiceUID] = catalogUID
	annotations[annotationRouteCode] = RouteCode(name.Project, name.Location)

	tmplSpec, err := buildKnativeRevisionTemplate(name, spec.GetTemplate(), refs)
	if err != nil {
		return nil, err
	}

	return &servingv1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:        name.Service,
			Namespace:   ns,
			Labels:      labels,
			Annotations: annotations,
		},
		Spec: servingv1.ServiceSpec{
			ConfigurationSpec: servingv1.ConfigurationSpec{
				Template: tmplSpec,
			},
			RouteSpec: servingv1.RouteSpec{
				Traffic: buildKnativeTraffic(spec.GetTraffic()),
			},
		},
	}, nil
}

func applyIngressVisibilityLabel(labels map[string]string, ingress cloudrunv1.IngressTraffic) {
	if ingress == cloudrunv1.IngressTraffic_INGRESS_TRAFFIC_INTERNAL_ONLY {
		labels[networking.VisibilityLabelKey] = serving.VisibilityClusterLocal
	} else {
		delete(labels, networking.VisibilityLabelKey)
	}
}

func buildKnativeRevisionTemplate(
	name cloudrunv1.ServiceName,
	tmpl *cloudrunv1.RevisionTemplate,
	refs credentialRefs,
) (servingv1.RevisionTemplateSpec, error) {
	c := tmpl.GetContainer()
	cpuQty, err := resource.ParseQuantity(c.GetCpu())
	if err != nil {
		return servingv1.RevisionTemplateSpec{}, biz.InvalidSpecf("invalid cpu quantity: %v", err)
	}
	memQty, err := resource.ParseQuantity(c.GetMemory())
	if err != nil {
		return servingv1.RevisionTemplateSpec{}, biz.InvalidSpecf("invalid memory quantity: %v", err)
	}

	portName := "http1"
	if c.GetProtocol() == cloudrunv1.ContainerPortProtocol_CONTAINER_PORT_PROTOCOL_H2C {
		portName = "h2c"
	}

	envList := make([]corev1.EnvVar, 0, len(c.GetEnv()))
	for _, item := range c.GetEnv() {
		switch src := item.GetValueSource().(type) {
		case *cloudrunv1.EnvVar_SecretValue, *cloudrunv1.EnvVar_RetainSecret:
			envList = append(envList, corev1.EnvVar{
				Name: item.GetName(),
				ValueFrom: &corev1.EnvVarSource{
					SecretKeyRef: &corev1.SecretKeySelector{
						LocalObjectReference: corev1.LocalObjectReference{Name: refs.env},
						Key:                  item.GetName(),
					},
				},
			})
		case *cloudrunv1.EnvVar_Value:
			envList = append(envList, corev1.EnvVar{
				Name:  item.GetName(),
				Value: src.Value,
			})
		default:
			envList = append(envList, corev1.EnvVar{Name: item.GetName()})
		}
	}

	resList := corev1.ResourceList{
		corev1.ResourceCPU:    cpuQty,
		corev1.ResourceMemory: memQty,
	}

	container := corev1.Container{
		Name:    biz.UserContainerName,
		Image:   c.GetImage(),
		Command: slices.Clone(c.GetCommand()),
		Args:    slices.Clone(c.GetArgs()),
		Ports: []corev1.ContainerPort{
			{
				Name:          portName,
				ContainerPort: c.GetContainerPort(),
			},
		},
		Env: envList,
		Resources: corev1.ResourceRequirements{
			Requests: resList,
			Limits:   resList,
		},
		StartupProbe:  buildK8sProbe(c.GetStartupProbe()),
		LivenessProbe: buildK8sProbe(c.GetLivenessProbe()),
	}

	concurrency := int64(tmpl.GetMaxInstanceRequestConcurrency())
	timeoutSec := int64(tmpl.GetTimeoutSeconds())
	automountSAToken := false

	return servingv1.RevisionTemplateSpec{
		ObjectMeta: metav1.ObjectMeta{
			Labels: managedObjectLabels(name.Project, name.Service),
			Annotations: map[string]string{
				autoscaling.ClassAnnotationKey:    autoscaling.KPA,
				autoscaling.MinScaleAnnotationKey: strconv.Itoa(int(tmpl.GetMinInstanceCount())),
				autoscaling.MaxScaleAnnotationKey: strconv.Itoa(int(tmpl.GetMaxInstanceCount())),
			},
		},
		Spec: servingv1.RevisionSpec{
			ContainerConcurrency: &concurrency,
			TimeoutSeconds:       &timeoutSec,
			PodSpec: corev1.PodSpec{
				AutomountServiceAccountToken: &automountSAToken,
				ImagePullSecrets:             refs.pullSecrets(),
				Containers:                   []corev1.Container{container},
			},
		},
	}, nil
}

func buildK8sProbe(in *cloudrunv1.Probe) *corev1.Probe {
	if in == nil {
		return nil
	}
	out := &corev1.Probe{
		InitialDelaySeconds: in.GetInitialDelaySeconds(),
		TimeoutSeconds:      in.GetTimeoutSeconds(),
		PeriodSeconds:       in.GetPeriodSeconds(),
		FailureThreshold:    in.GetFailureThreshold(),
	}
	switch action := in.GetProbeType().(type) {
	case *cloudrunv1.Probe_HttpGet:
		out.ProbeHandler = corev1.ProbeHandler{
			HTTPGet: &corev1.HTTPGetAction{
				Path: action.HttpGet.GetPath(),
				Port: intstr.FromInt32(action.HttpGet.GetPort()),
			},
		}
	case *cloudrunv1.Probe_TcpSocket:
		out.ProbeHandler = corev1.ProbeHandler{
			TCPSocket: &corev1.TCPSocketAction{
				Port: intstr.FromInt32(action.TcpSocket.GetPort()),
			},
		}
	}
	return out
}

func buildKnativeTraffic(targets []*cloudrunv1.TrafficTarget) []servingv1.TrafficTarget {
	if len(targets) == 0 {
		latest := true
		pct := int64(100)
		return []servingv1.TrafficTarget{
			{
				LatestRevision: &latest,
				Percent:        &pct,
			},
		}
	}
	out := make([]servingv1.TrafficTarget, 0, len(targets))
	for _, item := range targets {
		pct := int64(item.GetPercent())
		switch tgt := item.GetTarget().(type) {
		case *cloudrunv1.TrafficTarget_Revision:
			latest := false
			out = append(out, servingv1.TrafficTarget{
				LatestRevision: &latest,
				RevisionName:   tgt.Revision,
				Percent:        &pct,
				Tag:            item.GetTag(),
			})
		default:
			latest := true
			out = append(out, servingv1.TrafficTarget{
				LatestRevision: &latest,
				Percent:        &pct,
				Tag:            item.GetTag(),
			})
		}
	}
	return out
}

func projectKnativeService(
	name cloudrunv1.ServiceName,
	catalog *cloudrunv1.Service,
	knSvc *servingv1.Service,
	cfg *conf.Cloudrun,
) *cloudrunv1.Service {
	out := proto.CloneOf(catalog)
	out.Name = name.MustFormat()

	ingress := cloudrunv1.IngressTraffic_INGRESS_TRAFFIC_ALL
	if knSvc.Labels[networking.VisibilityLabelKey] == serving.VisibilityClusterLocal {
		ingress = cloudrunv1.IngressTraffic_INGRESS_TRAFFIC_INTERNAL_ONLY
	}
	out.Ingress = &ingress
	out.HasRegistryAuth = len(knSvc.Spec.Template.Spec.ImagePullSecrets) > 0
	out.RegistryAuth = nil
	out.Template = projectRevisionTemplate(&knSvc.Spec.Template, cfg)
	out.Traffic = projectDesiredTraffic(name, knSvc.Spec.Traffic)
	out.Generation = knSvc.Generation
	out.ObservedGeneration = knSvc.Status.ObservedGeneration
	out.Conditions = projectConditions(knSvc.Status.Conditions)
	out.Reconciling = isReconciling(knSvc.Generation, knSvc.Status.ObservedGeneration, knSvc.Status.Conditions)

	if rev := knSvc.Status.LatestReadyRevisionName; rev != "" {
		out.LatestReadyRevision = cloudrunv1.NewRevisionName(name.Project, name.Location, name.Service, rev).MustFormat()
	}
	if rev := knSvc.Status.LatestCreatedRevisionName; rev != "" {
		out.LatestCreatedRevision = cloudrunv1.NewRevisionName(name.Project, name.Location, name.Service, rev).MustFormat()
	}
	if knSvc.Status.URL != nil {
		out.Uri = knSvc.Status.URL.String()
	}
	out.TrafficStatuses = projectObservedTraffic(name, knSvc.Status.Traffic)
	projectServingStatus(out, knSvc)
	return out
}

func projectCatalogConditionService(
	catalog *cloudrunv1.Service,
	status cloudrunv1.ConditionStatus,
	reason, message string,
) *cloudrunv1.Service {
	out := proto.CloneOf(catalog)
	out.RegistryAuth = nil
	out.HasRegistryAuth = false
	out.Template = nil
	out.Traffic = nil
	out.TrafficStatuses = nil
	out.Reconciling = false
	out.ServingState = cloudrunv1.ServingState_SERVING_STATE_UNKNOWN
	if status == cloudrunv1.ConditionStatus_CONDITION_STATUS_FALSE {
		out.ServingState = cloudrunv1.ServingState_SERVING_STATE_UNAVAILABLE
	}
	out.Conditions = []*cloudrunv1.Condition{
		{
			Type:    string(servingv1.ServiceConditionReady),
			Status:  status,
			Reason:  reason,
			Message: message,
		},
	}
	return out
}

func projectRevisionTemplate(tmpl *servingv1.RevisionTemplateSpec, cfg *conf.Cloudrun) *cloudrunv1.RevisionTemplate {
	minInst, maxInst := parseScaleAnnotations(tmpl.Annotations, cfg)
	concurrency, timeoutSec := projectConcurrencyAndTimeout(&tmpl.Spec, cfg)
	return &cloudrunv1.RevisionTemplate{
		MinInstanceCount:              &minInst,
		MaxInstanceCount:              &maxInst,
		MaxInstanceRequestConcurrency: &concurrency,
		TimeoutSeconds:                &timeoutSec,
		Container:                     projectContainer(tmpl.Spec.Containers, cfg),
	}
}

func projectConcurrencyAndTimeout(spec *servingv1.RevisionSpec, cfg *conf.Cloudrun) (int32, int32) {
	concurrency := cfg.GetDefaultMaxConcurrency()
	if spec.ContainerConcurrency != nil && *spec.ContainerConcurrency > 0 {
		concurrency = int32(*spec.ContainerConcurrency)
	}
	timeoutSec := cfg.GetDefaultTimeoutSeconds()
	if spec.TimeoutSeconds != nil && *spec.TimeoutSeconds > 0 {
		timeoutSec = int32(*spec.TimeoutSeconds)
	}
	return concurrency, timeoutSec
}

func parseScaleAnnotations(annotations map[string]string, cfg *conf.Cloudrun) (int32, int32) {
	minInst := cfg.GetDefaultMinInstanceCount()
	if raw := autoscaling.MinScaleAnnotation.Value(annotations); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil {
			minInst = int32(parsed)
		}
	}
	maxInst := cfg.GetDefaultMaxInstanceCount()
	if raw := autoscaling.MaxScaleAnnotation.Value(annotations); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
			maxInst = int32(parsed)
		}
	}
	return minInst, maxInst
}

func projectContainer(containers []corev1.Container, cfg *conf.Cloudrun) *cloudrunv1.Container {
	if len(containers) == 0 {
		return &cloudrunv1.Container{}
	}
	selected := &containers[0]
	for i := range containers {
		if containers[i].Name == biz.UserContainerName {
			selected = &containers[i]
			break
		}
	}

	image := selected.Image
	cpuStr := biz.FormatCPUMilli(cfg.GetDefaultCpuMilli())
	if qty, ok := selected.Resources.Limits[corev1.ResourceCPU]; ok {
		cpuStr = qty.String()
	} else if qty, ok := selected.Resources.Requests[corev1.ResourceCPU]; ok {
		cpuStr = qty.String()
	}
	memStr := cfg.GetDefaultMemory()
	if qty, ok := selected.Resources.Limits[corev1.ResourceMemory]; ok {
		memStr = qty.String()
	} else if qty, ok := selected.Resources.Requests[corev1.ResourceMemory]; ok {
		memStr = qty.String()
	}

	port := biz.DefaultContainerPort
	protocol := cloudrunv1.ContainerPortProtocol_CONTAINER_PORT_PROTOCOL_HTTP1
	if len(selected.Ports) > 0 {
		if selected.Ports[0].ContainerPort > 0 {
			port = selected.Ports[0].ContainerPort
		}
		if selected.Ports[0].Name == "h2c" {
			protocol = cloudrunv1.ContainerPortProtocol_CONTAINER_PORT_PROTOCOL_H2C
		}
	}

	envList := make([]*cloudrunv1.EnvVar, 0, len(selected.Env))
	for _, ce := range selected.Env {
		if ce.ValueFrom != nil && ce.ValueFrom.SecretKeyRef != nil {
			envList = append(envList, &cloudrunv1.EnvVar{
				Name:      ce.Name,
				HasSecret: true,
			})
			continue
		}
		envList = append(envList, &cloudrunv1.EnvVar{
			Name:        ce.Name,
			ValueSource: &cloudrunv1.EnvVar_Value{Value: ce.Value},
		})
	}

	return &cloudrunv1.Container{
		Image:         &image,
		Command:       slices.Clone(selected.Command),
		Args:          slices.Clone(selected.Args),
		Env:           envList,
		Cpu:           &cpuStr,
		Memory:        &memStr,
		ContainerPort: &port,
		Protocol:      &protocol,
		StartupProbe:  projectProbe(selected.StartupProbe, port),
		LivenessProbe: projectProbe(selected.LivenessProbe, port),
	}
}

func projectProbe(in *corev1.Probe, defaultPort int32) *cloudrunv1.Probe {
	if in == nil {
		return nil
	}
	out := &cloudrunv1.Probe{}
	if in.InitialDelaySeconds > 0 {
		v := in.InitialDelaySeconds
		out.InitialDelaySeconds = &v
	}
	if in.TimeoutSeconds > 0 {
		v := in.TimeoutSeconds
		out.TimeoutSeconds = &v
	}
	if in.PeriodSeconds > 0 {
		v := in.PeriodSeconds
		out.PeriodSeconds = &v
	}
	if in.FailureThreshold > 0 {
		v := in.FailureThreshold
		out.FailureThreshold = &v
	}
	switch {
	case in.HTTPGet != nil:
		path := in.HTTPGet.Path
		if path == "" {
			path = "/"
		}
		port := defaultPort
		if in.HTTPGet.Port.IntVal > 0 {
			port = in.HTTPGet.Port.IntVal
		}
		out.ProbeType = &cloudrunv1.Probe_HttpGet{
			HttpGet: &cloudrunv1.HTTPGetAction{
				Path: &path,
				Port: &port,
			},
		}
	case in.TCPSocket != nil:
		port := defaultPort
		if in.TCPSocket.Port.IntVal > 0 {
			port = in.TCPSocket.Port.IntVal
		}
		out.ProbeType = &cloudrunv1.Probe_TcpSocket{
			TcpSocket: &cloudrunv1.TCPSocketAction{
				Port: &port,
			},
		}
	default:
		return nil
	}
	return out
}

func projectDesiredTraffic(name cloudrunv1.ServiceName, items []servingv1.TrafficTarget) []*cloudrunv1.TrafficTarget {
	out := make([]*cloudrunv1.TrafficTarget, 0, len(items))
	for _, item := range items {
		pct := int32(0)
		if item.Percent != nil {
			pct = int32(*item.Percent)
		}
		tgt := &cloudrunv1.TrafficTarget{
			Percent: &pct,
		}
		if item.Tag != "" {
			tag := item.Tag
			tgt.Tag = &tag
		}
		if item.RevisionName != "" && (item.LatestRevision == nil || !*item.LatestRevision) {
			tgt.Target = &cloudrunv1.TrafficTarget_Revision{
				Revision: cloudrunv1.NewRevisionName(name.Project, name.Location, name.Service, item.RevisionName).MustFormat(),
			}
		} else {
			tgt.Target = &cloudrunv1.TrafficTarget_LatestRevision{LatestRevision: true}
		}
		out = append(out, tgt)
	}
	return out
}

func projectObservedTraffic(name cloudrunv1.ServiceName, items []servingv1.TrafficTarget) []*cloudrunv1.TrafficTargetStatus {
	out := make([]*cloudrunv1.TrafficTargetStatus, 0, len(items))
	for _, item := range items {
		pct := int32(0)
		if item.Percent != nil {
			pct = int32(*item.Percent)
		}
		var revName string
		if item.RevisionName != "" {
			revName = cloudrunv1.NewRevisionName(name.Project, name.Location, name.Service, item.RevisionName).MustFormat()
		}
		var uri string
		if item.URL != nil {
			uri = item.URL.String()
		}
		out = append(out, &cloudrunv1.TrafficTargetStatus{
			LatestRevision: item.LatestRevision != nil && *item.LatestRevision,
			Revision:       revName,
			Percent:        pct,
			Tag:            item.Tag,
			Uri:            uri,
		})
	}
	return out
}

func projectConditions(conditions duckv1.Conditions) []*cloudrunv1.Condition {
	out := make([]*cloudrunv1.Condition, 0, len(conditions))
	for _, cond := range conditions {
		out = append(out, &cloudrunv1.Condition{
			Type:               string(cond.Type),
			Status:             mapConditionStatus(cond.Status),
			Reason:             cond.Reason,
			Message:            sanitizedMessage(cond.Message),
			LastTransitionTime: k8s.ProtoTimestamp(cond.LastTransitionTime.Inner.Time),
		})
	}
	return out
}

func mapConditionStatus(status corev1.ConditionStatus) cloudrunv1.ConditionStatus {
	switch status {
	case corev1.ConditionTrue:
		return cloudrunv1.ConditionStatus_CONDITION_STATUS_TRUE
	case corev1.ConditionFalse:
		return cloudrunv1.ConditionStatus_CONDITION_STATUS_FALSE
	case corev1.ConditionUnknown:
		return cloudrunv1.ConditionStatus_CONDITION_STATUS_UNKNOWN
	default:
		return cloudrunv1.ConditionStatus_CONDITION_STATUS_UNSPECIFIED
	}
}

func isReconciling(generation, observedGeneration int64, conditions duckv1.Conditions) bool {
	if generation != observedGeneration {
		return true
	}
	for _, cond := range conditions {
		if cond.Type == apis.ConditionReady && cond.Status == corev1.ConditionUnknown {
			return true
		}
	}
	return false
}

func translateK8sError(err error) error {
	if err == nil {
		return nil
	}
	kind := k8sErrorKind(err)
	if kind == biz.ErrInvalidSpec {
		return biz.InvalidSpecf("%s", err.Error())
	}
	return errors.Join(kind, err)
}

func k8sErrorKind(err error) error {
	if errors.Is(err, k8s.ErrNamespaceConflict) {
		return biz.ErrConflict
	}
	if errors.Is(err, k8s.ErrLocationNotFound) {
		return biz.ErrClusterUnavailable
	}
	switch {
	case apierrors.IsNotFound(err):
		return biz.ErrNotFound
	case apierrors.IsAlreadyExists(err), apierrors.IsConflict(err):
		return biz.ErrConflict
	case apierrors.IsInvalid(err), apierrors.IsBadRequest(err):
		return biz.ErrInvalidSpec
	case apierrors.IsTooManyRequests(err):
		return biz.ErrQuotaExceeded
	case apierrors.IsForbidden(err):
		lower := strings.ToLower(err.Error())
		if strings.Contains(lower, "exceeded quota") || strings.Contains(lower, "limitrange") || strings.Contains(lower, "quota") {
			return biz.ErrQuotaExceeded
		}
	}
	return biz.ErrClusterUnavailable
}
