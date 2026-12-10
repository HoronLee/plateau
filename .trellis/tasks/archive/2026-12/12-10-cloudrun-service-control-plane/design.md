# CloudRun 容器服务控制面与实时排障 v1 技术设计（design.md）

## 1. 架构概览与分层职责

`app/cloudrun/service/` 作为根 Go module 下的独立平台核心微服务（端口段 `20050–20059`：HTTP `:20050`、gRPC `:20051`），遵循 `service -> biz <- data` 标准四层结构，严格承担**多租户云产品契约翻译、多集群路由、受管密钥生命周期与排障数据投影**，不在 Knative 之上自建二层 CRD 或后台调谐 Controller：

```mermaid
flowchart LR
  Client["Console / CLI / SDK"] -->|"HTTPS /v1/cloudrun · Tenant JWT"| GW["Envoy Gateway"]
  Peer["平台内部服务 · admin"] -->|"gRPC :20051 · Service JWT"| Svc["app/cloudrun/service (:20050 / :20051)"]
  GW -->|"同源与公开云 API 转发"| Svc

  Svc -->|"只读地域列表"| Loc["infra/location.Handler"]
  Loc -->|"按产品白名单过滤"| Pool["infra/k8s.Pool"]

  Svc -->|"目录分页 · 索引 · ETag"| PG[("PostgreSQL services 表")]
  Svc -->|"按地域选集群 · 初始化 pcp-xxxx"| Pool
  Pool -->|"knative.dev/serving + client-go"| K8s["目标地域 K8s 集群 (Knative / Secret / Event / Logs)"]
```

### 1.1 去过度设计裁剪清单与依赖规范（Minimalism & Dependency Policy）
0. **最新第三方依赖约束**：实施过程中凡需新增引入的第三方库（如 `knative.dev/serving` 等），必须统一通过 `@latest` 拉取最新稳定发布版并与根 `go.mod` 执行 `go mod tidy` 对齐，禁止固定过时历史版本。
1. **零私有配置 Proto（不设 `internal/conf/`）**：完全复用平台共享配置段（`bootstrap.yaml` `servora.core.v1`、`cluster.yaml` `plateau.infra.k8s.v1.Cluster`、`jwt_authn.yaml`、`openfga.yaml`、`kafka.yaml`、`audit_emitter.yaml`）；规格护栏上限（如 `max_instance_count <= 100`、`max_log_pods = 5`）作为 `internal/biz` 领域常量维护，不发明多余 YAML 配置段。
2. **零出站内部 gRPC 依赖（不设 `oidc_client.yaml`）**：租户项目与组织冻结校验由 OpenFGA（`resourcemanager.fga` + `cloudrun.fga`）在路由中间件层一步完成，无需回调 `resourcemanager` 或 `identity` gRPC。
3. **零跨集群 Knative Informer 缓存**：控制面请求直接通过缓存于连接池或按指纹复用的 `knative.dev/serving` `versioned.Interface` 按需向目标 Namespace 发起 `Get/List`，无内存镜像陈旧读与跨 Namespace ClusterWatch 权限负担。
4. **零双状态机**：`CreateService` / `UpdateService` 同步返回带 `reconciling`、`generation`、`observed_generation`、`conditions` 的 `Service` 实体，不引入 Asynq/LRO 轮询任务。

---

## 2. 公开 Protobuf 契约设计（`proto/plateau/cloudrun/v1/`）

包名为 `plateau.cloudrun.v1`（`go_package = "github.com/HoronLee/plateau/api/gen/go/plateau/cloudrun/v1;cloudrunv1"`），按资源拆分为 3 个简洁文件：

