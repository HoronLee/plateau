# Cloud Run 日志与部署诊断组件精简重构实施指南

> **执行打卡规程**：每完成一项修改、校验或集群验证，必须立即回写本文件将对应 `- [ ]` 勾选为 `- [x]`，严禁批量跳步或事后补勾，防止实施偏移。

## 0. 执行前置约定（实施前必读）

1. **规范冲突处理原则**：
   - 本任务明确替代 `12-13-cloudrun-deployment-diagnostics` 中关于常驻部署观察器（`RevisionObserver`）、历史快照/事件持久化、实例归属表、缺口统计（`LogGap`）与异步物理删除的技术决策。既有 `.trellis/spec/` 文档与本任务冲突时，以本任务文档为准，并在阶段 6 同步更新规范文档。
2. **保留既有未提交变更为重构起点 & 严守 0.x 极简原则**：
   - 当前 `plateau` 工作区保留了原任务的未提交改动，**严禁执行全仓 `git checkout -- .` 或 `git clean -fd`**，所有删减与重写均按下方阶段定点执行。
   - `v1.0` 发布前**严禁使用 Proto `reserved`**：直接删除废弃字段、整理连续字段号并同步修改消费代码；不为假想旧客户端保留冗余入参（直接删除 `WatchRevisionLogsRequest.pod_name`），也不为切换前采集的旧开发日志提供回填、双读或兼容层。
3. **双仓本地联调约定（零 Dockerfile 改造）**：
   - 使用 Tilt 启动平台依赖中间件与后端微服务（`Tiltfile` 在宿主机交叉编译 Go 二进制，自动通过父目录 `../go.work` 消费本地 `../servora` Go 改动）。
   - 前端直接在宿主机执行 `just web::console::dev`（即 `pnpm dev`，监听 `:20042`；若 Tilt 中启用了 `console-web` 端口映射可先停掉该前端资源避免端口冲突），通过父目录 `../pnpm-workspace.yaml` 与 `app/console/web/vite.config.ts` 代理直连本地后端（`:20050` / `:20030` / `:20000`）消费本地 `@servora/proto-utils` 构建产物。无需提前发版、无需临时包仓库、无需改动生产 Dockerfile。
4. **GitNexus 强制规程**：
   - 修改或删除 `plateau` 与 `../servora` 中任何既有函数、方法、类型前，必须先执行 `impact` 上游影响分析；遇到 `risk: UNKNOWN` 必须辅以全文检索确认零遗漏调用方。
   - 全部阶段完成后，必须在 `plateau` 与 `../servora` **两个仓库**分别执行 `detect-changes` 图谱变更检查。
5. **代码生成顺序约束（避免编译依赖倒置）**：
   - `just gen` 会连带执行 `wire` 与 `gen-ent`，在手写代码尚未同步完已删除的 Proto/Ent 符号前直接运行 `just gen` 会编译失败。必须严格遵循：**阶段 3 仅执行 `just api` -> 阶段 4 先删废弃 Schema 执行 `just service::cloudrun::gen-ent` -> 完成 CloudRun 手写代码重构 -> 最后执行 `just service::cloudrun::wire` 与 `just service::cloudrun::openapi`**。

---

## 阶段 1：`deploy/k8s/otel/` 独立采集部署与两项集群开工验证

### 1.1 清单与配置修改

