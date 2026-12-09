package lro

import (
	"context"
	stdsql "database/sql"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"strings"
	"sync"
	"time"

	"entgo.io/ent/dialect"
	lrov1 "github.com/HoronLee/plateau/api/gen/go/plateau/lro/v1"
	infraasynq "github.com/HoronLee/plateau/infra/asynq"
	asynqserver "github.com/HoronLee/plateau/transport/server/asynq"
	kerrors "github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	goredis "github.com/redis/go-redis/v9"
)

const (
	// DefaultSweepInterval is the periodic interval for re-enqueueing stale PENDING operations.
	DefaultSweepInterval = 15 * time.Second
	// DefaultWorkerMaxRetry is the default failure retry count for LRO workers.
	DefaultWorkerMaxRetry = 3

	sweepBatchLimit         = 100
	dispatchEnqueueTimeout  = 5 * time.Second
	internalSweepTaskType   = "plateau.lro.internal.sweep_pending"
	internalCleanupTaskType = "plateau.lro.internal.cleanup_expired"
)

type workerMeta struct {
	logicalQueue string
	maxRetry     int
}

type managerOptions struct {
	retention     time.Duration
	dialect       string
	sweepInterval time.Duration
}

// ManagerOption configures an LRO Manager.
type ManagerOption func(*managerOptions)

// WithRetention configures optional periodic physical cleanup of terminal operations
// older than d. The default value 0 retains terminal operation history indefinitely
// (while still clearing the binary payload column upon completion).
func WithRetention(d time.Duration) ManagerOption {
	return func(o *managerOptions) {
		o.retention = d
	}
}

// WithDialect selects the SQL dialect used to render queries (dialect.Postgres by default,
// or dialect.SQLite for tests).
func WithDialect(d string) ManagerOption {
	return func(o *managerOptions) {
		o.dialect = d
	}
}

// WithSweepInterval overrides the stale-PENDING self-healing sweep interval (defaults to 15s).
func WithSweepInterval(d time.Duration) ManagerOption {
	return func(o *managerOptions) {
		o.sweepInterval = d
	}
}

// Manager coordinates LRO persistence, Asynq dispatch, cooperative cancellation,
// self-healing background sweeps, and Pub/Sub progress notifications.
type Manager struct {
	db            *stdsql.DB
	queue         *infraasynq.Client
	dialect       string
	retention     time.Duration
	sweepInterval time.Duration
	notifier      *notifier
	log           *slog.Logger

	mu      sync.RWMutex
	workers map[string]workerMeta

	opLocksMu sync.Mutex
	opLocks   map[string]*opLockEntry
}

type opLockEntry struct {
	mu   sync.Mutex
	refs int
}

// NewManager constructs an LRO Manager over db and an optional Layer-1 Asynq client.
// When queue is nil (pure local unit tests without Redis), progress notifications
// automatically fall back to in-memory broadcasting.
func NewManager(db *stdsql.DB, queue *infraasynq.Client, opts ...ManagerOption) (*Manager, error) {
	if db == nil {
		return nil, errors.New("lro: sql db must not be nil")
	}
	cfg := managerOptions{
		retention:     0,
		dialect:       dialect.Postgres,
		sweepInterval: DefaultSweepInterval,
	}
	for _, opt := range opts {
		opt(&cfg)
	}
	if cfg.retention < 0 {
		return nil, fmt.Errorf("lro: retention must not be negative, got %s", cfg.retention)
	}
	if cfg.sweepInterval <= 0 {
		return nil, fmt.Errorf("lro: sweep interval must be positive, got %s", cfg.sweepInterval)
	}
	if cfg.dialect != dialect.Postgres && cfg.dialect != dialect.SQLite {
		return nil, fmt.Errorf("lro: unsupported sql dialect %q", cfg.dialect)
	}

	var (
		rdb       goredis.UniversalClient
		namespace = "local"
	)
	if queue != nil {
		rdb = queue.Redis()
		namespace = queue.Namespace()
	}
	log := slog.Default().With("scope", "infra/lro", "namespace", namespace)

	return &Manager{
		db:            db,
		queue:         queue,
		dialect:       cfg.dialect,
		retention:     cfg.retention,
		sweepInterval: cfg.sweepInterval,
		notifier:      newNotifier(rdb, namespace),
		log:           log,
		workers:       make(map[string]workerMeta),
		opLocks:       make(map[string]*opLockEntry),
	}, nil
}