### 2.1 `location.proto`
- 声明 `LocationService`，直接引用 `plateau/location/v1/location.proto` 平台共享请求与响应类型，以便 `internal/service/location.go` 直接内嵌 `*location.Handler`：
  - `ListLocations(plateau.location.v1.ListLocationsRequest) returns (plateau.location.v1.ListLocationsResponse)`
    - HTTP：`GET /v1/cloudrun/{parent=projects/*}/locations`
    - Audit：`AUDIT_MODE_DISABLED`
    - AuthZ：`AUTHZ_MODE_REQUIRED`，`action: "can_view_cloudrun"`，`resource_type: "project"`，`resource_name: { field: "parent", pattern: "projects/{project}" }`
  - `GetLocation(plateau.location.v1.GetLocationRequest) returns (plateau.location.v1.Location)`
    - HTTP：`GET /v1/cloudrun/{name=projects/*/locations/*}`
    - Audit：`AUDIT_MODE_DISABLED`
    - AuthZ：`AUTHZ_MODE_REQUIRED`，`action: "can_view_cloudrun"`，`resource_type: "project"`，`resource_name: { field: "name", pattern: "projects/{project}/locations/{location}", variable: "project" }`

### 2.2 `service.proto`
- **注意 `protoc-gen-plateau-crud` 生命周期校验约束**：因 `Service` 声明了标准 `CreateService` 与 `UpdateService`，`Service` 及其所有非 `OUTPUT_ONLY` 单值嵌套消息（`RevisionTemplate`、`Container`、`RegistryAuth`、`Probe`、`HTTPGetAction`、`TCPSocketAction`）中的**每一个客户端可写单值标量/枚举字段均必须显式声明 `optional` 关键字（`HasPresence`）及唯一生命周期行为（`REQUIRED` 或 `OPTIONAL`）**；`repeated` 列表元素中的敏感字段（如 `EnvVar.secret_value`）不会被 `ResourcePlan.ToResponse` 递归遍历，必须同时由读投影保证永不赋值并加注 `(redact.v3.value).string = "[REDACTED]"`。
- **`ServiceErrorReason` 枚举（`servora.errors.v1`）**：
  - `SERVICE_ERROR_REASON_NOT_FOUND` (`404`)
  - `SERVICE_ERROR_REASON_LOCATION_NOT_FOUND` (`404`)
  - `SERVICE_ERROR_REASON_REVISION_NOT_FOUND` (`404`)
  - `SERVICE_ERROR_REASON_ALREADY_EXISTS` (`409`)
  - `SERVICE_ERROR_REASON_ETAG_MISMATCH` (`409`)
  - `SERVICE_ERROR_REASON_CONFLICT` (`409`，底层 K8s 对象版本冲突或 Namespace 归属冲突)
  - `SERVICE_ERROR_REASON_INVALID_SPEC` (`400`，CPU/内存定量越界、保留环境变量、流量百分比和不为 100、不存在的密钥保留引用等)
  - `SERVICE_ERROR_REASON_QUOTA_EXCEEDED` (`429`，触发 K8s `ResourceQuota` / `LimitRange` 拒绝)
  - `SERVICE_ERROR_REASON_CLUSTER_UNAVAILABLE` (`503`，目标地域集群 API Server 不可达)
