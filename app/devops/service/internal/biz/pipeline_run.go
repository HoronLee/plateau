package biz

import (
	"context"
	"fmt"
	"slices"
	"strings"

	devopsv1 "github.com/HoronLee/plateau/api/gen/go/plateau/devops/v1"
	corecrud "github.com/Servora-Kit/servora/crud"
	slicecrud "github.com/Servora-Kit/servora/crud/slice"
)

// PipelineRunFilter holds first-class convenience filters for ListPipelineRuns.
type PipelineRunFilter struct {
	ApplicationID string
	RepoConnID    string
	PipelineName  string
	State         devopsv1.PipelineRunState
	EventType     string
	TargetBranch  string
	CommitSHA     string
}

// PipelineRunListOutput bundles merged live+archived PipelineRuns with archive degradation status.
type PipelineRunListOutput struct {
	Items           []*devopsv1.PipelineRun
	ResultsDegraded bool
}

// PipelineRunLogQuery holds streaming log filter options for WatchPipelineRunLogs.
type PipelineRunLogQuery struct {
	TaskName  string
	StepName  string
	Follow    *bool
	TailLines int32
}

// PipelineRunRepo abstracts merged live K8s and archived Tekton Results PipelineRun reads.
type PipelineRunRepo interface {
	ListPipelineRuns(ctx context.Context, projectID string) (*PipelineRunListOutput, error)
	GetPipelineRun(ctx context.Context, name devopsv1.PipelineRunName) (*devopsv1.PipelineRun, error)
	WatchPipelineRunLogs(
		ctx context.Context,
		name devopsv1.PipelineRunName,
		query PipelineRunLogQuery,
		onWait func() error,
		send func(*devopsv1.WatchPipelineRunLogsResponse) error,
	) error
}

// PipelineRunPageOutput bundles a paginated page of merged live+archived PipelineRuns with archive degradation status.
type PipelineRunPageOutput struct {
	Page            corecrud.ListResult[*devopsv1.PipelineRun]
	ResultsDegraded bool
}

// PipelineRunUsecase provides filtered read access to merged live and archived PipelineRuns.
type PipelineRunUsecase struct {
	repo       PipelineRunRepo
	listFields *slicecrud.ListFields[*devopsv1.PipelineRun]
}

// NewPipelineRunUsecase constructs PipelineRunUsecase with precompiled AIP CRUD list bindings.
func NewPipelineRunUsecase(repo PipelineRunRepo) (*PipelineRunUsecase, error) {
	if repo == nil {
		return nil, fmt.Errorf("devops pipeline run usecase: repo is nil")
	}
	listFields, err := slicecrud.NewListFields[*devopsv1.PipelineRun](
		slicecrud.FilterOrderProtoFields[*devopsv1.PipelineRun](
			devopsv1.PipelineRunFields.Uid,
			devopsv1.PipelineRunFields.PipelineName,
			devopsv1.PipelineRunFields.RepoConnId,
			devopsv1.PipelineRunFields.ApplicationId,
			devopsv1.PipelineRunFields.State,
			devopsv1.PipelineRunFields.CreateTime,
			devopsv1.PipelineRunFields.DurationMs,
		),
		slicecrud.FilterProtoFields[*devopsv1.PipelineRun](
			devopsv1.PipelineRunFields.StorageSource,
			devopsv1.PipelineRunFields.EventType,
			devopsv1.PipelineRunFields.TargetBranch,
			devopsv1.PipelineRunFields.CommitSha,
			devopsv1.PipelineRunFields.Actor,
		),
		slicecrud.DefaultOrder[*devopsv1.PipelineRun](devopsv1.PipelineRunFields.CreateTime, corecrud.OrderDescending),
		slicecrud.ProtoCursorKey[*devopsv1.PipelineRun](devopsv1.PipelineRunFields.Uid, corecrud.OrderAscending),
	)
	if err != nil {
		return nil, fmt.Errorf("devops pipeline run usecase: build list fields: %w", err)
	}
	return &PipelineRunUsecase{repo: repo, listFields: listFields}, nil
}

