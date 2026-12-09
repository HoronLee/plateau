# 平台共享分布式任务队列与零 Any 强类型 LRO 底座（Asynq + LRO）

## Goal

围绕路线图阶段二任务 2.5（`.trellis/tasks/12-04-cloud-platform-roadmap/prd.md:90-93`），在 `plateau` 公共脚手架层以最小公开面构建正交分层的分布式任务队列与零 `Any` 强类型异步长任务（LRO）底座：

1. **第一层（通用分布式任务队列）**：基于 100% MIT 开源的 `hibiken/asynq` 直接复用现有 `infra/redis`（`go-redis/v9`，零新增 YAML 配置段），提供极简的 `infra/asynq` 入队客户端（直接透传原生 `asynq.Option` 与 `*asynq.Inspector`）和 `transport/server/asynq` Kratos `transport.Server`（声明式单任务、周期定时 Cron 及原生 `asynq.Config` 扩展口）；
2. **第二层（可追踪长耗时操作 LRO）**：在第一层队列之上构建零 `google.protobuf.Any` 的 `plateau.lro.v1.Operation` 契约、`infra/lro/ent` `OperationMixin`（17 列精简模型）、`infra/lro` `Manager` / `Handler` 与 `@horonlee/plateau-utils/lro` 前端辅助，提供长任务持久化追踪、协作式取消、长期历史查询与 SSE 实时订阅（正交的 `Get` / `List` / `Cancel` / `Watch` 四方法）。

## Background & Confirmed Facts

1. **模块职责与既有对称架构**：
   - 依循 `.trellis/spec/servora/framework/providers.md:3-5`，母框架 `../servora` 微内核保持零 Redis / 数据库驱动依赖；队列客户端与入站 `transport.Server` 落位于 `plateau` 根模块，对称既有 `infra/kafka` + `transport/server/kafka/server.go:29-53` 以及 `infra/redis/redis.go:1,80-88`（不重复包裹第三方 SDK 内置选项与方法，不自建非连接型 YAML 配置 Proto）。
   - `go.mod:36,55,66` 已引入 `github.com/redis/go-redis/v9`、`github.com/alicebob/miniredis/v2` 与 `go.uber.org/automaxprocs`（兼容 `CGO_ENABLED=0` 生产构建门禁）；`hibiken/asynq` 原生 `New{Client,Server,Inspector,Scheduler}FromRedisClient` 直接借用 `redis.UniversalClient` 而不接管其关闭生命周期，且原生 `asynq.Option` 已公开 `.Type()` / `.Value()`，`Scheduler.Register` 原生按独立 UUID 支持同一 `taskType` 挂载多条周期任务。
2. **既有事务、Schema 复用、代码生成与流式传输条件**：
   - `infra/entgo/tx.go:12-52`（`InTx` / `ForUpdate`）保持向后兼容；Ent 开启内置 `--feature=sql/execquery` 后在 `*ent.Client` 与 `*ent.Tx` 上原生暴露 `ExecContext` 与 `QueryContext`（与 `database/sql` `*sql.DB` / `*sql.Tx` 一致）；`infra/entgo/mixin/http_session.go:16-34` 已确立「共享 Ent Mixin 建表 + 共享运行时基于标准 SQL 接口读写且零导入下游私有 `internal/data/ent`」范式。
   - Kratos `protoc-gen-go-http/v3`（`NewServerSentEventServerStream`）、`protoc-gen-typescript-http`（`ServerStream<T>`）与 `web/packages/plateau-utils/src/client/sse.ts:61-113` 已原生打通服务端流 SSE，无需保留 Google 早期为兼容无流式 REST 而设计的 `WaitOperation` 长轮询。
   - `cmd/protoc-gen-plateau-crud/generate_go.go:94-153` 原生已支持多模式 `google.api.resource` 代码生成；仅 `cmd/protoc-gen-plateau-crud/validate.go:84-86,124,150,168` 将标准 `Create<R>` / `Update<R>` / `Delete<R>` 的异步返回豁免硬编码为 `"google.longrunning.Operation"`（全仓当前零业务 `.proto` 使用）。
   - `api/gen/package.json:24` 中 `@plateau/api` 已单向依赖 `@horonlee/plateau-utils`；`buf.typescript.gen.yaml:19-32` 支持按 `types` 白名单向 `web/packages/plateau-utils/src/gen` 直接生成公共 Proto TS 类型与错误守卫以避免循环依赖。

