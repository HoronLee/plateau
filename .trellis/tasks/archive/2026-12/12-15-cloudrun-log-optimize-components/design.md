# Cloud Run 日志与部署诊断组件精简重构技术设计

## 1. 设计目标与职责划分

本次重构基于「产品承诺匹配实际排障诉求（档位 B）」原则：充分利用 Knative、Kubernetes、OTel Collector 与 ClickHouse 现成能力，删除 CloudRun 自行维护的后台状态镜像、异步物理日志清理与双管道缺口计费系统，同时把通用的长流停机取消与 SSE 客户端能力下沉至 `../servora`。

### 1.1 模块职责表

| 模块 | 核心职责 | 明确不承担的职责 |
| --- | --- | --- |
| Knative Serving | 容器部署调谐、Revision 版本留存（`168h` / 最多 50 个非活跃版本）、Conditions 与流量分配 | 永久归档已 GC 版本 |
| Kubernetes | Pod 实时运行状态、容器退出码 / OOM / 重启次数、近期集群 Events | 长期审计或历史事件持久化 |
| OTel Collector（`deploy/k8s/otel/`） | 采集 `pcp-*` 下 `user-container` 日志、经 `k8sattributes` 注入可信工作负载 UID 与集群 UID、单实例窗口超量保护、批量写入 ClickHouse | 逐实例精确丢弃计数、双队列故障转缺口记录 |
| ClickHouse（`logging.otel_logs`） | 存储结构化应用日志并按表级 7 天 TTL 自动物理过期 | 接收业务进程的运行时 DDL 改表 |
| `infra/logging` | 与具体云产品无关的进程内只读日志查询、游标分页与实时轮询追踪 | 建表/改 TTL、物理删除日志、耦合 Knative 术语 |
| CloudRun（`app/cloudrun/service`） | `services` 薄目录与资源授权、按需合成中文部署诊断、组装可信 `(ClusterUID, RevisionUID)` 调用 `infra/logging` | 常驻 `RevisionObserver`、历史快照/事件/归属/清理表、手写长流停机钩子 |
| Console（`app/console/web`） | 故障摘要横幅、受影响配置定位、中文事件、独立日志页与 `易读`/`原始输出` 双视图 | `TransformStream` 劫持 `fetch`、手写 Kratos SSE 错误解包 |
| Servora（`../servora`） | Go 服务端停机长流上下文取消 + SSE 静默握手保活；Web `@servora/proto-utils` SSE 错误转换、状态通知与可选意外 EOF 重连 | 业务域专属协议或重量级后台 Worker 框架 |

### 1.2 目标数据流

```mermaid
flowchart TD
    Console["Cloud Console"] -->|"REST / SSE (@servora/proto-utils)"| CloudRun["CloudRun Service"]
    CloudRun -->|"服务目录与租户归属"| PG[("PostgreSQL (仅 services 表)")]
    CloudRun -->|"Service / Revision 状态与流量"| Knative["Knative Serving API"]
    CloudRun -->|"存续 Pod 状态与近期 Events"| K8s["Kubernetes API"]
    CloudRun -->|"只读查询 (ClusterUID, RevisionUID)"| InfraLogging["infra/logging (*Reader)"]
    UserPod["租户应用容器 (user-container)"] -->|"stdout / stderr 容器文件"| OTel["OTel Collector DaemonSet"]
    OTel -->|"k8sattributes 提取 revisionUID"| ClickHouse[("ClickHouse (logging.otel_logs, TTL 168h)")]
    InfraLogging -->|"SELECT"| ClickHouse
```

---

## 2. 既有实施问题与取舍记录

为避免后续迭代重复踩坑，记录对 `12-13-cloudrun-deployment-diagnostics` 既有未提交变更的关键架构裁决：

