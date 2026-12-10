# CloudRun 后端编排、流式鉴权与一致性规范

分层遵循 [共享微服务规范](../service/backend/index.md)，领域归属见 [架构](architecture.md)。

## Scenario: 多地域 Knative 服务编排、受管密钥零明文托管与双端日志流鉴权

### 1. Scope / Trigger

- Trigger：修改 `proto/plateau/cloudrun/v1/*`、`app/cloudrun/service/**`、`manifests/openfga/cloudrun.fga` 或 `deploy/k8s/{apps/cloudrun-service,apps/rbac,gateway/*}.yaml`。

### 2. Signatures

- 公开 RPC 服务：`LocationService`（`ListLocations`、`GetLocation`）、`ServiceService`（`CreateService`、`GetService`、`ListServices`、`UpdateService`、`DeleteService`、`ListServiceEvents`）、`RevisionService`（`WatchRevisionLogs`、`GetRevision`、`ListRevisions`）。
- PostgreSQL `cloudrun.services` 表（硬删除，无 `SoftDeleteMixin`）：`id` (PK, UUIDv7)、`project_id`、`location_id`、`service_id`、`display_name`、`description`、`etag`、`create_time`、`update_time`；唯一索引 `(project_id, location_id, service_id)`。
- 目标地域 K8s `ns = pcp-<16位base32>` 受管资源：`serving.knative.dev/v1.Service/<service_id>`、`Secret/<service_id>-env` (`Opaque`)、`Secret/<service_id>-registry` (`kubernetes.io/dockerconfigjson`)。

### 3. Contracts

- **规格默认值与护栏**：`service_id` 匹配 `^[a-z]([a-z0-9-]{0,28}[a-z0-9])?$`（`1..30` 字符）；流量 `tag` 匹配 `^[a-z0-9]([a-z0-9-]{0,13}[a-z0-9])?$`（`1..15` 字符，禁含 `---`）；固定默认 `container_port=8080`（`http1`/`h2c`），资源与扩缩容默认值及上限由私有配置 `internal/conf/cloudrun.proto` 统一驱动（默认 `cpu="0.5"`、`100m..4`，兼容毫核 `"500m"`；`memory="512Mi"`、`128Mi..8Gi`；`min_instance_count=0`、`0..20`；`max_instance_count=10`、`1..100` 且 `>= min`，禁止透传 `"0"` 无限扩容；`max_instance_request_concurrency=80`、`1..1000`；`timeout_seconds=300`、`1..600`），Knative `config-autoscaler` 与 `config-defaults` 不再重复维护业务配额上限；拒绝覆盖 `PORT`、`K_SERVICE`、`K_REVISION`、`K_CONFIGURATION`；`traffic` 权重和必须严格等于 `100`；生成 Knative `RevisionSpec.PodSpec` 时默认强制写入 `automountServiceAccountToken: false`；`LocationService` 通过 `location.WithMetadataBuilder` 动态输出基于当前配置的地域默认规格与上限元数据（`run_domain` 仅在集群 Secret 显式声明 `run_domain` 标签时输出）。
- **受管密钥与零明文回显**：`EnvVar.secret_value` 与 `RegistryAuth.password` 标注 `INPUT_ONLY` 与 `(servora.redact.v3.value).string = "[REDACTED]"`；读投影仅输出 `has_secret: true` 与 `has_registry_auth: true`；`UpdateService` 支持 `retain_secret: true` 继承既有密钥字节，以及将 `registry_auth` 列入 `update_mask` 并置空以删除拉取凭据；未关联敏感项时自动清理对应 K8s `Secret`。
- **跨存储一致性**：`CreateService` 先插入 PG `services` 目录行再创建远端 K8s 资源，远端失败时以 `context.WithoutCancel(ctx)` 独立短超时同步清理远端残留，仅在确认远端清理成功后删除 PG 目录行（若清理期集群失联则保留 PG 目录行，防止遗留失管孤儿 K8s 资源）；`UpdateService` 在远端 K8s 变更成功后以 `context.WithoutCancel(ctx)` 独立短超时提交 PG 目录与 `etag` 更新并支持瞬时重试；`DeleteService` 先幂等删除远端 Knative `Service` 与两类受管 `Secret`（`NotFound` 视为成功，集群失联返回 `503` 保留 PG 行供重试），再硬删除 PG `services` 行立即释放同名 `service_id`。
- **双端流式鉴权与日志合流**：`RevisionService.WatchRevisionLogs` 入口先通过 `svrhttp.StreamContext(stream.Context())` 恢复 HTTP SSE 客户端 TCP 断连信号（防静默容器在浏览器关页后泄漏 K8s 日志连接）；HTTP `:20050` 经 `ctx.Middleware` 执行 `TenantClaims` + OpenFGA；因 Kratos `kgrpc.Server` 仅对一元 RPC 挂载 `Middleware`，在 `security.ActorFrom(ctx)` 缺失时必须显式执行 `jwt.AuthenticateFor[jwt.ServiceClaims]` 与 `authorizer.Check(..., "can_view_cloudrun", "project", projectID)`。日志采集前必须校验 `Revision.Labels["serving.knative.dev/service"] == service_id` 防跨服务越权，固定采集 `Container: "user-container"`；`follow=true` 且 Revision 处于调谐或期望副本 `> 0` 的冷启动过渡期时，支持短窗口（`5s`）轮询等待 Pod 与容器就绪，而在确认缩零闲置态（`desiredReplicas == 0` 且非调谐中）立即闭合空流；未传 `pod_name` 时按创建时间倒序最多合流 **5 个 Pod**（`bufio.Scanner` 缓冲上限 `256 KiB`），通过单写协程串行调用 `stream.Send`。
- **环境变量配置**：`CLOUDRUN_DATABASE_SOURCE`、`CLOUDRUN_MAX_CPU_MILLI`、`CLOUDRUN_MAX_MEMORY`、`CLOUDRUN_MAX_INSTANCE_COUNT_LIMIT`、`CLOUDRUN_MAX_CONCURRENCY_LIMIT`、`CLOUDRUN_MAX_TIMEOUT_SECONDS`、`K8S_KUBECONFIG`、`K8S_CLUSTER_SECRET_NAMESPACE`、`K8S_LOCAL_FALLBACK`、`IDENTITY_PUBLIC_ORIGIN`、`CLOUD_API_AUDIENCE`、`IDENTITY_JWKS_URI`、`FGA_API_URL`、`KAFKA_BROKER_ADDR`、`AUDIT_KAFKA_TOPIC`。