## Requirements

1. **R1 — 第一层：极简通用分布式任务队列（`infra/asynq` + `transport/server/asynq`，零新增 YAML 配置 Proto）**：
   - **代码级命名空间隔离与原生选项直通**：`infra/asynq.NewClient(rdb, namespace, opts...)` 以代码级必填 `namespace` 强制将所有逻辑队列名格式化为 `<namespace>:<queue>`（空队列名归一为 `"default"`，拒绝空白字符及 `{`、`}`）；泛型 `Enqueue[P](ctx, cli, taskType, payload, opts ...asynq.Option) (*asynq.TaskInfo, error)` 直接接收原生 `asynq.Option` 并返回原生 `*asynq.TaskInfo`，仅在内部改写 `asynq.QueueOpt` 注入命名空间前缀与默认短期完成态保留时长（默认 `1h`），并通过 `cli.Inspector()` 直接暴露原生 `*asynq.Inspector`（零代理包装）。
   - **双模透明编解码与共享错误控制**：当载荷类型 `P` 实现 `proto.Message` 时自动采用 `proto.Marshal` / `proto.Unmarshal` 二进制编码，普通 Go 结构体自动回退 `encoding/json`；在 `infra/asynq` 统一提供跨两层复用的免扣重试延期 `Snooze(delay)` 与免重试失败标记 `Terminal(err)`（内部合并 `asynq.SkipRetry`）。
   - **声明式 Kratos `transport.Server`**：`transport/server/asynq.NewServer(rdb, namespace, opts...)` 实现 `Start` / `Stop` 优雅排空（并发度默认复用 `automaxprocs` 下的 `runtime.NumCPU()`，停机超时默认 `15s`），支持 `WithHandler[P]`、`WithPeriodicTask[P](cronSpec, taskType, payload, opts ...asynq.Option)`（支持同 `taskType` 多条注册并默认按 Cron 步长注入 `asynq.Unique` 多副本防重窗口）、`WithConcurrency`、`WithQueues`、`WithShutdownTimeout`、`WithLogger` 及原生 `WithConfig(func(*asynq.Config))` 扩展口，统一内置 `Snooze` 免扣重试处理、OTel Tracing、结构化日志与 Panic Recovery。
2. **R2 — 第二层：零 `Any` 强类型 `plateau.lro.v1` 契约与 CRUD 生成器衔接**：
   - 新增 `proto/plateau/lro/v1/operation.proto` 与 `proto/plateau/lro/v1/errors.proto`（`package plateau.lro.v1`），定义彻底不含 `google.protobuf.Any` 与 `google.rpc.Status` 的 `Operation` 资源及 `LroErrorReason` 枚举：
     - 多模式 `google.api.resource` 模板：同时支持 `projects/{project}/locations/{location}/operations/{operation}`、`projects/{project}/operations/{operation}` 与 `operations/{operation}` 三种路径形态；
     - 强类型核心字段：五态枚举 `OperationState`（`PENDING`、`RUNNING`、`SUCCEEDED`、`FAILED`、`CANCELLED`）、`verb`、`target_resource`、可选 `progress_percent`（`0..100`）、`stage`、`map<string, string> attributes`、`bool cancel_requested`、`create_time`、`start_time`、`end_time`，以及直接对齐平台 Kratos 错误契约的 `OperationError`（`code`、`reason`、`message`、`metadata`）；
     - 四个正交操作请求与响应消息（不含 `WaitOperation`）：`GetOperationRequest`、`ListOperationsRequest` / `ListOperationsResponse`（遵循 AIP-158/160 分页与过滤，含 `include_total` 与 `skip`）、`CancelOperationRequest` 与 `WatchOperationRequest`。
   - 更新 `cmd/protoc-gen-plateau-crud/validate.go`：将标准 `Create<R>` / `Update<R>` / `Delete<R>` 的异步返回类型豁免更新为 `const lroOperationFullName = "plateau.lro.v1.Operation"`，同时完整保留异步 CRUD 方法的请求入参与资源字段生命周期校验。
