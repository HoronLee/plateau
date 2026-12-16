package lro_test

import (
	"bufio"
	"context"
	stdsql "database/sql"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"entgo.io/ent"
	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	entschema "entgo.io/ent/dialect/sql/schema"
	"entgo.io/ent/entc/gen"
	"entgo.io/ent/entc/load"
	lrov1 "github.com/HoronLee/plateau/api/gen/go/plateau/lro/v1"
	infraasynq "github.com/HoronLee/plateau/infra/asynq"
	"github.com/HoronLee/plateau/infra/lro"
	lroent "github.com/HoronLee/plateau/infra/lro/ent"
	asynqserver "github.com/HoronLee/plateau/transport/server/asynq"
	crudv1 "github.com/Servora-Kit/servora/api/go/servora/crud/v1"
	serverv1 "github.com/Servora-Kit/servora/api/go/servora/transport/server/v1"
	svrhttp "github.com/Servora-Kit/servora/transport/server/http"
	"github.com/alicebob/miniredis/v2"
	kerrors "github.com/go-kratos/kratos/v3/errors"
	khttp "github.com/go-kratos/kratos/v3/transport/http"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	_ "github.com/mattn/go-sqlite3"
	goredis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

type fixtureOperationEntity struct {
	ent.Schema
}

func (fixtureOperationEntity) Mixin() []ent.Mixin {
	return []ent.Mixin{lroent.OperationMixin{}}
}

type backupPayload struct {
	Instance string `json:"instance"`
	Steps    int    `json:"steps"`
}

type testWatchStream struct {
	ctx    context.Context
	mu     sync.Mutex
	frames []*lrov1.Operation
	notify chan *lrov1.Operation
}

func newTestWatchStream(ctx context.Context) *testWatchStream {
	return &testWatchStream{
		ctx:    ctx,
		notify: make(chan *lrov1.Operation, 32),
	}
}

func (s *testWatchStream) Context() context.Context { return s.ctx }

func (s *testWatchStream) Send(op *lrov1.Operation) error {
	cloned := proto.CloneOf(op)
	s.mu.Lock()
	s.frames = append(s.frames, cloned)
	s.mu.Unlock()
	s.notify <- cloned
	return nil
}

func (s *testWatchStream) Frames() []*lrov1.Operation {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.frames)
}

func openSQLiteWithOperationMixin(t *testing.T) *stdsql.DB {
	t.Helper()
	dsn := fmt.Sprintf("file:lro_%s?mode=memory&cache=shared&_fk=1&_busy_timeout=5000", uuid.NewString())
	db, err := stdsql.Open("sqlite3", dsn)
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })

	raw, err := load.MarshalSchema(fixtureOperationEntity{})
	require.NoError(t, err)
	loaded, err := load.UnmarshalSchema(raw)
	require.NoError(t, err)
	graph, err := gen.NewGraph(&gen.Config{Package: "example.com/ent"}, loaded)
	require.NoError(t, err)
	tables, err := graph.Tables()
	require.NoError(t, err)

	drv := entsql.OpenDB(dialect.SQLite, db)
	migrate, err := entschema.NewMigrate(drv)
	require.NoError(t, err)
	require.NoError(t, migrate.Create(context.Background(), tables...))
	return db
}

func fastAsynqConfig(cfg *asynq.Config) {
	cfg.TaskCheckInterval = 20 * time.Millisecond
	cfg.DelayedTaskCheckInterval = 20 * time.Millisecond
	cfg.RetryDelayFunc = func(int, error, *asynq.Task) time.Duration {
		return 25 * time.Millisecond
	}
}

func startLROServer(t *testing.T, rdb *goredis.Client, namespace string, opts ...asynqserver.ServerOption) {
	t.Helper()
	allOpts := append([]asynqserver.ServerOption{
		asynqserver.WithConcurrency(4),
		asynqserver.WithShutdownTimeout(3 * time.Second),
		asynqserver.WithConfig(fastAsynqConfig),
	}, opts...)

	srv, err := asynqserver.NewServer(rdb, namespace, allOpts...)
	require.NoError(t, err)

	done := make(chan error, 1)
	go func() {
		done <- srv.Start(context.Background())
	}()
	t.Cleanup(func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		require.NoError(t, srv.Stop(stopCtx))
		require.NoError(t, <-done)
	})
}

func queryRawPayloadLen(t *testing.T, db *stdsql.DB, opID string) int {
	t.Helper()
	var payload []byte
	err := db.QueryRow(`SELECT payload FROM operations WHERE id = ?`, opID).Scan(&payload)
	require.NoError(t, err)
	return len(payload)
}