1. **为什么删除 `RevisionObserver` 与 4 张 PostgreSQL 表（`revision_snapshots`、`deployment_events`、`revision_instances`、`log_cleanups`）？**
   - `revision_instances` 原本用于解决 Pod 销毁后的日志归属问题。改由节点 OTel Collector `k8sattributes` 直接提取 Knative 控制器受管标签 `serving.knative.dev/revisionUID` 后，日志落盘即携带不可变版本 UID，每次查询无需再查 PostgreSQL 组装 Pod UID 列表。
   - `log_cleanups` 与 `infra/logging.Delete` 原本用于在删除服务后异步重试 ClickHouse `DELETE`。确认产品规则为「删除服务立即切断目录与授权访问、同名重建生成全新 Kubernetes UID、物理日志随 7 天 TTL 自然过期」后，不再需要异步删除队列与存储层删除接口。
   - `revision_snapshots` 与 `deployment_events` 原本用于承诺版本被 Knative GC 回收后或未创建出 Revision 时的永久历史回查。确认产品规则为「在 Knative 版本留存窗口内结合版本配置、Conditions 与已采集应用日志完成离线排障，不承诺永久归档」后，CloudRun 恢复单表薄目录架构。
2. **为什么删除 `deploy/k8s/apps/cloudrun-service.yaml` 的 `initContainers`，且不把 DDL 挪进 `infra/logging`？**
   - 业务微服务每个副本启动时用 `clickhouse-server` 镜像去 `ALTER TABLE logging.otel_logs MODIFY TTL` 属于职责错位；把 `MODIFY TTL` 搬进 `infra/logging.NewReader` 同样会让只读查询客户端反向篡改共享存储生命周期。
   - 日志表结构与物理 TTL 统一归属平台日志基础设施（`deploy/k8s/otel/` OTel ClickHouse Exporter `ttl: 168h` 与部署初始化流程），业务服务的 `log_retention_days` 仅用于计算查询侧回查时间下限 `retention_start_time`。
3. **为什么删除 `LogGap` 双管道？**
   - 原 `otel-application-logs.yaml` 为统计逐实例丢弃行数引入了 `routing`、`failover`、`log_dedup`、4 条子管道与双 ClickHouse 持久队列，复杂度极高且在共享队列满载时仍无法实现租户间无损隔离。砍掉 `LogGap` 后改为单管道尽力采集，仅在采集边缘保留内存限制与单实例窗口超量丢弃保护。
4. **为什么移除 `main.go` 中的 `revisions.StopStreams`？**
   - `RevisionService` 是 RPC Handler，不应进入 `cmd/server/main.go` 生命周期编排。Kratos `v3.0.0` 默认 `stopTimeout = 0` 且向 Server 传入未取消的根 `ctx`，导致无限流阻塞 `GracefulStop`/`Shutdown`。该问题下沉至 `../servora` 的 `StreamContext` 停机取消机制统一解决。

---

## 3. 公开 API 契约裁剪（`plateau.cloudrun.v1`）

在当前 `0.x`（`v1.0` 发布前）阶段，**严禁使用 Proto `reserved`**，直接删除废弃字段与假想兼容字段、整理保持编号整洁，并同步迁移双端消费方：

- **`proto/plateau/cloudrun/v1/service.proto`（保持现有增强结构）**：
  - 保留 `ServingState`、`DeploymentPhase`、`DiagnosticReason`、`DeploymentDiagnostic`、`DeploymentStatus`、`Service.serving_state`、`Service.latest_deployment`、`Service.route_diagnostic`、`ServiceEvent`（含 `revision`、`revision_not_created`、`internal_probe`、`diagnostic`）与 `ListServiceEventsRequest.filter`。
  - 更新 `ListServiceEvents` 注释，明确其返回当前服务近期集群事件与可观测部署状态事件（不再承诺跨 GC 持久化历史）。
