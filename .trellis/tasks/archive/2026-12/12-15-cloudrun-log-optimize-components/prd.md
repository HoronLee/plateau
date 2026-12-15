# Cloud Run 日志与部署诊断组件精简重构

## Goal

保留 `12-13-cloudrun-deployment-diagnostics` 中已经验证通过的控制台排障引导与独立双视图应用日志体验，同时砍掉脱离当前产品阶段的重状态后台组件（常驻 `RevisionObserver`、4 张新增 PostgreSQL 表、`LogGap` 双管道精确丢弃统计、`cloudrun-service` 日志 TTL `initContainers` 以及业务侧手写的长流停机/SSE 劫持补丁），让 Knative、Kubernetes、OTel Collector、ClickHouse、`infra/logging`、CloudRun、Console 与 Servora 各司其职。

> **规范优先级说明**：本任务明确替代 `12-13-cloudrun-deployment-diagnostics` 中关于常驻部署观察器、历史持久化、日志归属映射表、缺口统计和异步物理删除的技术决策。既有 `.trellis/spec/` 文档与本任务冲突时，以本任务确认的产品承诺与设计为准，实施完成后同步更新规范文档。

## Confirmed Facts

- 当前工作区保留了 `12-13-cloudrun-deployment-diagnostics` 的未提交变更作为重构起点：前端交互（独立 `/logs` 页面、`易读`/`原始输出` 双视图、部署摘要横幅、中文事件与跳转修复）符合预期，但后端与部署侧膨胀出了过度复杂的状态同步和补偿机制。
- 原实施把多地域监听、Knative 状态同步、Pod 取证重试、历史快照归档、实例归属登记与 ClickHouse 物理清理混入了 `app/cloudrun/service/internal/data/revision_observer.go`，并在 CloudRun PostgreSQL 中新增了 `revision_snapshots`、`deployment_events`、`revision_instances`、`log_cleanups` 四张表。
- Knative Serving 控制器本身已为 Revision 下级 Pod 写入不可变受管标签 `serving.knative.dev/revisionUID` 与 `serving.knative.dev/serviceUID`；只要目标 Revision 仍在 Knative 留存期内且通过服务归属校验，OTel Collector 通过 `k8sattributes` 即可在采集侧直接注入可信资源标识，无需 CloudRun 后台维护 PostgreSQL `revision_instances` 实例映射表。
- 参考 Google Cloud Run 官方排障体验，容器端口错配或启动超时的核心产品价值是：**明确告知容器未能在规定时间内通过就绪检查、提示核对目标端口及上一就绪版本端口，并配合同一页面下已采集的应用 stdout/stderr 日志定位真实监听地址**，而非承诺在后台永久捕捞所有瞬态代理报错。
- 平台日志共享包 `infra/logging` 定位为跨 Kubernetes 工作负载产品复用的进程内只读查询组件：不建独立微服务，不耦合 Knative 业务术语，也不在进程启动或业务 Pod `initContainers` 中执行共享 ClickHouse 表的 DDL / `MODIFY TTL`。
- Tilt 热更新挂起与前端 SSE 错误解析/断流重连绕行，根源分别在于 `../servora` Go 传输层缺少服务端停机时的长流上下文取消机制，以及 `@servora/proto-utils` SSE 客户端缺少流中途错误转换、连接状态回调与可选意外 EOF 重连能力。

## Requirements

### R1. 用户能够理解部署失败原因

- 根据平台实时观测到的 Knative Service / Configuration / Revision Conditions、版本配置（含当前目标端口与上一就绪版本端口对比）以及当前存续的 Pod 状态与 Kubernetes Events，提供清晰的中文故障说明、受影响配置项（`field_path`）与修复建议。
- 屏蔽平台内部实现细节（如 Kubernetes 内部 Pod IP、Knative `queue-proxy` `:8012`/`:8013` 探测端口与凭据错误原文）。
- 严格区分「最新一次部署失败/进行中」（`latest_deployment`）与「线上服务对外可用性」（`serving_state` + `traffic_statuses`），当旧就绪版本仍承接流量时明确告知线上流量未中断。