func TestLROPatternsScopeIsolationListCRUDAndIdempotency(t *testing.T) {
	t.Parallel()

	db := openSQLiteWithOperationMixin(t)
	mr := miniredis.RunT(t)
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	qCli, err := infraasynq.NewClient(rdb, "cloudsql")
	require.NoError(t, err)

	mgr, err := lro.NewManager(db, qCli, lro.WithDialect(dialect.SQLite))
	require.NoError(t, err)

	var execCount atomic.Int32
	workerOpt := lro.WithWorker(mgr, "db.op", func(ctx context.Context, wc *lro.WorkContext, p backupPayload) error {
		execCount.Add(1)
		return wc.ReportProgress(ctx, "running", 50, map[string]string{"instance": p.Instance})
	})
	startLROServer(t, rdb, "cloudsql", append(mgr.ServerOptions(), workerOpt)...)

	ctx := context.Background()
	regionalHandler := mgr.NewHandler(lro.PatternProjectLocation)
	projectHandler := mgr.NewHandler(lro.PatternProject)
	globalHandler := mgr.NewHandler(lro.PatternGlobal)

	// 1. Start operations in all three resource pattern modes + another tenant scope.
	opReg1, err := lro.Start(ctx, mgr, lro.StartParams[backupPayload]{
		OperationID:    "op-reg-1",
		Scope:          "projects/p1/locations/asia-east1",
		TaskType:       "db.op",
		Verb:           "backup",
		TargetResource: "projects/p1/locations/asia-east1/instances/db-1",
		Payload:        backupPayload{Instance: "db-1", Steps: 1},
		RequestID:      "req-idem-1",
		Stage:          "queued",
		Attributes:     map[string]string{"env": "prod"},
	})
	require.NoError(t, err)
	require.Equal(t, "projects/p1/locations/asia-east1/operations/op-reg-1", opReg1.GetName())

	// 2. Idempotent replay with identical (scope, verb, request_id, target_resource).
	replayed, err := lro.Start(ctx, mgr, lro.StartParams[backupPayload]{
		Scope:          "projects/p1/locations/asia-east1",
		TaskType:       "db.op",
		Verb:           "backup",
		TargetResource: "projects/p1/locations/asia-east1/instances/db-1",
		Payload:        backupPayload{Instance: "db-1", Steps: 1},
		RequestID:      "req-idem-1",
	})
	require.NoError(t, err)
	require.Equal(t, opReg1.GetName(), replayed.GetName())

	// 3. Different target_resource with same (scope, verb, request_id) must fail with 409 REQUEST_ID_CONFLICT.
	_, err = lro.Start(ctx, mgr, lro.StartParams[backupPayload]{
		Scope:          "projects/p1/locations/asia-east1",
		TaskType:       "db.op",
		Verb:           "backup",
		TargetResource: "projects/p1/locations/asia-east1/instances/db-OTHER",
		Payload:        backupPayload{Instance: "db-other"},
		RequestID:      "req-idem-1",
	})
	require.True(t, lrov1.IsLroErrorReasonRequestIdConflict(err), "got err=%v", err)

	// Seed a second regional op, a project-level op, a global op, and another tenant's regional op.
	opReg2, err := lro.Start(ctx, mgr, lro.StartParams[backupPayload]{
		OperationID:    "op-reg-2",
		Scope:          "projects/p1/locations/asia-east1",
		TaskType:       "db.op",
		Verb:           "restore",
		TargetResource: "projects/p1/locations/asia-east1/instances/db-2",
		Payload:        backupPayload{Instance: "db-2"},
	})
	require.NoError(t, err)

	opProj, err := lro.Start(ctx, mgr, lro.StartParams[backupPayload]{
		OperationID:    "op-proj-1",
		Scope:          "projects/p1",
		TaskType:       "db.op",
		Verb:           "migrate",
		TargetResource: "projects/p1/networks/net-1",
		Payload:        backupPayload{Instance: "net-1"},
	})
	require.NoError(t, err)
	require.Equal(t, "projects/p1/operations/op-proj-1", opProj.GetName())

	opGlobal, err := lro.Start(ctx, mgr, lro.StartParams[backupPayload]{
		OperationID:    "op-glob-1",
		Scope:          lro.GlobalScope,
		TaskType:       "db.op",
		Verb:           "gc",
		TargetResource: "catalogs/default",
		Payload:        backupPayload{Instance: "global"},
	})
	require.NoError(t, err)
	require.Equal(t, "operations/op-glob-1", opGlobal.GetName())

	opOtherTenant, err := lro.Start(ctx, mgr, lro.StartParams[backupPayload]{
		OperationID:    "op-other-tenant",
		Scope:          "projects/p2/locations/asia-east1",
		TaskType:       "db.op",
		Verb:           "backup",
		TargetResource: "projects/p2/locations/asia-east1/instances/db-9",
		Payload:        backupPayload{Instance: "db-9"},
	})
	require.NoError(t, err)

	// Wait for all 5 distinct operations to reach SUCCEEDED (replay must not run a 6th worker).
	require.Eventually(t, func() bool {
		g1, e1 := regionalHandler.GetOperation(ctx, &lrov1.GetOperationRequest{Name: opReg1.GetName()})
		g2, e2 := regionalHandler.GetOperation(ctx, &lrov1.GetOperationRequest{Name: opReg2.GetName()})
		g3, e3 := projectHandler.GetOperation(ctx, &lrov1.GetOperationRequest{Name: opProj.GetName()})
		g4, e4 := globalHandler.GetOperation(ctx, &lrov1.GetOperationRequest{Name: opGlobal.GetName()})
		g5, e5 := regionalHandler.GetOperation(ctx, &lrov1.GetOperationRequest{Name: opOtherTenant.GetName()})
		return e1 == nil && g1.GetState() == lrov1.OperationState_OPERATION_STATE_SUCCEEDED &&
			e2 == nil && g2.GetState() == lrov1.OperationState_OPERATION_STATE_SUCCEEDED &&
			e3 == nil && g3.GetState() == lrov1.OperationState_OPERATION_STATE_SUCCEEDED &&
			e4 == nil && g4.GetState() == lrov1.OperationState_OPERATION_STATE_SUCCEEDED &&
			e5 == nil && g5.GetState() == lrov1.OperationState_OPERATION_STATE_SUCCEEDED
	}, 4*time.Second, 25*time.Millisecond)

	require.Equal(t, int32(5), execCount.Load())
	// Terminal state must clear binary payload column in SQLite/PostgreSQL.
	require.Zero(t, queryRawPayloadLen(t, db, "op-reg-1"))

	// 4. Cross-scope & pattern mismatch checks.
	_, err = regionalHandler.GetOperation(ctx, &lrov1.GetOperationRequest{
		Name: "projects/p1/locations/asia-east1/operations/op-other-tenant",
	})
	require.True(t, lrov1.IsLroErrorReasonOperationNotFound(err))

	_, err = regionalHandler.GetOperation(ctx, &lrov1.GetOperationRequest{
		Name: "projects/p1/operations/op-proj-1",
	})
	require.True(t, lrov1.IsLroErrorReasonInvalidOperationScope(err))

	_, err = globalHandler.ListOperations(ctx, &lrov1.ListOperationsRequest{
		Parent: "projects/p1",
	})
	require.True(t, lrov1.IsLroErrorReasonInvalidOperationScope(err))

	// 5. ListOperations AIP-160 filter, order_by, cursor pagination, and cross-scope page_token isolation.
	page1, err := regionalHandler.ListOperations(ctx, &lrov1.ListOperationsRequest{
		Parent:       "projects/p1/locations/asia-east1",
		PageSize:     1,
		OrderBy:      "verb asc",
		IncludeTotal: true,
	})
	require.NoError(t, err)
	require.Len(t, page1.GetOperations(), 1)
	require.Equal(t, "backup", page1.GetOperations()[0].GetVerb())
	require.Equal(t, int64(2), page1.GetTotalSize())
	require.NotEmpty(t, page1.GetNextPageToken())

	// Using p1's page_token under p2's parent must fail with INVALID_PAGE_TOKEN!
	_, err = regionalHandler.ListOperations(ctx, &lrov1.ListOperationsRequest{
		Parent:    "projects/p2/locations/asia-east1",
		PageSize:  1,
		OrderBy:   "verb asc",
		PageToken: page1.GetNextPageToken(),
	})
	require.True(t, crudv1.IsCrudErrorReasonInvalidPageToken(err), "got err=%v", err)

	page2, err := regionalHandler.ListOperations(ctx, &lrov1.ListOperationsRequest{
		Parent:       "projects/p1/locations/asia-east1",
		PageSize:     1,
		OrderBy:      "verb asc",
		PageToken:    page1.GetNextPageToken(),
		IncludeTotal: true,
	})
	require.NoError(t, err)
	require.Len(t, page2.GetOperations(), 1)
	require.Equal(t, "restore", page2.GetOperations()[0].GetVerb())
	require.Empty(t, page2.GetNextPageToken())

	filtered, err := regionalHandler.ListOperations(ctx, &lrov1.ListOperationsRequest{
		Parent: "projects/p1/locations/asia-east1",
		Filter: `state = OPERATION_STATE_SUCCEEDED AND verb = "restore"`,
	})
	require.NoError(t, err)
	require.Len(t, filtered.GetOperations(), 1)
	require.Equal(t, opReg2.GetName(), filtered.GetOperations()[0].GetName())
	require.Nil(t, filtered.TotalSize)
}