// ServerOptions returns the transport/server/asynq ServerOptions that host the
// 15s stale-PENDING self-healing sweep and (when retention > 0) periodic terminal
// operation cleanup without spawning standalone background goroutines.
func (m *Manager) ServerOptions() []asynqserver.ServerOption {
	sweepSpec := fmt.Sprintf("@every %s", m.sweepInterval)
	opts := []asynqserver.ServerOption{
		asynqserver.WithHandler(internalSweepTaskType, func(ctx context.Context, _ struct{}) error {
			return m.sweepStalePending(ctx)
		}),
		asynqserver.WithPeriodicTask(sweepSpec, internalSweepTaskType, struct{}{}, asynq.MaxRetry(1)),
	}
	if m.retention > 0 {
		cleanupInterval := min(max(m.sweepInterval, m.retention/2), time.Hour)
		cleanupSpec := fmt.Sprintf("@every %s", cleanupInterval)
		opts = append(opts,
			asynqserver.WithHandler(internalCleanupTaskType, func(ctx context.Context, _ struct{}) error {
				return m.cleanupExpired(ctx)
			}),
			asynqserver.WithPeriodicTask(cleanupSpec, internalCleanupTaskType, struct{}{}, asynq.MaxRetry(1)),
		)
	}
	return opts
}

// StartParams describes a new Long-Running Operation to persist and enqueue.
type StartParams[P any] struct {
	// OperationID optionally specifies a deterministic operation ID; when empty, a UUID is generated.
	OperationID string
	// Scope is the mandatory isolation key: "projects/{p}/locations/{l}", "projects/{p}", or "global".
	Scope string
	// TaskType identifies the worker registered via WithWorker.
	TaskType string
	// Verb describes the business action (for example "create", "backup", "restore", "delete").
	Verb string
	// TargetResource is the canonical resource name operated on (also checked on RequestID replay).
	TargetResource string
	// Payload is the strongly typed worker input.
	Payload P
	// RequestID is the optional client idempotency key (AIP-155) scoped to (Scope, Verb).
	RequestID string
	// Stage is the optional initial stage label.
	Stage string
	// Attributes holds optional initial key-value metadata.
	Attributes map[string]string
}

// Start persists a PENDING operation outside an external transaction and dispatches
// it to Asynq immediately.
func Start[P any](ctx context.Context, m *Manager, params StartParams[P]) (*lrov1.Operation, error) {
	op, dispatch, err := CreateTx(ctx, m, m.db, params)
	if err != nil {
		return nil, err
	}
	dispatch()
	return op, nil
}

// CreateTx persists a PENDING operation inside caller-managed SQL transaction tx
// (compatible with *sql.Tx and Ent *ent.Tx with sql/execquery) and returns an
// idempotent post-commit dispatch closure. If the process crashes before dispatch
// runs, the 15s periodic sweep automatically heals the operation using TaskID(opID).
func CreateTx[P any](ctx context.Context, m *Manager, tx SQLExecutor, params StartParams[P]) (*lrov1.Operation, func(), error) {
	if err := ValidateScope(params.Scope); err != nil {
		return nil, nil, err
	}
	taskType := strings.TrimSpace(params.TaskType)
	if taskType == "" || taskType != params.TaskType {
		return nil, nil, fmt.Errorf("lro: invalid taskType %q", params.TaskType)
	}
	verb := strings.TrimSpace(params.Verb)
	if verb == "" {
		return nil, nil, errors.New("lro: verb must not be empty")
	}
	target := strings.TrimSpace(params.TargetResource)
	if target == "" {
		return nil, nil, errors.New("lro: targetResource must not be empty")
	}

	opID := strings.TrimSpace(params.OperationID)
	if opID == "" {
		opID = "op-" + uuid.NewString()
	}
	if _, err := FormatOperationName(params.Scope, opID); err != nil {
		return nil, nil, err
	}

	rawPayload, err := infraasynq.MarshalPayload(params.Payload)
	if err != nil {
		return nil, nil, err
	}

	var reqIDPtr *string
	if reqID := strings.TrimSpace(params.RequestID); reqID != "" {
		reqIDPtr = &reqID
	}

	now := time.Now().UTC()
	candidate := &operationRow{
		ID:             opID,
		Scope:          params.Scope,
		TaskType:       taskType,
		Payload:        rawPayload,
		RequestID:      reqIDPtr,
		State:          statePending,
		Verb:           verb,
		TargetResource: target,
		Stage:          params.Stage,
		Attributes:     maps.Clone(params.Attributes),
		CreateTime:     now,
		UpdateTime:     now,
	}

	persisted, replayed, err := m.insertOrReplay(ctx, tx, candidate)
	if err != nil {
		return nil, nil, err
	}
	dto, err := m.rowToDTO(persisted)
	if err != nil {
		return nil, nil, err
	}

	if replayed && persisted.State != statePending {
		return dto, func() {}, nil
	}

	dispatch := sync.OnceFunc(func() {
		enqCtx, cancel := context.WithTimeout(context.Background(), dispatchEnqueueTimeout)
		defer cancel()
		if err := m.enqueueRow(enqCtx, persisted.ID, persisted.TaskType, persisted.Payload); err != nil {
			m.log.WarnContext(enqCtx, "lro post-commit enqueue failed; sweep will self-heal",
				"operation_id", persisted.ID,
				"task_type", persisted.TaskType,
				"err", err,
			)
		}
		m.notifier.Publish(enqCtx, persisted.ID)
	})
	return dto, dispatch, nil
}

