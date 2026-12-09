# 技术设计方案：平台共享分布式任务队列与零 Any 强类型 LRO 底座（精简版）

## 1. 整体架构与分层职责

本方案在 `plateau` 根模块内采用**两层正交架构**，母框架 `../servora` 保持零 `go-redis` / `asynq` 依赖，且**不新增任何非连接型 YAML 配置 Proto、不二次包裹 `hibiken/asynq` 内置选项类型**（对称现有 `infra/redis`、`infra/kafka` 与 `transport/server/kafka`）：

```mermaid
flowchart TD
    subgraph Microservice["下游微服务（如 app/cloudsql、app/cloudrun、app/identity）"]
        BIZ["Biz 层\nStart[P] 或 CreateTx[P]"]
        MIXIN["Ent Schema\n混入 17 列 OperationMixin"]
        OPSVC["OperationsService\n内嵌 *lro.Handler（Get/List/Cancel/Watch）"]
        WORKERS["Worker / Cron 处理器\n短任务 · 周期任务 · LRO Worker"]
    end

    subgraph Layer2["第二层：可追踪长耗时操作 LRO（可选消费，依赖 PG + 第一层队列）"]
        LROPB["proto/plateau/lro/v1\nOperation + LroErrorReason（零 Any）"]
        LROENT["infra/lro/ent\nOperationMixin（17 列）"]
        LROMGR["infra/lro\nManager · WorkContext · Handler\n15s 补投与可选 TTL 清理挂入 ServerOptions()"]
        LROTS["@horonlee/plateau-utils/lro\nisTerminalOperation · operationErrorToApiError · watchOperation"]
    end

    subgraph Layer1["第一层：通用分布式任务队列（零 PG / LRO 耦合，零 YAML 配置 Proto）"]
        ASYNQCLI["infra/asynq\nNewClient · Enqueue[P](...asynq.Option)\nInspector() · Snooze · Terminal · 双模 Codec"]
        ASYNQSRV["transport/server/asynq\nKratos transport.Server\nWithHandler[P] · WithPeriodicTask[P] · WithConfig"]
    end

    subgraph Infra["共享存储与连接池"]
        PG[("各服务独立 PostgreSQL 库\noperations 表（默认永久保留，终态清空 payload）")]
        REDIS[("共享 Redis 8.12（infra/redis）\nAsynq 队列（完成态默认 1h 过期）\n+ Pub/Sub 进度与取消通知")]
    end

    MIXIN --> LROENT --> PG
    BIZ --> LROMGR
    BIZ --> ASYNQCLI
    OPSVC --> LROMGR
    WORKERS --> ASYNQSRV
    LROMGR --> PG
    LROMGR --> ASYNQCLI
    LROMGR --> ASYNQSRV
    ASYNQCLI --> REDIS
    ASYNQSRV --> REDIS
    LROTS -. "HTTP / SSE" .-> OPSVC
```

### 目录与包划分