- **`Service` 核心资源结构**：
  - `(google.api.resource)`：`type: "cloudrun.plateau.dev/Service"`，`pattern: "projects/{project}/locations/{location}/services/{service}"`，`singular: "service"`，`plural: "services"`。
  - 字段清单：
    - `string name = 1 [(google.api.field_behavior) = IDENTIFIER]`
    - `string uid = 2 [(google.api.field_behavior) = OUTPUT_ONLY]`（PG 目录主键 UUIDv7）
    - `optional string display_name = 3 [(google.api.field_behavior) = OPTIONAL]`（最大 64 字符）
    - `optional string description = 4 [(google.api.field_behavior) = OPTIONAL]`（最大 512 字符）
    - `optional IngressTraffic ingress = 5 [(google.api.field_behavior) = OPTIONAL]`（`INGRESS_TRAFFIC_UNSPECIFIED=0`、`INGRESS_TRAFFIC_ALL=1`、`INGRESS_TRAFFIC_INTERNAL_ONLY=2`；未设置或 `UNSPECIFIED` 时默认按 `ALL` 落盘）
    - `RegistryAuth registry_auth = 6 [(google.api.field_behavior) = OPTIONAL, (google.api.field_behavior) = INPUT_ONLY]`（含 `optional string server` [默认 `"https://index.docker.io/v1/"`]、`optional string username` [REQUIRED]、`optional string password` [REQUIRED, `(redact.v3.value).string = "[REDACTED]"`]；更新时将 `registry_auth` 列入 `update_mask` 且置空消息即可清除已绑定拉取凭据）
    - `bool has_registry_auth = 7 [(google.api.field_behavior) = OUTPUT_ONLY]`
    - `RevisionTemplate template = 8 [(google.api.field_behavior) = REQUIRED]`
    - `repeated TrafficTarget traffic = 9 [(google.api.field_behavior) = OPTIONAL]`
    - `int64 generation = 10 [(google.api.field_behavior) = OUTPUT_ONLY]`
    - `int64 observed_generation = 11 [(google.api.field_behavior) = OUTPUT_ONLY]`
    - `bool reconciling = 12 [(google.api.field_behavior) = OUTPUT_ONLY]`
    - `repeated Condition conditions = 13 [(google.api.field_behavior) = OUTPUT_ONLY]`
    - `string latest_ready_revision = 14 [(google.api.field_behavior) = OUTPUT_ONLY]`（完整资源名 `projects/.../revisions/{rev}` 或空）
    - `string latest_created_revision = 15 [(google.api.field_behavior) = OUTPUT_ONLY]`
    - `repeated TrafficTargetStatus traffic_statuses = 16 [(google.api.field_behavior) = OUTPUT_ONLY]`
    - `string uri = 17 [(google.api.field_behavior) = OUTPUT_ONLY]`
    - `google.protobuf.Timestamp create_time = 18 [(google.api.field_behavior) = OUTPUT_ONLY]`
    - `google.protobuf.Timestamp update_time = 19 [(google.api.field_behavior) = OUTPUT_ONLY]`
    - `string etag = 20`
- **嵌套规格消息**：
  - `RevisionTemplate`：
    - `optional int32 min_instance_count = 1 [(google.api.field_behavior) = OPTIONAL]`（`0..20`，默认 `0`）
    - `optional int32 max_instance_count = 2 [(google.api.field_behavior) = OPTIONAL]`（`1..100`，默认 `10`）
    - `optional int32 max_instance_request_concurrency = 3 [(google.api.field_behavior) = OPTIONAL]`（`1..1000`，默认 `80`）
    - `optional int32 timeout_seconds = 4 [(google.api.field_behavior) = OPTIONAL]`（`1..600`，默认 `300`）
    - `Container container = 5 [(google.api.field_behavior) = REQUIRED]`
  - `Container`：
    - `optional string image = 1 [(google.api.field_behavior) = REQUIRED]`
    - `repeated string command = 2 [(google.api.field_behavior) = OPTIONAL]`
    - `repeated string args = 3 [(google.api.field_behavior) = OPTIONAL]`
    - `repeated EnvVar env = 4 [(google.api.field_behavior) = OPTIONAL]`
    - `optional string cpu = 5 [(google.api.field_behavior) = OPTIONAL]`（默认 `"0.5"`）
    - `optional string memory = 6 [(google.api.field_behavior) = OPTIONAL]`（默认 `"512Mi"`）
    - `optional int32 container_port = 7 [(google.api.field_behavior) = OPTIONAL]`（`1..65535`，默认 `8080`）
    - `optional ContainerPortProtocol protocol = 8 [(google.api.field_behavior) = OPTIONAL]`（`HTTP1=1` 默认，`H2C=2`）
    - `Probe startup_probe = 9 [(google.api.field_behavior) = OPTIONAL]`
    - `Probe liveness_probe = 10 [(google.api.field_behavior) = OPTIONAL]`
  - `EnvVar`：
    - `string name = 1`
    - `oneof value_source { string value = 2; string secret_value = 3 [(google.api.field_behavior) = INPUT_ONLY, (redact.v3.value).string = "[REDACTED]"]; bool retain_secret = 4; }`
    - `bool has_secret = 5 [(google.api.field_behavior) = OUTPUT_ONLY]`
  - `Probe`：
    - `optional int32 initial_delay_seconds = 1 [(google.api.field_behavior) = OPTIONAL]`（`0..240`）
    - `optional int32 timeout_seconds = 2 [(google.api.field_behavior) = OPTIONAL]`（`1..240`）
    - `optional int32 period_seconds = 3 [(google.api.field_behavior) = OPTIONAL]`（`1..240`）
    - `optional int32 failure_threshold = 4 [(google.api.field_behavior) = OPTIONAL]`（`1..10`）
    - `oneof probe_type { HTTPGetAction http_get = 5; TCPSocketAction tcp_socket = 6; }`（`HTTPGetAction` 含 `optional string path`、`optional int32 port`；`TCPSocketAction` 含 `optional int32 port`）
  - `TrafficTarget`：
    - `oneof target { bool latest_revision = 1; string revision = 2; }`（`revision` 支持传短 ID 如 `hello-00001` 或完整 Revision 资源名，内部统一归一化校验归属同一 Service）
    - `optional int32 percent = 3 [(google.api.field_behavior) = OPTIONAL]`（`0..100`）
    - `optional string tag = 4 [(google.api.field_behavior) = OPTIONAL]`（DNS-1123 标签，`<= 15` 字符）
  - `TrafficTargetStatus`（`OUTPUT_ONLY`）：`latest_revision`、`revision`（完整资源名）、`percent`、`tag`、`uri`。
  - `Condition`（`OUTPUT_ONLY`）：`type`、`status`（`CONDITION_STATUS_TRUE` / `FALSE` / `UNKNOWN`）、`reason`、`message`、`last_transition_time`。
