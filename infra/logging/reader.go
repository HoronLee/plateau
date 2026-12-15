// Package logging reads application logs from the OpenTelemetry ClickHouse logs table.
// Callers authorize the workload resource and supply its immutable identity.
package logging

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	clickhousepb "github.com/Servora-Kit/servora/api/go/servora/infra/clickhouse/v1"
	pkgch "github.com/Servora-Kit/servora/infra/clickhouse"
)

// ErrInvalidArgument identifies invalid reader options, filters and page tokens.
var ErrInvalidArgument = errors.New("logging: invalid argument")

// Target identifies a workload container across clusters, optionally narrowed to a
// specific Pod instance and container restart sequence. A nil Restart includes all runs,
// while a pointer to zero selects only the initial run of PodUID.
type Target struct {
	ClusterUID  string
	ResourceUID string
	Container   string
	PodUID      string
	Restart     *uint32
}

// Scope is supplied by the authorizing service. Binding identifies the principal
// and immutable resource for pagination, independent of changes to Targets.
type Scope struct {
	Binding string
	Targets []Target
}

// ScopeResolver refreshes authorization and workload targets before each watch batch.
// An empty scope waits for new targets. Loss of access must return an error.
type ScopeResolver func(context.Context) (Scope, error)

// Filter matches [Start, End) and an optional case-sensitive literal in Body.
// Zero times leave the corresponding end of the retention window unrestricted.
type Filter struct {
	Start, End time.Time
	Keyword    string
}

func (f Filter) validate() error {
	for _, t := range [...]time.Time{f.Start, f.End} {
		if !t.IsZero() && !time.Unix(0, t.UnixNano()).Equal(t) {
			return fmt.Errorf("%w: timestamp outside DateTime64(9) range", ErrInvalidArgument)
		}
	}
	if !f.Start.IsZero() && !f.End.IsZero() && !f.Start.Before(f.End) {
		return fmt.Errorf("%w: start must precede end", ErrInvalidArgument)
	}
	return nil
}

type ListRequest struct {
	Filter    Filter
	PageSize  int
	PageToken string
}

type WatchRequest struct {
	Filter    Filter
	TailLines int
	Since     time.Duration
	Follow    bool
}

// Record is one collected output line, including a possibly empty body.
type Record struct {
	ID, PodUID, PodName, Stream, Body string
	Time                              time.Time
}

type Page struct {
	Records        []Record
	NextPageToken  string
	RetentionStart time.Time
}

// Reader borrows the application's ClickHouse pool for read-only log queries.
// Each Watch owns its own state.
type Reader struct {
	conn                    driver.Conn
	retention, pollInterval time.Duration
}

// Open connects a read-only Reader from Servora ClickHouse configuration using a 1s watch poll interval.
func Open(ctx context.Context, cfg *clickhousepb.ClickHouse, retention time.Duration) (*Reader, func(), error) {
	conn, err := pkgch.NewConnOptional(ctx, cfg)
	if err != nil {
		return nil, nil, fmt.Errorf("open clickhouse log reader: %w", err)
	}
	if conn == nil {
		return nil, nil, fmt.Errorf("%w: clickhouse configuration is required", ErrInvalidArgument)
	}
	reader, err := NewReader(conn, retention, time.Second)
	if err != nil {
		return nil, nil, errors.Join(err, conn.Close())
	}
	return reader, func() { _ = conn.Close() }, nil
}

func NewReader(conn driver.Conn, retention, pollInterval time.Duration) (*Reader, error) {
	if conn == nil || retention <= 0 || pollInterval <= 0 {
		return nil, fmt.Errorf("%w: connection, positive retention and poll interval required", ErrInvalidArgument)
	}
	return &Reader{conn: conn, retention: retention, pollInterval: pollInterval}, nil
}

// List reads the newest matching records in chronological order. The next page
// continues towards older records.
func (r *Reader) List(ctx context.Context, scope Scope, req ListRequest) (Page, error) {
	if req.PageSize < 0 || req.PageSize > 1000 {
		return Page{}, fmt.Errorf("%w: page size must be between 0 and 1000", ErrInvalidArgument)
	}
	if req.PageSize == 0 {
		req.PageSize = 100
	}
	if scope.Binding == "" && (len(scope.Targets) > 0 || req.PageToken != "") {
		return Page{}, fmt.Errorf("%w: missing pagination binding", ErrInvalidArgument)
	}
	before, err := decodePageToken(req.PageToken, scope.Binding, req.Filter)
	if err != nil {
		return Page{}, err
	}
	q, err := r.query(scope.Targets, req.Filter)
	if err != nil {
		return Page{}, err
	}
	page := Page{RetentionStart: q.retentionStart}
	if q.where == "" {
		return page, nil
	}
	page.Records, err = r.records(ctx, q, before, req.PageSize+1, true)
	if err != nil {
		return Page{}, err
	}
	if len(page.Records) > req.PageSize {
		page.Records = page.Records[:req.PageSize]
		last := page.Records[req.PageSize-1]
		page.NextPageToken, err = encodePageToken(cursor{last.Time, last.ID}, scope.Binding, req.Filter)
		if err != nil {
			return Page{}, err
		}
	}
	slices.Reverse(page.Records)
	return page, nil
}

// Exists applies the same output filters as List.
func (r *Reader) Exists(ctx context.Context, scope Scope, filter Filter) (bool, error) {
	q, err := r.query(scope.Targets, filter)
	if err != nil || q.where == "" {
		return false, err
	}
	where, args := q.recordsWhere()
	var found uint8
	err = r.conn.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM otel_logs WHERE `+where+` LIMIT 1)`, args...).Scan(&found)
	return found != 0, err
}
