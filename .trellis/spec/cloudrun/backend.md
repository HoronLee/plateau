# CloudRun 后端编排、流式鉴权与一致性规范

分层遵循 [共享微服务规范](../service/backend/index.md)，领域归属见 [架构](architecture.md)。

## Scenario: 多地域 Knative 无状态服务编排、受管密钥零明文托管与双端日志流鉴权

### 1. Scope / Trigger

- Trigger：修改 `proto/plateau/cloudrun/v1/*`、`app/cloudrun/service/**`、`manifests/openfga/cloudrun.fga` 或 `deploy/k8s/{apps/cloudrun-service,apps/rbac,logging/*,gateway/*}.yaml`。

### 2. Signatures

- 公开 RPC 服务包括 `LocationService`（`ListLocations`、`GetLocation`）、`ServiceService`（`CreateService`、`GetService`、`ListServices`、`UpdateService`、`DeleteService`、`ListServiceEvents`）与 `RevisionService`（`ListRevisionLogs`、`WatchRevisionLogs`、`GetRevision`、`ListRevisions`）。
- PostgreSQL `cloudrun.services` 单表（硬删除，无历史或清理附属表）。保留目录元数据、`etag` 与 `(project_id, location_id, service_id)` 唯一索引，以及不可变 `route_code` 与 `(route_code, service_id)` 联合唯一索引；运行态对象通过 `plateau.dev/service-uid` 与 `plateau.dev/route-code` 注解核验归属，防止访问或误删同名替代对象。
- 目标地域 `pcr-<项目码>` 中管理 `serving.knative.dev/v1.Service/<service_id>`、`Secret/<service_id>-<随机 UUID>`。环境密钥为 `Opaque`，私仓凭据为 `kubernetes.io/dockerconfigjson`。快照独立且 `immutable: true`，用 `plateau.dev/service-uid` 标注目录 UID；名称不含内容摘要。
- `service` 层先解包并校验 RPC 请求参数，再向 `biz` / `data` 传递领域查询结构（`EventListQuery`、`LogListQuery`、`LogWatchQuery`），禁止原地改写原始 `*v1.*Request` 或将其直接传入 `biz`/`data`。

### 3. Contracts

