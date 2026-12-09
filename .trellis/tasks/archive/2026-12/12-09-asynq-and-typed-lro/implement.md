# 实施执行计划：平台共享分布式任务队列与零 Any 强类型 LRO 底座（精简版）

## 1. 有序实施清单

### 阶段一：LRO Proto 契约、CRUD 插件异步豁免更新与生成链路

- [x] **1.1 GitNexus 影响面分析（编辑既有函数前必做）**
  - 对 `cmd/protoc-gen-plateau-crud/validate.go` 中的 `validateStandardMethod` 执行 GitNexus `impact({target: "validateStandardMethod", direction: "upstream", repo: "plateau"})`，确认调用链与回归测试范围。
- [x] **1.2 新增第二层 LRO 契约与错误枚举（不设第一层 YAML 配置 Proto）**
  - 新建 `proto/plateau/lro/v1/errors.proto`（`LroErrorReason`：`OPERATION_NOT_FOUND` `404`、`REQUEST_ID_CONFLICT` `409`、`INVALID_OPERATION_SCOPE` `400`）。
  - 新建 `proto/plateau/lro/v1/operation.proto`（多模式 `Operation` 资源、`OperationState`、`OperationError` 及正交的 `GetOperationRequest`、`ListOperationsRequest` / `ListOperationsResponse`、`CancelOperationRequest`、`WatchOperationRequest`，全程零 `google.protobuf.Any` 且不含 `WaitOperation`）。
- [x] **1.3 更新 `protoc-gen-plateau-crud` 异步返回豁免与 `buf.typescript.gen.yaml`**
  - 修改 `cmd/protoc-gen-plateau-crud/{validate,main_test}.go`：将 `lroOperationFullName` 常量设为 `"plateau.lro.v1.Operation"`，并在异步 `Create<R>` / `Update<R>` / `Delete<R>` 下完整保留请求字段与资源生命周期校验。
  - 修改 `buf.typescript.gen.yaml`：在输出至 `web/packages/plateau-utils/src/gen` 的 `types` 白名单中加入 `plateau.lro.v1` 相关类型与 `plateau.lro.v1.LroErrorReason`。
  - 运行 `just fmt-proto-check`、`go test -race ./cmd/protoc-gen-plateau-crud/...`、`just gen` 与 `GOWORK=off just gen-check`。

### 阶段二：第一层极简分布式任务队列（`infra/asynq` + `transport/server/asynq`）

- [x] **2.1 引入 `github.com/hibiken/asynq` 依赖**
  - 在根 `go.mod` 引入 `github.com/hibiken/asynq`（保持 `CGO_ENABLED=0` 兼容，复用既有 `go-redis/v9`）。
- [x] **2.2 实现 `infra/asynq`**
  - 双模透明编解码（`proto.Message` 优先二进制 `proto.Marshal` / `proto.Unmarshal`，普通 Go 结构体自动回退 `encoding/json`）。
  - 队列命名空间强隔离 `QueueName(logical)` -> `<namespace>:<logical>`（拦截空命名空间、空白字符及 `{` / `}`）。
  - 基于 `asynq.NewClientFromRedisClient` + `asynq.NewInspectorFromRedisClient` 封装 `*Client`（不关闭外部 `redis.UniversalClient`）：提供直通原生 `asynq.Option` 并返回原生 `*asynq.TaskInfo` 的泛型 `Enqueue[P]`、直通原生 `Inspector()`，以及跨两层复用的 `Snooze(delay)` 与 `Terminal(err)`。
- [x] **2.3 实现 `transport/server/asynq`**
  - 基于 `asynq.NewServerFromRedisClient` + `asynq.NewSchedulerFromRedisClient` 实现标准 Kratos `transport.Server`（`Start` / `Stop` 优雅排空）。
  - 实现声明式泛型 `WithHandler[P]`、`WithPeriodicTask[P]`（直接委托 `Scheduler.Register` 支持同 `taskType` 多次注册，自动推导默认 `asynq.Unique` 多副本防重窗口）以及 `WithConcurrency`、`WithQueues`、`WithShutdownTimeout`、`WithLogger`、`WithConfig(func(*asynq.Config))`。
  - 内置 `Snooze` 免扣重试集成（`IsFailure` + `RetryDelayFunc` + 底层 `MaxRetry+1` 保护）、OTel Tracing、结构化 slog 与 Panic Recovery。
  - 编写基于 `miniredis/v2` 的 `-race` 单元测试覆盖全部 AC2 场景。

### 阶段三：第二层零 Any 强类型 LRO 底座（`infra/lro/ent` + `infra/lro`）

- [x] **3.1 实现 `infra/lro/ent` 17 列精简 `OperationMixin`**
  - 定义 `OperationMixin`（固定 `operations` 表名、17 个核心列、`(scope, verb, request_id)` 唯一索引及列表/巡检索引）。
- [x] **3.2 实现 `infra/lro` 存储、CRUD 查询复用与实时通知器**
  - 定义对齐 Ent `sql/execquery` 与 `database/sql` 的 `SQLExecutor`（`ExecContext` + `QueryContext`），实现跨 PG / SQLite 持久化读写；终态自动清空 `payload` 字节列。
  - 实现轻量 `EntListQuery` 行扫描适配，100% 复用 `crud.MustBuildResourcePlan[*lrov1.Operation]` + `entcrud.NewListFields` + `entcrud.List` + `mapper.ResourceMapper` 完成 `ListOperations`（绑定 `scope` 过滤与游标指纹）。
  - 直接复用 `infra/asynq.Client` 持有的 `redis.UniversalClient` 实现 Pub/Sub 进度/终态通知器（无 Redis 纯本地单测自动回退内存订阅广播）。
