package biz

import (
	"context"
	"fmt"
	"strings"

	cloudrunv1 "github.com/HoronLee/plateau/api/gen/go/plateau/cloudrun/v1"
)

// LogWatchOptions holds normalized container log streaming filters.
type LogWatchOptions struct {
	PodName      string
	TailLines    int64
	SinceSeconds *int64
	Follow       bool
	Previous     bool
}

// RevisionRepo provides read-only revision snapshots and multi-pod user-container log streaming.
type RevisionRepo interface {
	GetRevision(ctx context.Context, name cloudrunv1.RevisionName) (*cloudrunv1.Revision, error)
	ListRevisions(ctx context.Context, parent cloudrunv1.ServiceName, pageSize int, pageToken string) ([]*cloudrunv1.Revision, string, error)
	WatchRevisionLogs(ctx context.Context, name cloudrunv1.RevisionName, opts LogWatchOptions, send func(*cloudrunv1.LogEntry) error) error
}

// RevisionUsecase coordinates read-only CloudRun Revision inspection and real-time log streaming.
type RevisionUsecase struct {
	serviceRepo  ServiceRepo
	revisionRepo RevisionRepo
}

// NewRevisionUsecase constructs RevisionUsecase.
func NewRevisionUsecase(serviceRepo ServiceRepo, revisionRepo RevisionRepo) (*RevisionUsecase, error) {
	if serviceRepo == nil {
		return nil, fmt.Errorf("cloudrun revision usecase: service repo is nil")
	}
	if revisionRepo == nil {
		return nil, fmt.Errorf("cloudrun revision usecase: revision repo is nil")
	}
	return &RevisionUsecase{
		serviceRepo:  serviceRepo,
		revisionRepo: revisionRepo,
	}, nil
}

// GetRevision verifies parent service ownership and returns one immutable Revision snapshot.
func (uc *RevisionUsecase) GetRevision(ctx context.Context, name cloudrunv1.RevisionName) (*cloudrunv1.Revision, error) {
	if _, err := uc.serviceRepo.GetCatalog(ctx, name.ServiceName()); err != nil {
		return nil, err
	}
	return uc.revisionRepo.GetRevision(ctx, name)
}

// ListRevisions verifies parent service ownership and paginates immutable Revisions newest-first.
func (uc *RevisionUsecase) ListRevisions(
	ctx context.Context,
	parent cloudrunv1.ServiceName,
	pageSize int32,
	pageToken string,
) ([]*cloudrunv1.Revision, string, error) {
	if pageSize < 0 {
		return nil, "", InvalidSpecf("page_size must not be negative")
	}
	if pageSize == 0 {
		pageSize = DefaultRevisionPageSize
	} else if pageSize > MaxRevisionPageSize {
		pageSize = MaxRevisionPageSize
	}
	if _, err := uc.serviceRepo.GetCatalog(ctx, parent); err != nil {
		return nil, "", err
	}
	return uc.revisionRepo.ListRevisions(ctx, parent, int(pageSize), pageToken)
}

// WatchRevisionLogs normalizes log streaming bounds, verifies parent service ownership, and streams user-container logs.
func (uc *RevisionUsecase) WatchRevisionLogs(
	ctx context.Context,
	name cloudrunv1.RevisionName,
	podName string,
	tailLines *int32,
	sinceSeconds *int32,
	follow *bool,
	previous *bool,
	send func(*cloudrunv1.LogEntry) error,
) error {
	opts, err := normalizeLogWatchOptions(podName, tailLines, sinceSeconds, follow, previous)
	if err != nil {
		return err
	}
	if _, err := uc.serviceRepo.GetCatalog(ctx, name.ServiceName()); err != nil {
		return err
	}
	return uc.revisionRepo.WatchRevisionLogs(ctx, name, opts, send)
}

func normalizeLogWatchOptions(
	podName string,
	tailLines *int32,
	sinceSeconds *int32,
	follow *bool,
	previous *bool,
) (LogWatchOptions, error) {
	tail := int64(DefaultLogTailLines)
	if tailLines != nil {
		v := *tailLines
		if v < 1 || v > MaxLogTailLines {
			return LogWatchOptions{}, InvalidSpecf("tail_lines must be between 1 and %d", MaxLogTailLines)
		}
		tail = int64(v)
	}

	var since *int64
	if sinceSeconds != nil {
		v := *sinceSeconds
		if v < 1 || v > MaxLogSinceSeconds {
			return LogWatchOptions{}, InvalidSpecf("since_seconds must be between 1 and %d", MaxLogSinceSeconds)
		}
		sv := int64(v)
		since = &sv
	}

	followVal := true
	if follow != nil {
		followVal = *follow
	}
	prevVal := false
	if previous != nil {
		prevVal = *previous
	}

	return LogWatchOptions{
		PodName:      strings.TrimSpace(podName),
		TailLines:    tail,
		SinceSeconds: since,
		Follow:       followVal,
		Previous:     prevVal,
	}, nil
}