// ListPipelineRuns returns merged live+archived PipelineRuns filtered by first-class query parameters and paginated via AIP CRUD.
func (uc *PipelineRunUsecase) ListPipelineRuns(
	ctx context.Context,
	projectID string,
	filter PipelineRunFilter,
	query corecrud.ListQuery,
) (*PipelineRunPageOutput, error) {
	raw, err := uc.repo.ListPipelineRuns(ctx, projectID)
	if err != nil {
		return nil, err
	}

	appID := strings.TrimSpace(filter.ApplicationID)
	repoConnID := strings.TrimSpace(filter.RepoConnID)
	pipelineName := strings.TrimSpace(filter.PipelineName)
	eventType := strings.TrimSpace(filter.EventType)
	branch := strings.TrimPrefix(strings.TrimSpace(filter.TargetBranch), "refs/heads/")
	commitSHA := strings.ToLower(strings.TrimSpace(filter.CommitSHA))

	filtered := make([]*devopsv1.PipelineRun, 0, len(raw.Items))
	for _, item := range raw.Items {
		if appID != "" && item.GetApplicationId() != appID && !slices.Contains(item.GetMatchedApplicationIds(), appID) {
			continue
		}
		if repoConnID != "" && item.GetRepoConnId() != repoConnID {
			continue
		}
		if pipelineName != "" && !strings.EqualFold(item.GetPipelineName(), pipelineName) {
			continue
		}
		if filter.State != devopsv1.PipelineRunState_PIPELINE_RUN_STATE_UNSPECIFIED && item.GetState() != filter.State {
			continue
		}
		if eventType != "" && !strings.EqualFold(item.GetEventType(), eventType) {
			continue
		}
		if branch != "" && item.GetTargetBranch() != branch {
			continue
		}
		if commitSHA != "" && !strings.HasPrefix(strings.ToLower(item.GetCommitSha()), commitSHA) {
			continue
		}
		filtered = append(filtered, item)
	}

	fingerprint := strings.Join([]string{
		"devops.pipelineRuns.v1",
		projectID,
		appID,
		repoConnID,
		pipelineName,
		filter.State.String(),
		eventType,
		branch,
		commitSHA,
	}, "|")
	page, err := slicecrud.List(filtered, query, uc.listFields, []byte(fingerprint))
	if err != nil {
		return nil, err
	}
	return &PipelineRunPageOutput{
		Page:            page,
		ResultsDegraded: raw.ResultsDegraded,
	}, nil
}

// GetPipelineRun reads one PipelineRun by immutable UID or Kubernetes name across live K8s and Tekton Results.
func (uc *PipelineRunUsecase) GetPipelineRun(
	ctx context.Context,
	name devopsv1.PipelineRunName,
) (*devopsv1.PipelineRun, error) {
	return uc.repo.GetPipelineRun(ctx, name)
}

// WatchPipelineRunLogs streams live Pod step logs or archived Tekton Results S3 logs for one task.
func (uc *PipelineRunUsecase) WatchPipelineRunLogs(
	ctx context.Context,
	name devopsv1.PipelineRunName,
	query PipelineRunLogQuery,
	onWait func() error,
	send func(*devopsv1.WatchPipelineRunLogsResponse) error,
) error {
	query.TaskName = strings.TrimSpace(query.TaskName)
	query.StepName = strings.TrimPrefix(strings.TrimSpace(query.StepName), "step-")
	if query.TaskName == "" {
		return InvalidSpecf("task_name is required")
	}
	if query.TailLines < 0 {
		return InvalidSpecf("tail_lines must be non-negative")
	}
	return uc.repo.WatchPipelineRunLogs(ctx, name, query, onWait, send)
}