func TestLROSelfHealingSweepSnoozeFailuresAndRetention(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	// Part A: Default retention = 0 (permanent history) + CreateTx missed dispatch self-healing + Snooze(MaxRetry=0 & MaxRetry>0) + FAILED.
	db := openSQLiteWithOperationMixin(t)
	mr := miniredis.RunT(t)
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	qCli, err := infraasynq.NewClient(rdb, "compute")
	require.NoError(t, err)

	mgr, err := lro.NewManager(db, qCli,
		lro.WithDialect(dialect.SQLite),
		lro.WithSweepInterval(150*time.Millisecond),
	)
	require.NoError(t, err)

	var max0Snoozes atomic.Int32
	var max2Snoozes atomic.Int32
	var retryExhaustRuns atomic.Int32

	opts := append(mgr.ServerOptions(),
		// MaxRetry = 0 with Snooze polling.
		lro.WithWorker(mgr, "vm.create.max0", func(ctx context.Context, wc *lro.WorkContext, p backupPayload) error {
			n := max0Snoozes.Add(1)
			if n <= 2 {
				_ = wc.ReportProgress(ctx, "provisioning", n*30, nil)
				return infraasynq.Snooze(25 * time.Millisecond)
			}
			return nil
		}, lro.WithWorkerMaxRetry(0)),
		// MaxRetry = 2 with Snooze polling.
		lro.WithWorker(mgr, "vm.create.max2", func(_ context.Context, _ *lro.WorkContext, _ backupPayload) error {
			if max2Snoozes.Add(1) <= 2 {
				return infraasynq.Snooze(25 * time.Millisecond)
			}
			return nil
		}, lro.WithWorkerMaxRetry(2)),
		// Retry exhaustion (MaxRetry = 1 -> 2 attempts then FAILED with Kratos OperationError).
		lro.WithWorker(mgr, "vm.fail.retry", func(_ context.Context, _ *lro.WorkContext, _ backupPayload) error {
			retryExhaustRuns.Add(1)
			return kerrors.ServiceUnavailable("UPSTREAM_TIMEOUT", "hypervisor unreachable").
				WithMetadata(map[string]string{"zone": "asia-east1-a"})
		}, lro.WithWorkerMaxRetry(1)),
		// Immediate Terminal(err) failure without retry.
		lro.WithWorker(mgr, "vm.fail.terminal", func(_ context.Context, _ *lro.WorkContext, _ backupPayload) error {
			return infraasynq.Terminal(
				kerrors.BadRequest("QUOTA_EXCEEDED", "cpu quota exceeded").
					WithMetadata(map[string]string{"limit": "64"}),
			)
		}, lro.WithWorkerMaxRetry(5)),
	)
	startLROServer(t, rdb, "compute", opts...)
	handler := mgr.NewHandler(lro.PatternProject)

	// 1. Simulate CreateTx committing to SQLite WITHOUT invoking post-commit dispatch()!
	sqlTx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	lostOp, _ /* intentionally drop dispatch */, err := lro.CreateTx(ctx, mgr, sqlTx, lro.StartParams[backupPayload]{
		OperationID:    "op-lost-dispatch",
		Scope:          "projects/p1",
		TaskType:       "vm.create.max0",
		Verb:           "create",
		TargetResource: "projects/p1/instances/vm-1",
		Payload:        backupPayload{Instance: "vm-1"},
	})
	require.NoError(t, err)
	require.NoError(t, sqlTx.Commit())

	// Periodic self-healing sweep must pick up op-lost-dispatch, run 2 Snoozes under MaxRetry=0, and succeed!
	require.Eventually(t, func() bool {
		got, getErr := handler.GetOperation(ctx, &lrov1.GetOperationRequest{Name: lostOp.GetName()})
		return getErr == nil && got.GetState() == lrov1.OperationState_OPERATION_STATE_SUCCEEDED
	}, 4*time.Second, 25*time.Millisecond)
	require.Equal(t, int32(3), max0Snoozes.Load())
	require.Zero(t, queryRawPayloadLen(t, db, "op-lost-dispatch"))

	// 2. Snooze under MaxRetry > 0.
	opMax2, err := lro.Start(ctx, mgr, lro.StartParams[backupPayload]{
		OperationID:    "op-max2-snooze",
		Scope:          "projects/p1",
		TaskType:       "vm.create.max2",
		Verb:           "create",
		TargetResource: "projects/p1/instances/vm-2",
		Payload:        backupPayload{Instance: "vm-2"},
	})
	require.NoError(t, err)

	// 3. Retry exhaustion -> FAILED with OperationError & cleared payload.
	opRetryFail, err := lro.Start(ctx, mgr, lro.StartParams[backupPayload]{
		OperationID:    "op-retry-fail",
		Scope:          "projects/p1",
		TaskType:       "vm.fail.retry",
		Verb:           "create",
		TargetResource: "projects/p1/instances/vm-3",
		Payload:        backupPayload{Instance: "vm-3"},
	})
	require.NoError(t, err)

	// 4. Terminal(err) -> immediate FAILED with OperationError & cleared payload.
	opTermFail, err := lro.Start(ctx, mgr, lro.StartParams[backupPayload]{
		OperationID:    "op-term-fail",
		Scope:          "projects/p1",
		TaskType:       "vm.fail.terminal",
		Verb:           "create",
		TargetResource: "projects/p1/instances/vm-4",
		Payload:        backupPayload{Instance: "vm-4"},
	})
	require.NoError(t, err)

	require.Eventually(t, func() bool {
		g1, e1 := handler.GetOperation(ctx, &lrov1.GetOperationRequest{Name: opMax2.GetName()})
		g2, e2 := handler.GetOperation(ctx, &lrov1.GetOperationRequest{Name: opRetryFail.GetName()})
		g3, e3 := handler.GetOperation(ctx, &lrov1.GetOperationRequest{Name: opTermFail.GetName()})
		return e1 == nil && g1.GetState() == lrov1.OperationState_OPERATION_STATE_SUCCEEDED &&
			e2 == nil && g2.GetState() == lrov1.OperationState_OPERATION_STATE_FAILED &&
			e3 == nil && g3.GetState() == lrov1.OperationState_OPERATION_STATE_FAILED
	}, 4*time.Second, 25*time.Millisecond)

	require.Equal(t, int32(2), retryExhaustRuns.Load())
	gotRetryFail, err := handler.GetOperation(ctx, &lrov1.GetOperationRequest{Name: opRetryFail.GetName()})
	require.NoError(t, err)
	require.Equal(t, int32(503), gotRetryFail.GetError().GetCode())
	require.Equal(t, "UPSTREAM_TIMEOUT", gotRetryFail.GetError().GetReason())
	require.Equal(t, "hypervisor unreachable", gotRetryFail.GetError().GetMessage())
	require.Equal(t, "asia-east1-a", gotRetryFail.GetError().GetMetadata()["zone"])
	require.Zero(t, queryRawPayloadLen(t, db, "op-retry-fail"))

	gotTermFail, err := handler.GetOperation(ctx, &lrov1.GetOperationRequest{Name: opTermFail.GetName()})
	require.NoError(t, err)
	require.Equal(t, int32(400), gotTermFail.GetError().GetCode())
	require.Equal(t, "QUOTA_EXCEEDED", gotTermFail.GetError().GetReason())
	require.Equal(t, "64", gotTermFail.GetError().GetMetadata()["limit"])
	require.Zero(t, queryRawPayloadLen(t, db, "op-term-fail"))

	// Default retention = 0 must preserve all terminal records indefinitely.
	time.Sleep(220 * time.Millisecond)
	listed, err := handler.ListOperations(ctx, &lrov1.ListOperationsRequest{
		Parent:       "projects/p1",
		IncludeTotal: true,
	})
	require.NoError(t, err)
	require.Equal(t, int64(4), listed.GetTotalSize())

	// Part B: Non-zero WithRetention(d) periodically purges expired terminal operations.
	dbTTL := openSQLiteWithOperationMixin(t)
	mrTTL := miniredis.RunT(t)
	rdbTTL := goredis.NewClient(&goredis.Options{Addr: mrTTL.Addr()})
	t.Cleanup(func() { _ = rdbTTL.Close() })

	qCliTTL, err := infraasynq.NewClient(rdbTTL, "ttlns")
	require.NoError(t, err)

	mgrTTL, err := lro.NewManager(dbTTL, qCliTTL,
		lro.WithDialect(dialect.SQLite),
		lro.WithRetention(100*time.Millisecond),
		lro.WithSweepInterval(120*time.Millisecond),
	)
	require.NoError(t, err)

	ttlWorker := lro.WithWorker(mgrTTL, "ttl.job", func(_ context.Context, _ *lro.WorkContext, _ backupPayload) error {
		return nil
	})
	startLROServer(t, rdbTTL, "ttlns", append(mgrTTL.ServerOptions(), ttlWorker)...)
	ttlHandler := mgrTTL.NewHandler(lro.PatternGlobal)

	ttlOp, err := lro.Start(ctx, mgrTTL, lro.StartParams[backupPayload]{
		OperationID:    "op-ttl-1",
		Scope:          lro.GlobalScope,
		TaskType:       "ttl.job",
		Verb:           "ephemeral",
		TargetResource: "jobs/1",
		Payload:        backupPayload{Instance: "1"},
	})
	require.NoError(t, err)

	require.Eventually(t, func() bool {
		_, getErr := ttlHandler.GetOperation(ctx, &lrov1.GetOperationRequest{Name: ttlOp.GetName()})
		return lrov1.IsLroErrorReasonOperationNotFound(getErr)
	}, 4*time.Second, 30*time.Millisecond)
}

