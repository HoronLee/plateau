# 零 Any 强类型长耗时操作（LRO）运行时与持久化

适用于平台第二层可追踪异步长任务：`proto/plateau/lro/v1`、`infra/lro/ent`（17 列 `OperationMixin`）与 `infra/lro`（`Manager`、`WorkContext`、`Handler`）。底层队列机制见 [Asynq 规范](asynq.md)，前端消费见 [plateau-utils 规范](../../web/plateau-utils/index.md)。

## Scenario: 事务持久化 LRO、自愈补投、两段式协作取消与 SSE 实时订阅

### 1. Scope / Trigger

- Trigger：业务服务声明返回 `plateau.lro.v1.Operation` 的异步 `Create` / `Update` / `Delete` 或自定义动作 RPC，需落库追踪进度、支持 `(scope, verb, request_id)` 幂等重放、两段式协作取消、`ListOperations` AIP-160 过滤分页及 `WatchOperation` SSE 实时推送。

### 2. Signatures

- 协议契约（[operation.proto](../../../../proto/plateau/lro/v1/operation.proto)、[errors.proto](../../../../proto/plateau/lro/v1/errors.proto)）：
  - `plateau.lro.v1.Operation`（多模式：`projects/{project}/locations/{location}/operations/{operation}`、`projects/{project}/operations/{operation}`、`operations/{operation}`；零 `google.protobuf.Any`，无 `WaitOperation`）
  - `GetOperationRequest`、`ListOperationsRequest` / `ListOperationsResponse`、`CancelOperationRequest`、`WatchOperationRequest`
  - `LroErrorReason`：`OPERATION_NOT_FOUND`（`404`）、`REQUEST_ID_CONFLICT`（`409`）、`INVALID_OPERATION_SCOPE`（`400`）
- Ent 持久化 Mixin（[infra/lro/ent/operation_mixin.go](../../../../infra/lro/ent/operation_mixin.go)）：
  - `OperationMixin`（固定表名 `operations`，17 列：`id`、`scope`、`task_type`、`payload`、`request_id`、`state`、`verb`、`target_resource`、`progress_percent`、`stage`、`attributes`、`cancel_requested`、`error_json`、`create_time`、`update_time`、`start_time`、`end_time`）
- 运行时与共享处理器（[infra/lro/manager.go](../../../../infra/lro/manager.go)、[handler.go](../../../../infra/lro/handler.go)）：
  - `type SQLExecutor interface { ExecContext(...); QueryContext(...) }`（兼容 `*sql.DB`、`*sql.Tx` 及开启 `--feature=sql/execquery` 的 `*ent.Client` / `*ent.Tx`）
  - `NewManager(db *sql.DB, queue *infraasynq.Client, opts ...ManagerOption) (*Manager, error)`（可选 `WithRetention(d)` 默认 `0` 永久保留、`WithDialect`、`WithSweepInterval` 默认 `15s`）
  - `(m *Manager) ServerOptions() []asynqserver.ServerOption`
  - `Start[P any](ctx context.Context, m *Manager, params StartParams[P]) (*lrov1.Operation, error)`
  - `CreateTx[P any](ctx context.Context, m *Manager, tx SQLExecutor, params StartParams[P]) (*lrov1.Operation, func(), error)`
  - `WithWorker[P any](m *Manager, taskType string, fn func(context.Context, *WorkContext, P) error, opts ...WorkerOption) asynqserver.ServerOption`
  - `(w *WorkContext) OperationID() string`、`ReportProgress(ctx context.Context, stage string, percent int32, attrs map[string]string) error`
  - `(m *Manager) NewHandler(mode PatternMode) *Handler`（`PatternProjectLocation` / `PatternProject` / `PatternGlobal`；公开 `GetOperation`、`ListOperations`、`CancelOperation`、`WatchOperation`）

### 3. Contracts

- **双层保留策略分离**：PostgreSQL `operations` 表作为长期真相源，默认 `retention = 0` 永久保留历史记录，进入任意终态（`SUCCEEDED` / `FAILED` / `CANCELLED`）时立即将 `payload` 置为空字节切片 `[]byte{}` 释放存储；仅在显式配置 `WithRetention(d > 0)` 时由 `ServerOptions()` 定期清理过期终态行。Redis Asynq 完成态维持短期保留（默认 `1h`）。
- **事务落库 + 即时触发 + 15s 周期自愈**：`CreateTx` 在业务事务内写入 `PENDING` 行并返回幂等 `dispatch()` 闭包供 `tx.Commit()` 后调用（以确定性 `asynq.TaskID(opID)` 入队）；若进程在提交后崩溃漏调 `dispatch()`，`Manager.ServerOptions()` 挂载的 15s 周期任务自动扫描滞留 `PENDING` 记录并以相同 `TaskID(opID)` 补投，不自建独立后台协程。
- **请求幂等与冲突检测**：非空 `RequestID` 在 `(scope, verb, request_id)` 唯一索引下执行幂等核查——`target_resource` 一致时直接重放已有 `Operation`，不一致时返回 `409 LRO_ERROR_REASON_REQUEST_ID_CONFLICT`。
- **Worker 状态流转与两段式协作取消**：
  - Worker 返回 `nil` -> 落库 `SUCCEEDED`（`progress_percent = 100`）；返回 `infraasynq.Snooze(d)` -> 免扣重试延期复查；返回 `infraasynq.Terminal(err)` 或 `retried >= maxRetry` -> 通过 Kratos `errors.FromError(err)` 提取结构化 `OperationError` 落库 `FAILED` 并返回 `asynq.RevokeTask`；
  - `CancelOperation`：`PENDING` 态先 `DeleteTask` 再条件更新 `WHERE state = 'PENDING'` 为 `CANCELLED`；`RUNNING` 态落库 `cancel_requested = true`，对活跃任务调用 `CancelProcessing(opID)` 打断 `ctx`、对处于 `Snooze`/退避休眠态的任务调用 `RunTask` 立即唤醒执行外部资源清理，待 Worker 退出后落为 `CANCELLED`；终态幂等返回。
