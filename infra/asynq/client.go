package asynq

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/hibiken/asynq"
	goredis "github.com/redis/go-redis/v9"
)

const (
	// DefaultQueue is the logical queue name used when no asynq.Queue option is supplied.
	DefaultQueue = "default"
	// DefaultCompletedRetention is the short-term Redis retention window for completed tasks.
	DefaultCompletedRetention = time.Hour
	// defaultMaxRetry matches hibiken/asynq's built-in default retry limit.
	defaultMaxRetry = 25
	// headerSnoozeGuard marks tasks whose underlying Asynq MaxRetry was incremented by +1
	// so Snooze(delay) remains reachable even when the caller configured MaxRetry(0).
	headerSnoozeGuard = "x-plateau-snooze-guard"
)

type clientOptions struct {
	completedRetention time.Duration
}

// ClientOption configures optional Client settings.
type ClientOption func(*clientOptions)

// WithCompletedRetention overrides the default Redis completed-task retention duration.
// Passing 0 disables automatic completed-task retention when asynq.Retention is omitted.
func WithCompletedRetention(d time.Duration) ClientOption {
	return func(o *clientOptions) {
		o.completedRetention = d
	}
}

// Client enqueues strongly typed tasks into namespace-isolated Asynq queues
// using a borrowed go-redis UniversalClient.
type Client struct {
	rdb                goredis.UniversalClient
	namespace          string
	completedRetention time.Duration
	client             *asynq.Client
	inspector          *asynq.Inspector
}

// NewClient constructs a namespace-isolated Asynq client borrowing rdb without
// taking ownership of its Close lifecycle.
func NewClient(rdb goredis.UniversalClient, namespace string, opts ...ClientOption) (*Client, error) {
	if rdb == nil {
		return nil, errors.New("asynq: redis client must not be nil")
	}
	if err := ValidateNamespace(namespace); err != nil {
		return nil, err
	}
	cfg := clientOptions{
		completedRetention: DefaultCompletedRetention,
	}
	for _, opt := range opts {
		opt(&cfg)
	}
	if cfg.completedRetention < 0 {
		return nil, fmt.Errorf("asynq: completed retention must not be negative, got %s", cfg.completedRetention)
	}
	return &Client{
		rdb:                rdb,
		namespace:          namespace,
		completedRetention: cfg.completedRetention,
		client:             asynq.NewClientFromRedisClient(rdb),
		inspector:          asynq.NewInspectorFromRedisClient(rdb),
	}, nil
}

// Namespace returns the mandatory queue namespace prefix configured on the client.
func (c *Client) Namespace() string { return c.namespace }

// Redis returns the borrowed Redis client.
func (c *Client) Redis() goredis.UniversalClient { return c.rdb }

// Inspector returns the native Asynq Inspector bound to the borrowed Redis client.
func (c *Client) Inspector() *asynq.Inspector { return c.inspector }

// QueueName formats a logical queue name as "<namespace>:<logical>" (defaulting empty to "default").
func (c *Client) QueueName(logical string) (string, error) {
	return FormatQueueName(c.namespace, logical)
}

// Enqueue serializes payload, enforces "<namespace>:<queue>" isolation, injects
// default completed-task retention, and enqueues the task via native asynq.Option values.
func Enqueue[P any](ctx context.Context, cli *Client, taskType string, payload P, opts ...asynq.Option) (*asynq.TaskInfo, error) {
	raw, err := MarshalPayload(payload)
	if err != nil {
		return nil, err
	}
	return EnqueueRaw(ctx, cli, taskType, raw, opts...)
}

// EnqueueRaw enqueues pre-serialized payload bytes with namespace queue isolation,
// default completed-task retention, and the +1 MaxRetry Snooze guard.
func EnqueueRaw(ctx context.Context, cli *Client, taskType string, rawPayload []byte, opts ...asynq.Option) (*asynq.TaskInfo, error) {
	task, normalizedOpts, err := BuildRawTask(cli.namespace, cli.completedRetention, taskType, rawPayload, opts...)
	if err != nil {
		return nil, err
	}
	return cli.client.EnqueueContext(ctx, task, normalizedOpts...)
}