func TestLROTwoPhaseCooperativeCancellationAndCrossInstanceWatchSSE(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	db := openSQLiteWithOperationMixin(t)
	mr := miniredis.RunT(t)

	// Instance A runs workers; Instance B has its own independent Redis connection & Manager for Watch/Cancel APIs.
	rdbWorker := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdbWorker.Close() })
	rdbAPI := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdbAPI.Close() })

	qWorker, err := infraasynq.NewClient(rdbWorker, "run")
	require.NoError(t, err)
	qAPI, err := infraasynq.NewClient(rdbAPI, "run")
	require.NoError(t, err)

	mgrWorker, err := lro.NewManager(db, qWorker, lro.WithDialect(dialect.SQLite))
	require.NoError(t, err)
	mgrAPI, err := lro.NewManager(db, qAPI, lro.WithDialect(dialect.SQLite))
	require.NoError(t, err)

	var pendingExecuted atomic.Int32
	activeRunning := make(chan struct{})
	activeCleaned := make(chan struct{})
	snoozeSleeping := make(chan struct{})
	snoozeCleaned := make(chan struct{})
	watchProceed := make(chan struct{})

	startLROServer(t, rdbWorker, "run",
		lro.WithWorker(mgrWorker, "deploy.pending", func(_ context.Context, _ *lro.WorkContext, _ backupPayload) error {
			pendingExecuted.Add(1)
			return nil
		}),
		lro.WithWorker(mgrWorker, "deploy.active", func(ctx context.Context, _ *lro.WorkContext, _ backupPayload) error {
			close(activeRunning)
			<-ctx.Done()
			time.Sleep(30 * time.Millisecond)
			close(activeCleaned)
			return ctx.Err()
		}),
		lro.WithWorker(mgrWorker, "deploy.snoozed", func(ctx context.Context, _ *lro.WorkContext, _ backupPayload) error {
			if ctx.Err() != nil {
				close(snoozeCleaned)
				return ctx.Err()
			}
			close(snoozeSleeping)
			// Long 30s Snooze that MUST be woken immediately by CancelOperation's RunTask!
			return infraasynq.Snooze(30 * time.Second)
		}),
		lro.WithWorker(mgrWorker, "deploy.watched", func(ctx context.Context, wc *lro.WorkContext, _ backupPayload) error {
			<-watchProceed
			if err := wc.ReportProgress(ctx, "building", 35, map[string]string{"step": "1"}); err != nil {
				return err
			}
			if err := wc.ReportProgress(ctx, "deploying", 80, map[string]string{"step": "2"}); err != nil {
				return err
			}
			return nil
		}),
	)

	apiHandler := mgrAPI.NewHandler(lro.PatternProjectLocation)

	// 1. PENDING immediate cancellation: pause queue so task remains PENDING, then CancelOperation.
	physQueue, err := qAPI.QueueName("")
	require.NoError(t, err)
	require.NoError(t, qAPI.Inspector().PauseQueue(physQueue))

	pendingOp, err := lro.Start(ctx, mgrAPI, lro.StartParams[backupPayload]{
		OperationID:    "op-cancel-pending",
		Scope:          "projects/p1/locations/asia-east1",
		TaskType:       "deploy.pending",
		Verb:           "deploy",
		TargetResource: "projects/p1/locations/asia-east1/services/svc-1",
		Payload:        backupPayload{Instance: "svc-1"},
	})
	require.NoError(t, err)

	cancelledPending, err := apiHandler.CancelOperation(ctx, &lrov1.CancelOperationRequest{Name: pendingOp.GetName()})
	require.NoError(t, err)
	require.Equal(t, lrov1.OperationState_OPERATION_STATE_CANCELLED, cancelledPending.GetState())
	require.True(t, cancelledPending.GetCancelRequested())
	require.NoError(t, qAPI.Inspector().UnpauseQueue(physQueue))
	time.Sleep(100 * time.Millisecond)
	require.Zero(t, pendingExecuted.Load(), "cancelled PENDING task must never execute")

	// Idempotent CancelOperation on terminal CANCELLED operation.
	again, err := apiHandler.CancelOperation(ctx, &lrov1.CancelOperationRequest{Name: pendingOp.GetName()})
	require.NoError(t, err)
	require.Equal(t, lrov1.OperationState_OPERATION_STATE_CANCELLED, again.GetState())

	// 2. Active RUNNING cancellation via CancelProcessing -> external cleanup -> CANCELLED.
	activeOp, err := lro.Start(ctx, mgrAPI, lro.StartParams[backupPayload]{
		OperationID:    "op-cancel-active",
		Scope:          "projects/p1/locations/asia-east1",
		TaskType:       "deploy.active",
		Verb:           "deploy",
		TargetResource: "projects/p1/locations/asia-east1/services/svc-2",
		Payload:        backupPayload{Instance: "svc-2"},
	})
	require.NoError(t, err)

	<-activeRunning
	cancelResp, err := apiHandler.CancelOperation(ctx, &lrov1.CancelOperationRequest{Name: activeOp.GetName()})
	require.NoError(t, err)
	require.True(t, cancelResp.GetCancelRequested())

	select {
	case <-activeCleaned:
	case <-time.After(3 * time.Second):
		t.Fatal("active worker cleanup was not triggered")
	}

	require.Eventually(t, func() bool {
		got, getErr := apiHandler.GetOperation(ctx, &lrov1.GetOperationRequest{Name: activeOp.GetName()})
		return getErr == nil && got.GetState() == lrov1.OperationState_OPERATION_STATE_CANCELLED
	}, 3*time.Second, 20*time.Millisecond)
	require.Zero(t, queryRawPayloadLen(t, db, "op-cancel-active"))

	// 3. Snooze-sleeping RUNNING cancellation: must wake immediately via RunTask without waiting 30s!
	snoozeOp, err := lro.Start(ctx, mgrAPI, lro.StartParams[backupPayload]{
		OperationID:    "op-cancel-snooze",
		Scope:          "projects/p1/locations/asia-east1",
		TaskType:       "deploy.snoozed",
		Verb:           "deploy",
		TargetResource: "projects/p1/locations/asia-east1/services/svc-3",
		Payload:        backupPayload{Instance: "svc-3"},
	})
	require.NoError(t, err)

	<-snoozeSleeping
	// Wait until Asynq places the snoozed task into Retry state.
	require.Eventually(t, func() bool {
		info, infoErr := qAPI.Inspector().GetTaskInfo(physQueue, "op-cancel-snooze")
		return infoErr == nil && info.State == asynq.TaskStateRetry
	}, 2*time.Second, 15*time.Millisecond)

	startCancel := time.Now()
	_, err = apiHandler.CancelOperation(ctx, &lrov1.CancelOperationRequest{Name: snoozeOp.GetName()})
	require.NoError(t, err)

	select {
	case <-snoozeCleaned:
	case <-time.After(2 * time.Second):
		t.Fatal("snoozed worker was not immediately woken by RunTask")
	}
	require.Less(t, time.Since(startCancel), 2*time.Second)

	require.Eventually(t, func() bool {
		got, getErr := apiHandler.GetOperation(ctx, &lrov1.GetOperationRequest{Name: snoozeOp.GetName()})
		return getErr == nil && got.GetState() == lrov1.OperationState_OPERATION_STATE_CANCELLED
	}, 2*time.Second, 20*time.Millisecond)

	// 4. Cross-instance Redis Pub/Sub WatchOperation streaming progress frames & auto-closing on SUCCEEDED.
	watchedOp, err := lro.Start(ctx, mgrAPI, lro.StartParams[backupPayload]{
		OperationID:    "op-watch-sse",
		Scope:          "projects/p1/locations/asia-east1",
		TaskType:       "deploy.watched",
		Verb:           "deploy",
		TargetResource: "projects/p1/locations/asia-east1/services/svc-4",
		Payload:        backupPayload{Instance: "svc-4"},
	})
	require.NoError(t, err)

	watchCtx, watchCancel := context.WithTimeout(ctx, 5*time.Second)
	defer watchCancel()
	stream := newTestWatchStream(watchCtx)

	watchDone := make(chan error, 1)
	go func() {
		watchDone <- apiHandler.WatchOperation(&lrov1.WatchOperationRequest{Name: watchedOp.GetName()}, stream)
	}()

	// Wait for the initial snapshot frame before releasing the worker's progress updates.
	select {
	case <-stream.notify:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for initial WatchOperation snapshot")
	}
	close(watchProceed)

	select {
	case watchErr := <-watchDone:
		require.NoError(t, watchErr)
	case <-time.After(4 * time.Second):
		t.Fatal("WatchOperation did not auto-close upon terminal state")
	}

	frames := stream.Frames()
	require.GreaterOrEqual(t, len(frames), 2)
	lastFrame := frames[len(frames)-1]
	require.Equal(t, lrov1.OperationState_OPERATION_STATE_SUCCEEDED, lastFrame.GetState())
	require.Equal(t, int32(100), lastFrame.GetProgressPercent())
}