| 路径 | 所属层级 | 核心职责 |
| --- | --- | --- |
| `infra/asynq/` | 第一层 | 借用 `redis.UniversalClient` 构造无关闭接管的 `*Client`、`<namespace>:<queue>` 队列名规范化、直通原生 `asynq.Option` 的泛型 `Enqueue[P]`、直通原生 `Inspector()`、Proto 优先 + JSON 回退双模编解码、跨两层复用的 `Snooze(delay)` 与 `Terminal(err)` |
| `transport/server/asynq/` | 第一层 | 标准 Kratos `transport.Server`：泛型 `WithHandler[P]`、声明式 `WithPeriodicTask[P]`（自动推导 `asynq.Unique` 防重窗口）、`WithConcurrency` / `WithQueues` / `WithShutdownTimeout` / `WithLogger` / `WithConfig(func(*asynq.Config))`、OTel Tracing / 结构化 slog / Panic Recovery |
| `proto/plateau/lro/v1/operation.proto` | 第二层 | 零 `Any` 多模式 `Operation` 资源、`OperationState`、`OperationError` 及正交的 `Get` / `List` / `Cancel` / `Watch` 请求响应消息（不含 `WaitOperation`） |
| `proto/plateau/lro/v1/errors.proto` | 第二层 | `LroErrorReason` 平台错误枚举（`OPERATION_NOT_FOUND` `404`、`REQUEST_ID_CONFLICT` `409`、`INVALID_OPERATION_SCOPE` `400`） |
| `cmd/protoc-gen-plateau-crud/` | 第二层 | 将标准 `Create/Update/Delete` 异步返回豁免更新为 `const lroOperationFullName = "plateau.lro.v1.Operation"`，并对异步 `Create/Update/Delete` 保持完整入参与字段生命周期校验 |
| `infra/lro/ent/` | 第二层 | 17 列精简 `OperationMixin`：定义统一 `operations` 表字段、`(scope, verb, request_id)` 唯一索引与列表/巡检索引 |
| `infra/lro/` | 第二层 | 单一入口 `*Manager`（复用 `asynq.Client` 内部 Redis 连接做 Pub/Sub、通过 `ServerOptions()` 挂载 15s 滞留补投与可选 TTL 终态清理）、`Start[P]` / `CreateTx[P]`、`WithWorker[P]`、`*WorkContext`、复用 `crud.ResourcePlan` + `entcrud.List` 的 `ListOperations` 与共享 `Handler` |
| `web/packages/plateau-utils/src/lro/` | 前端 | `@horonlee/plateau-utils/lro` 子路径导出 3 个正交函数：`isTerminalOperation`、`operationErrorToApiError`、`watchOperation` |

---

## 2. 协议与公开 API 契约

### 2.1 第一层 Go API：`infra/asynq` 与 `transport/server/asynq`

1. **零新增 YAML 配置 Proto**：
   - Asynq 直接复用 `infra/redis` 构造的 `*goredis.Client`；`namespace` 作为服务代码级拓扑常量由构造函数必填传入，杜绝多副本 YAML 漂移丢单；
   - 默认运行参数：`Concurrency` 走 `runtime.NumCPU()`（配合仓内已启用的 `go.uber.org/automaxprocs` 自动贴合容器 CPU 配额）、`ShutdownTimeout = 15s`、已完成任务 Redis 短期保留 `CompletedRetention = 1h`。
2. **`infra/asynq` 极简公开面**：
   - `NewClient(rdb redis.UniversalClient, namespace string, opts ...ClientOption) (*Client, error)`（仅含可选 `WithCompletedRetention(d)`）；
   - `Enqueue[P any](ctx context.Context, cli *Client, taskType string, payload P, opts ...asynq.Option) (*asynq.TaskInfo, error)`：直接接收原生 `asynq.Option`（`asynq.ProcessIn`、`asynq.Unique`、`asynq.TaskID`、`asynq.Group`、`asynq.MaxRetry`、`asynq.Queue` 等），内部通过 `opt.Type() == asynq.QueueOpt` 拦截改写为 `<namespace>:<queue>`（未传时默认 `<namespace>:default`，校验无空白及 `{`、`}`），并补齐默认 `asynq.Retention(completedRetention)`；
   - `(c *Client) QueueName(logical string) (string, error)`、`Namespace() string`、`Redis() redis.UniversalClient`、`Inspector() *asynq.Inspector`（直接暴露原生 Inspector，不写冗余代理方法）；
   - 双模编解码：`MarshalPayload[P any](v P) ([]byte, error)` / `UnmarshalPayload[P any](raw []byte) (P, error)`（`proto.Message` 走二进制 `proto.Marshal/Unmarshal`，其余 Go 类型走 `encoding/json`）；
   - 跨两层共享控制错误：
     - `Snooze(delay time.Duration) error`（免扣重试延期复查）；
     - `Terminal(err error) error`（内部 `errors.Join(err, asynq.SkipRetry)`，保留原 Kratos `*errors.Error` 链同时指示跳过重试）。