- [x] 新建 `deploy/k8s/otel/rbac.yaml`：定义 `ServiceAccount`（`otel-application-logs`，`namespace: plateau`）、只读 `ClusterRole`（`apiGroups: [""]`，`resources: ["pods"]`，`verbs: ["get", "list", "watch"]`）与 `ClusterRoleBinding`。
- [x] 新建 `deploy/k8s/otel/daemonset.yaml` 并删除 `deploy/k8s/infra/otel-application-logs.yaml`：配置 `serviceAccountName: otel-application-logs`（移除 `automountServiceAccountToken: false`），通过 Downward API 注入 `K8S_NODE_NAME`（`spec.nodeName`）。
- [x] 新建 `deploy/k8s/otel/configs/otel-application-logs.yaml` 并删除 `deploy/k8s/infra/configs/otel-application-logs.yaml`：
  - 保留 `file_log`（显式白名单 `include: ["/var/log/pods/${env:WORKLOAD_NAMESPACE}_*/user-container/*.log"]`、`preserve_leading_whitespaces: true`、`preserve_trailing_whitespaces: true`、`storage: file_storage`、`container` operator）；
  - 新增最小化 `k8sattributes` processor（`filter.node_from_env_var: K8S_NODE_NAME`；按 `k8s.pod.uid` 关联；仅声明提取 Pod label `serving.knative.dev/revisionUID` 至 `plateau.workload.uid`，不预加未经实证的等待项）；
  - 删除 `connectors`（`routing`、`failover`）、`log_dedup`、`transform/drop`、`transform/gap`、`clickhouse/gaps` 与多余子管道，合并为单一 `logs` 管道（`memory_limiter` -> `k8sattributes` -> `batch/window` -> `groupbyattrs` -> `transform` 注入 `k8s.cluster.uid`、剥离 Docker 尾随 `\r?\n`、按 1s 窗口统计实例行数/字节数、生成 `log.record.uid = UUID()` 并仅保留 `log.iostream` + `log.record.uid` -> `filter` 静默丢弃缺失 `plateau.workload.uid` 或超限记录）与单一 `clickhouse` exporter（`ttl: 168h`，`file_storage` 持久队列）。
- [x] 新建 `deploy/k8s/otel/kustomization.yaml`，并更新 `deploy/k8s/infra/kustomization.yaml`（移除旧采集器资源）与 `deploy/k8s/overlays/local/kustomization.yaml`（引入 `../../otel`）。
- [x] 更新 `deploy/k8s/knative/configmaps.yaml`（`retain-since-create-time: "168h"`）、`deploy/k8s/apps/cloudrun-service.yaml`（删除 `reconcile-log-retention` `initContainers`）及 `deploy/k8s/README.md`（说明工作负载集群部署 `deploy/k8s/otel/` 与日志表 TTL 策略）。

### 1.2 阶段校验与两项集群开工验证

- [x] 通过 `just k8s::validate`，并在本地集群滚动更新 `daemonset/otel-application-logs` 至就绪且日志无 RBAC/配置报错。
- [x] **完成验证 V1（新 Pod 首行日志归属与回收后查询）**：触发新 Pod 冷启动（含首行启动日志后静默场景），在 ClickHouse 核验 `ResourceAttributes['plateau.workload.uid'] == <Revision.metadata.uid>`（含首行启动输出）；待 Pod 缩容回收后按该 UID 仍能查回日志，随机错误 UID 返回 0 行。
- [x] **完成验证 V2（无 Observer 原始证据充足性验证）**：不依赖旧 PG 快照表与旧 CloudRun API，在端口错配（应用监听 `9898`、配置 `9847`）部署失败且 Pod 缩容归零后，直接从原始 Knative `Service` / `Revision` JSON（`status.conditions`、当前端口 `9847`、创建时间更早的存续就绪版本端口 `9898`）及 ClickHouse `otel_logs`（`Starting HTTP Server. addr=:9898`）确认离线排障原始证据完整，明确阶段 4 是否彻底移除 `queue-proxy` 日志读取。

---

## 阶段 2：Servora Go 长流停机取消与 Web SSE 客户端升级（`../servora`）

### 2.1 Go 传输生命周期（`../servora`）

- [x] 对 `../servora` 中 `StreamContext` 执行 GitNexus `impact` 分析。
- [x] 保持 `../servora/bootstrap/bootstrap.go` 原样零修改；在 `../servora/transport/server/http/{server,stream}.go` 内部通过标准库 `srv.RegisterOnShutdown` 合并客户端断连信号与服务端停机流取消信号，提供 `NewSSEKeepAlive` 静默握手与保活辅助；在 `../servora/transport/server/grpc/{server,stream}.go` 通过 `kgrpc.StreamInterceptor` 为单请求服务端流补齐单次中间件链执行，并同步更新 `../servora/TODO.md`。
- [x] 新增并通过 `go test -race -count=1 ../servora/bootstrap/... ../servora/transport/...` 单测（覆盖长流在 `srv.Stop(context.Background())` 零超时下立即退出、普通短请求排空不被提前中断）。