func TestLROInMemoryFallbackWithoutRedis(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	db := openSQLiteWithOperationMixin(t)

	// queue == nil exercises the pure local unit-test in-memory Pub/Sub fallback.
	mgr, err := lro.NewManager(db, nil, lro.WithDialect(dialect.SQLite))
	require.NoError(t, err)
	handler := mgr.NewHandler(lro.PatternGlobal)

	op, err := lro.Start(ctx, mgr, lro.StartParams[backupPayload]{
		OperationID:    "op-local-1",
		Scope:          lro.GlobalScope,
		TaskType:       "local.job",
		Verb:           "test",
		TargetResource: "items/1",
		Payload:        backupPayload{Instance: "1"},
	})
	require.NoError(t, err)

	watchCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	stream := newTestWatchStream(watchCtx)

	watchDone := make(chan error, 1)
	go func() {
		watchDone <- handler.WatchOperation(&lrov1.WatchOperationRequest{Name: op.GetName()}, stream)
	}()

	<-stream.notify
	_, err = handler.CancelOperation(ctx, &lrov1.CancelOperationRequest{Name: op.GetName()})
	require.NoError(t, err)

	require.NoError(t, <-watchDone)
	frames := stream.Frames()
	require.Equal(t, lrov1.OperationState_OPERATION_STATE_CANCELLED, frames[len(frames)-1].GetState())
}

