package asynq_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	lrov1 "github.com/HoronLee/plateau/api/gen/go/plateau/lro/v1"
	infraasynq "github.com/HoronLee/plateau/infra/asynq"
	asynqserver "github.com/HoronLee/plateau/transport/server/asynq"
	"github.com/alicebob/miniredis/v2"
	"github.com/hibiken/asynq"
	goredis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

type jobPayload struct {
	Key   string `json:"key"`
	Value int    `json:"value"`
}

func fastCheckConfig(cfg *asynq.Config) {
	cfg.TaskCheckInterval = 20 * time.Millisecond
	cfg.DelayedTaskCheckInterval = 20 * time.Millisecond
	cfg.RetryDelayFunc = func(int, error, *asynq.Task) time.Duration {
		return 25 * time.Millisecond
	}
}

func newServerRedis(t *testing.T) (*miniredis.Miniredis, *goredis.Client) {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	return mr, rdb
}

func startTestServer(t *testing.T, rdb *goredis.Client, namespace string, opts ...asynqserver.ServerOption) *asynqserver.Server {
	t.Helper()
	srv, err := asynqserver.NewServer(rdb, namespace, opts...)
	require.NoError(t, err)

	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.Start(context.Background())
	}()

	t.Cleanup(func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		require.NoError(t, srv.Stop(stopCtx))
		select {
		case err := <-errCh:
			require.NoError(t, err)
		case <-time.After(5 * time.Second):
			t.Fatal("server Start did not exit after Stop")
		}
	})
	return srv
}

func TestServerDualCodecNamespaceIsolationAndTracing(t *testing.T) {
	_, rdb := newServerRedis(t)

	exporter := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	prevTP := otel.GetTracerProvider()
	otel.SetTracerProvider(tp)
	t.Cleanup(func() {
		otel.SetTracerProvider(prevTP)
		_ = tp.Shutdown(context.Background())
	})

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	gotJSON := make(chan jobPayload, 1)
	gotProto := make(chan *lrov1.GetOperationRequest, 1)
	var otherCount atomic.Int32

	startTestServer(t, rdb, "alpha",
		asynqserver.WithConcurrency(2),
		asynqserver.WithQueues(map[string]int{"default": 1, "critical": 3}),
		asynqserver.WithShutdownTimeout(3*time.Second),
		asynqserver.WithLogger(logger),
		asynqserver.WithConfig(fastCheckConfig),
		asynqserver.WithHandler("json.task", func(_ context.Context, p jobPayload) error {
			gotJSON <- p
			return nil
		}),
		asynqserver.WithHandler("proto.task", func(_ context.Context, p *lrov1.GetOperationRequest) error {
			gotProto <- p
			return nil
		}),
	)

	startTestServer(t, rdb, "beta",
		asynqserver.WithConfig(fastCheckConfig),
		asynqserver.WithHandler("json.task", func(_ context.Context, _ jobPayload) error {
			otherCount.Add(1)
			return nil
		}),
	)

	cliAlpha, err := infraasynq.NewClient(rdb, "alpha")
	require.NoError(t, err)

	_, err = infraasynq.Enqueue(context.Background(), cliAlpha, "json.task", jobPayload{Key: "k1", Value: 99})
	require.NoError(t, err)
	_, err = infraasynq.Enqueue(context.Background(), cliAlpha, "proto.task",
		&lrov1.GetOperationRequest{Name: "projects/p1/operations/op-1"},
		asynq.Queue("critical"),
	)
	require.NoError(t, err)

	select {
	case p := <-gotJSON:
		require.Equal(t, jobPayload{Key: "k1", Value: 99}, p)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for json.task")
	}

	select {
	case p := <-gotProto:
		require.Equal(t, "projects/p1/operations/op-1", p.GetName())
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for proto.task")
	}

	require.Zero(t, otherCount.Load(), "beta namespace server must not consume alpha tasks")
	require.Eventually(t, func() bool {
		return len(exporter.GetSpans()) >= 2
	}, time.Second, 10*time.Millisecond)
}

