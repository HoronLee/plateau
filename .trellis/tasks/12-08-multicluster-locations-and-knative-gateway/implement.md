# 实施计划：多集群连接池、Locations Mixin 与 Knative 数据面网关底座就绪

## 1. 有序实施清单

### Step 1：定义极简 `Cluster` 配置 Proto，实现 `infra/k8s` 与 `infra/location` 包
1. 新增 `proto/plateau/infra/k8s/v1/config.proto`（定义 `message Cluster`，仅含 `kubeconfig`、`namespace`、`local_fallback` 3 个字段），运行 `just gen` 生成 `api/gen/go/plateau/infra/k8s/v1`，在根 `go.mod` 整理 `k8s.io/{api,apimachinery,client-go}` 与 `google.golang.org/genproto/googleapis/cloud/location` 直接依赖。
2. 实现后端中立 `infra/location/` 包：
   - 定义只读数据源接口 `Provider` 与 `Descriptor` 模型；
   - 实现 `Handler`（复用 `google.cloud.location` 标准消息，基于 `go.einride.tech/aip/resourcename` 校验 `projects/{project}` 与 `projects/{project}/locations/{location}`，支持按产品过滤、可选 `MetadataBuilder` `*anypb.Any` 注入、确定性 `location_id` 过滤、Base64URL 不透明游标分页与标准 Kratos `400`/`404` 错误）；
   - 编写 `infra/location/handler_test.go` 覆盖路径校验、通配符拒绝、产品过滤、`metadata` 注入、分页与 `404`。
3. 在 `infra/k8s/` 按 4 文件职责实现纯 Kubernetes 基础设施包（零 Kratos / `google.cloud.location` 依赖，并实现 `location.Provider`）：
   - `client.go`：`Option`（`WithQPS`、`WithUserAgent`、`WithRESTConfig`）、`NewRESTConfig`、`RESTConfigFromKubeconfig`、`New`（必选）与 `NewOptional`（`cfg == nil` 安全返回 `(nil, nil)`）。
   - `secret.go`：Cluster Secret 标准标签/注解常量、Secret 解析与校验（`plateau.dev/location`、显式产品白名单 `capability.plateau.dev/<product>: "true"`、`plateau.dev/in-cluster: "true"`、`data.kubeconfig` / `data.value`）。
   - `pool.go`：`NewPool` / `NewPoolOptional`（服务端 `plateau.dev/secret-type=cluster` 标签过滤 `SharedInformer`、本地 `local` 回退与同名 Secret 覆盖、坏 Secret 错误日志隔离、同 `location_id` 字典序择优告警、凭据未变时客户端缓存复用与 `atomic.Pointer` 快照替换）、`RESTConfigFor`、`ClientFor` 及 `location.Provider` 接口方法。
   - `namespace.go`：`WorkloadNamespaceName(projectID)`（`pcp-<16位小写base32(sha256(projectID)[:10])>` 定长 20 字符计算）与 `(*Pool).EnsureWorkloadNamespace`（按需同步幂等初始化、并发 `AlreadyExists` 重读、`plateau.dev/project-id` Annotation 防劫持校验、缺失受控标签幂等补齐）。
   - 编写 `client_test.go`、`pool_test.go`、`namespace_test.go`（同时覆盖 `*k8s.Pool` 对接 `location.NewHandler` 的联动断言）。

### Step 2：离线集成 `Knative Serving + net-gateway-api`（`knative-v1.24.1`）
1. 修改 `just/k8s.just`：
   - 新增 `KNATIVE_VERSION := env("KNATIVE_VERSION", "knative-v1.24.1")` 及 `serving-crds.yaml`、`serving-core.yaml`、`net-gateway-api.yaml` 下载地址；
   - 更新 `vendor`（Unix & Windows）固化 `deploy/k8s/vendor/knative-serving-crds.yaml`、`knative-serving-core.yaml`、`knative-net-gateway-api.yaml`（不引入 `gateway-api.yaml`）；
   - 更新 `bootstrap` 按顺序执行 `--server-side` 应用与 `kubectl wait` 就绪检查。
2. 执行 `just k8s::vendor` 拉取固化三份离线清单。