type workerConfig struct {
	logicalQueue string
	maxRetry     int
}

// WorkerOption configures an LRO worker registration.
type WorkerOption func(*workerConfig)

// WithWorkerQueue binds the LRO worker and its enqueued operations to a logical queue.
func WithWorkerQueue(queue string) WorkerOption {
	return func(c *workerConfig) {
		c.logicalQueue = queue
	}
}

// WithWorkerMaxRetry overrides the failure retry limit for the LRO worker (defaults to 3).
func WithWorkerMaxRetry(n int) WorkerOption {
	return func(c *workerConfig) {
		c.maxRetry = max(n, 0)
	}
}

// WorkContext provides progress reporting for an active LRO worker invocation.
type WorkContext struct {
	mgr  *Manager
	opID string
}

// OperationID returns the unique operation ID (matching Asynq TaskID).
func (w *WorkContext) OperationID() string { return w.opID }

// ReportProgress persists updated stage, progress percentage (0..100), and merged
// attributes for an active RUNNING operation, broadcasting a Pub/Sub update to SSE watchers.
func (w *WorkContext) ReportProgress(ctx context.Context, stage string, percent int32, attrs map[string]string) error {
	if percent < 0 || percent > 100 {
		return fmt.Errorf("lro: progress percent must be in 0..100, got %d", percent)
	}
	dbCtx := context.WithoutCancel(ctx)
	if err := w.mgr.updateProgressRow(dbCtx, w.opID, stage, percent, attrs, time.Now().UTC()); err != nil {
		return err
	}
	w.mgr.notifier.Publish(dbCtx, w.opID)
	return nil
}

// WithWorker registers a strongly typed Layer-2 LRO worker onto transport/server/asynq.
// Workers may return infra/asynq.Snooze(delay) for retry-free polling/yield and
// infra/asynq.Terminal(err) to fail immediately with structured Kratos OperationError details.
func WithWorker[P any](
	m *Manager,
	taskType string,
	fn func(context.Context, *WorkContext, P) error,
	opts ...WorkerOption,
) asynqserver.ServerOption {
	cfg := workerConfig{
		logicalQueue: infraasynq.DefaultQueue,
		maxRetry:     DefaultWorkerMaxRetry,
	}
	for _, opt := range opts {
		opt(&cfg)
	}
	m.registerWorkerMeta(taskType, workerMeta(cfg))

	return asynqserver.WithHandler(taskType, func(ctx context.Context, payload P) error {
		opID, ok := asynq.GetTaskID(ctx)
		if !ok || opID == "" {
			return infraasynq.Terminal(errors.New("lro: missing asynq task ID"))
		}
		return m.executeWorker(ctx, opID, taskType, cfg.maxRetry, func(wCtx context.Context, wc *WorkContext) error {
			return fn(wCtx, wc, payload)
		})
	})
}