- **`proto/plateau/cloudrun/v1/revision.proto`（删减归档、缺口与冗余 `pod_name` 请求字段）**：
  - `Revision`：删除 `archived`，顺延保留 `deployment = 17`、`replica_counts_known = 18`。
  - `ListRevisionsRequest`：删除 `show_archived`。
  - 删除 `enum LogGapReason`、`message LogGap`。
  - `ListRevisionLogsResponse`：删除 `gaps`，保留 `entries = 1`、`next_page_token = 2`、`retention_start_time = 3`、`has_previous = 4`。
  - `WatchRevisionLogsRequest`：一并删除冗余实例名筛选字段 `pod_name`（实例筛选统一使用 `pod_uid`，展示名称仍由 `LogEntry.pod_name` 输出）与 `include_gaps`，整理连续字段编号（`name = 1`、`tail_lines = 2`、`since_seconds = 3`、`follow = 4`、`previous = 5`、`keyword = 6`、`pod_uid = 7`、`start_time = 8`、`end_time = 9`）。
  - `LogEntry`：删除 `gap`，保留 `timestamp`、`pod_name`、`message`、`uid`、`pod_uid`、`stream`。

---

## 4. 平台日志采集与留存（`deploy/k8s/otel/` & `knative`）

### 4.1 独立 `deploy/k8s/otel/` 目录

将原混放在 `deploy/k8s/infra/` 下的工作负载节点应用日志采集清单迁移至独立目录 `deploy/k8s/otel/`：

```text
deploy/k8s/otel/
├── kustomization.yaml
├── rbac.yaml
├── daemonset.yaml
└── configs/
    └── otel-application-logs.yaml
```

- **采集器 RBAC（`rbac.yaml`）**：创建专用 `ServiceAccount`（`otel-application-logs`）、只读 `ClusterRole`（仅授予 `""` API group 下 `pods` 的 `get`、`list`、`watch`）与 `ClusterRoleBinding`。
- **DaemonSet（`daemonset.yaml`）**：
  - 挂载 `serviceAccountName: otel-application-logs`（启用 token 自动挂载供 `k8sattributes` 访问本集群 API Server）。
  - 通过 Downward API 注入 `K8S_NODE_NAME`（`spec.nodeName`），确保每个节点的采集器仅 watch 本节点上的 Pod，避免集群级连接放大。
  - 保留 `CLUSTER_UID`（来自 `otel-cluster` ConfigMap）、`WORKLOAD_NAMESPACE=pcp-*`、`LOG_LINES=1000`、`LOG_BYTES=1048576` 及 ClickHouse 连接凭据环境变量。
- **Kustomize 组装**：
  - 从 `deploy/k8s/infra/kustomization.yaml` 移除 `otel-application-logs.yaml` 与 `otel-application-logs-config` `configMapGenerator`。
  - 在 `deploy/k8s/overlays/local/kustomization.yaml`（单集群同时承载控制面与工作负载）引入 `../../otel`；同步更新 `Tiltfile` 与 `deploy/k8s/README.md`，说明生产环境中工作负载集群额外部署 `deploy/k8s/otel`，纯控制面集群无需部署节点采集器。

### 4.2 单管道 OTel Collector 配置（`configs/otel-application-logs.yaml`）

压缩为单一 `logs` 管道，同时完整保留格式保真、归属提取与边缘资源保护：

1. **`file_log` receiver**：
   - 保持显式容器白名单 `include: ["/var/log/pods/${env:WORKLOAD_NAMESPACE}_*/user-container/*.log"]`（`user-container` 为 Knative 上游默认用户容器名，未来新产品接入时显式追加路径）。
   - 保持 `preserve_leading_whitespaces: true`、`preserve_trailing_whitespaces: true`、`storage: file_storage` 与 `container` operator（从路径解析 `k8s.pod.uid`、`k8s.pod.name`、`k8s.namespace.name`、`k8s.container.name`、`k8s.container.restart_count`、`log.iostream`），不把应用输出的 JSON 解析为资源属性。