- **CRUD 列表复用与 Subscribe-before-Check SSE**：
  - `ListOperations` 基于 `crud.ResourcePlan[*lrov1.Operation]` + `entcrud.ListFields` + `entcrud.List` + `mapper.ResourceMapper` 实现，开放 `state`、`verb`、`target_resource`、`stage`、`progress_percent`、`cancel_requested`、`create_time`、`start_time`、`end_time` 过滤排序，并将 `scope` 纳入 `page_token` 指纹防跨租户篡改；
  - `WatchOperation` 通过 `svrhttp.StreamContext(stream.Context())` 绑定 HTTP SSE 客户端 TCP 断连取消通知（兼容 gRPC 流），先完成 Redis Pub/Sub `SUBSCRIBE` 握手确认（无 Redis 单测自动回退内存广播），再读取数据库快照推送首帧，收到终态帧或客户端主动断开连接后正常闭合流。

### 4. Validation & Error Matrix

| 条件 | 行为 |
| --- | --- |
| `scope`、`name` 或 `parent` 不合法或与 `Handler` 的 `PatternMode` 不匹配 | `400 LRO_ERROR_REASON_INVALID_OPERATION_SCOPE` |
| `operation` 不存在或不属于调用方 `scope` | `404 LRO_ERROR_REASON_OPERATION_NOT_FOUND` |
| 相同 `(scope, verb, request_id)` 绑定了不同 `target_resource` | `409 LRO_ERROR_REASON_REQUEST_ID_CONFLICT` |
| `ListOperations` 过滤字段、排序表达式或跨 `scope` `page_token` 违规 | `400 CRUD_ERROR_REASON_INVALID_{FILTER,ORDER_BY,PAGE_TOKEN}` |
| `ReportProgress` 传入 `percent < 0` 或 `percent > 100` | 返回参数校验错误 |

### 5. Good / Base / Bad Cases

- **Good**：业务 `CreateInstance` 在 Ent 事务内写入实例记录并调用 `lro.CreateTx`，事务提交成功后调用 `dispatch()`；Asynq Server 合并传入 `append(lroMgr.ServerOptions(), lro.WithWorker(...))`。
- **Base**：无需业务事务包裹的独立异步动作直接调用 `lro.Start(ctx, lroMgr, params)`。
- **Bad**：在业务事务尚未 `Commit` 前直接调用 `lro.Start` 或提前执行 `dispatch()`（Worker 可能在事务提交前抢先拉起并读不到业务行）。

### 6. Tests Required

- `GOWORK=off go test -race -count=1 ./infra/lro/...`：
  - 断言 `OperationMixin` 精确生成 17 列 `operations` 表与 6 个索引；
  - 断言三种资源路径模式、`scope` 越权隔离、`ListOperations` 过滤/排序/游标分页及跨 `scope` 令牌拦截；
  - 断言 `(scope, verb, request_id)` 幂等重放与异目标 `409` 冲突、漏调 `dispatch()` 后的周期自愈补投、`MaxRetry=0` 下 `Snooze` 续跑、失败 `OperationError` 落库与终态 `payload` 清空、默认永久保留与非零 `WithRetention` 清理；
  - 断言两段式取消（`PENDING` 即时取消、活跃 `RUNNING` 打断清理、`Snooze` 休眠态即时唤醒清理）及跨实例 Redis Pub/Sub `WatchOperation` SSE 推送与自动关流。

### 7. Wrong vs Correct

#### Wrong

```go
// 错误：在事务提交前就立即触发入队，Worker 可能在 Commit 完成前抢跑导致查不到刚创建的资源
err := entgo.InTx(ctx, data.ent.Tx, func(tx *ent.Tx) error {
    _, err := tx.Instance.Create()...Save(ctx)
    _, _ = lro.Start(ctx, mgr, params) // 错误！
    return err
})
```

#### Correct

```go
// 正确：事务内调用 CreateTx 落库，待 InTx 成功 Commit 后再调用 dispatch()
var (
    op       *lrov1.Operation
    dispatch func()
)
err := entgo.InTx(ctx, data.ent.Tx, func(tx *ent.Tx) error {
    if _, err := tx.Instance.Create()...Save(ctx); err != nil {
        return err
    }
    var txErr error
    op, dispatch, txErr = lro.CreateTx(ctx, mgr, tx, params)
    return txErr
})
if err != nil {
    return nil, err
}
dispatch()
return op, nil
```