func (m *Manager) executeWorker(
	ctx context.Context,
	opID string,
	taskType string,
	maxRetry int,
	invoke func(context.Context, *WorkContext) error,
) error {
	unlock := m.lockOperation(opID)
	defer unlock()

	dbCtx := context.WithoutCancel(ctx)
	row, err := m.selectByID(dbCtx, m.db, opID)
	if err != nil {
		if errors.Is(err, stdsql.ErrNoRows) {
			return asynq.RevokeTask
		}
		return err
	}
	if isTerminalStorageState(row.State) {
		return asynq.RevokeTask
	}

	if row.State == statePending {
		claimed, claimErr := m.claimPendingToRunning(dbCtx, opID, time.Now().UTC())
		if claimErr != nil {
			return claimErr
		}
		row, err = m.selectByID(dbCtx, m.db, opID)
		if err != nil {
			return err
		}
		if isTerminalStorageState(row.State) {
			return asynq.RevokeTask
		}
		if claimed {
			m.notifier.Publish(dbCtx, opID)
		}
	}

	workerCtx := ctx
	if row.CancelRequested {
		var cancel context.CancelFunc
		workerCtx, cancel = context.WithCancel(ctx)
		cancel()
	}

	wc := &WorkContext{mgr: m, opID: opID}
	runErr := func() (err error) {
		defer func() {
			if r := recover(); r != nil {
				err = fmt.Errorf("lro worker panic: %v", r)
			}
		}()
		return invoke(workerCtx, wc)
	}()

	now := time.Now().UTC()
	cancelRequested := row.CancelRequested
	if !cancelRequested {
		if latest, selErr := m.selectByID(dbCtx, m.db, opID); selErr == nil {
			if isTerminalStorageState(latest.State) {
				return asynq.RevokeTask
			}
			cancelRequested = latest.CancelRequested
		}
	}

	if cancelRequested {
		if err := m.markCancelledFromWorker(dbCtx, opID, now); err != nil {
			return err
		}
		m.deleteQueuedTask(opID, taskType)
		m.notifier.Publish(dbCtx, opID)
		return asynq.RevokeTask
	}

	if runErr == nil {
		if err := m.markSucceeded(dbCtx, opID, now); err != nil {
			return err
		}
		m.notifier.Publish(dbCtx, opID)
		return nil
	}

	if infraasynq.IsSnooze(runErr) {
		_ = m.touchRunning(dbCtx, opID, now)
		return runErr
	}

	retried, _ := asynq.GetRetryCount(ctx)
	if infraasynq.IsTerminal(runErr) || retried >= maxRetry {
		opErr := errorToOperationError(runErr)
		if err := m.markFailed(dbCtx, opID, opErr, now); err != nil {
			return err
		}
		m.notifier.Publish(dbCtx, opID)
		return asynq.RevokeTask
	}

	_ = m.touchRunning(dbCtx, opID, now)
	return runErr
}

func (m *Manager) getScopedOperation(ctx context.Context, scope, opID, rawName string) (*lrov1.Operation, error) {
	row, err := m.selectByScopedID(ctx, m.db, scope, opID)
	if err != nil {
		if errors.Is(err, stdsql.ErrNoRows) {
			return nil, lrov1.ErrorLroErrorReasonOperationNotFound("operation %q not found", rawName)
		}
		return nil, err
	}
	return m.rowToDTO(row)
}

func (m *Manager) cancelScopedOperation(ctx context.Context, scope, opID, rawName string) (*lrov1.Operation, error) {
	row, err := m.selectByScopedID(ctx, m.db, scope, opID)
	if err != nil {
		if errors.Is(err, stdsql.ErrNoRows) {
			return nil, lrov1.ErrorLroErrorReasonOperationNotFound("operation %q not found", rawName)
		}
		return nil, err
	}
	if isTerminalStorageState(row.State) {
		return m.rowToDTO(row)
	}

	now := time.Now().UTC()
	if row.State == statePending {
		m.deleteQueuedTask(opID, row.TaskType)
		cancelled, updErr := m.markCancelledFromPending(ctx, scope, opID, now)
		if updErr != nil {
			return nil, updErr
		}
		if cancelled {
			m.notifier.Publish(ctx, opID)
			return m.getScopedOperation(ctx, scope, opID, rawName)
		}
		// A worker concurrently transitioned the operation out of PENDING.
		row, err = m.selectByScopedID(ctx, m.db, scope, opID)
		if err != nil {
			return nil, err
		}
		if isTerminalStorageState(row.State) {
			return m.rowToDTO(row)
		}
	}

	updated, err := m.markCancelRequested(ctx, scope, opID, now)
	if err != nil {
		return nil, err
	}
	if updated {
		m.notifier.Publish(ctx, opID)
		m.interruptOrWakeRunningTask(opID, row.TaskType)
	}
	return m.getScopedOperation(ctx, scope, opID, rawName)
}