### 2.2 Web `@servora/proto-utils` SSE 升级

- [x] 对 `../servora/web/packages/proto-utils` 中 `createServerStream` / `SSEOptions` 执行 `impact` 分析。
- [x] 修改 `../servora/web/packages/proto-utils/src/client/sse.ts`、`index.ts` 与 `transport.ts`：
  - 处理 `event: error` 帧并经 `parseKratosErrorBody` 转为 `ApiError`（`TRANSIENT_STATUSES` `408/429/500/502/503/504` 自动退避重连，非瞬态 `4xx` 立即 `onError` 终止）；
  - `SSEOptions` 新增 `reconnectOnClose?: boolean`（默认 `false` 保持有限流完成语义，`true` 在未 `abort` 且无终态错误时遇 EOF 触发 `disconnected` 并重连）与 `onStateChange?: (state: "connected" | "disconnected" | "complete") => void`。
- [x] 新增单测并通过 `pnpm --dir ../servora/web/packages/proto-utils test` 与 `pnpm --dir ../servora/web/packages/proto-utils build`，同时核对 `web/packages/plateau-utils/src/lro/index.ts` 有限流完成语义不受影响。

---

## 阶段 3：Proto 契约裁剪（仅 `just api`）与平台基础设施层（`infra/k8s`、`infra/logging`、`security/authn/jwt`）

### 3.1 公开 Proto 裁剪（严禁 `reserved`）

- [x] 修改 `proto/plateau/cloudrun/v1/revision.proto`（删除 `Revision.archived`、`ListRevisionsRequest.show_archived`、`LogGapReason`、`LogGap`、`ListRevisionLogsResponse.gaps`、`WatchRevisionLogsRequest.pod_name`、`WatchRevisionLogsRequest.include_gaps`、`LogEntry.gap` 并整理连续字段号）与 `proto/plateau/cloudrun/v1/service.proto`（更新 `ListServiceEvents` 注释）。
- [x] 执行 `just fmt-proto-check` 与 **`just api`**（仅生成 `api/gen/go` 与 `api/gen/ts`，不提前跑 `just gen`）及 `just api-ts-check`。

### 3.2 平台共享基础设施重构

- [x] 对 `infra/k8s.Pool`、`infra/logging.Reader`、`security/authn/jwt` 相关符号执行 GitNexus `impact` 分析。
- [x] 在 `infra/k8s/pool.go` 新增 `(*Pool).ClusterUID(ctx context.Context, locationID, product string) (string, error)`（读取目标地域集群 `kube-system` Namespace `metadata.uid`）并补充单测。
- [x] 重构 `infra/logging/{reader,query,watch,reader_test}.go`：
  - 删除 `ReaderAPI`、`Gap`、`Page.Gaps`、`WatchRequest.IncludeGaps`、`(*Reader).Delete`、`gaps` 查询与单行 `logQuery.empty()`；
  - `Target` 精简为 `{ClusterUID, ResourceUID, Container, PodUID string; Restart *uint32}`，按 `(k8s.cluster.uid, plateau.workload.uid, k8s.container.name)` 及可选 `k8s.pod.uid`、`k8s.container.restart_count` 查询；
  - `Resolve` 重命名为 `ScopeResolver`，`recent` 重命名为 `dedupWindow`。
- [x] 保持 `security/authn/jwt` 原样零修改（gRPC 服务端流建连认证统一由 `../servora/transport/server/grpc` 流拦截器驱动 `server/grpc.go` 中间件链执行，业务 `service` 层零 `jwt` 依赖）。
- [x] 通过 `go test -race -count=1 ./infra/k8s/... ./infra/logging/... ./security/authn/jwt/...`，并确认 `infra/logging` 非测试生产源码零 `knative`/`cloudrun`/DDL/`DELETE FROM`。