### R2. 用户离开页面后仍可排查部署问题

- 应用容器运行期间（如部署就绪探测窗口或正常服务期间），由工作负载节点上的 OTel Collector 统一采集 `user-container` 的 `stdout` / `stderr` 并写入 ClickHouse，用户无需保持浏览器页签打开。
- 对于仍在 Knative 版本留存范围内的 Revision，用户可在应用日志保留期（默认 7 天）内随时回查已采集的应用输出与当前版本部署诊断结果。
- 平台将 Knative `retain-since-create-time` 调整至 `168h`（仍受 `max-non-active-revisions: 50` 数量上限约束），不承诺对已被 Knative GC 回收的版本或极短命瞬态实例提供永久归档与补录恢复。

### R3. 保留清晰易用的部署与日志前端体验

- 保留独立日志路由 `/projects/$projectId/cloudrun/$locationId/services/$serviceId/logs`（旧 `?tab=logs` 自动跳转），支持版本选择、按 `pod_uid` 实例过滤、关键词与时间范围筛选、向上历史分页（`ListRevisionLogs`）及实时追踪（`WatchRevisionLogs`）。
- 保留 `易读` / `原始输出` 无损切换：保留原始空行、Tab 与前导缩进，统一剥离 ANSI/OSC 控制序列与双向控制字符，不自动吞并多行堆栈或 JSON。
- 保留流量状态展示、中文事件摘要（可展开查看脱敏技术详情）、确认容器真实发生重启时的「上次容器日志」（`previous`）查看能力，以及指向受影响表单项的「重新部署」快捷入口。

## Engineering Constraints & Acceptance Criteria

- **AC1（无观察器离线排障验证）**：在完全移除 `RevisionObserver` 与 4 张历史/归属表的前提下，将已就绪服务（监听 `9898`）更新为错误容器端口（`9847`）后立即关闭控制台页面；待部署超时失败且失败 Pod 被缩容回收后首次打开详情页与日志页，用户能看到线上旧版本仍承接 100% 流量、清晰的就绪检查失败中文说明（含配置端口 `9847` 与上一就绪端口 `9898` 提示、「重新部署」定位至容器端口输入框），并能查到部署窗口内已采集的 `Starting HTTP Server. addr=:9898` 应用日志，且界面不暴露 `:8012` 或 Pod 内部 IP。
- **AC2（`k8sattributes` 归属与同名重建隔离验证）**：节点采集器仅采集工作负载命名空间 `pcp-*` 下的 `user-container`，通过 `k8sattributes` 提取受管 Revision UID 并注入可信 `k8s.cluster.uid`；Pod 缩容至 0 或删除后仍能按已授权 Revision 查询历史日志；删除服务并创建同名服务后，新服务不会读到旧服务的任何历史日志；未成功关联受管资源 UID 的孤儿记录不对外暴露。
- **AC3（服务删除断权与 TTL 自然过期）**：`DeleteService` 成功后，目录记录立即删除，新发起的日志查询立即拒绝访问；活跃订阅在下一次周期性授权与目录存续检查时统一终止（不维护跨仓储内存流表，也不设跨副本硬实时时限承诺）。已建连的 SSE 流通过 `event: error` 返回终态错误（或断连后重连请求收到 `404`），客户端收到资源不存在或权限失效终态错误后清空或锁定终止状态并停止自动重连。同名新服务使用新的不可变 UID，绝不继承旧日志；不再维护 `log_cleanups` 表或调用 ClickHouse `DELETE`，历史物理数据随 ClickHouse 表 7 天 TTL 自然过期。
- **AC4（存储与职责精简）**：
  - CloudRun PostgreSQL 仅保留 `services` 单表，删除 `revision_snapshots`、`deployment_events`、`revision_instances`、`log_cleanups` 及其 Ent 生成代码。
  - `app/cloudrun/service/cmd/server/main.go` 恢复为纯粹挂载 `grpc.Server` 与 `http.Server`，不含 `RevisionObserver` 或 `RevisionService.StopStreams` 生命周期钩子。
  - `infra/logging` 为纯只读查询包（无 `Delete`、无 `Gap`、无建表或 `ALTER TABLE ... MODIFY TTL`）。
  - 删除 `deploy/k8s/apps/cloudrun-service.yaml` 中的 `reconcile-log-retention` `initContainers`；节点采集器清单独立归口至 `deploy/k8s/otel/`，简化为单管道、单持久队列并保留采集器内存保护与单实例窗口超量丢弃保护。