2. **`memory_limiter` processor**：保护采集器自身内存上限。
3. **`k8sattributes` processor**：
   - `filter.node_from_env_var: K8S_NODE_NAME` 限定本节点 Pod，仅声明提取所需标签，不额外扩大元数据权限，也不预先叠加尚未实证需要的延迟等待配置（保持最小化配置运维，先跑通基础采集路径并在集群验证冷启动首行输出）。
   - `pod_association` 按 `resource_attribute` `k8s.pod.uid` 精确关联。
   - `extract.labels` 将 Knative Pod 受管标签 `serving.knative.dev/revisionUID` 提取为 Plateau 自定义 OTel 日志资源属性 `plateau.workload.uid`（注：`plateau.workload.uid` 是 ClickHouse `ResourceAttributes` 中的统一工作负载归属键，并非要求所有 K8s 工作负载额外打上的 K8s Annotation/Label；当前仅映射 CloudRun Revision UID，未来 Job 或云服务器接入时可由各自采集规则映射到同一资源属性，当下不为未来产品预留多余字段或配置）。
4. **单窗口超量保护与清洗（`batch/window` + `groupbyattrs` + `transform` + `filter`）**：
   - 注入可信 `resource.attributes["k8s.cluster.uid"] = "${env:CLUSTER_UID}"`。
   - 剥离 Docker JSON 尾随 `\r?\n`（CRI 格式已由 `file_log` 处理），保留原始空行、Tab 与缩进。
   - 按 1 秒窗口对同一资源实例累计行数与字节数，超出 `${env:LOG_LINES}` 或 `${env:LOG_BYTES}` 的记录标记超限并由 `filter` 直接静默丢弃；同时丢弃 `plateau.workload.uid` 缺失或为空的未归属记录。
   - 仅保留 `log.iostream` 日志属性并写入 `log.attributes["log.record.uid"] = UUID()` 供查询去重与游标分页使用。
5. **单一 `clickhouse` exporter**：
   - 使用单个 `file_storage` 持久化发送队列写入 `logging.otel_logs`，保持 `ttl: 168h`。

### 4.3 Knative GC、日志留存策略与开发期旧数据约定

- `deploy/k8s/knative/configmaps.yaml`：`config-gc` 中 `retain-since-create-time` 由 `"48h"` 调整为 `"168h"`（保留 `retain-since-last-active-time: "15h"`、`min-non-active-revisions: "5"`、`max-non-active-revisions: "50"`）。
- `deploy/k8s/apps/cloudrun-service.yaml`：删除 `initContainers`（`reconcile-log-retention`）。
- **留存配置归属**：不新增独立的共享 Logging 配置 Proto。日志物理保留期（默认 `168h` / 7 天）属于平台日志基础设施部署策略，由 `deploy/k8s/otel/` OTel ClickHouse Exporter `ttl: 168h` 及平台存储迁移流程负责；`app/cloudrun/service/internal/conf/cloudrun.proto` 中已有的 `log_retention_days`（默认 7，对应 `CLOUDRUN_LOG_RETENTION_DAYS`）继续保留用于计算查询窗口下限 `retention_start_time`，部署配置中保持两者天数一致。
- **开发期旧日志数据策略**：切换前已写入 ClickHouse 的旧开发测试日志不含 `ResourceAttributes['plateau.workload.uid']`，切换后自然不可被新查询读取；明确接受该行为，**不回填、不双读、不编写兼容读取层**。

---

## 5. 平台共享只读日志查询包（`infra/logging`）

`infra/logging` 保持零云产品业务概念，精简为纯只读实现：

- **暴露具体类型 `*logging.Reader`**：
  - 删除 `ReaderAPI` 接口（避免 Go 包侧预定义 `XxxAPI` 冗余接口；消费方测试若需替身可在消费侧定义最小接口或使用 ClickHouse 驱动桩）。
  - 仅保留 `NewReader`、`List`、`Exists`、`Watch` 三个核心方法；删除 `Delete`、删除 `Gap` 结构体与 `gaps` 查询方法、删除 `Page.Gaps` 与 `WatchRequest.IncludeGaps`。
