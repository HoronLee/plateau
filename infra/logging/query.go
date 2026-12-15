package logging

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
)

func targetPredicate(targets []Target) (string, []any, error) {
	const baseIdentity = `ResourceAttributes['k8s.cluster.uid'], ResourceAttributes['plateau.workload.uid'], ResourceAttributes['k8s.container.name']`
	const workloadsExpr = `(` + baseIdentity + `) IN {workloads:Array(Tuple(String,String,String))}`
	const podsExpr = `(` + baseIdentity + `, ResourceAttributes['k8s.pod.uid']) IN {pods:Array(Tuple(String,String,String,String))}`
	const runsExpr = `(` + baseIdentity + `, ResourceAttributes['k8s.pod.uid'], accurateCastOrNull(ResourceAttributes['k8s.container.restart_count'], 'UInt32')) IN {runs:Array(Tuple(String,String,String,String,UInt32))}`

	var workloads, pods, runs clickhouse.ArraySet
	for _, t := range targets {
		if t.ClusterUID == "" || t.ResourceUID == "" || t.Container == "" {
			return "", nil, fmt.Errorf("%w: incomplete workload container identity", ErrInvalidArgument)
		}
		if t.Restart != nil && t.PodUID == "" {
			return "", nil, fmt.Errorf("%w: restart filter requires pod_uid", ErrInvalidArgument)
		}
		switch {
		case t.PodUID == "":
			workloads = append(workloads, clickhouse.GroupSet{Value: []any{t.ClusterUID, t.ResourceUID, t.Container}})
		case t.Restart == nil:
			pods = append(pods, clickhouse.GroupSet{Value: []any{t.ClusterUID, t.ResourceUID, t.Container, t.PodUID}})
		default:
			runs = append(runs, clickhouse.GroupSet{Value: []any{t.ClusterUID, t.ResourceUID, t.Container, t.PodUID, *t.Restart}})
		}
	}

	var clauses []string
	var args []any
	if len(workloads) > 0 {
		clauses = append(clauses, workloadsExpr)
		args = append(args, clickhouse.Named("workloads", workloads))
	}
	if len(pods) > 0 {
		clauses = append(clauses, podsExpr)
		args = append(args, clickhouse.Named("pods", pods))
	}
	if len(runs) > 0 {
		clauses = append(clauses, runsExpr)
		args = append(args, clickhouse.Named("runs", runs))
	}
	if len(clauses) == 1 {
		return clauses[0], args, nil
	}
	return "(" + strings.Join(clauses, " OR ") + ")", args, nil
}

type logQuery struct {
	where          string
	args           []any
	filter         Filter
	retentionStart time.Time
}

func (r *Reader) query(targets []Target, f Filter) (logQuery, error) {
	if err := f.validate(); err != nil {
		return logQuery{}, err
	}
	q := logQuery{filter: f, retentionStart: time.Now().UTC().Add(-r.retention)}
	if len(targets) == 0 || (!f.End.IsZero() && !f.End.After(q.retentionStart)) {
		return q, nil
	}
	where, args, err := targetPredicate(targets)
	if err != nil {
		return logQuery{}, err
	}
	q.where = where + ` AND LogAttributes['log.record.uid'] != ''`
	q.args = args
	if !f.End.IsZero() {
		q.where += ` AND Timestamp < {end:DateTime64(9, 'UTC')}`
		q.args = append(q.args, clickhouse.Named("end", f.End))
	}
	return q, nil
}

func (q logQuery) recordsWhere() (string, []any) {
	start := q.retentionStart
	if q.filter.Start.After(start) {
		start = q.filter.Start
	}
	where := q.where + ` AND LogAttributes['log.iostream'] IN ('stdout', 'stderr')
		AND Timestamp >= {start:DateTime64(9, 'UTC')}`
	args := append(q.args, clickhouse.Named("start", start))
	if q.filter.Keyword != "" {
		where += ` AND position(Body, {keyword:String}) > 0`
		args = append(args, clickhouse.Named("keyword", q.filter.Keyword))
	}
	return where, args
}

func (r *Reader) records(ctx context.Context, q logQuery, key cursor, limit int, newest bool) ([]Record, error) {
	const selectRecords = `SELECT DISTINCT ON (ID) toTimeZone(Timestamp, 'UTC') AS Time,
		LogAttributes['log.record.uid'] AS ID, ResourceAttributes['k8s.pod.uid'] AS PodUID,
		ResourceAttributes['k8s.pod.name'] AS PodName, LogAttributes['log.iostream'] AS Stream, Body
		FROM otel_logs WHERE `
	where, args := q.recordsWhere()
	sql, args := key.ordered(selectRecords+where, args, newest, limit)
	var records []Record
	err := r.conn.Select(ctx, &records, sql, args...)
	return records, err
}

type cursor struct {
	Time time.Time `json:"t"`
	ID   string    `json:"i"`
}

func (c cursor) ordered(sql string, args []any, newest bool, limit int) (string, []any) {
	order, comparison := ` ORDER BY Timestamp, ID`, ` > `
	if newest {
		order, comparison = ` ORDER BY Timestamp DESC, ID DESC`, ` < `
	}
	if c.ID != "" {
		sql += ` AND (Timestamp, ID)` + comparison + `({at:DateTime64(9, 'UTC')}, {id:String})`
		args = append(args, clickhouse.Named("at", c.Time), clickhouse.Named("id", c.ID))
	}
	sql += order
	if limit > 0 {
		sql += ` LIMIT {limit:UInt64}`
		args = append(args, clickhouse.Named("limit", limit))
	}
	return sql, args
}

type pageToken struct {
	cursor
	Digest string `json:"d"`
}

// The token is a position, never an authorization grant. Hash the original
// filter, not the moving retention cutoff or the current set of live pods.
func (c cursor) digest(binding string, f Filter) string {
	raw := fmt.Appendf(nil, "%q %s %s %q %s %q", binding, f.Start.UTC(), f.End.UTC(), f.Keyword, c.Time.UTC(), c.ID)
	digest := sha256.Sum256(raw)
	return base64.RawURLEncoding.EncodeToString(digest[:])
}

func encodePageToken(c cursor, binding string, f Filter) (string, error) {
	raw, err := json.Marshal(pageToken{cursor: c, Digest: c.digest(binding, f)})
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func decodePageToken(token, binding string, f Filter) (cursor, error) {
	if token == "" {
		return cursor{}, nil
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(token)
	var p pageToken
	if err != nil || json.Unmarshal(raw, &p) != nil || p.Time.IsZero() || p.ID == "" || p.Digest != p.digest(binding, f) {
		return cursor{}, fmt.Errorf("%w: invalid page_token", ErrInvalidArgument)
	}
	return p.cursor, nil
}
