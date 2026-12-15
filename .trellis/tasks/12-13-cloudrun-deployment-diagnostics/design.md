# Cloud Run 部署诊断与应用日志：技术设计

[产品需求与验收](prd.md) · [Proto 字段与迁移](contracts.md) · [实施与验证清单](implement.md) · [PCR 总体设计](../12-13-cloudrun-roadmap/design.md) · [集群实现核对](research/revision-behavior.md) · [三平台对照](research/platform-diagnostics.md)

先用 `9898 → 9847` 的部署故障验证用户能否看懂日志页。日志存储负责事后回查，实时追踪尽力补入近期记录。集群连通性和启动顺序由运维保障。

## 1. 已确认的分工

| 数据 | 来源和存储 | 谁读取、何时失效 |
|---|---|---|
| 当前运行状态 | Knative Service、Revision、Route 和 Pod，仍通过地域集群直读 | CloudRun 判断已生效路由、就绪状态和能否切流；不从历史快照恢复运行态 |
| 发布历史 | CloudRun 的 PostgreSQL 独立历史表，保存脱敏版本快照、发布经过和关键诊断 | 原服务存续期间可读；目录硬删除时一并移除。原始 Kubernetes Events 仍按集群期限过期 |
| 代理探测证据 | CloudRun 在实例就绪受阻时限量读取 `queue-proxy` 日志 | 核实版本和目标端口后只保存脱敏诊断摘要，代理原文不向租户开放 |
| 应用日志 | 每个工作负载集群的 OTel Collector Contrib DaemonSet 采集，批量写入 ClickHouse 租户日志专库 | CloudRun 经 `infra/logging` 检索和追踪；按发生时间默认保留 7 天，删除服务后立即禁止读取 |
| 平台审计和运维 | Audit 记录管理操作；OpenObserve 仅用于内部运维 | 不向 Audit、审计 Topic、业务 PostgreSQL 或运维 OpenObserve 投递租户应用日志正文。生产日志负载不得挤占审计存储 |

`infra/logging` 是各 Kubernetes 业务可复用的进程内 Go 包。它复用 Servora 的 ClickHouse 适配，提供 `List` 历史查询和 `Watch` 增量追踪。业务服务负责授权和资源归属，传入允许读取的容器。共享包无需了解 CloudRun、Knative 或具体的业务表。

CloudRun 保持零出站内部 gRPC 依赖。业务服务可共享日志库配置并按需读写，不强制每个产品独立只读账号。首期只使用一张标准应用日志表，`infra/logging` 负责读取。