### 4. Validation & Error Matrix

| 条件 | 错误码与 Reason |
| --- | --- |
| 服务不存在（或 `DeleteService` `allow_missing=false` 未命中） | `404 SERVICE_ERROR_REASON_NOT_FOUND` |
| `CreateService` 目标 `location` 未启用 `cloudrun` | `404 SERVICE_ERROR_REASON_LOCATION_NOT_FOUND` |
| `Revision` 不存在或 `serving.knative.dev/service` 标签不匹配父 `Service` | `404 SERVICE_ERROR_REASON_REVISION_NOT_FOUND` |
| 同 `(project, location, service_id)` 已存在 | `409 SERVICE_ERROR_REASON_ALREADY_EXISTS` |
| `UpdateService` / `DeleteService` `etag` 不匹配 | `409 SERVICE_ERROR_REASON_ETAG_MISMATCH` |
| K8s `ResourceVersion` 冲突或工作负载 Namespace 归属冲突 | `409 SERVICE_ERROR_REASON_CONFLICT` |
| 规格越界、保留环境变量、流量和不为 100、`retain_secret` 引用不存在密钥 | `400 SERVICE_ERROR_REASON_INVALID_SPEC` |
| 触发 K8s `ResourceQuota` / `LimitRange` 拒绝 | `429 SERVICE_ERROR_REASON_QUOTA_EXCEEDED` |
| 单资源读写遇到地域集群失联；`ListServices` 遇到单地域失联或远端资源漂移缺失 | 单资源返回 `503 SERVICE_ERROR_REASON_CLUSTER_UNAVAILABLE`；`ListServices` 遇集群失联附加 `Ready=UNKNOWN (ClusterUnavailable)` Condition，集群正常但远端 Knative `Service` 缺失附加 `Ready=FALSE (ServiceNotFound)` Condition |

### 5. Good / Base / Bad Cases

- **Good**：只修改 `traffic` 时 `UpdateService` 仅更新 `knSvc.Spec.Traffic`，保持 `knSvc.Spec.Template` 原样不触发多余 Revision；`revision.proto` 将 `GET ...:watchLogs` 声明在 `GET .../{name}` 之前避免 `gorilla/mux` 贪婪路由吞噬自定义动词。
- **Base**：最小请求仅传 `template.container.image` 即可完成创建、默认规格填充、20 字符 `pcp-*` Namespace 初始化与公网 HTTPS 暴露。
- **Bad**：依赖 `kgrpc.Server` 的 `Middleware` 保护 gRPC 流式 `WatchRevisionLogs`，导致 `:20051` 流式接口绕过 JWT 与 OpenFGA 校验。

### 6. Tests Required

- `GOWORK=off go test -race -count=1 ./app/cloudrun/service/...`：
  - `biz`：默认值补齐、DNS/CPU/内存/保留环境变量/流量权重护栏、远端失败同步回滚 PG 行、硬删除幂等与 `503` 保留重试；
  - `data`：Knative 双向翻译、受管 Secret 生命周期与零明文回显、`locations/-` 局部集群失联降级、事件 UID 过滤、多 Pod（上限 5 个）`user-container` 日志合流与断连取消；
  - `server` + `cmd/server`：`configs/*.yaml` 真实扫描，以及 HTTP SSE 与 gRPC Stream 双端 `401` / `403` / `200` 鉴权实测。

### 7. Wrong vs Correct

#### Wrong

```go
// 错误 1：未在 gRPC 服务端流中显式执行鉴权，导致绕过 Kratos 一元拦截器；
// 错误 2：采集日志未限定 Container: "user-container"，混入 queue-proxy 噪音且未校验 Revision 归属 Service。
func (s *RevisionService) WatchRevisionLogs(req *pb.WatchRevisionLogsRequest, stream pb.RevisionService_WatchRevisionLogsServer) error {
	return s.uc.WatchLogs(stream.Context(), req.GetName(), stream.Send)
}
```

#### Correct

```go
// 正确：当 stream.Context() 未经 HTTP 中间件注入 Actor 时显式校验 ServiceClaims + OpenFGA，
// 并在 data 层校验 Revision 归属当前 Service 且固定采集 user-container。
if actor, ok := security.ActorFrom(ctx); !ok || actor.Type == security.ActorTypeAnonymous || !actor.Valid() {
	authedCtx, err := s.authorizeGRPCStream(ctx, req.GetName())
	if err != nil {
		return err
	}
	ctx = authedCtx
}
```