func (m *Manager) sweepStalePending(ctx context.Context) error {
	if m.queue == nil {
		return nil
	}
	cutoff := time.Now().UTC().Add(-m.sweepInterval)
	rows, err := m.listStalePendingRows(ctx, cutoff, sweepBatchLimit)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	for _, row := range rows {
		if err := m.enqueueRow(ctx, row.ID, row.TaskType, row.Payload); err != nil {
			m.log.WarnContext(ctx, "lro stale pending re-enqueue failed",
				"operation_id", row.ID,
				"task_type", row.TaskType,
				"err", err,
			)
			continue
		}
		_ = m.touchPending(ctx, row.ID, now)
	}
	return nil
}

func (m *Manager) cleanupExpired(ctx context.Context) error {
	if m.retention <= 0 {
		return nil
	}
	cutoff := time.Now().UTC().Add(-m.retention)
	return m.deleteExpiredTerminalRows(ctx, cutoff)
}

func (m *Manager) enqueueRow(ctx context.Context, opID, taskType string, rawPayload []byte) error {
	if m.queue == nil {
		return nil
	}
	meta := m.lookupWorkerMeta(taskType)
	_, err := infraasynq.EnqueueRaw(
		ctx,
		m.queue,
		taskType,
		rawPayload,
		asynq.TaskID(opID),
		asynq.Queue(meta.logicalQueue),
		asynq.MaxRetry(meta.maxRetry),
	)
	if errors.Is(err, asynq.ErrTaskIDConflict) || errors.Is(err, asynq.ErrDuplicateTask) {
		return nil
	}
	return err
}

func (m *Manager) deleteQueuedTask(opID, taskType string) {
	if m.queue == nil {
		return
	}
	for _, q := range m.candidatePhysicalQueues(taskType) {
		if m.queue.Inspector().DeleteTask(q, opID) == nil {
			return
		}
	}
}

func (m *Manager) interruptOrWakeRunningTask(opID, taskType string) {
	if m.queue == nil {
		return
	}
	inspector := m.queue.Inspector()
	for _, q := range m.candidatePhysicalQueues(taskType) {
		info, err := inspector.GetTaskInfo(q, opID)
		if err != nil {
			continue
		}
		if info.State == asynq.TaskStateScheduled || info.State == asynq.TaskStateRetry {
			_ = inspector.RunTask(q, opID)
			return
		}
		if info.State == asynq.TaskStateActive {
			_ = inspector.CancelProcessing(opID)
			return
		}
	}
	// Fallback when state transitioned concurrently between checks.
	_ = inspector.CancelProcessing(opID)
	for _, q := range m.candidatePhysicalQueues(taskType) {
		_ = inspector.RunTask(q, opID)
	}
}

func (m *Manager) candidatePhysicalQueues(taskType string) []string {
	meta := m.lookupWorkerMeta(taskType)
	primary, err := m.queue.QueueName(meta.logicalQueue)
	var out []string
	if err == nil {
		out = append(out, primary)
	}
	prefix := m.queue.Namespace() + ":"
	if all, qErr := m.queue.Inspector().Queues(); qErr == nil {
		for _, q := range all {
			if strings.HasPrefix(q, prefix) && q != primary {
				out = append(out, q)
			}
		}
	}
	return out
}

func (m *Manager) registerWorkerMeta(taskType string, meta workerMeta) {
	if meta.logicalQueue == "" {
		meta.logicalQueue = infraasynq.DefaultQueue
	}
	m.mu.Lock()
	m.workers[taskType] = meta
	m.mu.Unlock()
}

func (m *Manager) lookupWorkerMeta(taskType string) workerMeta {
	m.mu.RLock()
	meta, ok := m.workers[taskType]
	m.mu.RUnlock()
	if !ok {
		return workerMeta{
			logicalQueue: infraasynq.DefaultQueue,
			maxRetry:     DefaultWorkerMaxRetry,
		}
	}
	return meta
}

func (m *Manager) lockOperation(opID string) func() {
	m.opLocksMu.Lock()
	entry := m.opLocks[opID]
	if entry == nil {
		entry = &opLockEntry{}
		m.opLocks[opID] = entry
	}
	entry.refs++
	m.opLocksMu.Unlock()

	entry.mu.Lock()
	return func() {
		entry.mu.Unlock()
		m.opLocksMu.Lock()
		entry.refs--
		if entry.refs == 0 {
			delete(m.opLocks, opID)
		}
		m.opLocksMu.Unlock()
	}
}

func errorToOperationError(err error) *lrov1.OperationError {
	se := kerrors.FromError(err)
	return &lrov1.OperationError{
		Code:     se.Code,
		Reason:   se.Reason,
		Message:  se.Message,
		Metadata: maps.Clone(se.Metadata),
	}
}
