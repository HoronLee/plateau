package biz

import (
	"context"
	"strings"

	devopsv1 "github.com/HoronLee/plateau/api/gen/go/plateau/devops/v1"
	corecrud "github.com/Servora-Kit/servora/crud"
)

const (
	// DefaultDeploymentLogTailLines is used when WatchDeploymentLogs omits tail_lines.
	DefaultDeploymentLogTailLines int32 = 500
	// MaxDeploymentLogTailLines bounds per-stream tail_lines for workload containers.
	MaxDeploymentLogTailLines int32 = 5000
)

// DeploymentResourceKey identifies one owned Kubernetes resource within a deployment's target namespace.
type DeploymentResourceKey struct {
	Group        string
	Kind         string
	ResourceName string
}

// DeploymentLogQuery configures container log streaming for an owned Pod.
type DeploymentLogQuery struct {
	PodName       string
	ContainerName string
	Previous      bool
	Follow        bool
	TailLines     int32
}

// DeploymentRepo defines read-only GitOps deployment and workload inspection operations.
type DeploymentRepo interface {
	ListDeployments(
		ctx context.Context,
		parent devopsv1.ApplicationName,
		envFilter string,
		query corecrud.ListQuery,
	) (corecrud.ListResult[*devopsv1.Deployment], error)
	GetDeployment(ctx context.Context, name devopsv1.DeploymentName) (*devopsv1.Deployment, error)
	InspectDeploymentResource(
		ctx context.Context,
		name devopsv1.DeploymentName,
		target DeploymentResourceKey,
	) (*devopsv1.InspectDeploymentResourceResponse, error)
	WatchDeploymentLogs(
		ctx context.Context,
		name devopsv1.DeploymentName,
		query DeploymentLogQuery,
		onWait func() error,
		send func(*devopsv1.WatchDeploymentLogsResponse) error,
	) error
}

// DeploymentUsecase coordinates read-only GitOps deployment status, resource inspection, and Pod log streaming.
type DeploymentUsecase struct {
	repo DeploymentRepo
}

// NewDeploymentUsecase constructs DeploymentUsecase.
func NewDeploymentUsecase(repo DeploymentRepo) *DeploymentUsecase {
	return &DeploymentUsecase{repo: repo}
}

// ListDeployments returns a filtered and paginated page of deployment summaries for one application or all applications ("-") in a project.
func (uc *DeploymentUsecase) ListDeployments(
	ctx context.Context,
	parent devopsv1.ApplicationName,
	envFilter string,
	query corecrud.ListQuery,
) (corecrud.ListResult[*devopsv1.Deployment], error) {
	if parent.Project == "" || parent.Project == "-" {
		return corecrud.ListResult[*devopsv1.Deployment]{}, InvalidSpecf("project must not be empty or wildcard")
	}
	return uc.repo.ListDeployments(ctx, parent, strings.TrimSpace(envFilter), query)
}

// GetDeployment returns full metadata, resource hierarchy, and sync history for one (application, env) deployment.
func (uc *DeploymentUsecase) GetDeployment(
	ctx context.Context,
	name devopsv1.DeploymentName,
) (*devopsv1.Deployment, error) {
	if name.ContainsWildcard() {
		return nil, InvalidSpecf("deployment name must not contain wildcards")
	}
	return uc.repo.GetDeployment(ctx, name)
}

// InspectDeploymentResource returns Events and sanitized live YAML manifest for one owned Kubernetes resource.
func (uc *DeploymentUsecase) InspectDeploymentResource(
	ctx context.Context,
	name devopsv1.DeploymentName,
	target DeploymentResourceKey,
) (*devopsv1.InspectDeploymentResourceResponse, error) {
	if name.ContainsWildcard() {
		return nil, InvalidSpecf("deployment name must not contain wildcards")
	}
	target.Group = strings.TrimSpace(target.Group)
	target.Kind = strings.TrimSpace(target.Kind)
	target.ResourceName = strings.TrimSpace(target.ResourceName)
	if target.Kind == "" || target.ResourceName == "" {
		return nil, InvalidSpecf("kind and resource_name are required")
	}
	return uc.repo.InspectDeploymentResource(ctx, name, target)
}

// WatchDeploymentLogs streams live or previous-crashed container output for an owned Pod.
func (uc *DeploymentUsecase) WatchDeploymentLogs(
	ctx context.Context,
	name devopsv1.DeploymentName,
	podName, containerName string,
	previous bool,
	follow *bool,
	tailLines *int32,
	onWait func() error,
	send func(*devopsv1.WatchDeploymentLogsResponse) error,
) error {
	if name.ContainsWildcard() {
		return InvalidSpecf("deployment name must not contain wildcards")
	}
	podName = strings.TrimSpace(podName)
	if podName == "" {
		return InvalidSpecf("pod_name is required")
	}
	resolvedFollow := !previous
	if follow != nil {
		resolvedFollow = *follow
	}
	if previous {
		resolvedFollow = false
	}
	resolvedTail := DefaultDeploymentLogTailLines
	if tailLines != nil && *tailLines > 0 {
		resolvedTail = min(*tailLines, MaxDeploymentLogTailLines)
	}
	return uc.repo.WatchDeploymentLogs(ctx, name, DeploymentLogQuery{
		PodName:       podName,
		ContainerName: strings.TrimSpace(containerName),
		Previous:      previous,
		Follow:        resolvedFollow,
		TailLines:     resolvedTail,
	}, onWait, send)
}
