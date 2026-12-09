package asynq

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	infraasynq "github.com/HoronLee/plateau/infra/asynq"
	"github.com/go-kratos/kratos/v3/transport"
	"github.com/hibiken/asynq"
	goredis "github.com/redis/go-redis/v9"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

const tracerName = "plateau/transport/server/asynq"

var _ transport.Server = (*Server)(nil)

// Server runs an Asynq worker pool and optional declarative Cron scheduler as a
// Kratos transport.Server without taking ownership of the borrowed Redis client.
type Server struct {
	namespace string
	server    *asynq.Server
	scheduler *asynq.Scheduler
	handlers  map[string]func(context.Context, *asynq.Task) error
	log       *slog.Logger

	mu       sync.Mutex
	started  bool
	stopOnce sync.Once
	stopCh   chan struct{}
	doneCh   chan struct{}
}

// NewServer constructs a namespace-isolated Asynq transport.Server borrowing rdb.
func NewServer(rdb goredis.UniversalClient, namespace string, opts ...ServerOption) (*Server, error) {
	if rdb == nil {
		return nil, errors.New("asynq server: redis client must not be nil")
	}
	if err := infraasynq.ValidateNamespace(namespace); err != nil {
		return nil, err
	}

	o := serverOptions{
		concurrency:     max(runtime.NumCPU(), 1),
		shutdownTimeout: defaultShutdownTimeout,
	}
	for _, opt := range opts {
		opt(&o)
	}
	if len(o.errs) > 0 {
		return nil, errors.Join(o.errs...)
	}
	if o.concurrencySet && o.concurrency <= 0 {
		return nil, fmt.Errorf("asynq server: concurrency must be positive, got %d", o.concurrency)
	}
	if o.shutdownTimeout <= 0 {
		return nil, fmt.Errorf("asynq server: shutdown timeout must be positive, got %s", o.shutdownTimeout)
	}
	if len(o.handlers) == 0 && len(o.periodic) == 0 {
		return nil, errors.New("asynq server: at least one handler or periodic task must be registered")
	}

	handlers := make(map[string]func(context.Context, *asynq.Task) error, len(o.handlers))
	for _, reg := range o.handlers {
		if _, dup := handlers[reg.taskType]; dup {
			return nil, fmt.Errorf("asynq server: duplicate handler for taskType %q", reg.taskType)
		}
		handlers[reg.taskType] = reg.fn
	}

	queues, err := normalizeQueues(namespace, o.queues)
	if err != nil {
		return nil, err
	}

	log := o.logger
	if log == nil {
		log = slog.Default()
	}
	log = log.With("scope", "transport/server/asynq", "namespace", namespace)
	adapter := &slogLogger{log: log}

	cfg := asynq.Config{
		Concurrency:     o.concurrency,
		Queues:          queues,
		ShutdownTimeout: o.shutdownTimeout,
		Logger:          adapter,
	}
	for _, fn := range o.configFns {
		fn(&cfg)
	}
	if cfg.Concurrency <= 0 {
		return nil, fmt.Errorf("asynq server: concurrency must be positive, got %d", cfg.Concurrency)
	}
	if cfg.ShutdownTimeout <= 0 {
		return nil, fmt.Errorf("asynq server: shutdown timeout must be positive, got %s", cfg.ShutdownTimeout)
	}
	normalizedQueues, err := normalizeQueues(namespace, cfg.Queues)
	if err != nil {
		return nil, err
	}
	cfg.Queues = normalizedQueues

	baseIsFailure := cfg.IsFailure
	cfg.IsFailure = func(err error) bool {
		if infraasynq.IsSnooze(err) {
			return false
		}
		if baseIsFailure != nil {
			return baseIsFailure(err)
		}
		return err != nil
	}

	baseRetryDelay := cfg.RetryDelayFunc
	cfg.RetryDelayFunc = func(n int, err error, task *asynq.Task) time.Duration {
		if delay, ok := infraasynq.SnoozeDelay(err); ok {
			return delay
		}
		if baseRetryDelay != nil {
			return baseRetryDelay(n, err, task)
		}
		return asynq.DefaultRetryDelayFunc(n, err, task)
	}

	var scheduler *asynq.Scheduler
	if len(o.periodic) > 0 {
		scheduler = asynq.NewSchedulerFromRedisClient(rdb, &asynq.SchedulerOpts{
			Logger:   adapter,
			Location: time.UTC,
			PostEnqueueFunc: func(_ *asynq.TaskInfo, enqErr error) {
				if enqErr != nil && !errors.Is(enqErr, asynq.ErrDuplicateTask) {
					log.Error("asynq periodic task enqueue failed", "err", enqErr)
				}
			},
		})
		for _, reg := range o.periodic {
			task, taskOpts, buildErr := reg.build(namespace)
			if buildErr != nil {
				return nil, fmt.Errorf("asynq server: build periodic task %q: %w", reg.taskType, buildErr)
			}
			if _, regErr := scheduler.Register(reg.cronSpec, task, taskOpts...); regErr != nil {
				return nil, fmt.Errorf("asynq server: register periodic task %q (%s): %w", reg.taskType, reg.cronSpec, regErr)
			}
		}
	}

	var workerServer *asynq.Server
	if len(handlers) > 0 || cfg.GroupAggregator != nil {
		workerServer = asynq.NewServerFromRedisClient(rdb, cfg)
	}

	return &Server{
		namespace: namespace,
		server:    workerServer,
		scheduler: scheduler,
		handlers:  handlers,
		log:       log,
		stopCh:    make(chan struct{}),
		doneCh:    make(chan struct{}),
	}, nil
}