func TestServerSnoozeZeroRetryConsumptionTerminalAndPanicRecovery(t *testing.T) {
	t.Parallel()

	_, rdb := newServerRedis(t)
	ctx := context.Background()

	var zeroRetrySnoozeRuns atomic.Int32
	zeroRetryDone := make(chan int, 1)

	var retrySnoozeRuns atomic.Int32
	var terminalRuns atomic.Int32
	var panicRuns atomic.Int32

	startTestServer(t, rdb, "snooze-ns",
		asynqserver.WithConcurrency(4),
		asynqserver.WithConfig(fastCheckConfig),
		// Case 1: MaxRetry(0) snoozes twice without consuming retries, then succeeds!
		asynqserver.WithHandler("snooze.max0.ok", func(ctx context.Context, _ jobPayload) error {
			n := zeroRetrySnoozeRuns.Add(1)
			retried, _ := asynq.GetRetryCount(ctx)
			if n <= 2 {
				return infraasynq.Snooze(20 * time.Millisecond)
			}
			zeroRetryDone <- retried
			return nil
		}),
		// Case 2: MaxRetry(1) snoozes twice, then fails twice -> exact 1 retry (2 total failure runs)!
		asynqserver.WithHandler("snooze.max1.fail", func(_ context.Context, _ jobPayload) error {
			n := retrySnoozeRuns.Add(1)
			if n <= 2 {
				return infraasynq.Snooze(20 * time.Millisecond)
			}
			return errors.New("upstream error")
		}),
		// Case 3: Terminal(err) with MaxRetry(5) stops immediately on first attempt.
		asynqserver.WithHandler("terminal.fail", func(_ context.Context, _ jobPayload) error {
			terminalRuns.Add(1)
			return infraasynq.Terminal(errors.New("permanent validation failure"))
		}),
		// Case 4: Panic with MaxRetry(0) is recovered and archived after 1 run.
		asynqserver.WithHandler("panic.max0", func(_ context.Context, _ jobPayload) error {
			panicRuns.Add(1)
			panic("unexpected nil deref")
		}),
	)

	cli, err := infraasynq.NewClient(rdb, "snooze-ns")
	require.NoError(t, err)

	_, err = infraasynq.Enqueue(ctx, cli, "snooze.max0.ok", jobPayload{Key: "a"}, asynq.MaxRetry(0))
	require.NoError(t, err)

	select {
	case retried := <-zeroRetryDone:
		require.Equal(t, 0, retried)
		require.Equal(t, int32(3), zeroRetrySnoozeRuns.Load())
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for snooze.max0.ok")
	}

	infoFail, err := infraasynq.Enqueue(ctx, cli, "snooze.max1.fail", jobPayload{Key: "b"}, asynq.MaxRetry(1))
	require.NoError(t, err)

	infoTerm, err := infraasynq.Enqueue(ctx, cli, "terminal.fail", jobPayload{Key: "c"}, asynq.MaxRetry(5))
	require.NoError(t, err)

	infoPanic, err := infraasynq.Enqueue(ctx, cli, "panic.max0", jobPayload{Key: "d"}, asynq.MaxRetry(0))
	require.NoError(t, err)

	qName, err := cli.QueueName("")
	require.NoError(t, err)

	require.Eventually(t, func() bool {
		t1, e1 := cli.Inspector().GetTaskInfo(qName, infoFail.ID)
		t2, e2 := cli.Inspector().GetTaskInfo(qName, infoTerm.ID)
		t3, e3 := cli.Inspector().GetTaskInfo(qName, infoPanic.ID)
		return e1 == nil && t1.State == asynq.TaskStateArchived &&
			e2 == nil && t2.State == asynq.TaskStateArchived &&
			e3 == nil && t3.State == asynq.TaskStateArchived
	}, 4*time.Second, 25*time.Millisecond)

	// 2 snoozes + 1 initial failure + 1 retry failure = 4 total invocations.
	require.Equal(t, int32(4), retrySnoozeRuns.Load())
	require.Equal(t, int32(1), terminalRuns.Load())
	require.Equal(t, int32(1), panicRuns.Load())
}