### Step 3：配置常数级内外网关、`*.run.<domain>` 泛域名证书与三层超时策略
1. 修改 `deploy/k8s/gateway/gateway.yaml`：
   - 新增 `EnvoyProxy/plateau-envoy-proxy`（`LoadBalancer`，固定 Service 名 `envoy-plateau-gateway`）绑定至 `GatewayClass/plateau-envoy`；
   - 在 `Gateway/plateau-gateway` 上为控制面 `https` Listener 声明 `hostname: "*.plateau.localhost"`（保持 `from: Same`），并新增数据面 `run-https` Listener（`port: 443`、`hostname: "*.run.plateau.localhost"`、`certificateRefs: [plateau-run-wildcard-tls]`、`allowedRoutes.namespaces.from: Selector` 匹配 `plateau.dev/workload-namespace: "true"`）；
   - 新增 `EnvoyProxy/plateau-envoy-internal-proxy`（`ClusterIP`，固定 Service 名 `envoy-plateau-internal`）、`GatewayClass/plateau-envoy-internal` 与 `Gateway/plateau-internal-gateway`（`port: 80`、`Selector` 匹配 `plateau.dev/workload-namespace: "true"`）。
2. 修改 `deploy/k8s/gateway/traffic-policy.yaml`：
   - 保持 `plateau-gateway-traffic-policy` 指向 `plateau-gateway` `sectionName: https`（`30s`）；
   - 新增控制面流式豁免策略 `plateau-streaming-traffic-policy` 指向 `HTTPRoute/admin-mcp-route`（`requestTimeout: 0s`、`maxStreamDuration: 0s`、`streamIdleTimeout: 300s`）。
3. 新增 `deploy/k8s/knative/`（`kustomization.yaml` + `configmaps.yaml`）：
   - 配置 `knative-serving` 的 `config-network`、`config-domain`（`run.plateau.localhost`）与 `config-gateway`（对接 `envoy-plateau-gateway` 与 `envoy-plateau-internal`，开启 `HTTPRouteRequestTimeout`）。
4. 更新 `deploy/k8s/overlays/{local,prod}/` 与 `Tiltfile`：
   - `overlays/local/tls.yaml` 新增 `Certificate/plateau-run-wildcard-tls`（`*.run.plateau.localhost`），`overlays/local/kustomization.yaml` 引入 `../../knative`；
   - `overlays/prod/certificate.yaml` 新增生产 `Certificate/plateau-run-wildcard-tls`（`*.run.example.com`），`overlays/prod/kustomization.yaml` 增加 `plateau-gateway` Listener `hostname` 生产域名补丁，并新增 `overlays/prod/knative-serving.example.yaml` 供生产 `Knative Operator` 对齐；
   - `Tiltfile` 同步将新增网关对象、`plateau-run-wildcard-tls` 与本地 Knative ConfigMap 纳入编排及 `KEEP_LOCAL_TLS_OBJECTS`。

### Step 4：本地 Kubernetes 集群全链路 E2E 冒烟实测与清理
1. 执行 `just k8s::validate` 校验双环境 Kustomize 渲染。
2. 在本地 Kubernetes 集群执行 `just k8s::bootstrap` 与 `kubectl apply -k deploy/k8s/overlays/local`，核对 `EnvoyProxy` 产出的代理 Service 名称/命名空间与 `config-gateway` 一致，且所有控制器、`Gateway`、`Listener`、`Certificate`、`BackendTrafficPolicy` 均 `Ready` / `Programmed` / `Accepted`。
3. 执行五项真实流量正反例 E2E 冒烟验证并留存验收记录：
   - 正例：在带 `plateau.dev/workload-namespace: "true"` 标签的临时 `pcp-...` Namespace 中部署双 Revision + `0%` `canary` Tag 的冒烟 Knative Service，验证 `Service Ready=True`、主域名与 `canary---` 预览域名真实 TLS 访问命中对应 Revision；
   - 长流验证：通过数据面 HTTPS 域名发起持续 **35 秒以上** 的流式响应验证不被截断，并核验 `admin-mcp-route` 的 `plateau-streaming-traffic-policy` `Accepted=True`；
   - 重定向验证：请求 `http://<svc>-<ns>.run.plateau.localhost`（`:80`）返回 `301` 跳转至 `https://`；
   - 内网隔离验证：验证 `networking.knative.dev/visibility: cluster-local` 服务集群内经内部网关可达、宿主机外部公网网关不可达；
   - 反例验证：在不带 `plateau.dev/workload-namespace: "true"` 标签的普通 Namespace 中创建测试 `HTTPRoute` 指向 `plateau-gateway`，验证 `Accepted=False`（`NotAllowedByListeners`）。