---

## 阶段 4：CloudRun 后端无状态化、Ent/Wire 重生成与三层清理（`app/cloudrun/service`）

### 4.1 删除废弃 Ent 表与观察器

- [x] 删除 `app/cloudrun/service/internal/data/schema/{revision_snapshot,deployment_event,revision_instance,log_cleanup}.go` 及 `internal/data/ent/` 下对应的 4 张表旧生成文件，执行 `just service::cloudrun::gen-ent` 确认 `ent.Client` 仅剩 `Service`。
- [x] 对 `app/cloudrun/service` 待修改符号执行 GitNexus `impact` 分析；先将 `internal/data/revision_logs_test.go` 所需的最小化测试夹具从 `revision_observer_test.go` 迁出（剔除观察器与 4 张废弃表），再删除 `internal/data/{revision_observer.go,revision_observer_test.go,revision_history.go}`。

### 4.2 重构无状态业务实现与三层职责

- [x] 恢复 `cmd/server/main.go` 为纯粹 `rt.NewApp(kratos.Server(gs, hs))`；更新 `internal/data/data.go` 移除 `NewRevisionObserver`，将 `NewLogStore` 更名为 `NewLogReader` 返回 `*logging.Reader`。
- [x] 重构 `internal/biz/{revision,service,service_spec}.go` 与 `internal/service/{revision,service_crud}.go`：
  - 定义 `EventListQuery`、`LogListQuery`、`LogWatchQuery`，在 `service` 层解包入参（不原地改写 `req`，不让原始 `*v1.*Request` 进入 `biz`/`data`）；
  - 删除 `RevisionService` 的 `shutdown`/`cancelStreams`/`StopStreams`、`*jwt.Authenticator` 依赖与手写 `ResponseWriter` SSE 字节，接入 `../servora` SSE 握手保活与中间件注入的 `security.ActorFrom(ctx)`；
  - 删除 `hasMaskPath` 单行包装，合并 `parseConcrete*Name` 重复逻辑。
- [x] 重构 `internal/data/{service,revision,revision_diagnostic,service_events,revision_logs}.go` 及对应测试：
  - `DeleteCatalog` 迁回 `service.go`，`extractEventTimestamps` 迁入 `service_events.go`，统一零值时间转 `*timestamppb.Timestamp` 辅助函数；
  - `revision_diagnostic.go` 在就绪检查失败/超时补齐 `target_port` 与**严格创建时间早于目标版本**的最近存续就绪版本 `previous_ready_port`，新增 `00001 (9898 成功) -> 00002 (9847 失败) -> 00003 (8080 成功)` 回看 `00002` 的回归单测，按阶段 1 V2 结论移除后台补读及非必要 `queue-proxy` 日志读取；
  - `revision_logs.go` 使用 `pool.ClusterUID` + `ownedRevision` 构造 `logging.Target`，`has_previous` 同时检查存续 Pod `RestartCount > 0` 与 `Reader.Exists`；
  - 同步更新 `internal/server/integration_test.go` 与 `deploy/k8s/apps/rbac.yaml`（移除 `watch` 及非必要 `pods/log` 权限）。

### 4.3 生成器、编译、真实 ClickHouse 集成测试与代码巡检

- [x] 执行 `just service::cloudrun::wire` 与 `just service::cloudrun::openapi`，并通过 `CGO_ENABLED=0 go build ./app/cloudrun/service/cmd/server` 与 `go test -race -count=1 ./app/cloudrun/service/...`。
- [x] 注入真实 ClickHouse 地址 `LOGGING_TEST_CLICKHOUSE_ADDR` 跑通 `./infra/logging/...`（`TestReader`）与 `./app/cloudrun/service/internal/data/...`（`TestRevisionLogsLifecycle`），确认均为 `PASS` 而非 `SKIP`。
- [x] 完成 `app/cloudrun/service/internal/{service,biz,data}` 代码巡检（零无意义 `nil` 防御判空、零跨文件重复私有辅助函数、零原始 RPC Request 进入 `biz`/`data`）。