3. **`transport/server/asynq` 极简公开面**：
   - `NewServer(rdb redis.UniversalClient, namespace string, opts ...ServerOption) (*Server, error)`（实现 Kratos `transport.Server`）；
   - `WithHandler[P any](taskType string, fn func(context.Context, P) error) ServerOption`；
   - `WithPeriodicTask[P any](cronSpec, taskType string, payload P, opts ...asynq.Option) ServerOption`：直接委托 `asynq.Scheduler.Register`（原生按 UUID 区分条目，支持同一 `taskType` 多次注册而无需额外 `scheduleID`），未显式传 `asynq.Unique` 时自动按 `robfig/cron/v3` 步长推导 `clamp(interval/2, 1s, 24h)` 去重锁防多副本重投；
   - `WithConcurrency(n int)`、`WithQueues(weights map[string]int)`（自动补 `<namespace>:` 前缀）、`WithShutdownTimeout(d time.Duration)`、`WithLogger(l *slog.Logger)`、`WithConfig(fn func(*asynq.Config))`（原生配置逃生口，直接放开 `GroupAggregator`、`StrictPriority` 等全部 MIT Asynq 能力）；
   - 内置 `Snooze` 免扣重试处理（`IsFailure: !IsSnooze(err)` + `RetryDelayFunc` 返回 `snoozeDelay`，入队包装自动将底层 `MaxRetry` 抬高 `+1` 并在处理器侧核对真实失败次数以规避 `asynq@v0.26.0` `MaxRetry=0` 先归档分支）、OTel Span、slog 与 Panic Recovery。

### 2.2 第二层协议契约：`proto/plateau/lro/v1/{operation,errors}.proto`

`Operation` 消息（多模式 `projects/{project}/locations/{location}/operations/{operation}`、`projects/{project}/operations/{operation}`、`operations/{operation}`，零 `google.protobuf.Any`）：
- `name`（`IDENTIFIER`）、`state`（`PENDING / RUNNING / SUCCEEDED / FAILED / CANCELLED`）、`verb`、`target_resource`、`optional int32 progress_percent`（`0..100`）、`stage`、`map<string, string> attributes`、`bool cancel_requested`、`OperationError error`（`code`、`reason`、`message`、`metadata`）、`create_time`、`start_time`、`end_time`。
- **4 个正交操作消息对**（无 `WaitOperation`）：
  - `GetOperationRequest` -> `Operation`
  - `ListOperationsRequest`（`parent`、`page_size`、`page_token`、`skip`、`filter`、`order_by`、`include_total`）-> `ListOperationsResponse`（`operations`、`next_page_token`、`optional int64 total_size`）
  - `CancelOperationRequest` -> `Operation`
  - `WatchOperationRequest` -> `stream Operation`（Kratos HTTP 自动暴露为 SSE 服务端流）
- `LroErrorReason`（`proto/plateau/lro/v1/errors.proto`）：`OPERATION_NOT_FOUND`（`404`）、`REQUEST_ID_CONFLICT`（`409`）、`INVALID_OPERATION_SCOPE`（`400`）。

### 2.3 数据库持久化模型：`infra/lro/ent` 17 列 `OperationMixin`

固定表名 `operations`（已剔除 `request_hash`、`max_retries`、`retried`、`queue` 四个冗余列）：