- **AC5（上次容器日志真实性）**：仅当从当前存续 Pod 状态中确认 `user-container` 的 `RestartCount > 0`，且通过 `Reader.Exists` 确认 `Restart = RestartCount - 1` 在当前筛选条件下确有可读日志时，才报告 `has_previous = true` 并允许查询上次运行日志，绝不从 ClickHouse 已有记录的 `MAX(restart_count)` 猜测。
- **AC6（输出保真与终端安全）**：多行堆栈、JSON、空行、Tab 和缩进按原始行完整返回；前端清洗 ANSI/OSC/双向控制字符，后端诊断与事件清洗凭据参数、内部探测端口和 Pod IP。
- **AC7（Servora 长流停机与 Web SSE 统一能力）**：
  - `../servora` Go 传输层在服务收到停机信号时主动取消活跃长流上下文（不中断正在排空的普通短请求），并支持可配置停机超时兜底；Tilt 热更新或滚动重启 `cloudrun-service` 时，挂有静默 SSE 日志订阅的旧进程可按期干净退出。
  - `@servora/proto-utils` SSE 客户端原生支持流中途 `event: error` 转 `ApiError`、连接状态回调（`onStateChange`）与可选意外 EOF 自动重连（`reconnectOnClose`），且不影响 LRO 与 `previous=true` 等有限流的正常完成语义；Console 删除 `observeLogFetch` `TransformStream` 劫持与手写错误解包代码。
- **AC8（后端三层规范与门禁通过）**：修复 `internal/service` 原始 `*XxxRequest` 穿透 `biz` / `data` 及原地改写入参的违规；清理无意义单行透传包装与跨文件重复辅助函数；双仓本地联调阶段通过 `just wire`、`just test`（含连接真实 ClickHouse 的日志集成测试）、`just lint`、`just api-ts-check`、`just web::lint`、`just web::test`、`just web::build`、`just k8s::validate` 及 Plateau + Servora 双仓 GitNexus 变更检查（待 `servora` 发版同步 `go.mod` 后再执行 `GOWORK=off` 下的独立 `just gen-check`）。

## Out of Scope

- `LogGap` / `LogGapReason` 逐实例精确丢弃行数统计、双 ClickHouse 队列与采集故障转租户缺口记录。
- 已被 Knative GC 回收版本的永久快照归档（移除 `Revision.archived` 与 `ListRevisionsRequest.show_archived`）。
- 未能创建出 Knative Revision 的失败发布在后续发布覆盖或 Kubernetes Events 过期后的永久历史留存。
- 采集器宕机或极短命容器在 `k8sattributes` 关联前消亡的补录与归属恢复。
- 服务删除后的异步 ClickHouse 物理删除队列。
- 独立的平台 Logging 微服务或多租户日志查询语言。

## References

- 父路线图：[prd.md](../12-13-cloudrun-roadmap/prd.md)
- 原任务产物与验收记录：[prd.md](../12-13-cloudrun-deployment-diagnostics/prd.md)、[design.md](../12-13-cloudrun-deployment-diagnostics/design.md)、[implement.md](../12-13-cloudrun-deployment-diagnostics/implement.md)
- 前期调研：[platform-diagnostics.md](../12-13-cloudrun-deployment-diagnostics/research/platform-diagnostics.md)、[revision-behavior.md](../12-13-cloudrun-deployment-diagnostics/research/revision-behavior.md)
- 项目规范：[layers.md](../../spec/service/backend/layers.md)、[layout.md](../../spec/service/backend/layout.md)、[coding.md](../../spec/service/backend/coding.md)、[architecture.md](../../spec/cloudrun/architecture.md)