- **`ServiceService` RPC 与注解**：
  - `CreateService`：`POST /v1/cloudrun/{parent=projects/*/locations/*}/services`（`body: "service"`，必填 `service_id` query 参数：`^[a-z]([a-z0-9-]{0,28}[a-z0-9])?$`，1..30 字符），AuthZ `can_manage_cloudrun`（提取 `parent` 中 `project`），Audit `ENABLED`。
  - `GetService`：`GET /v1/cloudrun/{name=projects/*/locations/*/services/*}`，AuthZ `can_view_cloudrun`，Audit `DISABLED`。
  - `ListServices`：`GET /v1/cloudrun/{parent=projects/*/locations/*}/services`（包含标准 `page_size`、`page_token`、`skip`、`filter`、`order_by`、`include_total`；`parent` 支持具体地域或 `projects/{project}/locations/-`），AuthZ `can_view_cloudrun`，Audit `DISABLED`。
  - `UpdateService`：`PATCH /v1/cloudrun/{service.name=projects/*/locations/*/services/*}`（`body: "service"`，带 `update_mask`），AuthZ `can_manage_cloudrun`，Audit `ENABLED`。
  - `DeleteService`：`DELETE /v1/cloudrun/{name=projects/*/locations/*/services/*}`（支持可选 `etag`、`allow_missing`），返回 `google.protobuf.Empty`，AuthZ `can_manage_cloudrun`，Audit `ENABLED`。
  - `ListServiceEvents`：`GET /v1/cloudrun/{parent=projects/*/locations/*/services/*}/events`，返回按时间倒序排列的 `repeated ServiceEvent events`（含 `uid`、`involved_kind`、`involved_name`、`type` [`Normal`/`Warning`]、`reason`、`message`、`count`、`first_time`、`last_time`），AuthZ `can_view_cloudrun`，Audit `DISABLED`。

### 2.3 `revision.proto`
- **`Revision` 只读资源**（`(google.api.resource)`：`type: "cloudrun.plateau.dev/Revision"`，`pattern: "projects/{project}/locations/{location}/services/{service}/revisions/{revision}"`，`singular: "revision"`，`plural: "revisions"`）：
  - 仅暴露只读 RPC（无 Create/Update/Delete），全部业务字段为 `OUTPUT_ONLY`（`name` 为 `IDENTIFIER`）：`uid`、`generation`、`image`、`image_digest`、`container`（复用投影后的 `Container`，敏感项仅 `has_secret: true`）、`min_instance_count`、`max_instance_count`、`max_instance_request_concurrency`、`timeout_seconds`、`desired_replicas`、`actual_replicas`、`active`、`reconciling`、`conditions`、`create_time`。