| 列名 | 类型 | 可空 | 说明 |
| --- | --- | --- | --- |
| `id` | `varchar(64)` PK | 否 | 操作唯一 ID（对应 `{operation}` 及 Asynq `TaskID`） |
| `scope` | `varchar(255)` | 否 | 隔离键：`projects/{p}/locations/{l}`、`projects/{p}` 或 `global` |
| `task_type` | `varchar(128)` | 否 | 绑定的第一层队列 `taskType`（供 15s 补投器重投） |
| `payload` | `bytea / blob` | 否 | Worker 入参载荷；进入终态后立即置空 `[]byte{}` 释放长期历史存储 |
| `request_id` | `varchar(128)` | 是 | 客户端幂等键（AIP-155），未传时存 `NULL` |
| `state` | `varchar(32)` | 否 | `PENDING` / `RUNNING` / `SUCCEEDED` / `FAILED` / `CANCELLED` |
| `verb` | `varchar(64)` | 否 | 业务动作标识（如 `"backup"`、`"restore"`） |
| `target_resource` | `varchar(512)` | 否 | 目标资源规范名（同时用于 `request_id` 幂等一致性比对） |
| `progress_percent` | `int32` | 是 | 可选 `0..100` |
| `stage` | `varchar(128)` | 否 | 当前阶段标识 |
| `attributes` | `jsonb / json` | 否 | 附加键值属性 `map[string]string` |
| `cancel_requested` | `bool` | 否 | 默认 `false` |
| `error_json` | `jsonb / json` | 是 | 失败时持久化的 `OperationError` JSON |
| `create_time` | `timestamptz` | 否 | 创建时间 |
| `update_time` | `timestamptz` | 否 | 最近更新时间（供 15s 滞留补投巡检） |
| `start_time` | `timestamptz` | 是 | 首次进入 `RUNNING` 时间 |
| `end_time` | `timestamptz` | 是 | 进入终态时间（供排序与可选 TTL 终态清理） |

索引：`(scope, verb, request_id)` 唯一索引、`(scope, create_time, id)`、`(scope, state, create_time)`、`(scope, target_resource, create_time)`、`(state, update_time)`、`(state, end_time)`。

### 2.4 `infra/lro` 核心公开面与运行流转

1. **统一入口 `*lro.Manager`**：
   - `NewManager(db *sql.DB, queue *infraasynq.Client, opts ...ManagerOption) (*Manager, error)`（可选 `WithRetention(d)` 默认 `0` 永久保留、`WithDialect(dialect.Postgres|dialect.SQLite)`、测试无 Redis 时自动回退进程内广播）；
   - `(m *Manager) ServerOptions() []asynqserver.ServerOption`：将 15s 滞留 `PENDING` 补投巡检与（`retention > 0` 时的）定期终态清理直接注册为 `transport/server/asynq` 的周期任务，零独立后台协程；
   - `WithWorker[P any](m *Manager, taskType string, fn func(context.Context, *WorkContext, P) error, opts ...WorkerOption) asynqserver.ServerOption`（可选 `WithWorkerQueue`、`WithWorkerMaxRetry` 默认 `3`）；
   - `(m *Manager) NewHandler(mode PatternMode) *Handler`：暴露 `GetOperation`、`ListOperations`、`CancelOperation`、`WatchOperation`。
2. **对齐 Ent `sql/execquery` 的事务发起接口**：
   - `type SQLExecutor interface { ExecContext(context.Context, string, ...any) (sql.Result, error); QueryContext(context.Context, string, ...any) (*sql.Rows, error) }`——直接兼容 `*sql.DB`、`*sql.Tx` 以及开启 `--feature=sql/execquery` 的 `*ent.Client` / `*ent.Tx`；
   - `Start[P any](ctx context.Context, m *Manager, params StartParams[P]) (*lrov1.Operation, error)`（非事务一步落库并入队）；
   - `CreateTx[P any](ctx context.Context, m *Manager, tx SQLExecutor, params StartParams[P]) (*lrov1.Operation, func(), error)`（业务事务内落库，返回提交后调用的无参幂等 `dispatch()` 闭包；极端崩溃漏调时由 15s 补投巡检以相同 `TaskID(opID)` 自动自愈）。
3. **Worker 状态流转与两段式取消**：
   - `*WorkContext` 仅公开 `OperationID() string` 与 `ReportProgress(ctx, stage, percent, attrs) error`；
   - Worker 返回 `nil` -> 落库 `SUCCEEDED`（`progress=100`、清空 `payload`）并广播；返回 `infraasynq.Snooze(d)` -> 保持同一 `TaskID(opID)` 免扣重试延期复查；因取消导致 `ctx.Err() != nil` -> 落库 `CANCELLED` 并返回 `asynq.RevokeTask`；返回 `infraasynq.Terminal(err)` 或 `asynq.GetRetryCount(ctx) >= maxRetry` -> 通过 `kerrors.FromError(err)` 提取 `OperationError` 落库 `FAILED`、广播并返回 `asynq.RevokeTask`；
   - `CancelOperation`：`PENDING` 直接 `DeleteTask` + 条件更新 `CANCELLED`；`RUNNING` 更新 `cancel_requested = true` 并广播，依次调用 `CancelProcessing(opID)`（中断活跃执行）与 `RunTask(queue, opID)`（立即唤醒处于 `Snooze`/退避休眠中的任务完成外部资源清理后落库 `CANCELLED`）。