- **基于不可变工作负载 UID 的查询模型**：
  ```go
  type Target struct {
      ClusterUID  string  // 对应 ClickHouse ResourceAttributes['k8s.cluster.uid']
      ResourceUID string  // 对应 ClickHouse ResourceAttributes['plateau.workload.uid']
      Container   string  // 对应 ClickHouse ResourceAttributes['k8s.container.name']
      PodUID      string  // 可选：限定单个 Pod 实例 UID（展示名称继续使用 Record.PodName）
      Restart     *uint32 // 可选：限定容器重启序号（要求同时指定 PodUID）
  }
  ```
  - `ClusterUID`、`ResourceUID`、`Container` 三项必填，任一为空立即返回 `ErrInvalidArgument`；`Restart != nil && PodUID == ""` 返回 `ErrInvalidArgument`，防止跨 Pod 混用重启序号。
  - SQL 谓词始终锚定 `(ResourceAttributes['k8s.cluster.uid'], ResourceAttributes['plateau.workload.uid'], ResourceAttributes['k8s.container.name'])`，再按需追加 `k8s.pod.uid` 与 `accurateCastOrNull(ResourceAttributes['k8s.container.restart_count'], 'UInt32')` 过滤，彻底摆脱「必须先从 PG 查出全部历史 Pod UID 数组」的耦合。
- **命名与代码整洁优化**：
  - `type Resolve` 重命名为更具自解释性的 `type ScopeResolver func(context.Context) (Scope, error)`。
  - `Watch` 签名简化为 `Watch(ctx context.Context, resolve ScopeResolver, req WatchRequest, emit func(Record) error) error`。
  - `watch.go` 中的 `recent` 去重窗口结构体更名为 `dedupWindow`；删除 `query.go` 中单行无增益的 `logQuery.empty()` 包装，直接判断 `q.where == ""`。

---

## 6. CloudRun 后端无状态诊断与分层重构（`app/cloudrun/service`）

### 6.1 PostgreSQL Schema 与生命周期清理

- 删除 `internal/data/schema/{revision_snapshot,deployment_event,revision_instance,log_cleanup}.go`，重新执行 Ent 代码生成并清理残留的 `internal/data/ent/{revisionsnapshot,deploymentevent,revisioninstance,logcleanup}*` 生成文件，使 CloudRun 数据库恢复为唯一的 `services` 目录表。
- 删除 `internal/data/revision_observer.go`、`internal/data/revision_observer_test.go`、`internal/data/revision_history.go`。
- `cmd/server/main.go` 恢复为标准服务入口：
  ```go
  func newApp(rt *bootstrap.Runtime, gs *grpc.Server, hs *http.Server) *kratos.App {
      return rt.NewApp(kratos.Server(gs, hs))
  }
  ```
- 重新运行 `just wire` 更新 `cmd/server/wire_gen.go`。

### 6.2 按需无状态部署诊断（`internal/data/revision_diagnostic.go`）

完全基于实时 Knative / Kubernetes API 状态与版本配置按需合成诊断，不落库、不设后台补读队列：

