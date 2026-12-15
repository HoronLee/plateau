package logging

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	clickhousepb "github.com/Servora-Kit/servora/api/go/servora/infra/clickhouse/v1"
	pkgch "github.com/Servora-Kit/servora/infra/clickhouse"
	"github.com/stretchr/testify/require"
)

func TestReaderEmptyScopeAndValidation(t *testing.T) {
	r := &Reader{retention: time.Hour, pollInterval: time.Millisecond}
	ctx := t.Context()
	page, err := r.List(ctx, Scope{}, ListRequest{})
	require.NoError(t, err)
	require.Empty(t, page.Records)
	require.WithinDuration(t, time.Now().Add(-time.Hour), page.RetentionStart, time.Second)
	found, err := r.Exists(ctx, Scope{}, Filter{})
	require.NoError(t, err)
	require.False(t, found)

	_, err = NewReader(nil, time.Hour, time.Second)
	require.ErrorIs(t, err, ErrInvalidArgument)
	for _, req := range []ListRequest{
		{PageSize: -1}, {PageSize: 1001}, {PageToken: "bad"},
		{Filter: Filter{Start: time.Unix(1, 0), End: time.Unix(1, 0)}},
	} {
		_, err := r.List(ctx, Scope{Binding: "resource"}, req)
		require.ErrorIs(t, err, ErrInvalidArgument)
	}
	restartZero := uint32(0)
	for _, bad := range [][]Target{
		{{ResourceUID: "rev", Container: "app"}},
		{{ClusterUID: "c", Container: "app"}},
		{{ClusterUID: "c", ResourceUID: "rev"}},
		{{ClusterUID: "c", ResourceUID: "rev", Container: "app", Restart: &restartZero}},
	} {
		_, err = r.Exists(ctx, Scope{Targets: bad}, Filter{})
		require.ErrorIs(t, err, ErrInvalidArgument)
	}

	denied := errors.New("access revoked")
	polls := 0
	resolve := func(context.Context) (Scope, error) {
		polls++
		if polls == 1 {
			return Scope{}, nil
		}
		return Scope{}, denied
	}
	send := func(Record) error { return errors.New("unexpected output") }
	for _, req := range []WatchRequest{
		{TailLines: -1}, {TailLines: 2001}, {Since: -time.Second}, {Since: 25 * time.Hour},
		{Since: time.Second, Filter: Filter{Start: time.Now()}},
	} {
		require.ErrorIs(t, r.Watch(ctx, resolve, req, send), ErrInvalidArgument)
	}
	require.ErrorIs(t, r.Watch(ctx, nil, WatchRequest{}, send), ErrInvalidArgument)
	require.ErrorIs(t, r.Watch(ctx, resolve, WatchRequest{}, nil), ErrInvalidArgument)
	require.ErrorIs(t, r.Watch(ctx, resolve, WatchRequest{Follow: true}, send), denied)

	polls = 0
	req := WatchRequest{Follow: true, Filter: Filter{End: time.Now().Add(-time.Minute)}}
	require.ErrorIs(t, r.Watch(ctx, resolve, req, send), denied)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	require.ErrorIs(t, r.Watch(canceled, resolve, WatchRequest{Follow: true}, send), context.Canceled)
}

func TestWatchBurstRescan(t *testing.T) {
	ctx := t.Context()
	var seen dedupWindow
	var delivered int
	send := func(Record) error { delivered++; return nil }
	at := time.Unix(1700000000, 0)
	for i := range dedupWindowLimit + 4 {
		rec := Record{Time: at, ID: fmt.Sprintf("%08d", i)}
		require.NoError(t, deliver(ctx, &seen, cursor{rec.Time, rec.ID}, rec, send))
	}
	require.Len(t, seen.ids, dedupWindowLimit)
	require.Equal(t, cursor{at, "00000003"}, seen.floor)
	last := Record{Time: at, ID: fmt.Sprintf("%08d", dedupWindowLimit+3)}
	require.NoError(t, deliver(ctx, &seen, cursor{last.Time, last.ID}, last, send))
	require.Equal(t, dedupWindowLimit+4, delivered)
	failed := errors.New("send failed")
	key := cursor{at, "new"}
	require.ErrorIs(t, deliver(ctx, &seen, key, Record{ID: key.ID}, func(Record) error { return failed }), failed)
	require.NoError(t, deliver(ctx, &seen, key, Record{ID: key.ID}, send))
	require.Equal(t, dedupWindowLimit+5, delivered)
}

