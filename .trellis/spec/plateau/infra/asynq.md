# Asynq 分布式任务队列客户端与消费传输层

适用于平台第一层通用分布式任务队列 `infra/asynq`（入队客户端、双模编解码、控制错误）与 `transport/server/asynq`（Kratos `transport.Server` Worker 及声明式周期调度）。可追踪长耗时任务见 [LRO 规范](lro.md)。

## Scenario: 借用 Redis 连接池构建命名空间隔离任务队列与周期调度

### 1. Scope / Trigger

- Trigger：在微服务中投递异步短任务、注册强类型后台消费处理器、声明多副本防重 Cron 周期任务，或使用 `Snooze` / `Terminal` 控制任务重试。

### 2. Signatures

- 入队与控制客户端（[infra/asynq/client.go](../../../../infra/asynq/client.go)、[codec.go](../../../../infra/asynq/codec.go)、[errors.go](../../../../infra/asynq/errors.go)）：
  - `NewClient(rdb goredis.UniversalClient, namespace string, opts ...ClientOption) (*Client, error)`（可选 `WithCompletedRetention(d time.Duration)`，默认 `1h`）
  - `Enqueue[P any](ctx context.Context, cli *Client, taskType string, payload P, opts ...asynq.Option) (*asynq.TaskInfo, error)`
  - `EnqueueRaw(ctx context.Context, cli *Client, taskType string, rawPayload []byte, opts ...asynq.Option) (*asynq.TaskInfo, error)`
  - `(c *Client) QueueName(logical string) (string, error)`、`Namespace() string`、`Redis() goredis.UniversalClient`、`Inspector() *asynq.Inspector`
  - `MarshalPayload[P any](v P) ([]byte, error)` / `UnmarshalPayload[P any](raw []byte) (P, error)`
  - `Snooze(delay time.Duration) error` / `IsSnooze(err error) bool` / `SnoozeDelay(err error) (time.Duration, bool)`
  - `Terminal(err error) error` / `IsTerminal(err error) bool`
- 入站消费传输层（[transport/server/asynq/server.go](../../../../transport/server/asynq/server.go)、[options.go](../../../../transport/server/asynq/options.go)）：
  - `NewServer(rdb goredis.UniversalClient, namespace string, opts ...ServerOption) (*Server, error)`（实现 Kratos `transport.Server`）
  - `WithHandler[P any](taskType string, fn func(context.Context, P) error) ServerOption`
  - `WithPeriodicTask[P any](cronSpec, taskType string, payload P, opts ...asynq.Option) ServerOption`
  - `WithConcurrency(n int)`、`WithQueues(weights map[string]int)`、`WithShutdownTimeout(d time.Duration)`、`WithLogger(l *slog.Logger)`、`WithConfig(fn func(*asynq.Config))`

### 3. Contracts

- **零新增 YAML 配置段与连接借用**：直接复用 `infra/redis` 构造的 `redis.UniversalClient`（底层经 `asynq.New{Client,Inspector,Server,Scheduler}FromRedisClient` 标记 `sharedConnection = true`），`Stop` 绝不关闭外部 Redis 连接池。
- **代码级命名空间隔离**：`namespace` 为服务代码级必填常量，所有逻辑队列名统一格式化为 `<namespace>:<queue>`（未传或空字符串归一为 `<namespace>:default`），生成的 Redis 键名形如 `asynq:{<namespace>:<queue>}:*`，兼容 Redis Cluster Hash Tag。
- **双模透明编解码**：`P` 实现 `proto.Message` 时走二进制 `proto.Marshal` / `proto.Unmarshal`，其余 Go 类型走 `encoding/json`。
- **原生 `asynq.Option` 直通与 `Snooze` 免扣重试保护**：
  - `Enqueue` 直接透传原生 `asynq.Option`（`TaskID`、`ProcessIn`、`Unique`、`Queue`、`Retention`、`MaxRetry`、`Group` 等），未显式传 `Retention` 时默认注入 `1h` 短期完成态保留；
  - 为规避 `hibiken/asynq@v0.26.0` 在 `MaxRetry(0)` 下先命中归档而不走 `IsFailure` 的分支，`BuildRawTask` 自动将底层 `MaxRetry` 抬高 `+1` 并打标 `x-plateau-snooze-guard: "1"`，`Server` 在真实失败次数 `retried >= userMaxRetry` 时自动转为 `Terminal(err)` 归档；
  - `Snooze(delay)` 触发 `IsFailure == false` 与精确延迟重排，不递增 `Retried` 且保持同一 `TaskID`；`Terminal(err)` 实现 `errors.Is(err, asynq.SkipRetry)`，同时单链 `Unwrap()` 原错且不在 `Error()` 文本中拼接 `SkipRetry` 字符串。