3. **R3 — PostgreSQL 持久化真相源（`infra/lro/ent` `OperationMixin`）、双层保留策略与自愈补投**：
   - 在 `infra/lro/ent` 提供 17 列精简 `OperationMixin`（不冗余落库 `request_hash`、`max_retries`、`retried`、`queue`），统一 `operations` 表字段、`scope` 隔离列、`(scope, verb, request_id)` 唯一索引（命中相同非空 `request_id` 时比对 `target_resource`，一致则幂等重放，不一致返回 `409 REQUEST_ID_CONFLICT`）及列表过滤排序索引。
   - **双层保留期分离**：PostgreSQL `operations` 表默认永久保留（`retention = 0` 默认不自动物理删除终态记录，终态自动清空 `payload` 字节列节省空间），同时支持 `lro.WithRetention(d)` 按需开启定期终态清理；Redis 中的 Asynq 已完成任务状态在短暂保留窗口（默认 `1h`）后自动过期释放内存。
   - **事务落库 + 即时入队 + 15s 周期自愈**：`lro.SQLExecutor` 定义为 `{ ExecContext; QueryContext }`（同时兼容 `*sql.DB`、`*sql.Tx` 及开启 `sql/execquery` 的 `*ent.Client` / `*ent.Tx`）；提供一步发起的 `lro.Start[P]` 与事务内落库返回提交后触发闭包的 `lro.CreateTx[P]`（以确定性 `asynq.TaskID(operationID)` 入队），并由 `Manager.ServerOptions()` 向 `transport/server/asynq` 注册 15s 滞留 `PENDING` 自愈补投任务与可选保留期清理任务，不额外自建后台协程生命周期。
4. **R4 — `Manager`、`*WorkContext` 状态机与两段式协作取消（`infra/lro`）**：
   - 统一由 `lro.NewManager(db, asynqClient, opts...)` 构造（直接复用 `asynqClient` 内的 Redis 连接进行 Pub/Sub），通过 `lro.WithWorker[P](mgr, taskType, fn, opts...)` 生成 `transport/server/asynq.ServerOption`；
   - `*WorkContext` 仅暴露 `OperationID()` 与 `ReportProgress(ctx, stage, percent, attrs)`；Worker 直接复用第一层 `asynq.Snooze(delay)`（免扣重试并保持同一 `TaskID(operationID)` 延期复查）与 `asynq.Terminal(err)`（或重试耗尽时自动通过 Kratos `errors.FromError(err)` 提取 `OperationError` 落库 `FAILED` 并广播终态）；
   - `CancelOperation` 采用两段式协作取消：对 `PENDING` 尚未启动的任务直接调用 `Inspector().DeleteTask` 并原子更新为 `CANCELLED`；对 `RUNNING` 任务落库 `cancel_requested = true`、调用 `CancelProcessing` 打断活跃 Worker `ctx` 并调用 `RunTask` 立即唤醒处于 `Snooze`/退避休眠中的任务执行收尾清理，待 Worker 退出后正式落为 `CANCELLED`；对终态任务幂等返回当前状态。
5. **R5 — 复用平台 CRUD 的共享 `Handler` 与 Redis Pub/Sub SSE `WatchOperation`**：
   - `mgr.NewHandler(patternMode)` 返回后端中立的 `*lro.Handler`（实现 `GetOperation`、`ListOperations`、`CancelOperation`、`WatchOperation`），其中 `ListOperations` 基于 `entgo.io/ent/dialect/sql` 行扫描适配直接复用 `crud.ResourcePlan[*lrov1.Operation]` + `entcrud.ListFields` + `entcrud.List`，开放 `state`、`verb`、`target_resource`、`stage`、`progress_percent`、`cancel_requested`、`create_time`、`start_time`、`end_time` 过滤排序并与全仓共用防篡改 `page_token` 与 `scope` 指纹隔离。
   - `WatchOperation` 采用 Subscribe-before-Check 顺序订阅 Redis Pub/Sub 进度与终态通知（无 Redis 纯本地单测自动回退内存广播），通过服务端流（HTTP SSE）实时推送最新 `Operation` 直至进入终态后正常关流。
