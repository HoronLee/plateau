# CloudRun 诊断与日志的 Proto 增量草案

[设计 §4](design.md#4-接口和控制台) · [Go 查询契约](design.md#54-d4-共享-go-包的调用契约草案) · [实施清单](implement.md)

D5 评审稿。现有 `plateau.cloudrun.v1` 内新增一个 RPC `RevisionService.ListRevisionLogs`。版本详情、事件、实时流沿用已发布的名称和路径。无需新增 `LoggingService`、`Deployment` 或 BSR 模块。`infra/logging` 只依赖 Go 查询类型。下方各段均为增量，按首行标记并入原声明或添加新声明。已有字段的类型、存在性和编号均保留。`google.protobuf.Timestamp` 使用 UTC，字段沿用 ProtoJSON 小驼峰命名。

## 1. 服务状态、部署和诊断

在 [service.proto](../../../proto/plateau/cloudrun/v1/service.proto#L165-L211) 增加共用类型。`revision.proto` 已经导入该文件，反向导入会造成循环。状态分开传递，控制台无需从 `conditions[].message` 解析故障。

```proto
// service.proto | new
// 主入口当前能否承接流量。比例仍从 Service.traffic_statuses 读取。
enum ServingState {
  SERVING_STATE_UNSPECIFIED = 0;
  SERVING_STATE_SERVING = 1;
  SERVING_STATE_UNAVAILABLE = 2;
  SERVING_STATE_UNKNOWN = 3;
}

enum DeploymentPhase {
  DEPLOYMENT_PHASE_UNSPECIFIED = 0;
  DEPLOYMENT_PHASE_STARTING = 1;
  DEPLOYMENT_PHASE_WAITING_FOR_READINESS = 2;
  DEPLOYMENT_PHASE_READY = 3;
  DEPLOYMENT_PHASE_SCALED_TO_ZERO = 4;
  DEPLOYMENT_PHASE_FAILED = 5;
}

enum DiagnosticReason {
  DIAGNOSTIC_REASON_UNSPECIFIED = 0;
  DIAGNOSTIC_REASON_CONNECTION_REFUSED = 1;
  DIAGNOSTIC_REASON_HEALTH_CHECK_FAILED = 2;
  DIAGNOSTIC_REASON_IMAGE_PULL_FAILED = 3;
  DIAGNOSTIC_REASON_CONFIGURATION_ERROR = 4;
  DIAGNOSTIC_REASON_CONTAINER_EXITED = 5;
  DIAGNOSTIC_REASON_OUT_OF_MEMORY = 6;
  DIAGNOSTIC_REASON_SCHEDULING_FAILED = 7;
  DIAGNOSTIC_REASON_ROUTE_NOT_READY = 8;
}

message DeploymentDiagnostic {
  DiagnosticReason reason = 1 [(google.api.field_behavior) = OUTPUT_ONLY];
  string field_path = 2 [(google.api.field_behavior) = OUTPUT_ONLY];
  optional int32 target_port = 3 [(google.api.field_behavior) = OUTPUT_ONLY];
  optional int32 previous_ready_port = 4 [(google.api.field_behavior) = OUTPUT_ONLY];
  optional int32 exit_code = 5 [(google.api.field_behavior) = OUTPUT_ONLY];
  optional int32 restart_count = 6 [(google.api.field_behavior) = OUTPUT_ONLY];
  string memory_limit = 7 [(google.api.field_behavior) = OUTPUT_ONLY];
  google.protobuf.Timestamp observed_time = 8 [(google.api.field_behavior) = OUTPUT_ONLY];
  string message = 9 [(google.api.field_behavior) = OUTPUT_ONLY];
}

message DeploymentStatus {
  string revision = 1 [
    (google.api.field_behavior) = OUTPUT_ONLY,
    (google.api.resource_reference) = {type: "cloudrun.plateau.dev/Revision"}
  ];
  DeploymentPhase phase = 2 [(google.api.field_behavior) = OUTPUT_ONLY];
  DeploymentDiagnostic diagnostic = 3 [(google.api.field_behavior) = OUTPUT_ONLY];
}
```

```proto
// service.proto | extend Service
ServingState serving_state = 21 [(google.api.field_behavior) = OUTPUT_ONLY];
DeploymentStatus latest_deployment = 22 [(google.api.field_behavior) = OUTPUT_ONLY];
DeploymentDiagnostic route_diagnostic = 23 [(google.api.field_behavior) = OUTPUT_ONLY];
```

`GetService` 和 `ListServices` 都投影上述字段，避免列表逐行再查版本。未取得观测时区分新服务无已就绪目标和暂时未知。`UNSPECIFIED` 用于旧响应或未投影，不能推断不可用。只有已确认无可用入口或目标才报 `UNAVAILABLE`。有目标能服务时展示真实的 `traffic_statuses` 及已知的入口异常，不承诺请求成功率。

- `latest_deployment.revision` 用完整资源名。尚未创建版本时留空，禁用版本跳转，创建受阻可保持 `STARTING` 并附诊断。`Service.latest_created_revision`、`latest_ready_revision` 的旧含义不变。同一代重试归并，不能把旧版本号填到新一代创建失败上。
- `field_path` 使用 `Service` 的 Proto 字段路径，例如 `template.container.container_port`、`template.container.startup_probe.http_get.port`、`template.container.memory`。只允许前端白名单可定位的路径。没有可改字段时留空。`message` 只发脱敏后的补充说明，主文案由控制台按 `reason` 本地化。
- 端口错配时返回 `SERVING_STATE_SERVING`、`DEPLOYMENT_PHASE_WAITING_FOR_READINESS`、`DIAGNOSTIC_REASON_CONNECTION_REFUSED`、`target_port=9847`、`previous_ready_port=9898`。超时后仅更新阶段为 `FAILED`，保留已有证据。只有代理 `503` 时用 `HEALTH_CHECK_FAILED`，不填虚构端口。路由故障只填 `route_diagnostic`，允许版本保持 `READY`。
- 所有新增输出字段禁止写入 `UpdateService` 的字段掩码，不参与 `etag`、期望配置和模板差异比较。`conditions` 和事件原有文本也必须脱敏。

## 2. 版本历史与事件

[Revision 的 11、12 号字段](../../../proto/plateau/cloudrun/v1/revision.proto#L91-L96)保留 `int32` 和原存在性。改为 `optional` 会改变 Go 生成字段类型，并触发 Buf 的字段基数不兼容检查。R2 只要求两项计数都已知时显示数字，故增加一个 `replica_counts_known`。仅当源端两个数量都有值且版本仍存续时置为真。控制台仅在 `replicaCountsKnown === true` 时将省略的数值解释为零，其他情况显示 `待确认`，归档时不展示实时数量。缩零还需要已就绪且确认空闲，禁止仅凭两个零判定。

```proto
// revision.proto | extend Revision
bool archived = 17 [(google.api.field_behavior) = OUTPUT_ONLY];
DeploymentStatus deployment = 18 [(google.api.field_behavior) = OUTPUT_ONLY];
bool replica_counts_known = 19 [(google.api.field_behavior) = OUTPUT_ONLY];
```

```proto
// revision.proto | extend ListRevisionsRequest
bool show_archived = 4 [(google.api.field_behavior) = OPTIONAL];
```

`GetRevision` 按原名称返回存续版本或同一服务下的只读快照。`deployment.revision` 必须等于 `Revision.name`。归档时保留已确认的部署结果，省略实时副本数，不再显示可操作的实时状态。`show_archived=false` 用于流量候选，历史列表和终端选择器显式传 `true`。历史和存续记录按版本 UID 合并，沿用 `create_time DESC, name DESC`，默认 50、最大 1000。两种范围的缓存键和令牌不可混用。

```proto
// service.proto | extend ServiceEvent
string revision = 10 [
  (google.api.field_behavior) = OUTPUT_ONLY,
  (google.api.resource_reference) = {type: "cloudrun.plateau.dev/Revision"}
];
bool revision_not_created = 11 [(google.api.field_behavior) = OUTPUT_ONLY];
bool internal_probe = 12 [(google.api.field_behavior) = OUTPUT_ONLY];
DeploymentDiagnostic diagnostic = 13 [(google.api.field_behavior) = OUTPUT_ONLY];
```

```proto
// service.proto | extend ListServiceEventsRequest
int32 page_size = 2 [(google.api.field_behavior) = OPTIONAL, (buf.validate.field).int32 = {gte: 0, lte: 1000}];
string page_token = 3 [(google.api.field_behavior) = OPTIONAL];
string filter = 4 [(google.api.field_behavior) = OPTIONAL];
```

```proto
// service.proto | extend ListServiceEventsResponse
string next_page_token = 2;
```

沿用 [`ListServiceEvents`](../../../proto/plateau/cloudrun/v1/service.proto#L117-L132) 的 `parent` 和权限。`revision_not_created=true` 只表示已确认整次发布未生成版本，此时 `revision` 为空。服务级事件也可以没有版本，其 `revision_not_created` 为假。`uid` 是稳定的事件身份。`count`、`first_time`、`last_time` 和脱敏 `message` 表达尝试次数、时间和经过。`internal_probe` 只用于显示来源。

`ServiceEvent.diagnostic` 供控制台生成中文事件摘要和建议。只有内部探测超时证据时使用 `DIAGNOSTIC_REASON_HEALTH_CHECK_FAILED`，不把 `8012` 填为 `target_port`。`ServiceEvent.message` 保留经服务端脱敏的集群事件供技术详情使用。代理容器原始输出不得进入上述字段。`LogEntry.message` 仍是应用正文，不参与事件分类。

`filter` 首期仅支持 `revision = "完整版本名"` 或 `revision_not_created = true`，均可与 `type = "Warning"` 或 `type = "Normal"` 通过 `AND` 组合，也允许只筛级别。拒绝其他操作、矛盾条件和不属于 `parent` 的版本。先归并筛选，再按 `last_time DESC, uid DESC` 分页。缺省或零为 100 条。令牌绑定原服务 UID 和规范化筛选。

## 3. 历史查询和实时流

把新增 RPC 放入 [RevisionService](../../../proto/plateau/cloudrun/v1/revision.proto#L18-L70)，既有 `WatchRevisionLogs` 继续排在 `GetRevision` 前。HTTP GET 走 `/logs` 子集合，流式入口仍为 `:watchLogs`。一元查询继承原有认证和关闭审计的服务默认项，明确指定项目读权限。

```proto
// revision.proto | rpc RevisionService
rpc ListRevisionLogs(ListRevisionLogsRequest) returns (ListRevisionLogsResponse) {
  option (google.api.http) = {get: "/v1/cloudrun/{parent=projects/*/locations/*/services/*/revisions/*}/logs"};
  option (google.api.method_signature) = "parent";
  option (servora.security.authz.v1.rule) = {
    mode: AUTHZ_MODE_REQUIRED
    action: "can_view_cloudrun"
    resource_type: "project"
    resource_name: {
      field: "parent"
      pattern: "projects/{project}/locations/{location}/services/{service}/revisions/{revision}"
      variable: "project"
    }
  };
}
```

```proto
// revision.proto | new
enum LogStream {
  LOG_STREAM_UNSPECIFIED = 0;
  LOG_STREAM_STDOUT = 1;
  LOG_STREAM_STDERR = 2;
}

enum LogGapReason {
  LOG_GAP_REASON_UNSPECIFIED = 0;
  LOG_GAP_REASON_RATE_LIMITED = 1;
  LOG_GAP_REASON_COLLECTION_LOSS = 2;
}

message LogGap {
  string uid = 1 [(google.api.field_behavior) = OUTPUT_ONLY];
  google.protobuf.Timestamp start_time = 2 [(google.api.field_behavior) = OUTPUT_ONLY];
  google.protobuf.Timestamp end_time = 3 [(google.api.field_behavior) = OUTPUT_ONLY];
  LogGapReason reason = 4 [(google.api.field_behavior) = OUTPUT_ONLY];
  optional int64 dropped_count = 5 [(google.api.field_behavior) = OUTPUT_ONLY];
  string pod_uid = 6 [(google.api.field_behavior) = OUTPUT_ONLY];
}

message ListRevisionLogsRequest {
  string parent = 1 [
    (google.api.field_behavior) = REQUIRED,
    (google.api.resource_reference) = {type: "cloudrun.plateau.dev/Revision"},
    (buf.validate.field).string.min_len = 1
  ];
  int32 page_size = 2 [(google.api.field_behavior) = OPTIONAL, (buf.validate.field).int32 = {gte: 0, lte: 1000}];
  string page_token = 3 [(google.api.field_behavior) = OPTIONAL];
  google.protobuf.Timestamp start_time = 4 [(google.api.field_behavior) = OPTIONAL];
  google.protobuf.Timestamp end_time = 5 [(google.api.field_behavior) = OPTIONAL];
  string keyword = 6 [(google.api.field_behavior) = OPTIONAL];
  string pod_uid = 7 [(google.api.field_behavior) = OPTIONAL];
}

message ListRevisionLogsResponse {
  repeated LogEntry entries = 1;
  string next_page_token = 2;
  google.protobuf.Timestamp retention_start_time = 3;
  repeated LogGap gaps = 4;
  bool has_previous = 5;
}
```

```proto
// revision.proto | extend WatchRevisionLogsRequest
string keyword = 7 [(google.api.field_behavior) = OPTIONAL];
string pod_uid = 8 [(google.api.field_behavior) = OPTIONAL];
bool include_gaps = 9 [(google.api.field_behavior) = OPTIONAL];
google.protobuf.Timestamp start_time = 10 [(google.api.field_behavior) = OPTIONAL];
google.protobuf.Timestamp end_time = 11 [(google.api.field_behavior) = OPTIONAL];
```

```proto
// revision.proto | extend LogEntry
string uid = 4 [(google.api.field_behavior) = OUTPUT_ONLY];
string pod_uid = 5 [(google.api.field_behavior) = OUTPUT_ONLY];
LogStream stream = 6 [(google.api.field_behavior) = OUTPUT_ONLY];
LogGap gap = 7 [(google.api.field_behavior) = OUTPUT_ONLY];
```

### 3.1 历史查询和追踪

| 使用场景 | 约定 |
|---|---|
| 首屏与翻页 | `parent` 和 Watch 的 `name` 都是完整 Revision 名，不含通配符。`page_size=0` 或省略时为 100。首屏取最新一页，每页内时间正序，向前翻页把新页插到顶部。页令牌绑定原资源与过滤。天数按事件时间计算，区间左闭右开，非空起止必须递增。`keyword` 做区分大小写的字面量搜索 |
| 从历史到追踪 | 已存续的版本可用相同筛选启动 Watch。页面按最近可见记录的 `uid` 去掉重叠。历史翻页不影响追踪。`retention_start_time` 显示实际可查起点 |
| 直接 Watch | 缺省 `follow=true`、`previous=false`、`tail_lines=100`。保持 `tail_lines` 的 1 至 2000 和 `since_seconds` 的 1 至 86400 限制。`start_time` 与 `since_seconds` 互斥，首次把相对时间换成绝对值。原实现每 Pod 截尾、最多取 5 个 Pod，拟改为全版本合计 N 行，缩零仍等待新实例。`follow=false` 发完即结束，归档版本拒绝 `follow=true` |
| 断线恢复 | 保留已显示的行和所选实例 UID，重新请求近期输出。回扫窗口外的记录按发生时间重新查询。`page_token` 仅用于历史翻页 |
| 指定实例 | 新调用用 `pod_uid`。旧 `pod_name` 仍可用，须在该版本中唯一解析到实例，二者不可同传。不匹配时拒绝，不能扩大到所有实例。 |
| 上次容器 | `has_previous` 仅在当前查询范围内至少一个 Pod 的上一次应用容器有匹配记录时为真。控制台据此提供 `previous=true, follow=false`。按各 Pod 已确认的应用重启次数减一精确匹配，未重启、次数未知或上次没有记录的实例不返回更早日志。 |

### 3.2 消息与兼容

- 保留 `returns (stream LogEntry)` 以及 `timestamp=1`、`pod_name=2`、`message=3`。普通日志有独立 `uid`，即使正文为空也是真实行。记录来源 `stream` 只区分标准输出和标准错误，不能据此推断部署状态。
- `List` 的 `entries` 只包含应用输出，`gaps` 返回已确认的缺口。Watch 默认只返回应用输出。控制台显式传 `include_gaps=true` 后允许发送 `gap`，独立提示，不进入日志正文、下载或搜索。丢弃数量未知时省略 `dropped_count`。仅延迟到达不产生缺口。
- 即使应用停止输出或当前关键词无匹配，归属和时间范围匹配的已确认缺口仍独立返回：历史允许 `entries` 为空且 `gaps` 非空，实时允许仅发送一个含 `gap` 的 `LogEntry`。旧客户端未请求缺口时不发空行。仅按 `gap` 的存在性区分，空正文也可能是正常输出。
- 服务删除、权限丧失或版本回收时停止追踪。保留 SSE URL、网关流式超时豁免及 gRPC 流内授权。普通断线从近期输出恢复，日志追踪不要求客户端确认每条记录。

## 4. 错误与私有配置

```proto
// service.proto | extend ServiceErrorReason
SERVICE_ERROR_REASON_LOG_UNAVAILABLE = 10 [(servora.errors.v1.code) = 503];
```

日志后端暂不可用返回 `LOG_UNAVAILABLE`，与集群不可达区分。无效参数、翻页令牌或筛选不符沿用 `INVALID_SPEC`，已归档却要实时跟随返回 `CONFLICT`，服务和版本不存在沿用对应 `NOT_FOUND`。认证和授权失败走平台安全错误。已建立的流按现有错误通道结束，不发送伪日志行。

```proto
// cloudrun.proto | extend Cloudrun
// 应用容器标准输出与标准错误的滚动保留天数，按日志发生时间计算。
optional int32 log_retention_days = 15 [
  (servora.conf.v1.field) = {default: "7"},
  (buf.validate.field).int32.gte = 1
];
```

只修改 [Cloudrun 私有配置](../../../app/cloudrun/service/internal/conf/cloudrun.proto#L10-L16)。`configs/cloudrun.yaml` 绑定 `log_retention_days: "${CLOUDRUN_LOG_RETENTION_DAYS:7}"`。ClickHouse 独立使用 Servora 的 `servora.infra.clickhouse.v1.ClickHouse` 与 `configs/clickhouse.yaml`。选用 `logging` 库，不能继承 [Audit 的 `CLICKHOUSE_DB=audit`](../../../deploy/k8s/apps/configmap-env.yaml#L55-L58)。[启动扫描](../../../app/cloudrun/service/cmd/server/main.go#L66-L80)和 [Wire 入参](../../../app/cloudrun/service/cmd/server/wire.go#L25-L43)一起新增连接配置，不在业务 Proto 重复定义地址和凭据。

## 5. 调用方迁移与验证

1. 在隔离副本验证字段、HTTP 路由和生成器输出。公开接口变化需要重新生成 Go、TypeScript、鉴权规则、CRUD、错误及 OpenAPI，私有配置走 `gen-conf`。按[项目生成规范](../../spec/api/proto/generation.md)执行，不手改生成文件。
2. [业务层](../../../app/cloudrun/service/internal/biz/revision.go#L20-L25)保留强类型资源名验证。`ListRevisions` 增加归档范围，`ListServiceEvents` 的请求和响应向下传分页及筛选。日志用例接收原生成请求，替换旧 Watch 的长参数列表和 `LogWatchOptions`，在数据层把已经鉴权的范围映射到 `logging.Scope`。`service` 层保留 [StreamContext、授权和取消处理](../../../app/cloudrun/service/internal/service/revision.go#L90-L126)。事件调用还涉及 [ServiceUsecase](../../../app/cloudrun/service/internal/biz/service.go#L191-L199) 和 [ServiceService](../../../app/cloudrun/service/internal/service/service_crud.go#L143-L152)。
3. 后端先上线，更新 `projectKnativeRevision` 的已知标志、服务响应投影、`biz/service_test.go` 的仓库替身、`data/service_test.go` 的多实例和缩零假设，以及 `server/integration_test.go` 的流式鉴权用例。覆盖未知、已知零、`0 / 1` 与归档四种显示状态，验证旧请求不收到控制消息。
4. 控制台同步更新 [API 缓存键](../../../app/console/web/src/features/cloudrun/api.ts#L108-L121)、[副本数展示](../../../app/console/web/src/features/cloudrun/components/revisions.tsx#L79)、[流订阅和缩零分支](../../../app/console/web/src/features/cloudrun/revision-log-stream.ts#L20-L64)及[终端生命周期](../../../app/console/web/src/features/cloudrun/components/log-terminal-view.tsx#L48-L67)。切换版本或筛选时停止旧流并重置视图，普通重连保留已显示的行。