type kratosSSEWatchStream struct {
	khttp.ServerStream
}

func (s *kratosSSEWatchStream) Send(op *lrov1.Operation) error {
	return s.ServerStream.Send(op)
}

func TestLROWatchOperationHTTPSSEClientDisconnect(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	db := openSQLiteWithOperationMixin(t)
	mgr, err := lro.NewManager(db, nil, lro.WithDialect(dialect.SQLite))
	require.NoError(t, err)
	handler := mgr.NewHandler(lro.PatternGlobal)

	op, err := lro.Start(ctx, mgr, lro.StartParams[backupPayload]{
		OperationID:    "op-sse-disconnect",
		Scope:          lro.GlobalScope,
		TaskType:       "local.silent",
		Verb:           "watch",
		TargetResource: "items/silent",
		Payload:        backupPayload{Instance: "silent"},
	})
	require.NoError(t, err)

	watchExited := make(chan error, 1)
	hs, err := svrhttp.NewServer(
		svrhttp.WithConfig(&serverv1.Server_HTTP{
			Listen: &serverv1.Server_Listen{Addr: proto.String("127.0.0.1:0")},
		}),
		svrhttp.WithServices(func(s *khttp.Server) {
			s.Route("/").GET("/v1/operations/watch", func(kctx khttp.Context) error {
				stream := khttp.NewServerSentEventServerStream(kctx)
				khttp.SetOperation(kctx, "/plateau.lro.v1.OperationService/WatchOperation")
				h := kctx.Middleware(func(mctx context.Context, _ any) (any, error) {
					stream.SetContext(mctx)
					err := handler.WatchOperation(
						&lrov1.WatchOperationRequest{Name: op.GetName()},
						&kratosSSEWatchStream{ServerStream: stream},
					)
					watchExited <- err
					return nil, err
				})
				_, herr := h(kctx, nil)
				return stream.Close(herr)
			})
		}),
	)
	require.NoError(t, err)

	ep, err := hs.Endpoint()
	require.NoError(t, err)
	srvCtx, stopSrv := context.WithCancel(context.Background())
	go func() { _ = hs.Start(srvCtx) }()
	t.Cleanup(func() {
		stopSrv()
		_ = hs.Stop(context.Background())
	})

	reqCtx, cancelReq := context.WithCancel(ctx)
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, ep.String()+"/v1/operations/watch", nil)
	require.NoError(t, err)
	req.Header.Set("Accept", "text/event-stream")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)

	sc := bufio.NewScanner(resp.Body)
	gotInitial := false
	for sc.Scan() {
		if strings.Contains(sc.Text(), "op-sse-disconnect") {
			gotInitial = true
			break
		}
	}
	require.True(t, gotInitial)

	// Disconnect client while operation stays silent (never transitions or emits notifications).
	_ = resp.Body.Close()
	cancelReq()

	select {
	case watchErr := <-watchExited:
		require.NoError(t, watchErr)
	case <-time.After(2 * time.Second):
		t.Fatal("WatchOperation did not release subscription upon HTTP SSE client disconnect")
	}
}