func TestPageTokenBoundToOriginalSelection(t *testing.T) {
	at := time.Unix(1700000000, 123456789).UTC()
	filter := Filter{Start: at.Add(-time.Hour), End: at.Add(time.Hour), Keyword: "private query"}
	key := cursor{at, "uid"}
	token, err := encodePageToken(key, "principal/resource", filter)
	require.NoError(t, err)
	raw, err := base64.RawURLEncoding.DecodeString(token)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "principal/resource")
	require.NotContains(t, string(raw), filter.Keyword)
	filter.Start = filter.Start.In(time.FixedZone("UTC+8", 8*60*60))
	got, err := decodePageToken(token, "principal/resource", filter)
	require.NoError(t, err)
	require.Equal(t, key, got)
	_, err = decodePageToken(token, "other/resource", filter)
	require.ErrorIs(t, err, ErrInvalidArgument)
	for _, change := range []Filter{
		{Start: filter.Start.Add(time.Nanosecond), End: filter.End, Keyword: filter.Keyword},
		{Start: filter.Start, End: filter.End.Add(time.Nanosecond), Keyword: filter.Keyword},
		{Start: filter.Start, End: filter.End, Keyword: "Private query"},
	} {
		_, err = decodePageToken(token, "principal/resource", change)
		require.ErrorIs(t, err, ErrInvalidArgument)
	}
}

func testConn(t *testing.T, database string) driver.Conn {
	t.Helper()
	addr := os.Getenv("LOGGING_TEST_CLICKHOUSE_ADDR")
	if addr == "" {
		t.Skip("set LOGGING_TEST_CLICKHOUSE_ADDR to run against an isolated ClickHouse server")
	}
	conn, err := pkgch.NewConnOptional(t.Context(), &clickhousepb.ClickHouse{
		Addrs: []string{addr}, Database: database,
		Username: cmp.Or(os.Getenv("CLICKHOUSE_USER"), "clickhouse"),
		Password: cmp.Or(os.Getenv("CLICKHOUSE_PASSWORD"), "clickhouse"),
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, conn.Close()) })
	return conn
}

func isolatedLogs(t *testing.T) driver.Conn {
	t.Helper()
	admin := testConn(t, "default")
	db := "logging_it_" + rand.Text()
	name := clickhouse.Named("db", db)
	require.NoError(t, admin.Exec(t.Context(), `CREATE DATABASE {db:Identifier}`, name))
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		require.NoError(t, admin.Exec(ctx, `DROP DATABASE {db:Identifier} SYNC`, name))
	})
	conn := testConn(t, db)
	require.NoError(t, conn.Exec(t.Context(), `CREATE TABLE otel_logs (
		Timestamp DateTime64(9), EventName LowCardinality(String), Body String,
		ResourceAttributes Map(LowCardinality(String), String), LogAttributes Map(LowCardinality(String), String)
	) ENGINE = MergeTree ORDER BY Timestamp`))
	return conn
}

