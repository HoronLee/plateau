package biz

import (
	"context"
	"fmt"
	"strings"
	"time"

	cloudrunv1 "github.com/HoronLee/plateau/api/gen/go/plateau/cloudrun/v1"
)

// LogListQuery carries validated historical log pagination and filter parameters.
type LogListQuery struct {
	PageSize           int32
	PageToken          string
	StartTime, EndTime time.Time
	Keyword, PodUID    string
}

// LogPage carries one chronological page of retained application logs.
type LogPage struct {
	Entries            []*cloudrunv1.LogEntry
	NextPageToken      string
	RetentionStartTime time.Time
	HasPrevious        bool
}

// LogWatchQuery carries validated real-time or historical stream parameters.
type LogWatchQuery struct {
	TailLines          int32
	Since              time.Duration
	Follow, Previous   bool
	StartTime, EndTime time.Time
	Keyword, PodUID    string
}

// RevisionRepo scopes every lookup to the immutable catalog identity.
type RevisionRepo interface {
	GetRevision(context.Context, cloudrunv1.RevisionName, string) (*cloudrunv1.Revision, error)
	ListRevisions(context.Context, cloudrunv1.ServiceName, string, int, string) ([]*cloudrunv1.Revision, string, error)
	ListRevisionLogs(context.Context, cloudrunv1.RevisionName, string, LogListQuery) (LogPage, error)
	WatchRevisionLogs(context.Context, cloudrunv1.RevisionName, string, LogWatchQuery, func() error, func(*cloudrunv1.LogEntry) error) error
}

// RevisionUsecase coordinates immutable revisions and retained application output.
type RevisionUsecase struct {
	serviceRepo  ServiceRepo
	revisionRepo RevisionRepo
}

func NewRevisionUsecase(serviceRepo ServiceRepo, revisionRepo RevisionRepo) (*RevisionUsecase, error) {
	if serviceRepo == nil || revisionRepo == nil {
		return nil, fmt.Errorf("cloudrun revision usecase: service and revision repos are required")
	}
	return &RevisionUsecase{serviceRepo: serviceRepo, revisionRepo: revisionRepo}, nil
}

func (uc *RevisionUsecase) GetRevision(ctx context.Context, name cloudrunv1.RevisionName) (*cloudrunv1.Revision, error) {
	catalog, err := uc.serviceRepo.GetCatalog(ctx, name.ServiceName())
	if err != nil {
		return nil, err
	}
	return uc.revisionRepo.GetRevision(ctx, name, catalog.GetUid())
}

func (uc *RevisionUsecase) ListRevisions(ctx context.Context, parent cloudrunv1.ServiceName, pageSize int32, pageToken string) ([]*cloudrunv1.Revision, string, error) {
	if pageSize < 0 {
		return nil, "", InvalidSpecf("page_size must not be negative")
	}
	if pageSize == 0 {
		pageSize = DefaultRevisionPageSize
	}
	catalog, err := uc.serviceRepo.GetCatalog(ctx, parent)
	if err != nil {
		return nil, "", err
	}
	return uc.revisionRepo.ListRevisions(ctx, parent, catalog.GetUid(), int(min(pageSize, MaxRevisionPageSize)), pageToken)
}

func validateLogRange(start, end time.Time) error {
	if !start.IsZero() && !end.IsZero() && !start.Before(end) {
		return InvalidSpecf("start_time must be before end_time")
	}
	return nil
}

func (uc *RevisionUsecase) ListRevisionLogs(ctx context.Context, name cloudrunv1.RevisionName, query LogListQuery) (LogPage, error) {
	query.PodUID = strings.TrimSpace(query.PodUID)
	if err := validateLogRange(query.StartTime, query.EndTime); err != nil {
		return LogPage{}, err
	}
	if query.PageSize < 0 || query.PageSize > 1000 {
		return LogPage{}, InvalidSpecf("invalid log page_size")
	}
	catalog, err := uc.serviceRepo.GetCatalog(ctx, name.ServiceName())
	if err != nil {
		return LogPage{}, err
	}
	return uc.revisionRepo.ListRevisionLogs(ctx, name, catalog.GetUid(), query)
}

func (uc *RevisionUsecase) WatchRevisionLogs(ctx context.Context, name cloudrunv1.RevisionName, query LogWatchQuery, onPoll func() error, send func(*cloudrunv1.LogEntry) error) error {
	query.PodUID = strings.TrimSpace(query.PodUID)
	if err := validateLogRange(query.StartTime, query.EndTime); err != nil {
		return err
	}
	if query.Since != 0 {
		maxSince := time.Duration(MaxLogSinceSeconds) * time.Second
		if !query.StartTime.IsZero() || query.Since < time.Second || query.Since > maxSince {
			return InvalidSpecf("since_seconds must be between 1 and %d and cannot be used with start_time", MaxLogSinceSeconds)
		}
	}
	if query.TailLines == 0 {
		query.TailLines = DefaultLogTailLines
	}
	if query.TailLines < 1 || query.TailLines > MaxLogTailLines {
		return InvalidSpecf("tail_lines must be between 1 and %d", MaxLogTailLines)
	}
	if query.Previous && query.Follow {
		return InvalidSpecf("previous requires follow=false")
	}
	catalog, err := uc.serviceRepo.GetCatalog(ctx, name.ServiceName())
	if err != nil {
		return err
	}
	return uc.revisionRepo.WatchRevisionLogs(ctx, name, catalog.GetUid(), query, onPoll, send)
}