- **标识与域名**：`service_id` 匹配 `^[a-z]([a-z0-9-]{0,28}[a-z0-9])?$`，非空 `tag` 匹配 `^[a-z0-9]([a-z0-9-]{0,13}[a-z0-9])?$`，两者均禁含 `--`。服务与预览地址分别使用 `<service>-<code>` 和 `<tag>--<service>-<code>`；取项目和地域的 10 位小写 Base32 码，不拼接 Namespace。发布后读取 Knative 状态中的实际 URL。
- **规格默认值与护栏**：固定默认 `container_port=8080`（`http1`/`h2c`），资源与扩缩容默认值及上限由私有配置 `internal/conf/cloudrun.proto` 统一驱动（默认 `cpu="0.5"`、`100m..4`，兼容毫核 `"500m"`；`memory="512Mi"`、`128Mi..8Gi`；`min_instance_count=0`、`0..20`；`max_instance_count=10`、`1..100` 且 `>= min`，禁止透传 `"0"` 无限扩容；`max_instance_request_concurrency=80`、`1..1000`；`timeout_seconds=300`、`1..600`）；拒绝覆盖 `PORT`、`K_SERVICE`、`K_REVISION`、`K_CONFIGURATION`；`traffic` 权重和必须严格等于 `100`；生成 Knative `RevisionSpec.PodSpec` 时默认强制写入 `automountServiceAccountToken: false`；`LocationService` 通过 `location.WithMetadataBuilder` 动态输出基于当前配置的地域默认规格与上限元数据。
- **只写凭据**：`EnvVar.secret_value` 与 `RegistryAuth.password` 标注 `INPUT_ONLY` 与 `(servora.redact.v3.value).string = "[REDACTED]"`；读投影仅输出 `has_secret`、`has_registry_auth`。`retain_secret: true` 只能从当前模板实际引用的同名键继承。将 `registry_auth` 列入 `update_mask` 并省略值即可清除。Secret 写入失败只返回错误类别，禁止透传可能含敏感字节的原始错误。
- **随版本固定与回收**：内容相同复用当前快照；轮换凭据生成新快照引用并触发新 Revision。写入 Service 成功后，将旧快照的 `ownerReferences` 更新为仍引用它的所有存续 Revision（按 UID，遇 `409` 用 `retry.RetryOnConflict` 重读合并），最后一个所有者消失后由 Kubernetes GC 回收。
- **跨存储一致性**：`CreateService` 先插入 PG 目录，再创建快照与 Knative Service 并绑定所有者；创建失败在独立短超时内调用 `DeleteRuntime` 补偿清理远端资源（清理成功或确认远端归属冲突未落盘受管对象时立即删除新建 PG 行，集群失联返回 `503` 时保留 PG 行防孤儿）。`UpdateService` 在远端成功后以 `context.WithoutCancel(ctx)` 独立短超时提交目录和 `etag` 更新。`DeleteRuntime(ctx, name, uid)` 核对目录 UID 并以 K8s UID 为删除前提，防止误删同名重建实例；集群失联返回 `503` 并保留 PG 行供重试。
- **按需无状态部署诊断**：直接从存续 Knative `Service` / `Configuration` / `Revision` Conditions、版本容器配置及当前存续 `Pod` 状态提炼脱敏 `DeploymentDiagnostic`，不读取 `queue-proxy` `pods/log`，也不运行后台补读任务。就绪检查失败或 `ProgressDeadlineExceeded` 超时（且非应用 `HTTP 4xx/5xx` 响应）时，自动补齐当前版本 `target_port`，并仅从**创建时间与配置代数严格早于目标版本**的存续已就绪版本中选取最近一个填充 `previous_ready_port`（无更早存续就绪版本或端口相同时省略，严禁把后续新建的更新就绪版本误当成历史版本的「上一就绪版本」）。
- **日志授权与生命周期**：
  - 建连期认证与首轮鉴权统一由 `internal/server/{http,grpc}.go` 中间件链执行（HTTP `:20050` 校验 `TenantClaims`，gRPC `:20051` 通过 `svrgrpc` 服务端流拦截器校验 `ServiceClaims`），`RevisionService` 不注入 `*jwt.Authenticator`。
  - 长流存续期间每轮轮询复核 OpenFGA `can_view_cloudrun` 与 PostgreSQL `services` 目录 UID 存续性；静默期通过 `svrhttp.NewSSEKeepAlive` 发送注释帧完成握手与保活；停机取消统一由 `svrhttp.StreamContext`（`http.Server.RegisterOnShutdown`）处理，`cmd/server/main.go` 仅挂载 `grpc.Server` 与 `http.Server`。
  - 日志目标通过 `pool.ClusterUID` + 已校验归属的 Knative `Revision.UID`（对应 `ResourceAttributes['plateau.workload.uid']`）+ `user-container`（及可选 `pod_uid`）构造 `*logging.Reader` 查询范围。删除服务后新查询立即 `404`，活跃流在下一次周期复核时终止，同名重建服务拥有全新目录 UID 与 Revision UID，物理历史日志随 ClickHouse 7 天 TTL 自然过期。
  - `has_previous` 与 `previous=true`（须 `follow=false`）仅在当前存续 Pod 的 `user-container` `RestartCount > 0` 且 `Reader.Exists` 确认 `Restart = RestartCount - 1` 确有可读输出时生效，绝不从 ClickHouse `MAX(restart_count)` 反推。

### 4. Validation & Error Matrix