- **`RevisionService` RPC 与注解**：
  - `GetRevision`：`GET /v1/cloudrun/{name=projects/*/locations/*/services/*/revisions/*}`，AuthZ `can_view_cloudrun`，Audit `DISABLED`。
  - `ListRevisions`：`GET /v1/cloudrun/{parent=projects/*/locations/*/services/*}/revisions`（支持 `page_size`、`page_token`；由于 Revision 真相源完全在单地域 K8s Namespace 内，按 `create_time desc, name desc` 确定性排序并使用绑定 `(project, location, service)` 作用域的 opaque 游标分页），AuthZ `can_view_cloudrun`，Audit `DISABLED`。
  - `WatchRevisionLogs(WatchRevisionLogsRequest) returns (stream LogEntry)`：
    - HTTP：`GET /v1/cloudrun/{name=projects/*/locations/*/services/*/revisions/*}:watchLogs`
    - 请求参数：`name`（必填）、`pod_name`（可选精确过滤单实例）、`tail_lines`（可选，默认 `100`，上限 `2000`）、`since_seconds`（可选，`1..86400`）、`follow`（可选 bool，默认 `true`）、`previous`（可选 bool，读取上一次崩溃退出的容器日志）。
    - `LogEntry`：`timestamp`（`google.protobuf.Timestamp`，解析 K8s `Timestamps: true` 前缀）、`pod_name`、`message`。
    - AuthZ `can_view_cloudrun`，Audit `DISABLED`（流式 RPC 不启用 MCP 注解）。

---

## 3. 安全模型、流式双端鉴权与 OpenFGA 集成

### 3.1 `manifests/openfga/cloudrun.fga`
在 `manifests/openfga/fga.mod` 追加 `- cloudrun.fga`：

```fga
module cloudrun

extend type project
  relations
    define can_view_cloudrun: can_view
    define can_manage_cloudrun: can_edit
```

- 自动继承 `resourcemanager.fga` 中 `can_view: viewer but not deleted` 与 `can_edit: editor but not write_blocked`（`deleted or frozen from organization`），同时覆盖 `user` 与 `service_account` 两种租户主体，无需在 `app/cloudrun` 写入任何 OpenFGA Tuple。
- 在 `manifests/openfga/cloudrun.fga.yaml` 新增模型测试，覆盖 `viewer`/`editor`/`admin` 正常访问、`viewer` 写拒绝、软删除项目读写双拒、冻结组织只读放行且写拒绝。

### 3.2 HTTP SSE 与 gRPC 流式 RPC 的鉴权闭合（关键工程防漏点）
- **HTTP SSE（`:20050`）**：Kratos v3 `protoc-gen-go-http` 在服务端流处理器中先绑定请求路径/Query 到 `&in`，再调用 `ctx.Middleware(...)`（依次执行 `jwt.ServerFor[jwt.TenantClaims]` → `audit.Server` → `openfga.Server`），同时通过 `detachStreamContext` 自动剥离一元 30s 超时并保留客户端断连信号。
- **gRPC Stream（`:20051`）**：Kratos v3 `kgrpc.Server` 的 `Middleware(...)` 仅挂载在 `unaryServerInterceptor` 上，不会自动拦截 gRPC 服务端流 `WatchRevisionLogs`！
  - **加固设计**：在 `internal/server/grpc.go` 注入一个流式安全验证闭包（或由 `RevisionService.WatchRevisionLogs` 在 `security.ActorFrom(stream.Context())` 缺失时显式执行 `ServiceClaims` JWT 认证 + `authorizer.Check(ctx, actor, "can_view_cloudrun", "project", projectID)` 校验），确保 `:20051` gRPC 流与 `:20050` HTTP SSE 具备完全同等的安全防线，绝不裸奔。

---

## 4. 数据存储、Knative 翻译与跨系统一致性