// ValidateNamespace checks that namespace is non-empty and contains neither
// whitespace nor Redis Cluster hash-tag braces ('{' or '}').
func ValidateNamespace(namespace string) error {
	if namespace == "" {
		return errors.New("asynq: namespace must not be empty")
	}
	return validateSegment("namespace", namespace)
}

// FormatQueueName normalizes an empty logical queue name to "default", validates
// both namespace and logical queue segments, and returns "<namespace>:<logical>".
func FormatQueueName(namespace, logical string) (string, error) {
	if err := ValidateNamespace(namespace); err != nil {
		return "", err
	}
	if logical == "" {
		logical = DefaultQueue
	}
	if err := validateSegment("queue", logical); err != nil {
		return "", err
	}
	return namespace + ":" + logical, nil
}

func validateSegment(kind, value string) error {
	if strings.IndexFunc(value, unicode.IsSpace) >= 0 {
		return fmt.Errorf("asynq: %s %q must not contain whitespace", kind, value)
	}
	if strings.ContainsAny(value, "{}") {
		return fmt.Errorf("asynq: %s %q must not contain '{' or '}'", kind, value)
	}
	return nil
}

// BuildTask encodes payload and rewrites native asynq.Option values with namespace
// queue isolation, default completed retention, and the +1 MaxRetry Snooze guard.
func BuildTask[P any](
	namespace string,
	completedRetention time.Duration,
	taskType string,
	payload P,
	opts ...asynq.Option,
) (*asynq.Task, []asynq.Option, error) {
	raw, err := MarshalPayload(payload)
	if err != nil {
		return nil, nil, err
	}
	return BuildRawTask(namespace, completedRetention, taskType, raw, opts...)
}

// BuildRawTask wraps pre-serialized payload bytes into an *asynq.Task and rewrites
// native asynq.Option values with namespace queue isolation, default completed
// retention, and the +1 MaxRetry Snooze guard.
func BuildRawTask(
	namespace string,
	completedRetention time.Duration,
	taskType string,
	raw []byte,
	opts ...asynq.Option,
) (*asynq.Task, []asynq.Option, error) {
	if strings.TrimSpace(taskType) == "" {
		return nil, nil, errors.New("asynq: taskType must not be empty")
	}

	logicalQueue := DefaultQueue
	hasRetention := false
	userMaxRetry := defaultMaxRetry
	normalized := make([]asynq.Option, 0, len(opts)+3)

	for _, opt := range opts {
		switch opt.Type() {
		case asynq.QueueOpt:
			q, _ := opt.Value().(string)
			if q != "" {
				if err := validateSegment("queue", q); err != nil {
					return nil, nil, err
				}
				logicalQueue = q
			} else {
				logicalQueue = DefaultQueue
			}
		case asynq.RetentionOpt:
			hasRetention = true
			normalized = append(normalized, opt)
		case asynq.MaxRetryOpt:
			retry, _ := opt.Value().(int)
			if retry < 0 {
				retry = 0
			}
			userMaxRetry = retry
		default:
			normalized = append(normalized, opt)
		}
	}

	physicalQueue, err := FormatQueueName(namespace, logicalQueue)
	if err != nil {
		return nil, nil, err
	}
	normalized = append(normalized, asynq.Queue(physicalQueue))
	if !hasRetention && completedRetention > 0 {
		normalized = append(normalized, asynq.Retention(completedRetention))
	}
	normalized = append(normalized, asynq.MaxRetry(userMaxRetry+1))

	task := asynq.NewTaskWithHeaders(taskType, raw, map[string]string{
		headerSnoozeGuard: "1",
	})
	return task, normalized, nil
}

// EffectiveMaxRetry returns the caller-configured maximum failure retry count
// for task after accounting for the +1 Snooze guard applied by BuildTask.
func EffectiveMaxRetry(ctx context.Context, task *asynq.Task) (int, bool) {
	rawMax, ok := asynq.GetMaxRetry(ctx)
	if !ok {
		return 0, false
	}
	if task.Headers()[headerSnoozeGuard] == "1" {
		return max(rawMax-1, 0), true
	}
	return rawMax, true
}
