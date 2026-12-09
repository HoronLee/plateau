# `hibiken/asynq@v0.26.0` 与 Kratos v3 SSE 源码核查纪要

## 1. 连接池借用与队列命名规则

- **连接池零接管构造**：
  - `asynq.NewClientFromRedisClient(c redis.UniversalClient)`（`client.go:46-48`）
  - `asynq.NewServerFromRedisClient(c redis.UniversalClient, cfg asynq.Config)`（`server.go:420+`）
  - `asynq.NewInspectorFromRedisClient(c redis.UniversalClient)`（`inspector.go:41-46`）
  - `asynq.NewSchedulerFromRedisClient(c redis.UniversalClient, opts *asynq.SchedulerOpts)`（`scheduler.go:72-79`）
  - 四者内部均标记 `sharedConnection = true`，停机不会关闭 `infra/redis` 管理的 `*goredis.Client`。
- **队列名与 Redis Cluster Hash Tag**：
  - `internal/base/base.go:98-108` 中 `ValidateQueueName` 仅要求非空白字符串，底层键前缀统一拼为 `"asynq:{" + qname + "}:"`。
  - 采用 `<namespace>:<queue>`（如 `cloudsql:default`）生成 `"asynq:{cloudsql:default}:"`，兼容单机 Redis 与 Redis Cluster；为防止破坏 `{...}` Hash Tag，`infra/asynq` 需在构造与入队期校验 `namespace` 与逻辑 `queue` 非空、不含空白字符且不含 `{`、`}`。

## 2. 失败重试、免扣重试 `Snooze` 与跳过重试机制

- `processor.go:335-360` 的 `handleFailedMessage` 分支顺序如下：
  1. `errors.Is(err, asynq.RevokeTask)`：直接调用 `markAsDone` 从活跃队列移除，不重试且不进入归档集合（`archived`）；
  2. `msg.Retried >= msg.Retry || errors.Is(err, asynq.SkipRetry)`：进入 `archive`；
  3. `default`：调用 `retry(l, msg, err, p.isFailureFunc(err))`，延迟时长由 `RetryDelayFunc(msg.Retried, err, task)` 计算；当 `IsFailure(err) == false` 时，底层 Lua 脚本不会递增 `msg.Retried`，也不会计入队列失败率指标。
- **关键细节（`msg.Retry == 0` 陷阱规避）**：
  - 由于分支 2 先判断 `msg.Retried >= msg.Retry`，若任务底层 `asynq.MaxRetry(0)`，任何非 `nil` 返回值都会先命中归档而走不到 `IsFailure`。
  - 因此：对支持 `Snooze(delay)` 的任务（尤其是第二层 LRO 任务，用户配置的最大失败重试次数记为 `userMaxRetry >= 0`），投递给 Asynq 的底层 `MaxRetry` 固定设为 `userMaxRetry + 1`。
  - 当业务返回 `Snooze(delay)` 时，`IsFailure` 返回 `false`、`RetryDelayFunc` 返回 `delay`，`msg.Retried` 不递增（始终 `< userMaxRetry + 1`），且**原 `TaskID(operationID)` 全程保持不变**；
  - 当业务返回真实错误时，若 `errors.Is(err, TerminalError)` 或当前已重试次数 `retried >= userMaxRetry`，LRO 运行时直接将错误提取为 `OperationError` 落库 `FAILED`、广播终态并返回 `asynq.RevokeTask`（避免在 Redis `archived` 堆积垃圾副本，持久化历史以 PostgreSQL `operations` 为准）。

## 3. 协作式取消与 `Snooze` 休眠态即时唤醒

- `inspector.go:617-631`：`Inspector.DeleteTask(queue, id)` 支持删除处于 `pending`、`scheduled`、`retry`、`archived` 态的任务；仅当任务处于 `active`（正在某个 Worker 协程内运行）或不存在时返回错误。
- `inspector.go:681-695`：`Inspector.RunTask(queue, id)` 可将处于 `scheduled` 或 `retry`（含 `Snooze` 延期等待中）的任务立即提升至 `pending` 态。
- `inspector.go:764-766`：`Inspector.CancelProcessing(id)` 向全局 `asynq:cancel` Redis Pub/Sub 频道广播取消信号，触发活跃 Worker `ctx` 取消（`processor.go:205-210`）。
- **两段式安全取消配合**：
  - 若 `operations.state == PENDING`：优先 `DeleteTask(queue, opID)` 并带条件 `WHERE id = $1 AND state = 'PENDING'` 原子更新为 `CANCELLED`；若已被 Worker 抢先拉起则自动转入 `RUNNING` 分支。
  - 若 `operations.state == RUNNING`：更新 `cancel_requested = true` 并广播进度，同时依次调用 `CancelProcessing(opID)`（打断活跃执行）与 `RunTask(queue, opID)`（若正处于 `Snooze` / 退避休眠期则立即唤醒以便执行外部资源清理收尾后落库 `CANCELLED`）。

## 4. 周期调度 `Scheduler` 与多副本去重

- `scheduler.go:46,230+`：`Scheduler.Register(cronspec, task, opts...)` 返回唯一 `entryID`（`Scheduler.Unregister(entryID)` 卸载）。`transport/server/asynq` 在外层维护调用方显式命名的 `scheduleID -> entryID` 映射，允许同一 `taskType` 以不同参数和不同 `scheduleID` 注册多条周期任务。
- 多副本防重：为周期任务默认注入 `asynq.Unique(ttl)`（若调用方未显式传 `Unique`，按 `robfig/cron/v3` 解析出的相邻两次触发间隔取 `clamp(interval/2, 1s, 24h)`），依靠 Asynq Redis `SET NX` 唯一锁保证同一周期窗口仅一个副本成功入队。

## 5. Kratos v3 SSE 与 `protoc` 插件核查结论

- `github.com/go-kratos/kratos/cmd/protoc-gen-go-http/v3`（`httpTemplate.tpl:15-16,80-107`）对 `returns (stream plateau.lro.v1.Operation)` 自动生成 `NewServerSentEventServerStream(ctx)` 处理器，且先经过完整 Kratos 中间件链（含 `AuthN` 与 `AuthZ`）再调用 `WatchOperation(*WatchOperationRequest, <Service>_WatchOperationServer) error`。
- `cmd/protoc-gen-plateau-crud/generate_go.go:94-153` 原生支持多模式 `google.api.resource`，无需新增任何自定义 `protoc` 插件，仅需在 `cmd/protoc-gen-plateau-crud/validate.go:84,124,150,168` 将异步返回豁免切换为 `"plateau.lro.v1.Operation"`。
- `api/gen/package.json:24` 中 `@plateau/api` 已依赖 `@horonlee/plateau-utils`，因此在 `buf.typescript.gen.yaml:19-32` 将 `plateau.lro.v1` 类型加入 `web/packages/plateau-utils/src/gen` 生成白名单即可消除循环依赖并保持类型同源。
