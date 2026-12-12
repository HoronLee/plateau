# 实验期 Asynq 分布式任务队列客户端与消费传输层

适用于 `plateau/infra/asynq`（入队客户端、双模编解码、控制错误）与 `plateau/transport/server/asynq`（Kratos `transport.Server` Worker 及声明式周期调度），与实验期 `plateau/infra/lro` 同仓演进。

## 1. 核心签名

- 入队与控制客户端（`github.com/HoronLee/plateau/infra/asynq`）：
  - `NewClient(rdb goredis.UniversalClient, namespace string, opts ...ClientOption) (*Client, error)`（可选 `WithCompletedRetention(d time.Duration)`，默认 `1h`）
  - `Enqueue[P any](ctx context.Context, cli *Client, taskType string, payload P, opts ...asynq.Option) (*asynq.TaskInfo, error)` / `EnqueueRaw(...)`
  - `(c *Client) QueueName(logical string) (string, error)`、`Namespace() string`、`Redis() goredis.UniversalClient`、`Inspector() *asynq.Inspector`
  - `MarshalPayload[P any](v P) ([]byte, error)` / `UnmarshalPayload[P any](raw []byte) (P, error)`
  - `Snooze(delay time.Duration) error` / `IsSnooze(err error) bool` / `SnoozeDelay(err error) (time.Duration, bool)`
  - `Terminal(err error) error` / `IsTerminal(err error) bool`
- 入站消费传输层（`github.com/HoronLee/plateau/transport/server/asynq`）：
  - `NewServer(rdb goredis.UniversalClient, namespace string, opts ...ServerOption) (*Server, error)`
  - `WithHandler[P any](taskType string, fn func(context.Context, P) error) ServerOption`
  - `WithPeriodicTask[P any](cronSpec, taskType string, payload P, opts ...asynq.Option) ServerOption`
  - `WithConcurrency(n int)`、`WithQueues(weights map[string]int)`、`WithShutdownTimeout(d time.Duration)`、`WithLogger(l *slog.Logger)`、`WithConfig(fn func(*asynq.Config))`

## 2. 行为契约

- **连接借用与代码级命名空间隔离**：直接复用 `servora/infra/redis` 构造的 `redis.UniversalClient`（`Stop` 绝不关闭外部 Redis 连接池）；`namespace` 为代码级必填常量（拒绝空白或 `{`/`}`），所有逻辑队列名格式化为 `<namespace>:<queue>`（空队列归一为 `<namespace>:default`），兼容 Redis Cluster Hash Tag。
- **双模编解码**：`P` 实现 `proto.Message` 时走二进制 `proto.Marshal` / `proto.Unmarshal`，其余 Go 类型走 `encoding/json`。
- **`Snooze` 免扣重试保护与 `Terminal` 单链归档**：`BuildRawTask` 为 `MaxRetry` 自动注入免扣重试保护标记，`Snooze(delay)` 不递增 `Retried` 且保持同一 `TaskID`；真实失败达到 `userMaxRetry` 或返回 `Terminal(err)` 时立即跳过重试归档，保留原始 Kratos `*errors.Error` 元数据。
- **精确路由与周期防重**：`Server` 按精确 `taskType` 路由（不使用前缀模糊匹配）；`WithPeriodicTask` 未显式传 `asynq.Unique` 时按相邻触发间隔自动注入 `Unique(clamp(interval/2, 1s, 24h))` 多副本防重窗口。

## 3. 验证

- 运行 `GOWORK=off go test -race -count=1 ./infra/asynq/... ./transport/server/asynq/...`。
