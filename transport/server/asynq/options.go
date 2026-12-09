// Package asynq provides a Kratos transport.Server implementation backed by
// hibiken/asynq Server and Scheduler over a borrowed infra/redis client.
package asynq

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"time"

	infraasynq "github.com/HoronLee/plateau/infra/asynq"
	"github.com/hibiken/asynq"
	"github.com/robfig/cron/v3"
)

const (
	defaultShutdownTimeout = 15 * time.Second
	minUniqueTTL           = time.Second
	maxUniqueTTL           = 24 * time.Hour
)

type handlerRegistration struct {
	taskType string
	fn       func(ctx context.Context, task *asynq.Task) error
}

type periodicRegistration struct {
	cronSpec string
	taskType string
	build    func(namespace string) (*asynq.Task, []asynq.Option, error)
}

type serverOptions struct {
	concurrency     int
	concurrencySet  bool
	queues          map[string]int
	shutdownTimeout time.Duration
	logger          *slog.Logger
	configFns       []func(*asynq.Config)
	handlers        []handlerRegistration
	periodic        []periodicRegistration
	errs            []error
}

// ServerOption configures an Asynq Kratos transport.Server.
type ServerOption func(*serverOptions)

// WithHandler registers a strongly typed handler for taskType.
// Payloads implementing proto.Message are decoded as binary Protobuf; other Go
// types are decoded from JSON.
func WithHandler[P any](taskType string, fn func(context.Context, P) error) ServerOption {
	return func(o *serverOptions) {
		trimmed := strings.TrimSpace(taskType)
		if trimmed == "" || trimmed != taskType {
			o.errs = append(o.errs, fmt.Errorf("asynq server: invalid taskType %q", taskType))
			return
		}
		if fn == nil {
			o.errs = append(o.errs, fmt.Errorf("asynq server: handler for %q must not be nil", taskType))
			return
		}
		o.handlers = append(o.handlers, handlerRegistration{
			taskType: taskType,
			fn: func(ctx context.Context, task *asynq.Task) error {
				payload, err := infraasynq.UnmarshalPayload[P](task.Payload())
				if err != nil {
					return infraasynq.Terminal(err)
				}
				return fn(ctx, payload)
			},
		})
	}
}

// WithPeriodicTask declaratively registers a periodic Cron task delegated to
// asynq.Scheduler.Register. Multiple entries may share the same taskType with
// distinct payloads or schedules. When asynq.Unique is not explicitly supplied
// in opts, a deduplication window of clamp(interval/2, 1s, 24h) is derived from
// cronSpec to prevent duplicate enqueues across replicas.
func WithPeriodicTask[P any](cronSpec, taskType string, payload P, opts ...asynq.Option) ServerOption {
	clonedOpts := slices.Clone(opts)

	return func(o *serverOptions) {
		trimmedSpec := strings.TrimSpace(cronSpec)
		if trimmedSpec == "" {
			o.errs = append(o.errs, errors.New("asynq server: periodic task cronSpec must not be empty"))
			return
		}
		trimmedType := strings.TrimSpace(taskType)
		if trimmedType == "" || trimmedType != taskType {
			o.errs = append(o.errs, fmt.Errorf("asynq server: invalid periodic taskType %q", taskType))
			return
		}
		uniqueTTL, err := deriveUniqueTTL(trimmedSpec)
		if err != nil {
			o.errs = append(o.errs, fmt.Errorf("asynq server: invalid cronSpec %q for %q: %w", cronSpec, taskType, err))
			return
		}

		hasUnique := false
		for _, opt := range clonedOpts {
			if opt.Type() == asynq.UniqueOpt {
				hasUnique = true
				break
			}
		}
		finalOpts := clonedOpts
		if !hasUnique {
			finalOpts = append(slices.Clone(clonedOpts), asynq.Unique(uniqueTTL))
		}

		o.periodic = append(o.periodic, periodicRegistration{
			cronSpec: trimmedSpec,
			taskType: taskType,
			build: func(namespace string) (*asynq.Task, []asynq.Option, error) {
				return infraasynq.BuildTask(namespace, infraasynq.DefaultCompletedRetention, taskType, payload, finalOpts...)
			},
		})
	}
}

// WithConcurrency overrides the worker concurrency (defaults to runtime.NumCPU()).
func WithConcurrency(n int) ServerOption {
	return func(o *serverOptions) {
		o.concurrency = n
		o.concurrencySet = true
	}
}

// WithQueues configures logical queue priority weights; each logical queue name
// is automatically prefixed with "<namespace>:".
func WithQueues(weights map[string]int) ServerOption {
	cloned := maps.Clone(weights)
	return func(o *serverOptions) {
		if len(cloned) == 0 {
			o.errs = append(o.errs, errors.New("asynq server: WithQueues weights must not be empty"))
			return
		}
		o.queues = cloned
	}
}

// WithShutdownTimeout overrides the worker graceful drain timeout (defaults to 15s).
func WithShutdownTimeout(d time.Duration) ServerOption {
	return func(o *serverOptions) {
		o.shutdownTimeout = d
	}
}

// WithLogger binds a structured slog.Logger to the server, scheduler, and task handlers.
func WithLogger(l *slog.Logger) ServerOption {
	return func(o *serverOptions) {
		o.logger = l
	}
}

// WithConfig applies a native *asynq.Config customization hook (for example
// GroupAggregator, StrictPriority, or custom check intervals) while preserving
// mandatory namespace queue prefixing and Snooze retry exemption.
func WithConfig(fn func(*asynq.Config)) ServerOption {
	return func(o *serverOptions) {
		o.configFns = append(o.configFns, fn)
	}
}

func deriveUniqueTTL(cronSpec string) (time.Duration, error) {
	sched, err := cron.ParseStandard(cronSpec)
	if err != nil {
		return 0, err
	}
	ref := time.Now().UTC()
	t1 := sched.Next(ref)
	if t1.IsZero() {
		return 0, errors.New("cron schedule never triggers")
	}
	t2 := sched.Next(t1)
	if t2.IsZero() || !t2.After(t1) {
		return minUniqueTTL, nil
	}
	half := t2.Sub(t1) / 2
	if half < minUniqueTTL {
		return minUniqueTTL, nil
	}
	if half > maxUniqueTTL {
		return maxUniqueTTL, nil
	}
	return half, nil
}