- **周期任务与精确路由**：
  - `Server` 按精确 `taskType` 路由（不使用 `asynq.ServeMux` 的前缀模糊匹配，杜绝异构载荷误投）；
  - `WithPeriodicTask` 支持同一 `taskType` 以不同参数多次注册，未显式传 `asynq.Unique` 时按 `robfig/cron/v3` 相邻触发间隔自动注入 `Unique(clamp(interval/2, 1s, 24h))` 多副本防重窗口；
  - 默认并发度 `runtime.NumCPU()`（配合 `automaxprocs`），默认停机排空超时 `15s`，内置 OTel Consumer Span、结构化 `slog` 与 Panic Recovery。

### 4. Validation & Error Matrix

| 条件 | 行为 |
| --- | --- |
| `rdb == nil` 或 `namespace` 为空、含空白字符、含 `{` / `}` | `NewClient` / `NewServer` 返回配置错误 |
| `asynq.Queue(...)` 含空白字符或 `{` / `}` | `Enqueue` / `NewServer` 拒绝并返回错误 |
| `NewServer` 未注册任何 Handler 或周期任务、重复 `taskType` Handler 或非法 `cronSpec` | 构造期直接返回错误 |
| Worker 入参反序列化失败或返回 `Terminal(err)` | 跳过重试立即归档 |
| Worker 返回 `Snooze(delay)` | 免扣重试延迟 `delay` 重新入队 |
| `Inspector().CancelProcessing(taskID)` | 触发运行中 Worker 的 `ctx.Done()` |

### 5. Good / Base / Bad Cases

- **Good**：同一微服务 `data` 层与 `server` 层共用同一代码常量 `const queueNamespace = "cloudsql"`，借用 `infra/redis` 单例分别构造 `*infraasynq.Client` 与 `*asynqserver.Server` 并挂入 `kratos.Server(...)`。
- **Base**：普通单次短任务直接调用 `infraasynq.Enqueue(ctx, cli, "mail.welcome", payload, asynq.MaxRetry(3))`，无需引入第二层 LRO 表。
- **Bad**：在 YAML 配置文件暴露 `namespace` 由运维手填（易导致生产端与消费端副本命名空间漂移丢单），或使用 `errors.Join(err, asynq.SkipRetry)` 污染业务错误消息文本。

### 6. Tests Required

- `GOWORK=off go test -race -count=1 ./infra/asynq/... ./transport/server/asynq/...`：
  - 断言 Proto 二进制与 JSON 双模编解码往返一致、`<namespace>:<queue>` 隔离与非法字符拒绝；
  - 断言 `MaxRetry(0)` 与 `MaxRetry(>0)` 下多次 `Snooze` 不消耗重试次数且真实失败严格按 `userMaxRetry` 归档；
  - 断言 `Terminal(err)` 保留 Kratos `*errors.Error` 元数据且不重试、同 `taskType` 多条 `WithPeriodicTask` 独立触发、`CancelProcessing` 取消活跃 `ctx`、Panic 恢复与 `Stop` 优雅排空且不关闭借用的 Redis 连接。

### 7. Wrong vs Correct

#### Wrong

```go
// 错误：绕过 infra/asynq 直接裸调 asynq.NewClient 投递到无命名空间的 "default" 队列，与其他共享 Redis 的微服务串队列
rawCli := asynq.NewClientFromRedisClient(rdb)
_, _ = rawCli.Enqueue(asynq.NewTask("instance.sync", data))
```

#### Correct

```go
// 正确：通过固定代码常量 namespace 构造客户端与传输服务端，享受双模编解码、队列隔离与 Snooze 保护
cli, err := infraasynq.NewClient(rdb, "cloudsql")
info, err := infraasynq.Enqueue(ctx, cli, "instance.sync", &pb.SyncPayload{InstanceId: "db-1"}, asynq.MaxRetry(3))
```