1. **必需来源（Knative Conditions + 严格早于目标版本的上一就绪端口对比）**：
   - 从 Knative `Service`、`Configuration`、目标 `Revision` 及同服务下存续的已就绪 Revision 读取 Conditions 与 `ContainerPort`。
   - **历史版本 `previous_ready_port` 选取规则（防止引用未来版本）**：Knative 的 `LatestReadyRevisionName` 指向服务**当前**最新就绪版本，不能无条件当作任意历史版本的前一就绪版本（例如 `00001: 9898 成功 -> 00002: 9847 失败 -> 00003: 8080 成功` 后回看 `00002` 时，`LatestReadyRevisionName` 已变为 `00003`）。因此计算目标版本 `R` 的 `previous_ready_port` 时：
     - 仅当某个已就绪 Revision 的创建时间（同秒时辅以 generation / 版本序号）**严格早于目标版本 `R`** 时才可作为候选，从中选取距离 `R` 最近的一个已就绪版本的 `ContainerPort`；
     - 若目标版本是当前正在发布的最新版本且 `LatestReadyRevisionName` 早于目标版本，可直接取该就绪版本；查看历史版本或 `LatestReadyRevisionName` 晚于 `R` 时，从当前仍存续的 Revision 列表中筛选早于 `R` 的最近就绪版本；若已无满足条件的存续版本则省略 `previous_ready_port`，不猜测、不新增持久化。
   - 当 Revision 处于 `ProgressDeadlineExceeded`、`ExitCode*`、镜像拉取失败、配置校验失败或持续 `WaitingForReadiness`（如 `ContainerHealthy` / `ResourcesAvailable` 未就绪）时，直接生成结构化 `DeploymentDiagnostic`：
     - 就绪检查失败/超时统一填入 `target_port`（当前版本配置端口）与按上述规则确认的 `previous_ready_port`，`field_path = "template.container.container_port"`，清洗所有 `:8012` / `:8013` / Pod IP 内部探测文本。即便失败 Pod 已被缩容回收，用户第二天打开页面依然能获得准确的端口核对提示与保留在 ClickHouse 中的应用启动日志。
2. **按存续情况增强来源（存续 Pod Status + Kubernetes Events）**：
   - 若该 Revision 仍有存续 Pod 或近期 Events，从中提取 `OOMKilled`（附带容器 `memory_limit` 与 `field_path = "template.container.memory"`）、非零退出码（`exit_code`、`restart_count`）、`ImagePullBackOff` / `ErrImagePull`（清洗镜像仓库凭据参数，`field_path = "template.container.image"`）及 `FailedScheduling` 原因。
   - `ListServiceEvents` 直接读取目标服务工作负载命名空间下关联该 Service / Configuration / Route / Revision / Pod 的近期 Kubernetes Events，完成脱敏、内部探测标记（`internal_probe`）与 `diagnostic` 派生后在内存完成过滤与分页。
3. **关于 `queue-proxy` 尾部日志读取的验证裁决**：
   - 在阶段 V 集群验证中，优先验证**完全不读 `queue-proxy` 容器日志**时的端口错配离线与在线排障体验。
   - 若仅凭 `Knative Conditions + target_port / previous_ready_port + ClickHouse 应用日志` 已能清晰指导用户修复，则彻底删除 `probeDiagnostic` 及 `deploy/k8s/apps/rbac.yaml` 中 `plateau-cloudrun-orchestrator` 的 `pods/log` 与所有资源的 `watch` 权限（最小权限收敛为无 `watch`、无 `pods/log`）；仅当实测确有明显体验缺口时，才保留对单个存续未就绪 Pod 的单次非阻塞 `tailLines=30` 尝试（无重试定时器、无缓存）。

### 6.3 集群 UID 获取、日志查询与 `previous` 语义（`infra/k8s` & `internal/data/revision_logs.go`）

- **通用可信 `ClusterUID` 获取（`infra/k8s/pool.go`）**：
  - 删除 `RevisionObserver` 后，为避免各云产品重复手写读取 `kube-system` Namespace UID 的代码，在 `infra/k8s.Pool` 新增通用方法 `ClusterUID(ctx context.Context, locationID, product string) (string, error)`：复用连接池中目标地域客户端读取 `kube-system` Namespace 的 `metadata.uid`（与 `Tiltfile` 注入 `otel-cluster` ConfigMap 的集群标识来源完全一致）。单次日志查询或单次流订阅建连时解析一次即可，暂不引入额外缓存系统，`infra/logging` 仍保持与 Kubernetes API 解耦。
- **归属校验**：
  - 先通过 `ownedService` 校验 PostgreSQL `services` 目录存在并调用 `pool.ClusterUID` 取得目标集群 `clusterUID`，再通过 `ownedRevision` 从 Knative 获取目标 Revision 并校验 `serving.knative.dev/serviceUID` 归属，拿到可信 `revision.UID`。
