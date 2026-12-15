package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	cloudrunv1 "github.com/HoronLee/plateau/api/gen/go/plateau/cloudrun/v1"
	"github.com/HoronLee/plateau/app/cloudrun/service/internal/biz"
	"github.com/HoronLee/plateau/security"
	"github.com/HoronLee/plateau/security/authz/openfga"
	securityerrorspb "github.com/Servora-Kit/servora/api/go/servora/security/errors/v1"
	corecrud "github.com/Servora-Kit/servora/crud"
	svrhttp "github.com/Servora-Kit/servora/transport/server/http"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	actionViewCloudRun  = "can_view_cloudrun"
	resourceTypeProject = "project"
)

// RevisionService adapts plateau.cloudrun.v1.RevisionServiceServer to biz.RevisionUsecase
// and re-verifies project authorization across long-lived log streams.
type RevisionService struct {
	cloudrunv1.UnimplementedRevisionServiceServer
	uc         *biz.RevisionUsecase
	plan       *corecrud.ResourcePlan[*cloudrunv1.Revision]
	authorizer *openfga.Authorizer
}

// NewRevisionService constructs RevisionService.
func NewRevisionService(
	uc *biz.RevisionUsecase,
	authorizer *openfga.Authorizer,
) (*RevisionService, error) {
	if uc == nil {
		return nil, fmt.Errorf("cloudrun revision service: usecase is nil")
	}
	if authorizer == nil {
		return nil, fmt.Errorf("cloudrun revision service: openfga authorizer is nil")
	}
	return &RevisionService{
		uc:         uc,
		plan:       corecrud.MustBuildResourcePlan[*cloudrunv1.Revision](cloudrunv1.RevisionCRUDDescriptor()),
		authorizer: authorizer,
	}, nil
}

func (s *RevisionService) GetRevision(ctx context.Context, req *cloudrunv1.GetRevisionRequest) (*cloudrunv1.Revision, error) {
	revName, err := cloudrunv1.ParseRevisionName(req.GetName())
	if err != nil {
		return nil, err
	}
	rev, err := s.uc.GetRevision(ctx, revName)
	if err != nil {
		return nil, serviceError(ctx, err)
	}
	return s.plan.ToResponse(rev)
}

func (s *RevisionService) ListRevisions(ctx context.Context, req *cloudrunv1.ListRevisionsRequest) (*cloudrunv1.ListRevisionsResponse, error) {
	svcName, err := cloudrunv1.ParseServiceName(req.GetParent())
	if err != nil {
		return nil, err
	}
	revisions, nextToken, err := s.uc.ListRevisions(ctx, svcName, req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, serviceError(ctx, err)
	}
	items, err := s.plan.ToResponses(revisions)
	if err != nil {
		return nil, err
	}
	return &cloudrunv1.ListRevisionsResponse{
		Revisions:     items,
		NextPageToken: nextToken,
	}, nil
}

func (s *RevisionService) ListRevisionLogs(ctx context.Context, req *cloudrunv1.ListRevisionLogsRequest) (*cloudrunv1.ListRevisionLogsResponse, error) {
	name, err := cloudrunv1.ParseRevisionName(req.GetParent())
	if err != nil {
		return nil, err
	}
	startTime, endTime, err := unpackLogPeriod(req.GetStartTime(), req.GetEndTime())
	if err != nil {
		return nil, serviceError(ctx, err)
	}
	page, err := s.uc.ListRevisionLogs(ctx, name, biz.LogListQuery{
		PageSize:  req.GetPageSize(),
		PageToken: req.GetPageToken(),
		StartTime: startTime,
		EndTime:   endTime,
		Keyword:   req.GetKeyword(),
		PodUID:    req.GetPodUid(),
	})
	if err != nil {
		return nil, serviceError(ctx, err)
	}
	var retentionStart *timestamppb.Timestamp
	if !page.RetentionStartTime.IsZero() {
		retentionStart = timestamppb.New(page.RetentionStartTime)
	}
	return &cloudrunv1.ListRevisionLogsResponse{
		Entries:            page.Entries,
		NextPageToken:      page.NextPageToken,
		RetentionStartTime: retentionStart,
		HasPrevious:        page.HasPrevious,
	}, nil
}

func (s *RevisionService) WatchRevisionLogs(
	req *cloudrunv1.WatchRevisionLogsRequest,
	stream cloudrunv1.RevisionService_WatchRevisionLogsServer,
) error {
	ctx, cancel := svrhttp.StreamContext(stream.Context())
	defer cancel()

	actor, ok := security.ActorFrom(ctx)
	if !ok || !actor.Valid() || actor.Type == security.ActorTypeAnonymous {
		return securityerrorspb.ErrorSecurityErrorReasonUnauthenticated("authentication required")
	}
	revName, err := cloudrunv1.ParseRevisionName(req.GetName())
	if err != nil {
		return err
	}

	// Transport middleware authorizes stream entry on both HTTP SSE and gRPC.
	// Recheck project access on each poll tick while the long-lived stream remains open.
	authorize := func() error {
		allowed, err := s.authorizer.Check(ctx, actor, actionViewCloudRun, resourceTypeProject, revName.Project)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return securityerrorspb.ErrorSecurityErrorReasonUnavailable("authorization service unavailable").WithCause(err)
		}
		if !allowed {
			return securityerrorspb.ErrorSecurityErrorReasonPermissionDenied("permission denied")
		}
		return nil
	}

	startTime, endTime, err := unpackLogPeriod(req.GetStartTime(), req.GetEndTime())
	if err != nil {
		return serviceError(ctx, err)
	}
	follow := true
	if req.Follow != nil {
		follow = *req.Follow
	}
	tailLines := int32(biz.DefaultLogTailLines)
	if req.TailLines != nil {
		tailLines = *req.TailLines
	}
	var since time.Duration
	if req.SinceSeconds != nil {
		since = time.Duration(*req.SinceSeconds) * time.Second
	}

	keepAlive := svrhttp.NewSSEKeepAlive(ctx, stream, time.Minute)
	onPoll := func() error {
		if err := authorize(); err != nil {
			return err
		}
		return keepAlive.Ping()
	}
	err = s.uc.WatchRevisionLogs(ctx, revName, biz.LogWatchQuery{
		TailLines: tailLines,
		Since:     since,
		Follow:    follow,
		Previous:  req.GetPrevious(),
		StartTime: startTime,
		EndTime:   endTime,
		Keyword:   req.GetKeyword(),
		PodUID:    req.GetPodUid(),
	}, onPoll, stream.Send)
	if err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return nil
		}
		return serviceError(ctx, err)
	}
	return nil
}

func unpackLogPeriod(start, end *timestamppb.Timestamp) (time.Time, time.Time, error) {
	var startTime, endTime time.Time
	if start != nil {
		if !start.IsValid() {
			return time.Time{}, time.Time{}, biz.InvalidSpecf("invalid log timestamp")
		}
		startTime = start.AsTime()
	}
	if end != nil {
		if !end.IsValid() {
			return time.Time{}, time.Time{}, biz.InvalidSpecf("invalid log timestamp")
		}
		endTime = end.AsTime()
	}
	return startTime, endTime, nil
}