6. **R6 — 前端 `@horonlee/plateau-utils/lro` 精简导出与开发规范沉淀**：
   - 在 `buf.typescript.gen.yaml` 将 `plateau.lro.v1` 加入 `web/packages/plateau-utils/src/gen` 生成列表，使 `classifyApiError` 支持 `LroErrorReason`，并在新增导出的 `./lro` 子路径仅公开 3 个正交函数：`isTerminalOperation`、`operationErrorToApiError`、`watchOperation`。
   - 在 `.trellis/spec/` 同步更新 `plateau/infra`、`plateau/codegen`、`api/proto` 与 `web/plateau-utils` 规范及 `AGENTS.md` 目录说明。

## Out of Scope

- 引入 `riverqueue/river` 或任何带商业 Pro 付费锁定的任务队列框架。
- 新增 `proto/plateau/infra/asynq/v1/config.proto` YAML 配置段、自定义 `protoc` 插件或自定义 Proto Option 注解。
- 在无业务调用方前预埋自定义多任务类型批量聚合信封 `WithBatchHandler`、运行期动态增删定时任务接口或一元长轮询 `WaitOperation`。
- 在母框架 `../servora` 中引入 `go-redis` 或 `asynq` 依赖。
- 具体业务服务（如 `cloudrun`、`cloudsql`、`identity`）的业务功能接入改造及独立队列管理后台 UI。

## Acceptance Criteria

- [x] AC1：`proto/plateau/lro/v1/operation.proto` 与 `proto/plateau/lro/v1/errors.proto` 通过 `just fmt-proto-check`、`just gen` 与 `GOWORK=off just gen-check`，生成物中零 `google.protobuf.Any` 引用且不含冗余 `WaitOperation`；`protoc-gen-plateau-crud` 单测验证标准 `Create/Update/Delete` 支持返回 `plateau.lro.v1.Operation` 并拒绝 `google.longrunning.Operation`。
- [x] AC2：`infra/asynq` 与 `transport/server/asynq` 通过 `-race` 竞态测试（基于 `miniredis/v2`），验证 Proto/JSON 双模编解码、`<namespace>:<queue>` 队列隔离、原生 `asynq.Option` 直通、单条强类型任务执行、免扣重试 `Snooze(delay)` 与 `Terminal(err)`、多条同 `taskType` 声明式周期任务独立触发与 `Unique` 防重、运行中任务 `context.Context` 取消、`WithConfig` 原生配置扩展及 `Stop` 优雅停机。
- [x] AC3：`infra/lro/ent` 17 列 `OperationMixin` 与 `infra/lro.Manager` 通过 SQLite + `miniredis` `-race` 集成测试，覆盖三种资源路径模板与 `scope` 越权隔离、`ListOperations` AIP-160 过滤/排序/游标分页、`(scope, verb, request_id)` 幂等重放与异目标 `409` 冲突、模拟丢投后的 15s 周期补投自愈、`MaxRetry=0` 与 `MaxRetry>0` 下的 `Snooze` 延期复查、重试耗尽或 `Terminal(err)` 落 `FAILED`（携带完整 Kratos `OperationError` 且清空 `payload`）以及默认 `retention = 0` 永久保留历史与非零 `retention` 定期终态清理。
- [x] AC4：端到端验证两段式协作取消（`PENDING` 即时取消、`RUNNING` 活跃执行及 `Snooze` 休眠态即时唤醒清理后转 `CANCELLED`、终态幂等）以及跨实例 Redis Pub/Sub 唤醒 `WatchOperation`（SSE 流实时收到进度帧并在终态自动闭合）。
- [x] AC5：`pnpm --filter @horonlee/plateau-utils test`、`typecheck`、`pack --dry-run` 与 `just web::{lint,test,build}` 全部通过，验证 `classifyApiError` 识别 `LroErrorReason` 且 `./lro` 的 `isTerminalOperation`、`operationErrorToApiError`、`watchOperation` 行为正确。
- [x] AC6：全仓 `CGO_ENABLED=0 go build ./...`、`GOWORK=off just lint`、`GOWORK=off just test` 零错误通过，`.trellis/spec/` 与 `AGENTS.md` 文档同步无断链。