- **常规日志查询（`previous == false`）**：
  - 直接构造单条 `logging.Target{ClusterUID: clusterUID, ResourceUID: string(revision.UID), Container: biz.UserContainerName, PodUID: query.PodUID}` 查询 `infra/logging`，无需目标 Pod 当前存活。
- **上次容器日志（`previous == true` 及 `ListRevisionLogsResponse.has_previous`）**：
  - 查询当前存续且带 `serving.knative.dev/revisionUID=<revision.UID>` 标签的 Pod 列表；仅收集 `user-container` 真实 `RestartCount > 0` 的实例（若指定了 `query.PodUID` 则精确匹配该实例，不匹配或未重启返回 `INVALID_SPEC`），为每个匹配实例构造 `Restart = uint32(RestartCount - 1)` 的精确 `logging.Target`。
  - 计算 `ListRevisionLogsResponse.has_previous` 时，除确认存在 `RestartCount > 0` 的存续实例外，继续保留调用 `Reader.Exists` 核验对应上次运行序号在当前过滤条件下确有可读日志的逻辑，避免展示空白的「上次容器日志」入口。
- **删除断权**：
  - `DeleteCatalog` 删除 `services` 行时同步触发本副本活跃 `logStreams` 的 `cancel(biz.ErrNotFound)`；其他副本在 `Watch` 的下一次 `ScopeResolver` 轮询或突发输出节流检查（当前间隔 1 秒）中核验目录存续与 `authorize()` 后返回终态错误并关闭流。

### 6.4 三层职责修复与代码整理

遵循 `.trellis/spec/service/backend/{layers,layout,coding}.md`：

- **禁止 RPC Request 跨层穿透与原地改写**：
  - 在 `internal/biz/` 定义领域查询参数结构 `EventListQuery`、`LogListQuery`、`LogWatchQuery`（领域实体返回结果继续直接复用 Proto 生成的 `*v1.Service`、`*v1.Revision`、`*v1.ServiceEvent`、`*v1.LogEntry`）。
  - 在 `internal/service/` 完成资源名解析、默认分页/Tail 参数归一与查询结构转换，不再原地修改入站 `*v1.WatchRevisionLogsRequest` 指针，也不把 `*v1.List*Request` / `*v1.Watch*Request` 传入 `biz` 或 `data`。
- **文件归位与辅助函数去重**：
  - `DeleteCatalog` 迁回 `internal/data/service.go`；`extractEventTimestamps` 迁至 `internal/data/service_events.go`。
  - 删除 `internal/biz/service_spec.go` 中无语义增益的 `hasMaskPath` 单行包装。
  - 在 `internal/data/` 统一零值时间转 `*timestamppb.Timestamp` 辅助函数，消除多文件重复判零转换。
  - 在 `internal/service/` 合并 `parseConcreteServiceName` / `parseConcreteRevisionName` 的重复通配校验模式。
  - 将 `RevisionService` 中从服务端入站传输上下文提取并校验 JWT（验签与标准有效期检查，配合长流轮询期的项目权限和资源存续复核，不单独扩展 Identity 实时令牌吊销查询机制）的通用逻辑提炼至 `security/authn/jwt` 可复用辅助函数，避免后续流式 RPC 重复拼装元数据解析。

---

## 7. Servora 框架流生命周期与前端 SSE 增强

### 7.1 `../servora` Go 服务端长流停机与 SSE 握手保活