func TestReaderClickHouseWorkloadAndInstanceQueries(t *testing.T) {
	ctx := t.Context()
	conn := isolatedLogs(t)
	r, err := NewReader(conn, 24*time.Hour, time.Millisecond)
	require.NoError(t, err)
	at := time.Now().UTC().Add(-10 * time.Second).Truncate(time.Second).Add(123456789 * time.Nanosecond)
	const body = "\tAbc %_'\\n\n  "

	batch, err := conn.PrepareBatch(ctx, "INSERT INTO otel_logs")
	require.NoError(t, err)
	defer func() { _ = batch.Close() }()
	add := func(cluster, workload, pod, container, run string, ts time.Time, id, stream, text string) {
		t.Helper()
		attrs := map[string]string{"log.record.uid": id, "log.iostream": stream}
		resource := map[string]string{
			"k8s.cluster.uid":    cluster,
			"k8s.pod.uid":        pod,
			"k8s.pod.name":       "pod-" + pod,
			"k8s.container.name": container,
		}
		if workload != "" {
			resource["plateau.workload.uid"] = workload
		}
		if run != "" {
			resource["k8s.container.restart_count"] = run
		}
		require.NoError(t, batch.Append(ts, "", text, resource, attrs))
	}

	// Workload rev-1 across two pods (pod-a, pod-b) and multiple restarts, plus isolated neighbors.
	add("east", "rev-1", "pod-a", "user-container", "0", at, "a", "stderr", body)
	add("east", "rev-1", "pod-a", "user-container", "0", at, "a", "stderr", body) // duplicate record UID
	add("east", "rev-1", "pod-a", "user-container", "0", at, "b", "stderr", body)
	add("east", "rev-1", "pod-a", "user-container", "0", at.Add(time.Nanosecond), "c", "stdout", "")
	add("east", "rev-1", "pod-a", "user-container", "1", at.Add(2*time.Nanosecond), "d", "stdout", "   ")
	add("east", "rev-1", "pod-b", "user-container", "0", at.Add(3*time.Nanosecond), "e", "stdout", "pod-b-run0")
	add("east", "rev-1", "pod-b", "user-container", "1", at.Add(4*time.Nanosecond), "f", "stdout", "pod-b-run1")
	add("east", "rev-1", "pod-a", "user-container", "0", at.Add(-25*time.Hour), "old", "stdout", "expired")
	add("east", "", "pod-a", "user-container", "0", at, "orphan", "stdout", "missing workload uid")
	add("east", "rev-2", "pod-a", "user-container", "0", at, "other-rev", "stdout", "recreated same-name service")
	add("west", "rev-1", "pod-a", "user-container", "0", at, "other-cluster", "stdout", "wrong cluster")
	add("east", "rev-1", "pod-a", "queue-proxy", "0", at, "proxy", "stdout", "wrong container")
	require.NoError(t, batch.Send())

	// 1. Whole-workload query (PodUID == "") reads across all present/deleted pods of rev-1 without needing a Pod UID list.
	workloadScope := Scope{
		Binding: "principal/rev-1",
		Targets: []Target{{ClusterUID: "east", ResourceUID: "rev-1", Container: "user-container"}},
	}
	page, err := r.List(ctx, workloadScope, ListRequest{PageSize: 3})
	require.NoError(t, err)
	require.Equal(t, []Record{
		{ID: "d", PodUID: "pod-a", PodName: "pod-pod-a", Stream: "stdout", Body: "   ", Time: at.Add(2 * time.Nanosecond)},
		{ID: "e", PodUID: "pod-b", PodName: "pod-pod-b", Stream: "stdout", Body: "pod-b-run0", Time: at.Add(3 * time.Nanosecond)},
		{ID: "f", PodUID: "pod-b", PodName: "pod-pod-b", Stream: "stdout", Body: "pod-b-run1", Time: at.Add(4 * time.Nanosecond)},
	}, page.Records)
	require.NotEmpty(t, page.NextPageToken)

	older, err := r.List(ctx, workloadScope, ListRequest{PageToken: page.NextPageToken})
	require.NoError(t, err)
	require.Equal(t, []Record{
		{ID: "a", PodUID: "pod-a", PodName: "pod-pod-a", Stream: "stderr", Body: body, Time: at},
		{ID: "b", PodUID: "pod-a", PodName: "pod-pod-a", Stream: "stderr", Body: body, Time: at},
		{ID: "c", PodUID: "pod-a", PodName: "pod-pod-a", Stream: "stdout", Body: "", Time: at.Add(time.Nanosecond)},
	}, older.Records)
	require.Empty(t, older.NextPageToken)

	_, err = r.List(ctx, Scope{Binding: "other", Targets: workloadScope.Targets}, ListRequest{PageToken: page.NextPageToken})
	require.ErrorIs(t, err, ErrInvalidArgument)

	// 2. Single-instance filter (PodUID != "", Restart == nil).
	podBScope := Scope{
		Binding: "principal/rev-1/pod-b",
		Targets: []Target{{ClusterUID: "east", ResourceUID: "rev-1", Container: "user-container", PodUID: "pod-b"}},
	}
	podBPage, err := r.List(ctx, podBScope, ListRequest{})
	require.NoError(t, err)
	require.Len(t, podBPage.Records, 2)

	// 3. Exact previous container run filter across multiple restarted pods.
	run0, run1 := uint32(0), uint32(1)
	prevScope := Scope{
		Binding: "principal/rev-1/prev",
		Targets: []Target{
			{ClusterUID: "east", ResourceUID: "rev-1", Container: "user-container", PodUID: "pod-a", Restart: &run0},
			{ClusterUID: "east", ResourceUID: "rev-1", Container: "user-container", PodUID: "pod-b", Restart: &run1},
		},
	}
	prevPage, err := r.List(ctx, prevScope, ListRequest{})
	require.NoError(t, err)
	require.Equal(t, []string{"a", "b", "c", "f"}, []string{
		prevPage.Records[0].ID, prevPage.Records[1].ID, prevPage.Records[2].ID, prevPage.Records[3].ID,
	})

	found, err := r.Exists(ctx, workloadScope, Filter{Keyword: body})
	require.NoError(t, err)
	require.True(t, found)
	found, err = r.Exists(ctx, workloadScope, Filter{Keyword: "recreated"})
	require.NoError(t, err)
	require.False(t, found)
	found, err = r.Exists(ctx, workloadScope, Filter{Keyword: "missing workload uid"})
	require.NoError(t, err)
	require.False(t, found)

	// 4. Query-window retention filtering.
	for _, days := range []int{2, 4, 6, 8} {
		require.NoError(t, conn.Exec(ctx, `INSERT INTO otel_logs SELECT now64(9) - toIntervalDay({days:UInt8}), '',
			concat('retained-', toString({days:UInt8})), ResourceAttributes,
			map('log.iostream','stdout','log.record.uid',concat('day-', toString({days:UInt8})))
			FROM otel_logs WHERE LogAttributes['log.record.uid']='b'`, clickhouse.Named("days", uint8(days))))
	}
	for _, tc := range []struct {
		days int
		want []string
	}{{7, []string{"retained-6", "retained-4", "retained-2"}}, {3, []string{"retained-2"}}} {
		reader, err := NewReader(conn, time.Duration(tc.days)*24*time.Hour, time.Second)
		require.NoError(t, err)
		filter := Filter{Keyword: "retained-"}
		history, err := reader.List(ctx, workloadScope, ListRequest{Filter: filter})
		require.NoError(t, err)
		var bodies []string
		for _, rec := range history.Records {
			bodies = append(bodies, rec.Body)
		}
		require.Equal(t, tc.want, bodies)
	}
}