- [x] **3.3 实现 `*lro.Manager`、`*WorkContext` 与共享 `Handler`**
  - 实现 `NewManager`、`ServerOptions()`（将 15s 滞留 `PENDING` 补投巡检与可选非零 `retention` 终态清理直接挂入 `transport/server/asynq`）、`Start[P]` 与 `CreateTx[P]`（含 `(scope, verb, request_id)` 幂等重放与异目标 `409 REQUEST_ID_CONFLICT`）。
  - 实现 `WithWorker[P]`、`*WorkContext`（仅公开 `OperationID` 与 `ReportProgress`）、复用 `infraasynq.Snooze` / `infraasynq.Terminal` -> Kratos `OperationError` 映射以及两段式协作取消（`PENDING` 直接 `DeleteTask` 落 `CANCELLED`；`RUNNING` 标记 `cancel_requested` + `CancelProcessing` + `RunTask` 立即唤醒休眠任务清理后落 `CANCELLED`）。
  - 实现后端中立 `Handler`（支持三种资源路径模式：`GetOperation`、`ListOperations`、`CancelOperation`、Subscribe-before-Check 防丢帧 SSE `WatchOperation`）。
  - 编写 SQLite + `miniredis/v2` `-race` 集成测试覆盖全部 AC3、AC4 场景。

### 阶段四：前端 `@horonlee/plateau-utils/lro` 与规范文档同步

- [x] **4.1 扩展 `@horonlee/plateau-utils` 错误分类与精简 `./lro` 子路径**
  - 在 `web/packages/plateau-utils/src/client/errors.ts` 接入生成的 `isLroErrorReason` / `LroErrorReason`。
  - 新建 `web/packages/plateau-utils/src/lro/index.ts` 并在 `web/packages/plateau-utils/package.json` `exports` 中新增 `"./lro"`：仅公开 `isTerminalOperation`、`operationErrorToApiError` 与 `watchOperation`（封装 SSE 流并在终态自动关流）。
  - 在 `web/packages/plateau-utils/test/` 新增单元测试覆盖 SSE 流进度与终态闭合、异常分类与 `OperationError` 转换。
- [x] **4.2 代码去重巡检与文档沉淀**
  - 全量巡检新增 Go / TS 代码：合并可复用私有辅助函数，清理无意义的接收者 `nil` 判空、`ctx == nil` 判空与空切片多余包装，确认无仅为单测暴露的冗余私有方法或变量。
  - 同步更新 `.trellis/spec/plateau/infra/`（新增 `asynq.md` 与 `lro.md` 并更新 `index.md`）、`.trellis/spec/plateau/codegen/cmd.md`、`.trellis/spec/api/proto/contracts.md`、`.trellis/spec/web/plateau-utils/index.md` 及根 `AGENTS.md` 目录说明。
  - 提交前运行 GitNexus `detect_changes({scope: "all", repo: "plateau"})` 完成图变更校验。

---

## 2. 验证命令清单

```bash
# Proto 格式与全仓代码生成无漂移校验
just fmt-proto-check
just gen
GOWORK=off just gen-check

# Go 生产无 CGO 编译门禁、静态检查与竞态单测
CGO_ENABLED=0 go build ./...
GOWORK=off go test -race -count=1 ./cmd/protoc-gen-plateau-crud/... ./infra/asynq/... ./transport/server/asynq/... ./infra/lro/...
GOWORK=off just lint
GOWORK=off just test

# 前端工具包与全仓 Web 校验
pnpm --filter @horonlee/plateau-utils test
pnpm --filter @horonlee/plateau-utils run typecheck
pnpm --filter @horonlee/plateau-utils pack --dry-run
just web::lint
just web::test
just web::build
```

---

## 3. 风险文件与回滚点

1. **`cmd/protoc-gen-plateau-crud/validate.go`**：编辑前先执行 GitNexus `impact` 分析，并同步更新 `validate_test.go` 中的异步返回类型断言。
2. **`buf.typescript.gen.yaml` 与 `web/packages/plateau-utils/package.json`**：新增 `src/gen/plateau/lro/v1/*` 与 `./lro` 导出后，跑通 `pnpm --filter @horonlee/plateau-utils build` 与 `just web::build` 验证根 workspace 与独立 `app/admin/web` 零循环依赖、产物路径一致。
3. **`go.mod` / `go.sum` 新增 `github.com/hibiken/asynq`**：通过 `CGO_ENABLED=0 go build ./...` 验证纯 Go 编译门禁。

---

## 4. `task.py start` 前置复核项

- [x] `prd.md` 已按 7 项精简决策完成收敛重写，无悬空待决问题、无重复段落。
- [x] `design.md` 与 `implement.md` 已同步至最小公开面契约，并记录批处理无损扩展路径。
- [x] `implement.jsonl` 与 `check.jsonl` 已填入真实 `.trellis/spec/` 与 `research/` 上下文条目。
- [x] 已向用户展示更新后的最终规划摘要，并在下一条用户回复中获得明确实施批准。