4. **`ListOperations` 与 `WatchOperation`（SSE）**：
   - `ListOperations` 经 `entgo.io/ent/dialect/sql` 行扫描适配直接复用 `crud.ResourcePlan[*lrov1.Operation]` + `entcrud.ListFields` + `entcrud.List`；
   - `WatchOperation` 采用 Subscribe-before-Check 订阅 `plateau:lro:<namespace>:op:<id>` Redis Pub/Sub，先推当前快照，终态即关流，运行中实时推送进度变更（辅以 10s 低频 DB 兜底复查）。

### 2.5 前端 `@horonlee/plateau-utils/lro`

- `buf.typescript.gen.yaml` 向 `web/packages/plateau-utils/src/gen` 直接生成 `plateau.lro.v1` 消息与 `LroErrorReason`（消除与 `@plateau/api` 的循环依赖），`classifyApiError` 同步识别 `lroReason` / `isLroError`；
- `./lro` 仅导出 3 个函数：`isTerminalOperation(op)`、`operationErrorToApiError(error, context?)`、`watchOperation(openStream, request, options?)`。

---

## 3. 未来批处理（Batch Processing）无损演进路径

平台异步批处理分为两类截然不同的业务形态，当前极简设计对两类形态均保持 **100% 向后兼容、零破坏增量演进**：

1. **形态 A — 后台高频小事件微批合并（`asynq.Group` Coalescing，第一层短任务）**：
   - **典型场景**：告警邮件/Webhook 防轰炸合并（5 秒内同一项目的 30 条告警合并为 1 封汇总通知）、计费用量采样批量刷库、搜索索引/权限元组批量同步、高频配置变更防抖重算。
   - **扩展方式**：`infra/asynq.Enqueue` 已原生支持传入 `asynq.Group("...")`，`transport/server/asynq` 已暴露 `WithConfig(func(*asynq.Config))`；未来首个真实消费服务落地时，仅需在 `transport/server/asynq` 纯增量补一个约 40 行的 `WithBatchHandler[P]` `ServerOption`，现有 API 零改动。
2. **形态 B — 用户发起的批量长耗时操作（Batch LRO，第二层长任务）**：
   - **场景 1（单 `Operation` 托管 N 个子目标，如批量删除镜像版本、批量迁移实例）**：**现成零改动直接支持**——Payload `P` 携带目标列表，Worker 分批处理并通过 `wc.ReportProgress(ctx, "processing", 40, map[string]string{"total": "50", "succeeded": "20", "failed": "0"})` 实时经 SSE 推送子项计数，耗时较长时还可每批 `return asynq.Snooze(0)` 分片续跑。
   - **场景 2（超大规模并行分片 Fan-out 子任务汇总）或场景 3（多租户并发 LRO 底层共享一次上游 Batch API 调用）**：未来仅需在 `infra/lro` 内部增量补充 Redis 原子子任务计数器或 `WithBatchWorker[P]`，`plateau.lro.v1.Operation` Proto、`operations` 表结构与前端 `watchOperation` 均无需任何破坏性变更。

---

## 4. 兼容性、运维与回滚考量

- 既有 `infra/entgo/tx.go`、`infra/redis`、`crud`、`infra/entgo/crud` 与全部现有业务微服务保持零破坏性变更；
- 回滚路径：所有运行时实现均位于新建包，若需回退，还原 `cmd/protoc-gen-plateau-crud/validate.go`、`buf.typescript.gen.yaml`、`web/packages/plateau-utils/package.json` 并重跑 `just gen` 即可无损恢复。