本设计扩展[当前单表目录约定](../../spec/cloudrun/architecture.md#L3-L6)：历史记录只描述已经发生的事实，不改 `cloudrun.services` 表结构，不持久化实时实例数或当前分流，不双写期望规格，不让快照参与调谐。控制器跟随上游正式版升级，保持现有路由拓扑，不定制 Knative 控制面或引入 BuildKit。部署与切流仍不用 LRO。

### 版本选择与锁定

以[交付约束](prd.md#交付约束)为准。实施和提交前按各自上游发布通道检查 OTel、Kubernetes、客户端及控制器。镜像采用明确版本和对应的多架构索引摘要，检查目标平台可用性。依赖与控制器清单按正式版本锁定。禁止把浮动 `:latest`、候选版或旧文档中的示例当成交付版本。若最新正式版之间不兼容，列出冲突与验证结果，先解决或取得明确取舍，不能静默降级。

下表是规划时核对的上游发布记录，不是长期固定版本。实施时重新查版，包括当前镜像仓库的索引摘要。本次查到的 `otel/opentelemetry-collector-contrib:0.167.0` 索引为 `sha256:f563e1c93442c64c14b6922c9ec92ef611b74af509987e17014e685d64f2b8d0`。

| 对象 | 上游证据 | 落点 |
|---|---|---|
| Collector Contrib | [v0.167.0](https://github.com/open-telemetry/opentelemetry-collector-releases/releases/tag/v0.167.0)，[镜像索引](https://hub.docker.com/v2/repositories/otel/opentelemetry-collector-contrib/tags/0.167.0)含 amd64、arm64 | 节点 DaemonSet 和复用的运维 Collector 都查版。按[发行清单](https://github.com/open-telemetry/opentelemetry-collector-releases/blob/v0.167.0/distributions/otelcol-contrib/manifest.yaml)验内置组件。此版的 filelog、ClickHouse exporter 为 v0.167.0，k8sattributes 和 transform 为 v1.6.0，不按镜像版本拼模块号 |
| Go 依赖和工具 | [OTel Go](https://github.com/open-telemetry/opentelemetry-go/releases/latest)、[Kubernetes 稳定版](https://dl.k8s.io/release/stable.txt)、[client-go](https://proxy.golang.org/k8s.io/client-go/@latest) | 规划时分别为 v1.48.0、v1.37.4、v0.37.4。核对 `go.mod`、`go.sum`、`mise.toml` 和实际集群；`k8s.io/api`、`apimachinery`、`client-go` 对齐同一发布系列。集群升级由运维执行 |
| 集群控制器与清单 | [Knative Serving](https://github.com/knative/serving/releases/latest) 1.24.2、[net-gateway-api](https://github.com/knative-extensions/net-gateway-api/releases/latest) 1.24.1、[Envoy Gateway](https://github.com/envoyproxy/gateway/releases/latest) 1.10.1、[cert-manager](https://github.com/cert-manager/cert-manager/releases/latest) 1.21.3 | [当前下载配置](../../../just/k8s.just#L7-L14)共用一个 Knative 版本。Serving 与网络适配器分别解析和锁定；Serving CRD、控制器、代理镜像取自同一发布。同步 `deploy/k8s/vendor/` 和部署说明 |

## 2. D1 发布观察与端口诊断（已确定）

CloudRun 复用[多集群连接池和现有客户端](../../spec/plateau/infra/k8s.md#L36-L50)，在后台通过 List/Watch 观察受管的 Configuration、Revision、Pod 和 Event。当前运行状态按需直读，发布历史按第 3 节记录。节点 Collector 只采集应用日志。这条路径沿用现有部署拓扑。

### 2.1 就绪受阻时读取代理日志

1. 应用和代理已运行但就绪检查受阻时，CloudRun 通过 `pods/log` 限量读取 `queue-proxy` 的混合输出。限定行数、字节数和请求时长，关闭 `Follow`，按 [Pod 日志参数约定](https://github.com/kubernetes/api/blob/v0.37.4/core/v1/types.go#L7611-L7639)省略 `Stream`。
2. 首次没读到明确原因时，对同一 Pod UID 的这次受阻过程最多再延迟读取两次，无需等待新的 Pod 通知。命中、恢复就绪、实例消失或发布结束即停止。补读间隔按实际部署验证，避免依赖特定 Knative 版本的探测周期。
3. 核实实例归属及当次探测目标，按第 3.2 节判断原因并保存到 PostgreSQL。若 Pod 回收过快，只有检查失败的证据，就提示「就绪检查未通过」。

### 2.2 验证 D1（AC1、AC2、AC6、AC16）

- 控制台关闭，`00001` 承接全部流量。`00002` 首次读取为空，之后才出现 `9847` 拒绝连接，期间一直未就绪。无需新通知即可补读并记录一次诊断。实例回收后首次打开页面，仍能看到原因、上一就绪版本端口 `9898` 和实际流量。应用日志限流不影响这条路径。
- 若只读到内部探测超时、`503`，或读取前 Pod 已回收，不宣称应用端口拒绝连接，不展示代理原文。

## 3. 发布过程、状态和归档

### 3.1 归并发布过程（R2、R4、R8；AC3、AC10 至 AC12）

1. 区分 PCR 目录 UID、Knative Service UID、Configuration UID 和 Revision UID。先核实项目、地域、受管命名空间及对象所有者，再按集群、原服务身份、`Configuration UID + generation` 关联一次发布。同名重建和不同代次分别记录。
2. 同代 `CreationFailed` 仅记创建受阻，归并次数、时间及脱敏原因。以实际观测的代次和 [Revision 的控制器归属与标签](https://github.com/knative/serving/blob/knative-v1.24.2/pkg/reconciler/configuration/resources/revision.go#L100-L112)关联后来创建的版本。[事件对象引用](https://github.com/kubernetes/api/blob/v0.37.4/core/v1/types.go#L7800-L7830)没有 `generation`，不得按名称、时间或收到事件时的最新代次猜测。关联创建成功后转入就绪判断，不立即报成功。
3. 核实未创建版本就被下一代取代时，保留一条服务级发布摘要，通过 `ListServiceEvents` 查阅，不造 Revision，不引入独立 Deployment 资源或 RPC。不能仅凭一次观察中断就断言从未创建版本。镜像解析失败时如已有 Revision，仍记在该版本下。
4. 在版本存续时保存公开只读投影和已核实的结果，按服务和版本 UID 去重。仅保存允许读出的配置、镜像引用及可用摘要、创建时间与故障摘要。禁止存储 Secret 内容、`secret_value`、`RegistryAuth.password` 或含凭据的底层错误，沿用[只写凭据规则](../../spec/cloudrun/backend.md#L20-L23)。终态仅更新所属发布，不让旧事件改写后续版本。
   在首次确认版本及其归属时写入脱敏快照，后续按版本 UID 更新发布结果。首次确认 Pod 归属时即写入第 5.1 节的映射，无需等待就绪或首次日志查询。
5. 只有确认特定 UID 的版本被回收才标记归档。零流量、缩零、连接失败、未完成首次同步均不能用作删除证据。归档不是历史部署结果，和原成功或失败状态并列。

### 3.2 状态和故障判断（R1 至 R4；AC1 至 AC4、AC6）

- 服务看主入口的实际路由和目标就绪状态；版本看自己的阶段，展示已观测流量，不能从最新创建版、上一就绪版或期望分流反推。如果集群不可达，遵守当前错误约定，不把旧快照说成实时结果。
- 两个源计数均已观测到时设置 `replica_counts_known`。`actual_replicas` 表示就绪数。区分未启动、已启动未就绪、就绪、确认空闲缩零和失败。终态和原始故障分开存储，`ProgressDeadlineExceeded` 不覆盖更具体的已观测原因。
- 解析条件、应用容器的等待及退出信息、探针目标和事件。对 `queue-proxy` 仅提取可核实的探测时间、目标、结果等白名单信息。只有实际目标拒绝连接才可报告端口故障；`8012`、`8013` 超时或 `503` 单独只支持检查未通过。内部代理原文不进入租户终端、公开错误或历史快照。
- 后端提供结构化阶段、原因、受影响字段和可核实的值。前端按原因展示中文提示。八类故障的证据与反例见[分类对照](research/platform-diagnostics.md#原稿八类问题逐项核对)。部署诊断必须独立于应用日志限流，不能只靠检索应用日志补建发布历史。

## 4. 接口和控制台

### 4.1 读取契约（R4 至 R8）

字段和迁移见 [Proto 增量草案](contracts.md)。`GetRevision` 提供所选版本的诊断，`GetService` 提供当前线上流量。只新增 `ListRevisionLogs` 用于回看和向前翻页，`WatchRevisionLogs` 继续返回 `stream LogEntry`。即使应用还没写出一行，诊断也能单独展示。

CloudRun 每次查询和重连都验证 JWT、OpenFGA `can_view_cloudrun` 和资源归属。沿用[流式鉴权](../../spec/cloudrun/backend.md#L24)和[网关超时豁免](../../../deploy/k8s/gateway/traffic-policy.yaml#L55-L71)。关闭页面、切换版本或删除服务时终止对应订阅。查询范围由服务端决定，租户筛选只能缩小范围。

### 4.2 Console（R1、R2、R4、R5；AC1、AC3、AC5 至 AC7）

**日志页首屏**先显示所选版本的部署阶段和当前流量，再给出原因和操作。按 [AC1 的状态契约](contracts.md#1-服务状态部署和诊断)，等待期间即使确认端口 `9847` 拒绝连接，标题仍显示「版本 00002 等待就绪」，下方同步提示端口问题。以下示例适用于部署已超时且已确认 `9847` 拒绝连接的情况。

> **版本 00002 部署失败**　当前流量仍由 00001 承接（100%）。
>
> 无法连接容器端口 9847。上一就绪版本使用 9898。请核对应用监听端口和部署配置。
>
> 重新部署　查看事件

终端上方的诊断独立于日志视图。没有拒绝证据时用 AC2 的就绪检查提示，不能把上一就绪版本的端口当成本版实际监听端口。

`重新部署` 复用[现有服务编辑入口](../../../app/console/web/src/features/cloudrun/components/deploy-service.tsx#L18-L55)，以当前服务配置初始化。根据 `diagnostic.field_path` 定位允许编辑的字段。历史版本只提供对比，不回填旧配置。沿用现有写权限、冻结检查与 `etag`，由用户确认变更后提交，不新增重试 RPC。

**同一批输出，两种视图（R5、AC5）**。在 `log-terminal-view.tsx` 工具栏的筛选框旁提供 `易读` / `原始输出` 切换。默认 `易读`。`log-buffer.ts` 分开保存可安全显示的正文和元数据，两种视图从同一份缓存渲染。

| 视图 | 同一条 `LogEntry` 的展示 |
|---|---|
| 易读 | `10:42:07  实例 a3f2  stdout  Server listening on :9898` |
| 原始输出 | `Server listening on :9898` |

- 原文视图只显示应用的 `message`，不拼平台前缀、颜色或补入标记。[当前 `safeText`](../../../app/console/web/src/features/cloudrun/log-buffer.ts#L7-L12) 的 `\p{Cc}` 会连同 Tab 和换行一起删除。元数据仍按单行净化。正文先剥离完整 ANSI/CSI、OSC 序列，将 CRLF 归一为 LF，保留 LF、Tab 和普通空格，再过滤其余控制字符和双向控制符。按记录恢复行分隔，保留空正文，避免重复添加换行。复制和下载复用安全正文，终端绘制时才适配换行。原文指已采集的应用文本。
- 视图是本地显示状态，不进入 Query 键、SSE 参数或组件挂载键。切换时从已有记录重绘，沿用当前暂停状态、筛选与订阅。关键词匹配正文。原文模式复制和下载当前已加载的匹配正文，诊断、日志缺口和来源详情留在正文之外。
- 易读模式下短实例标识冲突时延长至可区分。多实例需要定位单一来源时沿用实例选择器。两种视图共用 `user-container` 范围，不能通过切换读取 `queue-proxy` 或其他容器，Proto 和 `infra/logging` 不需要感知视图。

独立终端路由 `/projects/$projectId/cloudrun/$locationId/services/$serviceId/logs`。旧 `?tab=logs` 和 `?tab=logs&revision=...` 转到新页并保留选中版本。未指定版本才选择最新版本，显式选择失效时引导重选。服务列表、顶栏、横幅、版本列表和抽屉共用此入口。路由切换释放连接，迟到响应不得污染新版本。

概览与抽屉的 `Conditions` 默认折叠。服务状态与版本阶段分别渲染，调谐期间同步刷新服务、版本、事件，不能等 `reconciling` 结束才失效。文案与可见操作以 [R5](prd.md#r5-单概念精简导航与独立容器日志页) 为准，替换原 `概览与配置`、`版本与流量`、`实时日志`、`诊断事件`、`部署新版本`、`编辑设置`、`管理流量`、`变量和密钥` 等旧文案。

**事件摘要（R4、AC4）**。[当前事件页](../../../app/console/web/src/features/cloudrun/components/service-events.tsx#L32-L43)直接渲染 `event.message`。改为复用部署诊断的文案映射，按 `event.diagnostic.reason` 和已核实的字段生成中文原因和建议。`internalProbe` 标识平台检查来源。缺少诊断时按已知事件类型给出可核实的简述，未知类型仅展示事件类别和详情入口。技术详情按行展开，只展示服务端已脱敏的集群事件。应用 `LogEntry.message` 独立渲染，不按地址或报错字符串改写正文或判断故障。

## 5. 应用日志写入与读取

**沿用 OTel 标准表。** 按[版本选择与锁定](design.md#版本选择与锁定)选用最新正式版 `otelcol-contrib` 的内置 ClickHouse exporter，目标为 `logging.otel_logs`。CloudRun 先接入。其他业务可复用查询组件，保留策略不同的业务无需共用同一张表。

- [Exporter 默认配置](https://github.com/open-telemetry/opentelemetry-collector-contrib/blob/v0.167.0/exporter/clickhouseexporter/README.md#L360-L376) 中 `create_schema` 为 `true`。有建库建表权限时，启动会创建缺失的库和表。`ttl` 默认 `0` 表示不自动过期。Go 包不维护 DDL。
- [上游表模板](https://github.com/open-telemetry/opentelemetry-collector-contrib/blob/v0.167.0/exporter/clickhouseexporter/internal/sqltemplates/logs_table.sql) 已有 `Timestamp`、`Body`、`EventName`、`ResourceAttributes`、`LogAttributes` 和常用 Kubernetes 物化列。不增加产品专属列或索引。[生产部署建议](https://github.com/open-telemetry/opentelemetry-collector-contrib/blob/v0.167.0/exporter/clickhouseexporter/README.md#L456-L462)是由部署流程统一建表，节点端设 `create_schema: false`。

### 5.1 最小身份和写入路径（R5 至 R7；AC5、AC6、AC8）

- 节点采集器读取容器文件，持久化读取位置，使用有上限的缓冲和重试。PCR 只允许 `user-container` 的应用输出。按标准容器文件布局启用 `filelog.include_file_path` 与 [container 解析器](https://github.com/open-telemetry/opentelemetry-collector-contrib/blob/v0.167.0/pkg/stanza/docs/operators/container.md#L25-L88)，从路径取得 `k8s.pod.uid`、`k8s.container.name`、`k8s.container.restart_count` 等资源属性，从 `LogAttributes` 读取 `log.iostream` 区分 stdout 和 stderr。
- 在租户 `filelog` 接收器显式设置 `preserve_leading_whitespaces: true` 和 `preserve_trailing_whitespaces: true`，两项在[参考发行版默认均为 false](https://github.com/open-telemetry/opentelemetry-collector-contrib/blob/v0.167.0/receiver/filelogreceiver/README.md#L38-L39)。解析后保留空正文记录，写入和查询均不裁剪正文或按空值丢行。用 [AC5 样本](implement.md#ac5-逐行样本) 验证采集结果。
- 文件路径不含集群身份。部署时由可信配置统一提供标准属性 [`k8s.cluster.uid`](https://opentelemetry.io/docs/specs/semconv/resource/k8s/)，其值为该集群 `kube-system` 命名空间的 UID。控制面与采集器使用同一标识，租户输出不能覆盖它。Exporter 只写入收到的属性，自动建表无法补齐身份。
- CloudRun 持久记录 `(cluster_id, pod_uid) → (project_id, location_id, service_uid, revision_uid)`，覆盖日志可查期、允许补读期和删除清理所需时间。查询时先按已授权业务资源查出对应的集群、Pod 和允许的容器，再由 `infra/logging` 按完整组合过滤。各集群的 Pod 集合不得交叉匹配。无授权目标返回空结果，不放宽成全表查询。缺失或冲突的归属保持不可见，禁止按名称、IP 或最新版本回填，补齐时仍校验删除与过期状态。
- 复用现有 Pod 观察。按容器名从 `status.containerStatuses` 读取 `user-container` 的 [restartCount](https://github.com/kubernetes/api/blob/v0.37.4/core/v1/types.go#L3556-L3560)，在同一条 `(cluster_id, pod_uid)` 归属记录上保存并随状态更新。未观测到与已确认零次重启分开存储。Pod 回收后保留最后确认的值。无需新观察器或为每次查询调用集群。
- 采集器元数据缓存不能替代持久归属表。AC8 覆盖采集器重启、积压超过[实际删除缓存期](https://github.com/open-telemetry/opentelemetry-collector-contrib/blob/v0.167.0/processor/k8sattributesprocessor/README.md#L241)、跨集群相同 Pod UID、同名服务重建、伪造正文和归属迟到。早期核对见[短命 Pod 依据](research/revision-behavior.md#设计验收短命-pod-的日志归属)。

### 5.2 回看与实时追踪（R6、R7；AC7 至 AC9、AC17）

**D2 统一读取。** `List` 和 `Watch` 都读取 `logging.otel_logs`，CloudRun 通过已有 SSE 或 gRPC 流推送。正常负载下以秒级可见为目标。`pods/log` 只用于 D1。用单条和连续输出验证产生到显示的延迟。厂商依据见[三平台对照](research/platform-diagnostics.md)。

**D3 显示顺序。** 终端沿用[追加输出](../../../app/console/web/src/features/cloudrun/log-buffer.ts#L23-L38)。迟到行保留原时间，追加到末尾并标明「补入」。回看时按发生时间排列。写入前按行数和字节数分批，待写输出不参与回看缓存淘汰。回看沿用当前 [2000 行、8 MiB 本地缓存](../../../app/console/web/src/features/cloudrun/log-buffer.ts#L3-L4)，更多内容从历史查询取得。

**D4 轻量追踪。** 页面打开时读取最近一页。追踪和重连用相同筛选重查最近一小段时间，以当前页面缓存中的记录 UID 跳过重叠。空首屏仍可等待新日志。断线期间保留现有内容，恢复后提示可回查对应时段。超出回扫范围、太晚入库或归属较晚确认的记录通过历史查询找回。例见 [AC9](prd.md#acceptance-criteria)。

版本订阅每批刷新已授权容器范围，纳入同版本新实例。指定实例时按原 `(cluster_id, pod_uid)` 限定。缩零时等待，查询不触发唤醒。停止条件为取消、版本回收、服务删除或失去权限。

### 5.3 容量与缺口（R10；AC15、AC16）

应用输出尽力采集。采集端按实例限制行数与字节数，允许启动突发；阈值按实测容量确定。只有采集端确认丢弃且能关联可信实例时，CloudRun 才按原因和时段归并为 `LogGap`，历史查询通过 `ListRevisionLogsResponse.gaps` 返回，追踪仅在请求 `include_gaps=true` 时发送 `LogEntry.gap`。丢弃数不明时省略。节点总量、队列积压和空日志不用于判定某个租户丢失了日志。诊断、缺口通知和审计不消耗应用日志限额。

逐集群核实 kubelet 的 `containerLogMaxSize`、`containerLogMaxFiles`、`containerLogMonitorInterval`、`containerLogMaxWorkers`。按容器密度、写入峰值和轮转延迟预留临时存储及系统盘余量。Collector 检查点和持久队列放在有容量上限的卷或磁盘配额内，监测实际用量，不能将[队列条目数](https://github.com/open-telemetry/opentelemetry-collector-contrib/blob/v0.167.0/exporter/clickhouseexporter/README.md#L419-L420)当作磁盘上限。

AC15 记录节点规格、同节点实例数、输出速率、持续时间和磁盘安全余量。让项目 A 持续输出跨越多次实际轮转，B 输出连续标记同时接收探测请求。再暂停下游写入，核查缓冲盘上限、节点余量和 `DiskPressure`，恢复后验证 B 可追踪和回查。AC16 分开注入限流丢弃、超出缓冲容量、仅暂时积压三种情况，检查用户提示与诊断独立性。

#### AC16 首项验证：丢弃后没有下一行

以下是需要用所选发行镜像验证的方案。标准 exporter 能写 [EventName](https://github.com/open-telemetry/opentelemetry-collector-contrib/blob/v0.167.0/exporter/clickhouseexporter/exporter_logs.go#L168-L170)，不会自行产生带实例身份的丢弃证据。[Collector 自身的失败计数](https://opentelemetry.io/docs/collector/internal-telemetry/)不足以独立判定具体实例丢失了几行。

1. **产生**：在实际执行限流或确认不可恢复丢弃的位置生成缺口摘要，按可信集群、Pod、容器、重启序号和原因定时结算。即使应用停止打印，仍须独立触发发送。优先验证官方发行包能否提供这项信号。不能取得可信归属时停止该方案评审，不能用节点总数、推测或手工插入替代验证。
2. **传递**：通过不受应用限流的独立 exporter 队列写入同一张 `logging.otel_logs`，不增服务或新表。保留 `EventName=plateau.logging.gap` 专用于可信采集路径，正文为空。`ResourceAttributes` 使用与所属应用相同的资源组合，`LogAttributes` 记录缺口 UID、影响时段、原因及可选数量。应用路径清除保留标记，禁止从应用 JSON 生成该事件。
3. **查询**：`infra/logging.List` 按相同授权目标与保留期单独查询重叠时段的缺口。缺口不参与正文关键词、分页和 `has_previous` 判断。`Watch` 在 `IncludeGaps` 开启时每轮也查缺口，即使正文返回零行。按缺口 UID 合并并独立发送，不用正文回调带出缺口。CloudRun 将其转换为公开的 `LogGap`。证据随所属数据过期或清理。

### 5.4 D4 共享 Go 包的调用契约（草案）

`*logging.Reader` 仅持有 ClickHouse 连接及保留期和轮询参数。下列 `ReaderAPI` 展示方法签名，调用方按需声明接口。`Resolve` 让业务层在追踪期间更新授权范围。

```go
package logging

import (
    "context"
    "time"

    "github.com/ClickHouse/clickhouse-go/v2/lib/driver"
)

type Target struct {
    ClusterUID, PodUID, Container string
    Restart *uint32
}

type Scope struct {
    Binding string
    Targets []Target
}

type Resolve func(context.Context) (Scope, error)

type Filter struct {
    Start, End time.Time
    Keyword string
}

type ListRequest struct {
    Filter Filter
    PageSize int
    PageToken string
}

type WatchRequest struct {
    Filter Filter
    TailLines int
    Since time.Duration
    IncludeGaps bool
    Follow bool
}

type Record struct {
    ID, PodUID, PodName, Stream, Body string
    Time time.Time
}

type Gap struct {
    ID, PodUID, Reason string
    Start, End time.Time
    DroppedCount *int64
}

type Page struct {
    Records []Record
    Gaps []Gap
    NextPageToken string
    RetentionStart time.Time
}

type Reader struct {
    conn driver.Conn
    retention, pollInterval time.Duration
}

type ReaderAPI interface {
    List(context.Context, Scope, ListRequest) (Page, error)
    Watch(context.Context, Resolve, WatchRequest, func(Record) error, func(Gap) error) error
}
```

| 文件 | 实现职责 |
|---|---|
| `infra/logging/reader.go` | `NewReader(conn driver.Conn, retention, pollInterval time.Duration) (*Reader, error)`。复用连接池，每条订阅只在进程内记录本次查询进度 |
| `infra/logging/query.go` | 按已授权的容器组合、时间和关键词查询，处理历史翻页，返回需要显示的字段 |
| `infra/logging/watch.go` | 定时按授权范围查正文和请求的缺口，两种回调在同一循环串行发送，互不依赖。上下文取消、授权或发送失败时返回 |
| `app/cloudrun/service/internal/data/revision_logs.go` | 解析权限范围，映射 `Record` 与 `Gap`，分别产生应用行和已确认的缺口提示 |

**资源与注入**。比照 [Audit 的连接构造](../../../app/audit/service/internal/data/data.go#L32-L53)，复用 Servora `clickhouse.NewConnOptional` 返回的 `driver.Conn`，在 `cmd/server/main.go`、`wire.go` 和 [data.ProviderSet](../../../app/cloudrun/service/internal/data/data.go#L32-L51) 装配 `*logging.Reader`。连接池由 Wire cleanup 关闭，包内不再建池。查询上下文从 HTTP 或 gRPC 传到底层，关闭一条订阅只释放自己的计时器和行游标。

`Binding` 由服务端根据已核实的主体、服务 UID、版本 UID 和可选的固定实例确定，只用于约束历史翻页。翻页时重新鉴权。无可查容器时返回空页或等待。`Restart` 指定重启序号，零有效。

**上次容器（AC6）**。CloudRun 对授权范围内每个 Pod 单独取已确认的应用重启次数 `n`。仅 `n > 0` 时生成 `Target.Restart = n - 1`，未知或为零时跳过该 Pod，不能放宽为全部运行次数。`has_previous` 与 `previous=true` 使用同一组精确目标和筛选条件。前者用存在性查询，至少命中一条保留期内的应用日志才为真。新容器可能尚未输出，禁止用日志库的最大序号推算当前次数，也不回退到更早的记录。

### 5.5 ClickHouse 查询

使用服务端参数，以下为查询的公共部分。`targets` 来自已验证的 `Scope`，按完整元组比较，空列表不执行 SQL。指定重启序号时把 `toUInt32OrNull(ResourceAttributes['k8s.container.restart_count'])` 加入对应元组比较，不把缺失值当作零。仅当关键词非空时附加 `position(Body, {keyword:String}) > 0`，按区分大小写的字面量匹配。保留精确到纳秒的时间，统一使用 UTC `[start, end)`，无上限时去掉上界。

```sql
SELECT Timestamp, LogAttributes['log.record.uid'] AS record_id,
       ResourceAttributes['k8s.pod.uid'] AS pod_uid,
       ResourceAttributes['k8s.pod.name'] AS pod_name,
       LogAttributes['log.iostream'] AS stream, Body
FROM otel_logs
WHERE (ResourceAttributes['k8s.cluster.uid'], ResourceAttributes['k8s.pod.uid'],
       ResourceAttributes['k8s.container.name']) IN {targets:Array(Tuple(String,String,String))}
  AND EventName != 'plateau.logging.gap'
  AND Timestamp >= {start:DateTime64(9, 'UTC')}
  AND Timestamp < {end:DateTime64(9, 'UTC')}
```

1. 采集端在导出前为每条输出设置 [`log.record.uid`](https://opentelemetry.io/docs/specs/semconv/registry/attributes/log/#log-record-uid)，写入标准表已有的 `LogAttributes`。导出重试沿用原值。相同时间、相同正文的两行也有不同标识。
2. `List` 按 `(Timestamp, record_id)` 倒序取 `page_size + 1` 条，本页正序展示。下一页从本页最小键向前查。页令牌只保存翻页键和查询范围摘要，遵守当前保留期和授权。服务端不保存查询会话。
3. `Watch` 首次按 `tail_lines` 取最近 N 行。追踪期间复用相同查询和排序键，分批读到当前，回扫时用有界的近期 UID 集合去重。同一连接中只对已成功发送的记录去重。重连时由页面再次按当前筛选发起追踪。查询失败与无输出分别提示。

**实现范围**。使用标准表和普通查询即可。PostgreSQL 只保留业务历史与归属、清理所需数据。追踪不依赖数据库写入顺序，首期不提供跨会话逐条送达保证。

## 6. 留存、迁移与清理

- **R9、AC13** 拟在 [Cloudrun 私有配置](../../../app/cloudrun/service/internal/conf/cloudrun.proto#L11-L89) 增加 `optional int32 log_retention_days = 15`，中文说明，Servora 默认 `7`，校验至少 `1`。沿用 [cloudrun.yaml](../../../app/cloudrun/service/configs/cloudrun.yaml#L1-L6) 配置 `CLOUDRUN_LOG_RETENTION_DAYS`，不暴露到租户服务模板。部署从同一个值生成查询窗口和应用表 TTL，7 天对应 exporter 的 `ttl: 168h`。已有表不会因 `CREATE TABLE IF NOT EXISTS` 自动更新 TTL，变更保留期时由部署流程同步[修改表 TTL](https://clickhouse.com/docs/reference/statements/alter/ttl)。查询即时排除过期记录，不等后台清理，也不改动审计或其他产品的保留策略。
- **R9、AC14** 沿用 [`DeleteService` 的删除顺序](../../../app/cloudrun/service/internal/biz/service.go#L165-L189)。远端删除未确认时保留目录和历史。目录、历史硬删除和登记清理任务在同一数据库事务内完成。清理任务保留原服务 UID 与对应的集群、Pod 和容器组合，用这些组合异步清理 ClickHouse 中的日志，不依赖额外的服务 UID 列。提交后拒绝历史、续读和后续流式输出，迟到数据不可重新发布。覆盖存储暂时不可用、订阅跨副本和同名重建。
- **上线**：先部署历史存储、权限和采集依赖，按可核实身份建立存续对象快照，再启用查询与控制台。无法还原启用前已回收的对象和已消失日志，不伪造历史。验证老客户端对新增字段、原流式接口和旧链接的行为。
- **回退**：保留旧接口可读性，停止新入口前先保护授权、删除和过期检查。暂停异常写入而不删历史表或清理任务，恢复后按身份重放。不得把已删除或过期的数据重新开放。

## 现状与设计依据

下列位置记录改动前的行为，供设计和实施复核。历史源码链接中的版本仅说明当时的行为；实施以本任务的最新正式版要求为准。

- [副本字段](../../../proto/plateau/cloudrun/v1/revision.proto#L91-L92) 是非可选 `int32`，[当前投影](../../../app/cloudrun/service/internal/data/revision.go#L516-L522)将缺失值归零。[Service](../../../proto/plateau/cloudrun/v1/service.proto#L174-L211) 和 [Revision](../../../proto/plateau/cloudrun/v1/revision.proto#L73-L97) 暴露的底层条件不足以表达按版本归因的阶段和故障。
- [默认 TCP 就绪探测](research/revision-behavior.md#revision-条件pod-状态事件和日志不是同一信号)与显式 `startup_probe` 不同。`dial tcp 127.0.0.1:9847: connect: connection refused` 可能只在代理标准错误出现。[现有角色](../../../deploy/k8s/apps/rbac.yaml#L89-L98)已有 Pod 读取、日志读取与事件列举权限，但[缺少 Configuration 读取与相应 watch 权限](../../../deploy/k8s/apps/rbac.yaml#L95-L103)。按 D1 仅给实际观察方补足必要权限。
- [事件收集](../../../app/cloudrun/service/internal/data/revision.go#L379-L427)遗漏 Configuration，[按存续 Pod UID 过滤](../../../app/cloudrun/service/internal/data/revision.go#L399-L428)会漏掉回收前的 `Unhealthy`、`Failed`、`BackOff`。参见 [Knative 的同代重试](https://github.com/knative/serving/blob/knative-v1.24.1/pkg/reconciler/configuration/configuration.go#L66-L99)。[现有事件 RPC](../../../proto/plateau/cloudrun/v1/service.proto#L422-L434) 只接受 `parent`，按[最近发生时间和 UID 倒序截断](../../../app/cloudrun/service/internal/data/revision.go#L455-L466)，[上限 100 条](../../../app/cloudrun/service/internal/biz/consts.go#L22)。AC12 验证第 101 条仍能直接筛到。
- [现有流式接口](../../../proto/plateau/cloudrun/v1/revision.proto#L23-L37)依赖 [Pod Logs](../../../app/cloudrun/service/internal/data/revision.go#L242-L254)，[版本查找和列表](../../../app/cloudrun/service/internal/data/revision.go#L59-L128)依赖存续 Revision。Pod 消失和 [Revision GC](https://github.com/knative/serving/blob/knative-v1.24.1/pkg/reconciler/gc/gc.go#L36-L163)是两件事。
- [平台运维 Collector](../../../deploy/k8s/infra/configs/otel-collector.yaml#L29-L43)接收 OTLP，不采集各节点的租户日志。[容器资源配置](../../../app/cloudrun/service/internal/data/service_knative.go#L117-L137)只声明 CPU 和内存。运行时先写盘，Collector 后读取；[kubelet 周期轮转](https://kubernetes.io/docs/concepts/cluster-administration/logging/#log-rotation)与采集限流均不能保证瞬时磁盘硬上限。
- [状态映射](../../../app/console/web/src/features/cloudrun/service-model.ts#L31-L39)混用服务和版本状态。[详情页](../../../app/console/web/src/features/cloudrun/components/service-detail.tsx#L22-L27)将 `@wterm/react` 终端并列为主标签。[抽屉](../../../app/console/web/src/features/cloudrun/components/revisions.tsx#L142-L145)和[事件视图](../../../app/console/web/src/features/cloudrun/components/service-events.tsx#L32-L45)平铺原始条件和代理事件。[缓存失效逻辑](../../../app/console/web/src/features/cloudrun/api.ts#L84-L93)等到调谐结束才更新版本及事件。

## 实施验证

按[实施清单](implement.md)先查版、锁定交付镜像并验证 AC16 的采集证据。在这套版本上验证部署诊断、历史回查、追踪和授权。限额、缓冲空间和验证负载按实际容量确定。
