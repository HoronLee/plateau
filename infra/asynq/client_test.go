package asynq_test

import (
	"context"
	"errors"
	"testing"
	"time"

	lrov1 "github.com/HoronLee/plateau/api/gen/go/plateau/lro/v1"
	infraasynq "github.com/HoronLee/plateau/infra/asynq"
	"github.com/alicebob/miniredis/v2"
	kerrors "github.com/go-kratos/kratos/v3/errors"
	"github.com/hibiken/asynq"
	goredis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

type sampleJSONPayload struct {
	ProjectID string `json:"project_id"`
	Count     int    `json:"count"`
}

func newTestRedis(t *testing.T) (*miniredis.Miniredis, *goredis.Client) {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	return mr, rdb
}

func TestCodecDualModeProtoAndJSON(t *testing.T) {
	t.Parallel()

	pbIn := &lrov1.Operation{
		Name:            "projects/p1/operations/op-1",
		State:           lrov1.OperationState_OPERATION_STATE_RUNNING,
		Verb:            "backup",
		TargetResource:  "projects/p1/instances/db-1",
		ProgressPercent: new(int32(45)),
		Attributes:      map[string]string{"region": "asia-east1"},
	}
	rawPB, err := infraasynq.MarshalPayload(pbIn)
	require.NoError(t, err)
	// Binary protobuf wire format does not start with '{'.
	require.NotEqual(t, byte('{'), rawPB[0])

	pbOut, err := infraasynq.UnmarshalPayload[*lrov1.Operation](rawPB)
	require.NoError(t, err)
	require.True(t, proto.Equal(pbIn, pbOut))

	jsonIn := sampleJSONPayload{ProjectID: "p-42", Count: 7}
	rawJSON, err := infraasynq.MarshalPayload(jsonIn)
	require.NoError(t, err)
	require.Equal(t, byte('{'), rawJSON[0])

	jsonOut, err := infraasynq.UnmarshalPayload[sampleJSONPayload](rawJSON)
	require.NoError(t, err)
	require.Equal(t, jsonIn, jsonOut)
}

func TestSnoozeAndTerminalErrors(t *testing.T) {
	t.Parallel()

	snoozed := infraasynq.Snooze(250 * time.Millisecond)
	require.True(t, infraasynq.IsSnooze(snoozed))
	delay, ok := infraasynq.SnoozeDelay(snoozed)
	require.True(t, ok)
	require.Equal(t, 250*time.Millisecond, delay)

	zeroSnooze := infraasynq.Snooze(-5 * time.Second)
	delay, ok = infraasynq.SnoozeDelay(zeroSnooze)
	require.True(t, ok)
	require.Zero(t, delay)

	require.Nil(t, infraasynq.Terminal(nil))

	kerr := lrov1.ErrorLroErrorReasonRequestIdConflict("duplicate request_id").
		WithMetadata(map[string]string{"request_id": "req-1"})
	term := infraasynq.Terminal(kerr)
	require.True(t, infraasynq.IsTerminal(term))
	require.ErrorIs(t, term, asynq.SkipRetry)
	require.NotContains(t, term.Error(), asynq.SkipRetry.Error())

	extracted := kerrors.FromError(term)
	require.Equal(t, int32(409), extracted.Code)
	require.Equal(t, lrov1.LroErrorReason_LRO_ERROR_REASON_REQUEST_ID_CONFLICT.String(), extracted.Reason)
	require.Equal(t, "duplicate request_id", extracted.Message)
	require.Equal(t, "req-1", extracted.Metadata["request_id"])

	plainTerm := infraasynq.Terminal(errors.New("quota exceeded"))
	require.Equal(t, "quota exceeded", plainTerm.Error())
	require.ErrorIs(t, plainTerm, asynq.SkipRetry)
}

func TestNamespaceValidationAndQueueFormatting(t *testing.T) {
	t.Parallel()

	_, rdb := newTestRedis(t)

	_, err := infraasynq.NewClient(nil, "cloudsql")
	require.Error(t, err)

	for _, badNS := range []string{"", " ", "cloud sql", "cloud\tsql", "cloud{sql}", "cloud}sql"} {
		_, err := infraasynq.NewClient(rdb, badNS)
		require.Error(t, err, "expected error for namespace %q", badNS)
	}

	cli, err := infraasynq.NewClient(rdb, "cloudsql")
	require.NoError(t, err)
	require.Equal(t, "cloudsql", cli.Namespace())
	require.Same(t, rdb, cli.Redis())
	require.NotNil(t, cli.Inspector())

	q, err := cli.QueueName("")
	require.NoError(t, err)
	require.Equal(t, "cloudsql:default", q)

	q, err = cli.QueueName("critical")
	require.NoError(t, err)
	require.Equal(t, "cloudsql:critical", q)

	for _, badQ := range []string{" ", "high priority", "{slot}", "slot}"} {
		_, err := cli.QueueName(badQ)
		require.Error(t, err, "expected error for queue %q", badQ)
	}
}

func TestEnqueueOptionPassThroughAndIsolation(t *testing.T) {
	t.Parallel()

	_, rdb := newTestRedis(t)
	ctx := context.Background()

	cliA, err := infraasynq.NewClient(rdb, "svc-a")
	require.NoError(t, err)
	cliB, err := infraasynq.NewClient(rdb, "svc-b", infraasynq.WithCompletedRetention(30*time.Minute))
	require.NoError(t, err)

	infoA, err := infraasynq.Enqueue(ctx, cliA, "email.send", sampleJSONPayload{ProjectID: "p1", Count: 1},
		asynq.TaskID("task-fixed-1"),
	)
	require.NoError(t, err)
	require.Equal(t, "task-fixed-1", infoA.ID)
	require.Equal(t, "svc-a:default", infoA.Queue)
	require.Equal(t, infraasynq.DefaultCompletedRetention, infoA.Retention)

	infoB, err := infraasynq.Enqueue(ctx, cliB, "backup.run", &lrov1.GetOperationRequest{Name: "operations/op-9"},
		asynq.Queue("critical"),
		asynq.TaskID("task-fixed-1"), // Same TaskID in a different namespace must not collide!
		asynq.ProcessIn(10*time.Second),
		asynq.Unique(5*time.Second),
		asynq.MaxRetry(0),
	)
	require.NoError(t, err)
	require.Equal(t, "task-fixed-1", infoB.ID)
	require.Equal(t, "svc-b:critical", infoB.Queue)
	require.Equal(t, 30*time.Minute, infoB.Retention)
	require.Equal(t, asynq.TaskStateScheduled, infoB.State)
	// MaxRetry(0) is lifted to 1 under the hood so Snooze remains reachable.
	require.Equal(t, 1, infoB.MaxRetry)

	// Inspector reflects both isolated queues and borrowed Redis stays open.
	gotA, err := cliA.Inspector().GetTaskInfo("svc-a:default", "task-fixed-1")
	require.NoError(t, err)
	require.Equal(t, "email.send", gotA.Type)

	_, err = infraasynq.Enqueue(ctx, cliA, "email.send", sampleJSONPayload{}, asynq.Queue("bad{queue}"))
	require.Error(t, err)

	require.NoError(t, rdb.Ping(ctx).Err())
}