### 4.1 PostgreSQL Ent Schema（`app/cloudrun/service/internal/data/schema/service.go`）
- 数据库：`cloudrun`（更新 `deploy/k8s/infra/configs/create-databases.sh` 默认列表为 `openfga,identity,blog,resourcemanager,cloudrun`，并在 `deploy/k8s/overlays/local/secrets.yaml` 补充 `CLOUDRUN_DATABASE_SOURCE`）。
- 表名：`services`（硬删除，不使用 `SoftDeleteMixin`）：
  - `id` (`string`, UUIDv7, Immutable, PK)
  - `project_id` (`string`, NotEmpty, Immutable)
  - `location_id` (`string`, NotEmpty, Immutable)
  - `service_id` (`string`, NotEmpty, Immutable)
  - `display_name` (`string`, Optional)
  - `description` (`string`, Optional, Nillable)
  - `etag` (`string`, NotEmpty)
  - `create_time` (`time.Time`, Immutable)
  - `update_time` (`time.Time`)
  - 索引：唯一索引 `(project_id, location_id, service_id)`；复合索引 `(project_id, create_time)`、`(project_id, location_id, create_time)`。
- `entcrud.List` 开放过滤/排序字段：`display_name`、`create_time`、`update_time`；当 `parent` 为具体地域时在 Ent Query 叠加 `Where(service.ProjectIDEQ(proj), service.LocationIDEQ(loc))`，当 `parent` 为 `projects/{project}/locations/-` 时仅限定 `ProjectIDEQ(proj)`，并将 `(project_id, location_id_or_wildcard)` 拼入 `scopeFingerprint` 防止跨作用域混用 `page_token`。

### 4.2 受管 K8s Secret 命名与 Knative `Service` 翻译映射
在目标地域集群的租户受管 Namespace `ns = pcp-<16位base32>` 下，每个 CloudRun `Service` 最多按需托管 2 个确定性命名的 K8s `Secret`（均打上标签 `plateau.dev/managed-by: plateau`、`plateau.dev/project-id`、`plateau.dev/cloudrun-service: <service_id>`）：
1. **环境变量密钥 `<service_id>-env`（`corev1.SecretTypeOpaque`）**：
   - 仅当 `env` 中存在敏感项时创建/更新；若更新后不再含任何敏感项则自动删除该 Secret。
   - 当客户端在 `UpdateService` 传入 `EnvVar{ name: "K", retain_secret: true }` 时，从既有 `<service_id>-env` Secret 读取 `"K"` 的现存字节保留，若既有 Secret 中不存在 `"K"` 则返回 `400 SERVICE_ERROR_REASON_INVALID_SPEC`。
2. **镜像拉取凭据 `<service_id>-registry`（`corev1.SecretTypeDockerConfigJson`）**：
   - 将 `{ auths: { <server>: { username, password, auth: base64(user:pass) } } }` 序列化写入 `.dockerconfigjson` 键，并在 `RevisionTemplate.Spec.ImagePullSecrets` 挂载 `{ Name: "<service_id>-registry" }`；显式通过 `update_mask` 置空 `registry_auth` 时移除引用并删除该 Secret。
3. **Knative `serving.knative.dev/v1.Service` 关键字段映射**：
   - `ObjectMeta.Labels`：`plateau.dev/managed-by: "plateau"`、`plateau.dev/cloudrun-service: <service_id>`；当 `ingress == INGRESS_TRAFFIC_INTERNAL_ONLY` 时设置 `networking.knative.dev/visibility: "cluster-local"`，为 `ALL` 时确保移除该键。
   - `ObjectMeta.Annotations`：`plateau.dev/project-id: <project_id>`、`plateau.dev/service-uid: <pg_uid>`。
   - `Spec.Template.ObjectMeta.Annotations`：
     - `autoscaling.knative.dev/class: "kpa.autoscaling.knative.dev"`
     - `autoscaling.knative.dev/min-scale: "<min>"`（默认 `"0"`）
     - `autoscaling.knative.dev/max-scale: "<max>"`（默认 `"10"`，强制 `1..100`）
   - `Spec.Template.Spec`：
     - `ContainerConcurrency`: `*int64(concurrency)`（默认 `80`）
     - `TimeoutSeconds`: `*int64(timeout)`（默认 `300`）
     - `Containers`: 单元素 `corev1.Container{ Name: "user-container", ... }`（固定命名为 `"user-container"`，与日志采集过滤名严格一致！端口 `Name` 按协议枚举填 `"http1"` 或 `"h2c"`，`Resources.Requests == Resources.Limits`）。
   - `Spec.Traffic`：未指定或置空时传 `[{ LatestRevision: ptr(true), Percent: ptr(int64(100)) }]`；指定时将 `revision` 归一化为短名 `<revision_id>` 写入 `RevisionName`（同时设 `LatestRevision: ptr(false)`）。