// Start launches the Asynq worker pool and optional periodic scheduler, blocking
// until Stop is called or ctx is canceled.
func (s *Server) Start(ctx context.Context) error {
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return errors.New("asynq server: already started")
	}
	s.started = true
	s.mu.Unlock()

	if s.server != nil {
		if err := s.server.Start(asynq.HandlerFunc(s.processTask)); err != nil {
			close(s.doneCh)
			return fmt.Errorf("asynq server: start worker: %w", err)
		}
	}
	if s.scheduler != nil {
		if err := s.scheduler.Start(); err != nil {
			if s.server != nil {
				s.server.Shutdown()
			}
			close(s.doneCh)
			return fmt.Errorf("asynq server: start scheduler: %w", err)
		}
	}

	s.log.InfoContext(ctx, "asynq server started", "handlers", len(s.handlers), "scheduler_enabled", s.scheduler != nil)

	select {
	case <-s.stopCh:
	case <-ctx.Done():
		s.shutdownComponents()
	}
	return nil
}

// Stop halts periodic scheduling and gracefully drains in-flight worker tasks.
func (s *Server) Stop(ctx context.Context) error {
	s.mu.Lock()
	started := s.started
	s.mu.Unlock()

	if !started {
		return nil
	}

	go s.shutdownComponents()

	select {
	case <-s.doneCh:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Server) shutdownComponents() {
	s.stopOnce.Do(func() {
		close(s.stopCh)
		if s.scheduler != nil {
			s.scheduler.Shutdown()
		}
		if s.server != nil {
			s.server.Shutdown()
		}
		close(s.doneCh)
	})
}

func (s *Server) processTask(ctx context.Context, task *asynq.Task) (retErr error) {
	taskType := task.Type()
	taskID, _ := asynq.GetTaskID(ctx)
	queueName, _ := asynq.GetQueueName(ctx)
	retried, _ := asynq.GetRetryCount(ctx)

	handler, ok := s.handlers[taskType]
	if !ok {
		err := fmt.Errorf("%w: %q", asynq.ErrHandlerNotFound, taskType)
		s.log.ErrorContext(ctx, "asynq handler not found",
			"task_type", taskType,
			"task_id", taskID,
			"queue", queueName,
		)
		return s.finalizeError(ctx, task, retried, err)
	}

	ctx, span := otel.Tracer(tracerName).Start(ctx, "asynq.process/"+taskType,
		trace.WithSpanKind(trace.SpanKindConsumer),
		trace.WithAttributes(
			attribute.String("messaging.system", "asynq"),
			attribute.String("messaging.destination.name", queueName),
			attribute.String("messaging.message.id", taskID),
			attribute.String("asynq.task.type", taskType),
			attribute.Int("asynq.task.retried", retried),
		),
	)
	defer span.End()

	start := time.Now()
	defer func() {
		if r := recover(); r != nil {
			stack := debug.Stack()
			panicErr := fmt.Errorf("asynq handler panic: %v", r)
			span.RecordError(panicErr)
			span.SetStatus(codes.Error, panicErr.Error())
			s.log.ErrorContext(ctx, "asynq task panicked",
				"task_type", taskType,
				"task_id", taskID,
				"queue", queueName,
				"retried", retried,
				"panic", r,
				"stack", string(stack),
			)
			retErr = s.finalizeError(ctx, task, retried, panicErr)
		}
	}()

	err := handler(ctx, task)
	if err == nil {
		span.SetStatus(codes.Ok, "")
		s.log.DebugContext(ctx, "asynq task completed",
			"task_type", taskType,
			"task_id", taskID,
			"queue", queueName,
			"elapsed", time.Since(start),
		)
		return nil
	}

	if delay, snoozed := infraasynq.SnoozeDelay(err); snoozed {
		span.SetAttributes(attribute.String("asynq.snooze.delay", delay.String()))
		s.log.DebugContext(ctx, "asynq task snoozed",
			"task_type", taskType,
			"task_id", taskID,
			"queue", queueName,
			"delay", delay,
		)
		return err
	}

	if errors.Is(err, asynq.RevokeTask) {
		return err
	}

	span.RecordError(err)
	span.SetStatus(codes.Error, err.Error())
	s.log.ErrorContext(ctx, "asynq task failed",
		"task_type", taskType,
		"task_id", taskID,
		"queue", queueName,
		"retried", retried,
		"elapsed", time.Since(start),
		"err", err,
	)
	return s.finalizeError(ctx, task, retried, err)
}

func (s *Server) finalizeError(ctx context.Context, task *asynq.Task, retried int, err error) error {
	if infraasynq.IsTerminal(err) || errors.Is(err, asynq.RevokeTask) {
		return err
	}
	if effectiveMax, ok := infraasynq.EffectiveMaxRetry(ctx, task); ok && retried >= effectiveMax {
		return infraasynq.Terminal(err)
	}
	return err
}

func normalizeQueues(namespace string, queues map[string]int) (map[string]int, error) {
	if len(queues) == 0 {
		defaultQueue, err := infraasynq.FormatQueueName(namespace, infraasynq.DefaultQueue)
		if err != nil {
			return nil, err
		}
		return map[string]int{defaultQueue: 1}, nil
	}
	prefix := namespace + ":"
	out := make(map[string]int, len(queues))
	for q, weight := range queues {
		if weight <= 0 {
			return nil, fmt.Errorf("asynq server: queue %q weight must be positive, got %d", q, weight)
		}
		logical, _ := strings.CutPrefix(q, prefix)
		formatted, err := infraasynq.FormatQueueName(namespace, logical)
		if err != nil {
			return nil, err
		}
		out[formatted] += weight
	}
	return out, nil
}

type slogLogger struct {
	log *slog.Logger
}

func (l *slogLogger) Debug(args ...any) { l.log.Debug(fmt.Sprint(args...)) }
func (l *slogLogger) Info(args ...any)  { l.log.Info(fmt.Sprint(args...)) }
func (l *slogLogger) Warn(args ...any)  { l.log.Warn(fmt.Sprint(args...)) }
func (l *slogLogger) Error(args ...any) { l.log.Error(fmt.Sprint(args...)) }
func (l *slogLogger) Fatal(args ...any) { l.log.Error(fmt.Sprint(args...)) }