func TestReaderClickHouseFollow(t *testing.T) {
	conn := isolatedLogs(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	r, err := NewReader(conn, time.Hour, time.Millisecond)
	require.NoError(t, err)
	at := time.Now().UTC().Add(-time.Second)
	const insert = `INSERT INTO otel_logs SELECT {at:DateTime64(9, 'UTC')} + toIntervalNanosecond(number), '', 'same',
		map('k8s.cluster.uid','c','plateau.workload.uid','rev-follow','k8s.pod.uid',{pod:String},'k8s.container.name','app'),
		map('log.iostream','stdout','log.record.uid',concat({pod:String},toString(number))) FROM numbers({n:UInt64})`
	add := func(pod string, ts time.Time, n int) {
		t.Helper()
		require.NoError(t, conn.Exec(ctx, insert, clickhouse.Named("pod", pod), clickhouse.Named("at", ts), clickhouse.Named("n", n)))
	}
	add("a", at, 3)
	var ids []string
	denied := errors.New("permission revoked")
	addedSecondBatch := false
	resolve := func(context.Context) (Scope, error) {
		if len(ids) >= watchBatchSize+5 {
			return Scope{}, denied
		}
		return Scope{
			Binding: "principal/rev-follow",
			Targets: []Target{{ClusterUID: "c", ResourceUID: "rev-follow", Container: "app"}},
		}, nil
	}
	err = r.Watch(ctx, resolve, WatchRequest{TailLines: 2, Follow: true}, func(rec Record) error {
		ids = append(ids, rec.ID)
		if !addedSecondBatch && len(ids) == 2 {
			addedSecondBatch = true
			add("b", at.Add(time.Millisecond), watchBatchSize+3)
		}
		return nil
	})
	require.ErrorIs(t, err, denied)
	want := []string{"a1", "a2"}
	for i := range watchBatchSize + 3 {
		want = append(want, fmt.Sprintf("b%d", i))
	}
	require.Equal(t, want, ids)

	ids = nil
	resolvePodA := func(context.Context) (Scope, error) {
		return Scope{
			Binding: "principal/rev-follow/a",
			Targets: []Target{{ClusterUID: "c", ResourceUID: "rev-follow", Container: "app", PodUID: "a"}},
		}, nil
	}
	err = r.Watch(ctx, resolvePodA, WatchRequest{Follow: true}, func(rec Record) error {
		ids = append(ids, rec.ID)
		cancel()
		return nil
	})
	require.ErrorIs(t, err, context.Canceled)
	require.Equal(t, []string{"a0"}, ids)
}