### 4.3 读写流程、回滚与局部降级
- **`CreateService`**：
  1. 校验资源名、参数范围与目标 `location` 是否在 `pool.GetLocation(loc, "cloudrun")` 中启用（未启用返回 `404 LOCATION_NOT_FOUND`）；
  2. 在 PG `services` 表插入目录记录（唯一索引冲突返回 `409 ALREADY_EXISTS`）；
  3. 调用 `pool.EnsureWorkloadNamespace(ctx, loc, "cloudrun", projectID)`，按需写入受管 Secret 并创建 Knative `Service`；
  4. **失败补偿**：若步骤 3 任意远端 K8s 调用失败，在返回转换后的业务错误（如 `503 CLUSTER_UNAVAILABLE` / `429 QUOTA_EXCEEDED`）前，立即同步清理已创建的受管 Secret 与刚插入的 PG `services` 行（带独立短超时清理 `context.WithoutCancel`，防止请求 `ctx` 已取消导致孤儿行残留）。
- **`UpdateService`**：
  1. 读取 PG 目录行并校验非空 `prepared.Etag()`；从目标集群读取现存 Knative `Service`（携带其 `ObjectMeta.ResourceVersion`）；
  2. 按 `prepared.WriteMask()` 合并目标配置（例如只改 `traffic` 时完全不动 `Spec.Template`，确保不触发新建 Revision；只改 `display_name`/`description` 时仅更新 PG 与顶层注解）；
  3. 先向 K8s 提交受管 Secret 与带 `ResourceVersion` 的 Knative `Service.Update`（若 K8s 返回 `409 Conflict` 映射为 `SERVICE_ERROR_REASON_CONFLICT`），成功后再推进 PG `etag` 与 `update_time`。
- **`DeleteService`（幂等硬删除）**：
  1. 查询 PG 目录行（不存在时：若 `allow_missing=true` 直接返回 `Empty`，否则 `404 NOT_FOUND`；若传了 `etag` 不匹配返回 `409 ETAG_MISMATCH`）；
  2. 在目标地域集群幂等删除 Knative `Service`、`<service_id>-env` Secret、`<service_id>-registry` Secret（`apierrors.IsNotFound` 均视为成功；若集群失联返回 `503 CLUSTER_UNAVAILABLE` 保留 PG 行以便客户端重试清理）；
  3. 删除 PG `services` 目录行并返回 `Empty`。
- **`ListServices`（并发扇出与局部降级）**：
  1. 先查 PG `services` 获取当前页目录切片；
  2. 按当前页涉及的 `(location_id, namespace)` 分组并发（`errgroup`）向各地域集群批量 `Services(ns).List`（按页内数量决定单次 Namespace `List` 还是逐个 `Get`）；
  3. 若某地域集群 `ErrLocationNotFound` 或网络超时失联，不中断其它健康地域，将该地域条目的配置字段置空、`reconciling: false`，并填入单条 `Condition{ Type: "Ready", Status: CONDITION_STATUS_UNKNOWN, Reason: "ClusterUnavailable", Message: "regional cluster is temporarily unreachable" }`。

---

## 5. 实时排障管线（Events 与多 Pod 日志 SSE）

1. **`ListServiceEvents`**：
   - 校验服务归属 PG 目录后，在目标集群 `ns` 下读取该 Knative `Service`、其所属 `Revisions`（标签 `serving.knative.dev/service=<service_id>`）以及活跃 `Pods`（标签 `serving.knative.dev/service=<service_id>`），收集这些对象的 `UID` 集合，再读取 `CoreV1().Events(ns).List` 过滤 `InvolvedObject.UID` 命中的事件，按 `lastTimestamp / eventTime` 倒序返回（上限最新 100 条）。