- **问题根因**：Kratos `v3.0.0` `App` 默认 `stopTimeout == 0`，且 `Server.Start` 派生自未取消的根 `ctx`；当客户端持有 `follow=true` 的长生命周期 HTTP SSE 或 gRPC Server Stream 时，收到 `SIGTERM` 后 `http.Server.Shutdown` 与 `grpc.Server.GracefulStop` 会无限等待活跃流自行返回。
- **设计方案（与 `../servora/TODO.md` 中 Kratos PR #3912 过渡垫片同目录闭环，不修改 `bootstrap`）**：
  1. 利用 Kratos `*khttp.Server` 直接内嵌标准库 `*net/http.Server` 的特性，在 `../servora/transport/server/http/server.go` 构造实例时通过标准库 `srv.RegisterOnShutdown(cancelStreams)` 注册停机通知——`http.Server.Shutdown` 启动瞬间立即触发该回调，同时不取消正在排空的普通短请求的 `ctx`。
  2. 在 `../servora/transport/server/http/stream.go` 的 `StreamContext` 中合并客户端断连信号与上述 `RegisterOnShutdown` 停机信号，并在 `../servora/TODO.md` 统一登记待向 Kratos 上游补充 `RegisterOnShutdown` 流取消。
  3. 在 `../servora/transport/server/http/stream.go` 提供 `NewSSEKeepAlive` 辅助器，封装 SSE 首包静默握手刷新与周期 `: keep-alive\n\n` 注释帧写入，彻底删除 `RevisionService` 上的 `shutdown`、`cancelStreams`、`StopStreams` 及底层 `ResponseWriter` 手写字节。

### 7.2 `../servora/web/packages/proto-utils` SSE 客户端升级与 Console 清理

- **`../servora/web/packages/proto-utils/src/client/sse.ts`**：
  1. **流中途业务错误统一转 `ApiError`**：收到 `event: error` 帧时，复用 `parseKratosErrorBody` 解析 JSON 载荷并构造结构化 `ApiError`；状态码属于 `TRANSIENT_STATUSES`（`408`、`429`、`500`、`502`、`503`、`504`）时按指数退避策略自动重连，非瞬态错误（如 `400`、`401`、`403`、`404`）立即进入 `onError` 并终止。
  2. **连接状态通知与可选意外 EOF 重连**：在 `SSEOptions`（由 `createServerStream` 消费并透传至 transport `serverStream`）新增：
     - `reconnectOnClose?: boolean`（默认 `false`，保持 LRO `watchOperation` 与 `previous=true` 等有限流在服务端关闭连接时触发 `onComplete` 的既有语义；`follow=true` 实时日志流显式传 `true`，当服务端热更新重启或网关空闲掐断导致流静默 EOF 时，自动退避重连而非静默假死）。
     - `onStateChange?: (state: "connected" | "disconnected" | "complete") => void`（连接建立/恢复响应头到达时通知 `"connected"`，断线等待重连时通知 `"disconnected"`，有限流正常结束时通知 `"complete"`）。
- **`app/console/web/src/features/cloudrun/`**：
  - **补齐无直接拒绝证据时的端口诊断文案（`service-model.ts`）**：修改 `diagnosticSummary` 的 `DIAGNOSTIC_REASON_HEALTH_CHECK_FAILED` 分支——当未携带具体 HTTP 错误状态码时，结合 `targetPort` 与 `previousReadyPort`（当 `previousReadyPort && previousReadyPort !== targetPort` 时追加对照）输出清晰提示，例如：`容器未能在规定时间内通过就绪检查。请确认应用已启动并监听配置的容器端口 9847。上一就绪版本使用 9898。`；有明确连接拒绝证据（`DIAGNOSTIC_REASON_CONNECTION_REFUSED`）时继续保持 `无法连接配置的容器端口 9847。请核对应用监听端口。上一就绪版本使用 9898。`。
  - 删除 `revision-log-stream.ts` 中通过 `TransformStream` 包装 `fetch` 探针流的 `observeLogFetch` hack，直接使用升级后的 `createServerStream` / transport `serverStream` 选项。
  - 删除 `use-revision-logs.ts` 中手写的 `parseKratosErrorBody(error.cause)` 转换逻辑；移除所有 `LogGap`、`gaps`、`includeGaps`、`archived`、`showArchived`、`podName` 请求入参相关死代码。
  - 整理 `log-buffer.ts` 方法命名（`metadata` -> `sanitizeMetadata`、`body` -> `sanitizeLogBody`、`download` -> `toPlainText`），并合并 `service-model.ts` 与 `traffic.ts` 中重复的 `revisionName` / `belongsToService` 辅助函数。