| 条件 | 错误码与 Reason |
| --- | --- |
| 服务不存在（或 `DeleteService` `allow_missing=false` 未命中） | `404 SERVICE_ERROR_REASON_NOT_FOUND` |
| `CreateService` 目标 `location` 未启用 `cloudrun` | `404 SERVICE_ERROR_REASON_LOCATION_NOT_FOUND` |
| `Revision` 不存在（含已被 Knative GC 回收）或标签不匹配当前目录服务 | `404 SERVICE_ERROR_REASON_REVISION_NOT_FOUND` |
| 同 `(project, location, service_id)` 已存在 | `409 SERVICE_ERROR_REASON_ALREADY_EXISTS` |
| `UpdateService` / `DeleteService` `etag` 不匹配 | `409 SERVICE_ERROR_REASON_ETAG_MISMATCH` |
| K8s `resourceVersion`、服务 UID 或代数冲突，凭据归属不符，或工作负载 Namespace 归属冲突 | `409 SERVICE_ERROR_REASON_CONFLICT` |
| 规格越界、保留环境变量、流量和不为 100、`previous=true` 搭配 `follow=true` 或非法 `pod_uid` / `page_token` | `400 SERVICE_ERROR_REASON_INVALID_SPEC` |
| 日志库读取失败 | `503 SERVICE_ERROR_REASON_LOG_UNAVAILABLE` |
| 触发 K8s `ResourceQuota` / `LimitRange` 拒绝 | `429 SERVICE_ERROR_REASON_QUOTA_EXCEEDED` |
| 单资源读写遇到地域集群失联；`ListServices` 遇到单地域失联或远端资源漂移缺失 | 单资源返回 `503 SERVICE_ERROR_REASON_CLUSTER_UNAVAILABLE`；`ListServices` 遇集群失联附加 `Ready=UNKNOWN (ClusterUnavailable)` Condition，远端缺失附加 `Ready=FALSE (ServiceNotFound)` Condition |

### 5. Good / Base / Bad Cases

- **Good**：`00001 (端口 9898 就绪) -> 00002 (端口 9847 超时失败且 Pod 缩零回收) -> 00003 (端口 8080 就绪)` 后回看 `00002`：按存续 Revision 时间与代数向前查找，稳定提示配置端口 `9847` 与上一就绪端口 `9898`（绝不误报 `8080`），同时按 `00002` 的 `Revision.UID` 从 ClickHouse 查回启动期应用日志。
- **Good**：只修改 `traffic` 时 `UpdateService` 仅更新 `knSvc.Spec.Traffic`，不触发多余 Revision；`revision.proto` 将 `GET ...:watchLogs` 声明在 `GET .../{name}` 之前避免 `gorilla/mux` 路由遮蔽。
- **Base**：最小请求仅传 `template.container.image` 即可完成创建、默认规格填充、`pcr-*` Namespace 初始化与公网 HTTPS 暴露。
- **Bad**：在业务 `RevisionService` 中手写 HTTP `ResponseWriter` SSE 帧、持有 `StopStreams` 停机表或硬编码 `jwt.ServiceClaims`；或在 `Data` 中维护跨仓储 `sync.Map` 活跃流表与 PostgreSQL 历史快照表。

### 6. Tests Required

- `GOWORK=off go test -race -count=1 ./infra/logging/... ./app/cloudrun/service/...`，设置 `LOGGING_TEST_CLICKHOUSE_ADDR` 执行真实 ClickHouse 存储集成用例。
  - `biz`：默认值补齐、规格护栏、远端失败同步回滚 PG 行、硬删除幂等与日志查询参数校验；
  - `data`：Knative 投影、密钥快照轮换与回收、无状态故障分类、三版本历史 `previous_ready_port` 回归、事件归属过滤，以及真实 ClickHouse 下的缩零历史查询、存续 Pod 上次容器日志、删除断权与同名重建 UID 隔离；
  - `server` 与 `cmd/server`：配置扫描，HTTP、gRPC、SSE 双端未认证/越权/正常流读取，静默流握手与 `http.Server.Stop` 优雅取消。

### 7. Wrong vs Correct

#### Wrong

```go
// 错误 1：将原始 *v1.ListRevisionLogsRequest 直接传入 biz/data 层并原地改写 req；
// 错误 2：直接把 Service.Status.LatestReadyRevisionName 当作任意历史失败版本的上一就绪版本。
prevPort := latestReadyRevision.Port
return s.uc.ListRevisionLogs(ctx, revName, req)
```

#### Correct

```go
// 正确：在 service 层解包为纯领域查询值对象；
// 诊断仅从严格早于目标版本的存续就绪版本提取对照端口，建连鉴权交由 server 层中间件统一完成。
page, err := s.uc.ListRevisionLogs(ctx, name, biz.LogListQuery{
	PageSize:  req.GetPageSize(),
	PageToken: req.GetPageToken(),
	StartTime: startTime,
	EndTime:   endTime,
	Keyword:   req.GetKeyword(),
	PodUID:    req.GetPodUid(),
})
```