2. **`WatchRevisionLogs`**：
   - 先校验服务存在于当前项目目录，并校验目标 `Revision` 在 `ns` 下存在且 `Revision.Labels["serving.knative.dev/service"] == service_id`（防止跨服务越权猜 Revision 名！不匹配一律返回 `404 REVISION_NOT_FOUND`）。
   - 查询 `CoreV1().Pods(ns).List`（LabelSelector `serving.knative.dev/revision=<revision_id>`）：
     - 若请求指定了 `pod_name`，仅保留名称匹配的 Pod（未找到则返回空流正常结束）；
     - 若未指定 `pod_name`，按 Pod 创建时间倒序选取最多 **5 个** Pod。
   - 对选中的每个 Pod 启动读取协程：`CoreV1().Pods(ns).GetLogs(pod.Name, &corev1.PodLogOptions{ Container: "user-container", Follow: follow, Previous: previous, Timestamps: true, TailLines: ..., SinceSeconds: ... }).Stream(ctx)`，使用 `bufio.Scanner`（扩容缓冲区上限至 `256 KiB` 防单行长堆栈截断报错）逐行切分 RFC3339Nano 时间戳前缀与正文，汇入带缓冲 `chan *pb.LogEntry` 由主协程串行调用 `stream.Send`（保证 `grpc.ServerStream` 并发写安全）；任一端关闭或 `stream.Context().Done()` 触发时立即取消子 `ctx` 并关闭全部 `io.ReadCloser`。

---

## 6. Kubernetes 部署、RBAC 与 Envoy Gateway 路由设计

### 6.1 独立 `ServiceAccount` 与最小权限 RBAC（`deploy/k8s/apps/rbac.yaml`）
为 `cloudrun-service` 声明专属 `ServiceAccount/cloudrun-service`（不与 `plateau-service` 混用）：
- `plateau` Namespace 内 `Role`：允许 `pods`（Servora kuberegistry 服务发现）及带 `plateau.dev/secret-type=cluster` 用途的 `secrets` 只读（`get/list/watch`）。
- 集群级 `ClusterRole/plateau-cloudrun-orchestrator`（绑定至 `ServiceAccount/cloudrun-service`）：
  - `""` (`core`)：`namespaces` (`get`, `create`, `update`)；`secrets` (`get`, `create`, `update`, `delete`)；`pods` (`get`, `list`)；`pods/log` (`get`)；`events` (`list`)。
  - `serving.knative.dev`：`services` (`get`, `list`, `create`, `update`, `delete`)；`revisions`, `routes` (`get`, `list`)。
  - **显式不授予**：`pods/exec`、`clusterroles`、`rolebindings`、`gateway.networking.k8s.io/*`、跨组件 TLS Secret 写权限。

### 6.2 Envoy Gateway 路由与 SSE 超时豁免（`deploy/k8s/gateway/{httproutes,traffic-policy}.yaml`）
- 在 `console-app-route` 与 `cloud-api-route` 中分别为 `/v1/cloudrun` 增加两条规则：
  1. 具名流式规则 `name: cloudrun-stream`（匹配 `PathPrefix: /v1/cloudrun` + Header `Accept: text/event-stream`，或正则 `^/v1/cloudrun/.+:watchLogs$`）转发至 `cloudrun-service:20050`；
  2. 常规规则（匹配 `PathPrefix: /v1/cloudrun`）转发至 `cloudrun-service:20050`（继续享受全局 30s 请求超时保护）。
- 在 `plateau-streaming-traffic-policy` 的 `spec.targetRefs` 中追加 `console-app-route`（`sectionName: cloudrun-stream`）与 `cloud-api-route`（`sectionName: cloudrun-stream`），精确豁免日志 SSE 流的 30s 超时而不放宽其它一元 API。
- 在 `cloud-api-docs-route` 追加 `PathPrefix: /docs/cloudrun` → `cloudrun-service:20050`。
- 在 `deploy/k8s/overlays/prod/kustomization.yaml` 补齐 `- ../../knative` 及将 `knative-serving/config-domain` 替换为 `run.example.com` 的 patch，并在 `deploy/k8s/overlays/local/kustomization.yaml` 的热更新 Deployment 正则中加入 `cloudrun`。
