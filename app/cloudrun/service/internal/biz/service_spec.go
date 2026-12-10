package biz

import (
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	cloudrunv1 "github.com/HoronLee/plateau/api/gen/go/plateau/cloudrun/v1"
	corecrud "github.com/HoronLee/plateau/crud"
	"google.golang.org/protobuf/proto"
	"k8s.io/apimachinery/pkg/api/resource"
)

var (
	serviceIDPattern  = regexp.MustCompile(`^[a-z]([a-z0-9-]{0,28}[a-z0-9])?$`)
	trafficTagPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,13}[a-z0-9])?$`)
	envNamePattern    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

	reservedEnvKeys = map[string]struct{}{
		"PORT":            {},
		"K_SERVICE":       {},
		"K_REVISION":      {},
		"K_CONFIGURATION": {},
	}
)

// ServiceUpdatePlan carries normalized update intentions resolved from PreparedUpdate.
type ServiceUpdatePlan struct {
	CatalogUpdated    bool
	DisplayName       string
	Description       *string
	IngressUpdated    bool
	Ingress           cloudrunv1.IngressTraffic
	RegistryUpdated   bool
	ClearRegistryAuth bool
	RegistryAuth      *cloudrunv1.RegistryAuth
	TemplateUpdated   bool
	EnvUpdated        bool
	Template          *cloudrunv1.RevisionTemplate
	TrafficUpdated    bool
	Traffic           []*cloudrunv1.TrafficTarget
	NewEtag           string
}

// ValidateServiceID checks RFC 1035 DNS label syntax and the 30-character CloudRun length ceiling.
func ValidateServiceID(serviceID string) error {
	if len(serviceID) == 0 || len(serviceID) > MaxServiceIDLength || !serviceIDPattern.MatchString(serviceID) {
		return InvalidSpecf("service_id %q must be a lowercase DNS label starting with a letter and at most %d characters", serviceID, MaxServiceIDLength)
	}
	return nil
}

func normalizeAndValidateCreateSpec(name cloudrunv1.ServiceName, input *cloudrunv1.Service) (*cloudrunv1.Service, error) {
	out := proto.CloneOf(input)
	if err := validateMetadataFields(out.DisplayName, out.Description); err != nil {
		return nil, err
	}

	ingress, err := normalizeIngress(out.GetIngress())
	if err != nil {
		return nil, err
	}
	out.Ingress = &ingress

	if out.RegistryAuth != nil {
		normAuth, authErr := normalizeRegistryAuth(out.RegistryAuth)
		if authErr != nil {
			return nil, authErr
		}
		out.RegistryAuth = normAuth
	}

	if out.Template == nil {
		return nil, InvalidSpecf("template is required")
	}
	normTmpl, err := normalizeAndValidateTemplate(out.Template, false)
	if err != nil {
		return nil, err
	}
	out.Template = normTmpl

	normTraffic, err := normalizeAndValidateTraffic(name, out.Traffic)
	if err != nil {
		return nil, err
	}
	out.Traffic = normTraffic
	return out, nil
}

func buildAndValidateUpdatePlan(
	name cloudrunv1.ServiceName,
	current *cloudrunv1.Service,
	prepared corecrud.PreparedUpdate[*cloudrunv1.Service],
	newEtag string,
) (ServiceUpdatePlan, error) {
	req := prepared.Resource()
	paths := prepared.WriteMask().GetPaths()
	if len(paths) == 0 {
		return ServiceUpdatePlan{}, InvalidSpecf("update_mask must select at least one mutable field")
	}

	plan := ServiceUpdatePlan{
		DisplayName: current.GetDisplayName(),
		NewEtag:     newEtag,
	}
	if current.Description != nil {
		desc := current.GetDescription()
		plan.Description = &desc
	}

	if prepared.Has(cloudrunv1.ServiceUpdateFields.DisplayName) {
		plan.CatalogUpdated = true
		plan.DisplayName = req.GetDisplayName()
	}
	if prepared.Has(cloudrunv1.ServiceUpdateFields.Description) {
		plan.CatalogUpdated = true
		if req.Description == nil || req.GetDescription() == "" {
			plan.Description = nil
		} else {
			desc := req.GetDescription()
			plan.Description = &desc
		}
	}
	var dnPtr *string
	if plan.CatalogUpdated {
		dn := plan.DisplayName
		dnPtr = &dn
	}
	if err := validateMetadataFields(dnPtr, plan.Description); err != nil {
		return ServiceUpdatePlan{}, err
	}

	if prepared.Has(cloudrunv1.ServiceUpdateFields.Ingress) {
		ingress, err := normalizeIngress(req.GetIngress())
		if err != nil {
			return ServiceUpdatePlan{}, err
		}
		plan.IngressUpdated = true
		plan.Ingress = ingress
	}

	if hasMaskPrefix(paths, "registry_auth.") {
		plan.RegistryUpdated = true
		ra := req.GetRegistryAuth()
		if ra == nil || (ra.Server == nil && ra.Username == nil && ra.Password == nil) {
			plan.ClearRegistryAuth = true
		} else {
			normAuth, err := normalizeRegistryAuth(ra)
			if err != nil {
				return ServiceUpdatePlan{}, err
			}
			plan.RegistryAuth = normAuth
		}
	}

	if hasMaskPrefix(paths, "template.") {
		plan.TemplateUpdated = true
		plan.EnvUpdated = prepared.Has(cloudrunv1.ServiceUpdateFields.TemplateContainerEnv)
		mergedTmpl := mergeTemplate(current.GetTemplate(), req.GetTemplate(), prepared, paths)
		normTmpl, err := normalizeAndValidateTemplate(mergedTmpl, true)
		if err != nil {
			return ServiceUpdatePlan{}, err
		}
		plan.Template = normTmpl
	}

	if prepared.Has(cloudrunv1.ServiceUpdateFields.Traffic) {
		plan.TrafficUpdated = true
		normTraffic, err := normalizeAndValidateTraffic(name, req.GetTraffic())
		if err != nil {
			return ServiceUpdatePlan{}, err
		}
		plan.Traffic = normTraffic
	}

	return plan, nil
}

func mergeTemplate(
	base *cloudrunv1.RevisionTemplate,
	patch *cloudrunv1.RevisionTemplate,
	prepared corecrud.PreparedUpdate[*cloudrunv1.Service],
	paths []string,
) *cloudrunv1.RevisionTemplate {
	merged := proto.CloneOf(base)
	if merged == nil {
		merged = &cloudrunv1.RevisionTemplate{}
	}
	if merged.Container == nil {
		merged.Container = &cloudrunv1.Container{}
	}
	if prepared.Has(cloudrunv1.ServiceUpdateFields.TemplateMinInstanceCount) {
		merged.MinInstanceCount = patch.MinInstanceCount
	}
	if prepared.Has(cloudrunv1.ServiceUpdateFields.TemplateMaxInstanceCount) {
		merged.MaxInstanceCount = patch.MaxInstanceCount
	}
	if prepared.Has(cloudrunv1.ServiceUpdateFields.TemplateMaxInstanceRequestConcurrency) {
		merged.MaxInstanceRequestConcurrency = patch.MaxInstanceRequestConcurrency
	}
	if prepared.Has(cloudrunv1.ServiceUpdateFields.TemplateTimeoutSeconds) {
		merged.TimeoutSeconds = patch.TimeoutSeconds
	}

	pc := patch.GetContainer()
	mc := merged.Container
	if prepared.Has(cloudrunv1.ServiceUpdateFields.TemplateContainerImage) {
		mc.Image = nil
		if pc != nil {
			mc.Image = pc.Image
		}
	}
	if prepared.Has(cloudrunv1.ServiceUpdateFields.TemplateContainerCommand) {
		mc.Command = nil
		if pc != nil {
			mc.Command = slices.Clone(pc.Command)
		}
	}
	if prepared.Has(cloudrunv1.ServiceUpdateFields.TemplateContainerArgs) {
		mc.Args = nil
		if pc != nil {
			mc.Args = slices.Clone(pc.Args)
		}
	}
	if prepared.Has(cloudrunv1.ServiceUpdateFields.TemplateContainerEnv) {
		mc.Env = nil
		if pc != nil {
			mc.Env = make([]*cloudrunv1.EnvVar, len(pc.Env))
			for i, item := range pc.Env {
				mc.Env[i] = proto.CloneOf(item)
			}
		}
	} else {
		// Existing secret env items were not touched by update_mask; mark them retain_secret so translation preserves them.
		for _, item := range mc.Env {
			if item.GetHasSecret() && item.GetValueSource() == nil {
				item.ValueSource = &cloudrunv1.EnvVar_RetainSecret{RetainSecret: true}
			}
		}
	}
	if prepared.Has(cloudrunv1.ServiceUpdateFields.TemplateContainerCpu) {
		mc.Cpu = nil
		if pc != nil {
			mc.Cpu = pc.Cpu
		}
	}
	if prepared.Has(cloudrunv1.ServiceUpdateFields.TemplateContainerMemory) {
		mc.Memory = nil
		if pc != nil {
			mc.Memory = pc.Memory
		}
	}
	if prepared.Has(cloudrunv1.ServiceUpdateFields.TemplateContainerContainerPort) {
		mc.ContainerPort = nil
		if pc != nil {
			mc.ContainerPort = pc.ContainerPort
		}
	}
	if prepared.Has(cloudrunv1.ServiceUpdateFields.TemplateContainerProtocol) {
		mc.Protocol = nil
		if pc != nil {
			mc.Protocol = pc.Protocol
		}
	}
	if hasMaskPrefix(paths, "template.container.startup_probe.") {
		var patchProbe *cloudrunv1.Probe
		if pc != nil {
			patchProbe = pc.StartupProbe
		}
		mc.StartupProbe = mergeProbe(mc.StartupProbe, patchProbe, paths, "template.container.startup_probe.")
	}
	if hasMaskPrefix(paths, "template.container.liveness_probe.") {
		var patchProbe *cloudrunv1.Probe
		if pc != nil {
			patchProbe = pc.LivenessProbe
		}
		mc.LivenessProbe = mergeProbe(mc.LivenessProbe, patchProbe, paths, "template.container.liveness_probe.")
	}
	return merged
}

func mergeProbe(base, patch *cloudrunv1.Probe, paths []string, prefix string) *cloudrunv1.Probe {
	allSelected := hasMaskPath(paths, prefix+"initial_delay_seconds") &&
		hasMaskPath(paths, prefix+"timeout_seconds") &&
		hasMaskPath(paths, prefix+"period_seconds") &&
		hasMaskPath(paths, prefix+"failure_threshold")
	if allSelected {
		if patch == nil || patch.GetProbeType() == nil {
			return nil
		}
		return proto.CloneOf(patch)
	}
	merged := proto.CloneOf(base)
	if merged == nil {
		merged = &cloudrunv1.Probe{}
	}
	if patch == nil {
		return merged
	}
	if hasMaskPath(paths, prefix+"initial_delay_seconds") {
		merged.InitialDelaySeconds = patch.InitialDelaySeconds
	}
	if hasMaskPath(paths, prefix+"timeout_seconds") {
		merged.TimeoutSeconds = patch.TimeoutSeconds
	}
	if hasMaskPath(paths, prefix+"period_seconds") {
		merged.PeriodSeconds = patch.PeriodSeconds
	}
	if hasMaskPath(paths, prefix+"failure_threshold") {
		merged.FailureThreshold = patch.FailureThreshold
	}
	if patch.GetProbeType() != nil {
		switch pt := patch.ProbeType.(type) {
		case *cloudrunv1.Probe_HttpGet:
			merged.ProbeType = &cloudrunv1.Probe_HttpGet{HttpGet: proto.CloneOf(pt.HttpGet)}
		case *cloudrunv1.Probe_TcpSocket:
			merged.ProbeType = &cloudrunv1.Probe_TcpSocket{TcpSocket: proto.CloneOf(pt.TcpSocket)}
		}
	}
	return merged
}

func hasMaskPrefix(paths []string, prefix string) bool {
	return slices.ContainsFunc(paths, func(p string) bool {
		return strings.HasPrefix(p, prefix)
	})
}

func hasMaskPath(paths []string, target string) bool {
	return slices.Contains(paths, target)
}

func validateMetadataFields(displayName, description *string) error {
	if displayName != nil && utf8.RuneCountInString(*displayName) > MaxDisplayNameRunes {
		return InvalidSpecf("display_name must not exceed %d characters", MaxDisplayNameRunes)
	}
	if description != nil && utf8.RuneCountInString(*description) > MaxDescriptionRunes {
		return InvalidSpecf("description must not exceed %d characters", MaxDescriptionRunes)
	}
	return nil
}

func normalizeIngress(in cloudrunv1.IngressTraffic) (cloudrunv1.IngressTraffic, error) {
	switch in {
	case cloudrunv1.IngressTraffic_INGRESS_TRAFFIC_UNSPECIFIED,
		cloudrunv1.IngressTraffic_INGRESS_TRAFFIC_ALL:
		return cloudrunv1.IngressTraffic_INGRESS_TRAFFIC_ALL, nil
	case cloudrunv1.IngressTraffic_INGRESS_TRAFFIC_INTERNAL_ONLY:
		return cloudrunv1.IngressTraffic_INGRESS_TRAFFIC_INTERNAL_ONLY, nil
	default:
		return 0, InvalidSpecf("unsupported ingress traffic value %d", in)
	}
}

func normalizeRegistryAuth(in *cloudrunv1.RegistryAuth) (*cloudrunv1.RegistryAuth, error) {
	server := strings.TrimSpace(in.GetServer())
	if server == "" {
		server = DefaultRegistryServer
	}
	username := strings.TrimSpace(in.GetUsername())
	password := in.GetPassword()
	if username == "" || password == "" {
		return nil, InvalidSpecf("registry_auth requires both non-empty username and password")
	}
	return &cloudrunv1.RegistryAuth{
		Server:   &server,
		Username: &username,
		Password: &password,
	}, nil
}

func normalizeAndValidateTemplate(in *cloudrunv1.RevisionTemplate, allowRetainSecret bool) (*cloudrunv1.RevisionTemplate, error) {
	out := proto.CloneOf(in)

	minInst := DefaultMinInstanceCount
	if out.MinInstanceCount != nil {
		minInst = out.GetMinInstanceCount()
	}
	if minInst < 0 || minInst > MaxMinInstanceCount {
		return nil, InvalidSpecf("min_instance_count must be between 0 and %d", MaxMinInstanceCount)
	}
	out.MinInstanceCount = &minInst

	maxInst := DefaultMaxInstanceCount
	if out.MaxInstanceCount != nil {
		maxInst = out.GetMaxInstanceCount()
	}
	if maxInst < MinMaxInstanceCount || maxInst > MaxMaxInstanceCount {
		return nil, InvalidSpecf("max_instance_count must be between %d and %d", MinMaxInstanceCount, MaxMaxInstanceCount)
	}
	if maxInst < minInst {
		return nil, InvalidSpecf("max_instance_count (%d) must be greater than or equal to min_instance_count (%d)", maxInst, minInst)
	}
	out.MaxInstanceCount = &maxInst

	concurrency := DefaultMaxConcurrency
	if out.MaxInstanceRequestConcurrency != nil {
		concurrency = out.GetMaxInstanceRequestConcurrency()
	}
	if concurrency < MinConcurrency || concurrency > MaxConcurrency {
		return nil, InvalidSpecf("max_instance_request_concurrency must be between %d and %d", MinConcurrency, MaxConcurrency)
	}
	out.MaxInstanceRequestConcurrency = &concurrency

	timeoutSec := DefaultTimeoutSeconds
	if out.TimeoutSeconds != nil {
		timeoutSec = out.GetTimeoutSeconds()
	}
	if timeoutSec < MinTimeoutSeconds || timeoutSec > MaxTimeoutSeconds {
		return nil, InvalidSpecf("timeout_seconds must be between %d and %d", MinTimeoutSeconds, MaxTimeoutSeconds)
	}
	out.TimeoutSeconds = &timeoutSec

	if out.Container == nil {
		return nil, InvalidSpecf("template.container is required")
	}
	normContainer, err := normalizeAndValidateContainer(out.Container, allowRetainSecret)
	if err != nil {
		return nil, err
	}
	out.Container = normContainer
	return out, nil
}

func normalizeAndValidateContainer(in *cloudrunv1.Container, allowRetainSecret bool) (*cloudrunv1.Container, error) {
	out := proto.CloneOf(in)

	image := strings.TrimSpace(out.GetImage())
	if image == "" || strings.ContainsAny(image, " \t\r\n") {
		return nil, InvalidSpecf("container.image must be a non-empty image reference without whitespace")
	}
	out.Image = &image

	cpuStr := strings.TrimSpace(out.GetCpu())
	if cpuStr == "" {
		cpuStr = DefaultCPU
	}
	cpuQty, err := resource.ParseQuantity(cpuStr)
	if err != nil {
		return nil, InvalidSpecf("invalid container.cpu quantity %q: %v", cpuStr, err)
	}
	if milli := cpuQty.MilliValue(); milli < MinCPUMilli || milli > MaxCPUMilli {
		return nil, InvalidSpecf("container.cpu %q is out of allowed range 0.1..4 cores", cpuStr)
	}
	out.Cpu = &cpuStr

	memStr := strings.TrimSpace(out.GetMemory())
	if memStr == "" {
		memStr = DefaultMemory
	}
	memQty, err := resource.ParseQuantity(memStr)
	if err != nil {
		return nil, InvalidSpecf("invalid container.memory quantity %q: %v", memStr, err)
	}
	if bytes := memQty.Value(); bytes < MinMemoryBytes || bytes > MaxMemoryBytes {
		return nil, InvalidSpecf("container.memory %q is out of allowed range 128Mi..8Gi", memStr)
	}
	out.Memory = &memStr

	port := DefaultContainerPort
	if out.ContainerPort != nil {
		port = out.GetContainerPort()
	}
	if port < 1 || port > 65535 {
		return nil, InvalidSpecf("container.container_port must be between 1 and 65535")
	}
	out.ContainerPort = &port

	protocol := out.GetProtocol()
	switch protocol {
	case cloudrunv1.ContainerPortProtocol_CONTAINER_PORT_PROTOCOL_UNSPECIFIED,
		cloudrunv1.ContainerPortProtocol_CONTAINER_PORT_PROTOCOL_HTTP1:
		protocol = cloudrunv1.ContainerPortProtocol_CONTAINER_PORT_PROTOCOL_HTTP1
	case cloudrunv1.ContainerPortProtocol_CONTAINER_PORT_PROTOCOL_H2C:
	default:
		return nil, InvalidSpecf("unsupported container.protocol %d", protocol)
	}
	out.Protocol = &protocol

	seenEnv := make(map[string]struct{}, len(out.Env))
	for _, item := range out.Env {
		if item == nil {
			return nil, InvalidSpecf("env entry must not be nil")
		}
		key := strings.TrimSpace(item.GetName())
		if !envNamePattern.MatchString(key) {
			return nil, InvalidSpecf("invalid environment variable name %q", item.GetName())
		}
		if _, reserved := reservedEnvKeys[key]; reserved {
			return nil, InvalidSpecf("environment variable %q is reserved by CloudRun runtime", key)
		}
		if _, dup := seenEnv[key]; dup {
			return nil, InvalidSpecf("duplicate environment variable name %q", key)
		}
		seenEnv[key] = struct{}{}
		item.Name = key

		switch src := item.ValueSource.(type) {
		case nil:
			item.ValueSource = &cloudrunv1.EnvVar_Value{Value: ""}
		case *cloudrunv1.EnvVar_Value:
		case *cloudrunv1.EnvVar_SecretValue:
			if src.SecretValue == "" {
				return nil, InvalidSpecf("secret_value for environment variable %q must not be empty", key)
			}
		case *cloudrunv1.EnvVar_RetainSecret:
			if !src.RetainSecret {
				return nil, InvalidSpecf("retain_secret for environment variable %q must be true when selected", key)
			}
			if !allowRetainSecret {
				return nil, InvalidSpecf("retain_secret for environment variable %q is only valid on UpdateService", key)
			}
		}
	}

	if out.StartupProbe != nil {
		normStartup, probeErr := normalizeAndValidateProbe("startup_probe", out.StartupProbe, port)
		if probeErr != nil {
			return nil, probeErr
		}
		out.StartupProbe = normStartup
	}
	if out.LivenessProbe != nil {
		normLiveness, probeErr := normalizeAndValidateProbe("liveness_probe", out.LivenessProbe, port)
		if probeErr != nil {
			return nil, probeErr
		}
		out.LivenessProbe = normLiveness
	}
	return out, nil
}

func normalizeAndValidateProbe(label string, in *cloudrunv1.Probe, defaultPort int32) (*cloudrunv1.Probe, error) {
	out := proto.CloneOf(in)
	if out.InitialDelaySeconds != nil {
		if v := out.GetInitialDelaySeconds(); v < 0 || v > MaxProbeInitialDelaySec {
			return nil, InvalidSpecf("%s.initial_delay_seconds must be between 0 and %d", label, MaxProbeInitialDelaySec)
		}
	}
	if out.TimeoutSeconds != nil {
		if v := out.GetTimeoutSeconds(); v < MinProbePeriodOrTimeoutSec || v > MaxProbePeriodOrTimeoutSec {
			return nil, InvalidSpecf("%s.timeout_seconds must be between %d and %d", label, MinProbePeriodOrTimeoutSec, MaxProbePeriodOrTimeoutSec)
		}
	}
	if out.PeriodSeconds != nil {
		if v := out.GetPeriodSeconds(); v < MinProbePeriodOrTimeoutSec || v > MaxProbePeriodOrTimeoutSec {
			return nil, InvalidSpecf("%s.period_seconds must be between %d and %d", label, MinProbePeriodOrTimeoutSec, MaxProbePeriodOrTimeoutSec)
		}
	}
	if out.FailureThreshold != nil {
		if v := out.GetFailureThreshold(); v < MinProbeFailureThreshold || v > MaxProbeFailureThreshold {
			return nil, InvalidSpecf("%s.failure_threshold must be between %d and %d", label, MinProbeFailureThreshold, MaxProbeFailureThreshold)
		}
	}

	switch action := out.ProbeType.(type) {
	case *cloudrunv1.Probe_HttpGet:
		if action.HttpGet == nil {
			return nil, InvalidSpecf("%s.http_get must not be empty", label)
		}
		path := strings.TrimSpace(action.HttpGet.GetPath())
		if path == "" {
			path = "/"
		} else if !strings.HasPrefix(path, "/") {
			return nil, InvalidSpecf("%s.http_get.path %q must start with '/'", label, path)
		}
		action.HttpGet.Path = &path
		port := defaultPort
		if action.HttpGet.Port != nil {
			port = action.HttpGet.GetPort()
		}
		if port < 1 || port > 65535 {
			return nil, InvalidSpecf("%s.http_get.port must be between 1 and 65535", label)
		}
		action.HttpGet.Port = &port
	case *cloudrunv1.Probe_TcpSocket:
		if action.TcpSocket == nil {
			return nil, InvalidSpecf("%s.tcp_socket must not be empty", label)
		}
		port := defaultPort
		if action.TcpSocket.Port != nil {
			port = action.TcpSocket.GetPort()
		}
		if port < 1 || port > 65535 {
			return nil, InvalidSpecf("%s.tcp_socket.port must be between 1 and 65535", label)
		}
		action.TcpSocket.Port = &port
	default:
		return nil, InvalidSpecf("%s must specify either http_get or tcp_socket", label)
	}
	return out, nil
}

func normalizeAndValidateTraffic(svcName cloudrunv1.ServiceName, targets []*cloudrunv1.TrafficTarget) ([]*cloudrunv1.TrafficTarget, error) {
	if len(targets) == 0 {
		pct := int32(100)
		return []*cloudrunv1.TrafficTarget{
			{
				Target:  &cloudrunv1.TrafficTarget_LatestRevision{LatestRevision: true},
				Percent: &pct,
			},
		}, nil
	}

	var totalPercent int32
	seenTags := make(map[string]struct{}, len(targets))
	out := make([]*cloudrunv1.TrafficTarget, 0, len(targets))

	for _, item := range targets {
		if item == nil {
			return nil, InvalidSpecf("traffic entry must not be nil")
		}
		cloned := proto.CloneOf(item)
		pct := int32(0)
		if cloned.Percent != nil {
			pct = cloned.GetPercent()
		}
		if pct < 0 || pct > 100 {
			return nil, InvalidSpecf("traffic percent must be between 0 and 100, got %d", pct)
		}
		cloned.Percent = &pct
		totalPercent += pct

		if cloned.Tag != nil && cloned.GetTag() != "" {
			tag := cloned.GetTag()
			if len(tag) > MaxTrafficTagLength || strings.Contains(tag, "---") || !trafficTagPattern.MatchString(tag) {
				return nil, InvalidSpecf("traffic tag %q must be a lowercase DNS-1123 label of at most %d characters without '---'", tag, MaxTrafficTagLength)
			}
			if _, dup := seenTags[tag]; dup {
				return nil, InvalidSpecf("duplicate traffic tag %q", tag)
			}
			seenTags[tag] = struct{}{}
		} else {
			cloned.Tag = nil
		}

		switch tgt := cloned.Target.(type) {
		case *cloudrunv1.TrafficTarget_LatestRevision:
			if !tgt.LatestRevision {
				return nil, InvalidSpecf("traffic latest_revision must be true when selected")
			}
		case *cloudrunv1.TrafficTarget_Revision:
			revID, err := normalizeRevisionReference(svcName, tgt.Revision)
			if err != nil {
				return nil, err
			}
			cloned.Target = &cloudrunv1.TrafficTarget_Revision{Revision: revID}
		default:
			return nil, InvalidSpecf("traffic target must specify either latest_revision or revision")
		}
		out = append(out, cloned)
	}

	if totalPercent != 100 {
		return nil, InvalidSpecf("traffic percent sum must equal 100, got %d", totalPercent)
	}
	return out, nil
}

func normalizeRevisionReference(svcName cloudrunv1.ServiceName, raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", InvalidSpecf("traffic revision must not be empty")
	}
	if strings.Contains(trimmed, "/") {
		parsed, err := cloudrunv1.ParseRevisionName(trimmed)
		if err != nil {
			return "", InvalidSpecf("invalid traffic revision resource name %q", raw)
		}
		if parsed.Project != svcName.Project || parsed.Location != svcName.Location || parsed.Service != svcName.Service {
			return "", InvalidSpecf("traffic revision %q does not belong to service %q", raw, svcName.MustFormat())
		}
		trimmed = parsed.Revision
	}
	if !strings.HasPrefix(trimmed, svcName.Service+"-") {
		return "", InvalidSpecf("traffic revision %q does not belong to service %q", raw, svcName.Service)
	}
	return trimmed, nil
}