func TestServerMultiplePeriodicTasksSameTypeAndUniqueDeduplication(t *testing.T) {
	t.Parallel()

	_, rdb := newServerRedis(t)

	var mu sync.Mutex
	counts := map[string]int{}
	// Hold each execution briefly so simultaneous enqueues from two replica schedulers
	// hit the auto-derived Unique(1s) lock in Redis.
	handler := func(_ context.Context, p jobPayload) error {
		time.Sleep(80 * time.Millisecond)
		mu.Lock()
		counts[p.Key]++
		mu.Unlock()
		return nil
	}

	opts := []asynqserver.ServerOption{
		asynqserver.WithConcurrency(4),
		asynqserver.WithConfig(fastCheckConfig),
		asynqserver.WithHandler("region.sync", handler),
		asynqserver.WithPeriodicTask("@every 200ms", "region.sync", jobPayload{Key: "asia-east1"}),
		asynqserver.WithPeriodicTask("@every 200ms", "region.sync", jobPayload{Key: "us-west1"}),
	}

	// Start two replica servers sharing the same Redis & periodic registrations.
	startTestServer(t, rdb, "cron-ns", opts...)
	startTestServer(t, rdb, "cron-ns", opts...)

	require.Eventually(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return counts["asia-east1"] >= 2 && counts["us-west1"] >= 2
	}, 4*time.Second, 30*time.Millisecond)
}

func TestServerActiveContextCancellationAndGracefulStop(t *testing.T) {
	t.Parallel()

	_, rdb := newServerRedis(t)
	ctx := context.Background()

	cancelStarted := make(chan struct{})
	cancelObserved := make(chan error, 1)

	drainStarted := make(chan struct{})
	drainFinished := make(chan struct{})

	srv, err := asynqserver.NewServer(rdb, "life-ns",
		asynqserver.WithConcurrency(2),
		asynqserver.WithShutdownTimeout(3*time.Second),
		asynqserver.WithConfig(fastCheckConfig),
		asynqserver.WithHandler("long.cancelable", func(ctx context.Context, _ jobPayload) error {
			close(cancelStarted)
			<-ctx.Done()
			cancelObserved <- ctx.Err()
			return asynq.RevokeTask
		}),
		asynqserver.WithHandler("long.drain", func(_ context.Context, _ jobPayload) error {
			close(drainStarted)
			time.Sleep(150 * time.Millisecond)
			close(drainFinished)
			return nil
		}),
	)
	require.NoError(t, err)

	startDone := make(chan error, 1)
	go func() {
		startDone <- srv.Start(ctx)
	}()

	cli, err := infraasynq.NewClient(rdb, "life-ns")
	require.NoError(t, err)

	cancelInfo, err := infraasynq.Enqueue(ctx, cli, "long.cancelable", jobPayload{Key: "c"})
	require.NoError(t, err)

	<-cancelStarted
	require.NoError(t, cli.Inspector().CancelProcessing(cancelInfo.ID))

	select {
	case gotErr := <-cancelObserved:
		require.ErrorIs(t, gotErr, context.Canceled)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for worker context cancellation")
	}

	_, err = infraasynq.Enqueue(ctx, cli, "long.drain", jobPayload{Key: "d"})
	require.NoError(t, err)

	<-drainStarted
	stopCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	require.NoError(t, srv.Stop(stopCtx))

	// Stop must not return before the in-flight task finishes draining.
	select {
	case <-drainFinished:
	default:
		t.Fatal("Stop returned before active worker finished draining")
	}

	require.NoError(t, <-startDone)
	// Borrowed Redis connection must still be alive after server shutdown.
	require.NoError(t, rdb.Ping(ctx).Err())
}

func TestServerValidationErrors(t *testing.T) {
	t.Parallel()

	_, rdb := newServerRedis(t)

	_, err := asynqserver.NewServer(nil, "ns", asynqserver.WithHandler("t", func(context.Context, jobPayload) error { return nil }))
	require.Error(t, err)

	_, err = asynqserver.NewServer(rdb, "bad ns", asynqserver.WithHandler("t", func(context.Context, jobPayload) error { return nil }))
	require.Error(t, err)

	_, err = asynqserver.NewServer(rdb, "ns")
	require.Error(t, err)

	_, err = asynqserver.NewServer(rdb, "ns",
		asynqserver.WithHandler("dup", func(context.Context, jobPayload) error { return nil }),
		asynqserver.WithHandler("dup", func(context.Context, jobPayload) error { return nil }),
	)
	require.Error(t, err)

	_, err = asynqserver.NewServer(rdb, "ns",
		asynqserver.WithPeriodicTask("invalid-cron", "t", jobPayload{}),
	)
	require.Error(t, err)
}