---

## 阶段 5：Console 前端诊断文案补齐、SSE 简化与冗余字段清理（`app/console/web`）

- [x] 对 `app/console/web/src/features/cloudrun/` 待修改函数执行 GitNexus `impact` 分析。
- [x] 修改 `app/console/web/src/features/cloudrun/service-model.ts` & `traffic.ts`（含单测）：补齐 `diagnosticSummary` 中 `DIAGNOSTIC_REASON_HEALTH_CHECK_FAILED` 在无 HTTP 状态码时的 `targetPort` 与 `previousReadyPort` 对照文案；合并重复的 `revisionName` / `belongsToService`；移除 `Revision.archived` 分支。
- [x] 修改 `revision-log-stream.ts`、`use-revision-logs.ts` 与 `api.ts`：删除 `observeLogFetch` 与 `TransformStream` `fetch` 劫持，直接向 `createServerStream` / `serverStream` 传 `onStateChange` 与 `reconnectOnClose: Boolean(request.follow && !request.previous)`；删除手写 `parseKratosErrorBody` 二次包装；移除 `gaps`、`includeGaps`、`showArchived`、`podName` 入参。
- [x] 修改 `log-buffer.ts`（含单测）及 `components/{service-logs,revision-log-terminal,log-terminal-view,revision-selector,deployment-summary,service-events}.tsx`：移除 `LogGap`、归档开关与归档徽章；重命名 `sanitizeMetadata`、`sanitizeLogBody`、`toPlainText`；完整保留双视图、向上分页、实时追踪、中文事件与跳转修复体验。
- [x] 通过 `just api-ts-check`、`just web::lint`、`just web::test`、`just web::build`，并确认 `features/cloudrun/` 零 `TransformStream`、零 `LogGap`、零 `showArchived`。

---

## 阶段 6：Tilt 后端 + 本地 `pnpm dev` 全链路验收、旧表清理与规范同步

- [x] **验收 AC7（长流停机与前端自动重连）**：宿主机 `just web::console::dev` 打开静默实时日志流（`follow=true`），触发 Tilt 重启 `cloudrun-service`，确认旧进程按期干净退出且前端自动重连恢复。
- [x] **验收 AC1（无观察器离线端口错配排障与三版本历史对比）**：验证 `00001 (9898 就绪) -> 00002 (9847 失败且关页等待 Pod 回收后首次打开) -> 00003 (恢复就绪后回看 00002)` 全流程流量提示、端口对照文案（始终指向 `9898`、无 `:8012`/Pod IP）、「重新部署」字段直达及应用启动日志双视图显示。
- [x] **验收 AC2 & AC3（删除断权与同名重建隔离）**：验证删除服务后新查询立即 `404`、活跃流收到终态错误停止重连，创建同名服务不继承任何旧服务日志。
- [x] **验收 AC4（清理本地开发库遗留 4 张废弃表并确认重启不重建）**：分开执行 `psql -c '\dt'` 与 `DROP TABLE IF EXISTS log_cleanups, revision_instances, deployment_events, revision_snapshots;`，重启 `cloudrun-service` 后确认 `cloudrun` 库仅存 `services` 单表。
- [x] **验收 AC8（双仓门禁与 GitNexus 图谱检查）**：通过 `go test -race -count=1 ../servora/...`、`pnpm --dir ../servora/web/packages/proto-utils test`、`just fmt-proto-check`、`just test`、`just lint`、`just api-ts-check`、`just web::lint`、`just web::test`、`just web::build`、`just k8s::validate`，并在 `../servora` 与 `plateau` 两仓分别完成 `detect-changes`。
- [x] **同步 `.trellis/spec/` 规范文档**：更新 `.trellis/spec/cloudrun/{architecture,backend}.md`、`.trellis/spec/plateau/infra/{index,k8s,clickhouse}.md` 与 `.trellis/spec/servora/{framework/transport,web/sse}.md`。