4. 彻底删除上述临时冒烟测试 Namespace 与测试对象，确认集群恢复干净运行态。

### Step 5：沉淀平台规范、同步目录文档与全量门禁检查
1. 更新 `AGENTS.md` 与 `.trellis/spec/plateau/project/structure.md`（登记 `infra/k8s/` 与 `infra/location/`）、`.trellis/spec/plateau/infra/`（新增 `k8s.md` 记录 `Cluster` 配置、Cluster Secret 契约、租户工作负载 Namespace 规范与 `infra/location` 处理器契约，并在 `index.md` 登记）、`deploy/k8s/README.md` 及路线图 `.trellis/tasks/12-04-cloud-platform-roadmap/{prd.md,design.md}`。
2. 运行下方全部质量门禁命令，主动巡检合并可复用私有函数、清理无意义判空与过度防御代码。

---

## 2. 验证命令

```bash
# 1. Proto 格式、Lint 与全仓生成产物零漂移校验
GOWORK=off just fmt-proto-check
GOWORK=off just lint-proto
GOWORK=off just gen-check
just api-ts-check

# 2. infra/k8s 与 infra/location 专项竞态单测及全仓 Go 测试、Lint、无 CGO 构建门禁
GOWORK=off go test -race -count=1 -v ./infra/k8s/... ./infra/location/...
GOWORK=off just test
GOWORK=off just lint-go
GOWORK=off CGO_ENABLED=0 go build ./app/...

# 3. Kustomize 双环境清单渲染校验
just k8s::validate

# 4. 本地 Kubernetes 集群控制器安装与网关状态核验
just k8s::bootstrap
kubectl apply -k deploy/k8s/overlays/local
kubectl -n plateau get gateway,certificate,backendtrafficpolicy
```

---

## 3. 重点风险文件与回滚检查点

- **`just/k8s.just` 与 `deploy/k8s/vendor/knative-*.yaml`**：
  - 严禁混入上游 `gateway-api.yaml`（`v1.4.1`），防止降级覆盖 `envoy-gateway.yaml` 内置的 Gateway API `v1.6.1` CRD；`bootstrap` 须先等待 Knative CRD `Established` 再应用控制器清单。
- **`deploy/k8s/gateway/gateway.yaml` 与 `deploy/k8s/knative/configmaps.yaml`**：
  - 实测核对 `EnvoyProxy` 固定名称代理 `Service`（`envoy-plateau-gateway`、`envoy-plateau-internal`）生成的实际 Namespace（`envoy-gateway-system`）与 `config-gateway` 引用一致，且修改 `GatewayClass/plateau-envoy` 后控制面既有路由零中断。
- **`deploy/k8s/overlays/prod/kustomization.yaml`**：
  - 新增 `plateau-gateway` Listener 后，确保生产域名补丁与 `gateway.yaml` 的 Listener 列表严格对齐，并通过 `kubectl kustomize deploy/k8s/overlays/prod` 检查渲染产物。

---

## 4. 启动实施前检查（Pre-Start Gate）

- [x] PRD Grill Gate 与 Design Grill Gate 均已达成共识，并按用户审阅意见完成四项精简与分层修正
- [x] `prd.md` 已完成收敛且无阻塞问题
- [x] `design.md` 与 `implement.md` 已更新就绪
- [x] `implement.jsonl` 与 `check.jsonl` 已注入真实规范与调研条目
- [ ] 用户审阅并明确批准最新规划摘要后，执行 `python3 ./.trellis/scripts/task.py start 12-08-multicluster-locations-and-knative-gateway`
