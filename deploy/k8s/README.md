# Plateau Kubernetes 部署清单（Kustomize + Envoy Gateway）

本目录维护 Plateau 全栈 Kubernetes 原生编排清单，统一覆盖本地开发集群（OrbStack / 本地 k3s）与标准生产 Kubernetes 集群。

## 目录结构

```text
deploy/k8s/
├── vendor/                   # 离线固化的官方控制器与 Chart 清单（cert-manager v1.21.3 / Envoy Gateway v1.10.0 / Knative Operator v1.24.2 / forgejo / zot / tekton / argocd）
├── operators/                # 持久控制面层（KnativeServing 1.24 / TektonConfig v0.78.6 + PaC v0.55.0 / Argo CD Operator v0.18.0，由 just k8s::bootstrap 幂等维护）
├── infra/                    # 单节点开发与实验态中间件（PG / Redis / OpenFGA / NATS JetStream / CH / Meili / RustFS / OO / 内部 OTel）
├── otel/                     # 工作负载集群节点 OTel 采集组件（otel-application-logs DaemonSet、最小只读 Pod RBAC 与单管道配置）
├── apps/                     # Namespace、kuberegistry RBAC、ConfigMap、openfga-setup Job 与 7 Go + 4 Web 工作负载
├── controller/               # Plateau 自研控制器清单（devops.plateau.dev/v1alpha1 RepoConn / Env / Application CRD、最小 RBAC 与 plateau-controller-manager）
├── devops/                   # DevOps 业务基础组件（官方 Chart 叠加的 Forgejo 17.0.4、Zot v2.1.24、内置 buildkit-oci Tekton Task、Argo CD v3.3.10 实例与 AppProject）
├── gateway/                  # 常数级内外网关（单外部 plateau-gateway + 内网 ClusterIP plateau-internal-gateway）、HTTPRoute、SecurityPolicy 与三层 BackendTrafficPolicy
└── overlays/
    ├── local/                # 本地开发开箱即用层（含 infra + otel + apps + controller + devops + gateway + Mailpit + 自签根 CA + *.plateau.localhost / *.run.plateau.localhost 证书）
    └── prod/                 # 标准生产集群补丁层（含 apps + controller + devops + gateway + ACME 双通配 Certificate）
```

## 核心设计要点

1. **Servora 内置 Kubernetes 服务发现**：所有 Go 微服务启用 `registry.kubernetes.enable: true` 并挂载最小权限 `ServiceAccount/plateau-service`（仅当前 Namespace `pods` 的 `get/list/watch/patch/update`），服务间 gRPC 通过 `discovery:///<service>` 解析。
2. **Envoy Gateway 边缘认证与受众隔离**：
   - `admin-app-route` 在同一 `HTTPRoute` 上聚合 `/v1/admin`、`/docs`（`admin-service:20020`）与 `/`（`admin-web:20022`），挂载 `admin-oidc-policy` 完成 OIDC 登录卸载（回调 `/oauth2/callback`、登出 `/oauth2/logout`）、自动续期并向后端转发 Bearer Access Token（`aud="admin"`，由 `AccessService.GetAccess` / `GET /v1/admin/access` 完成实时授权校验）；
   - `admin-mcp-route` 独立暴露 `/mcp` 与 `/.well-known/oauth-protected-resource`，不挂载浏览器 OIDC 策略，供 AI Agent 携带 RFC 8707 受众限定令牌直连；
   - `console-app-route`（`console.plateau.localhost`）在同一 `HTTPRoute` 上聚合 `/v1/resourcemanager`（`resourcemanager-service:20030`）、`/v1/cloudrun`（`cloudrun-service:20050`）、`/v1/devops`（`devops-service:20060`）、同源 `Exact /userinfo`（`identity-service:20000`）与 `/`（`console-web:20042`），挂载 `console-oidc-policy` 完成租户控制台 OIDC 登录卸载与受众限定令牌透传；
   - `registry-route`（`registry.plateau.localhost`）将 `Exact /v2/token` 转发至 `devops-service:20060` 完成 OpenFGA 动态换票，其余路径转发至 `zot:5000`；
   - `cloud-api-route`（`api.plateau.localhost`）挂载单条 `cloud-api-jwt-policy`，由网关拉取集群内 `identity-service:20000/keys` 缓存验签并按 `/v1/<service>` 前缀转发；`traffic-policy.yaml` 按三层治理超时——控制面常规 `https` 监听器挂载 `30s` 默认超时、本地速率限制与 Envoy 本地 `401`/`429` JSON 响应覆写（`source: Local`），控制面流式路由（如 `admin-mcp-route`）通过路由级 `plateau-streaming-traffic-policy` 豁免请求总超时（`0s` + `300s` 空闲回收），租户容器数据面 `run-https`（`*.run.<domain>`，按 `plateau.dev/workload-namespace: "true"` Namespace Selector 自动放行）通过 Knative `HTTPRouteRequestTimeout` 将网关层超时置为 `0s` 并交由 Knative Revision `timeoutSeconds` 管控；
   - `plateau-internal-gateway` 以 `ClusterIP` 形态承接 Knative `local-gateways`（`cluster-local` 集群内私有服务流量），不占用宿主机 `:80/:443` 端口。
3. **持久层 Operator 与官方清单离线安装**：`vendor/` 固化 `cert-manager.yaml`、`envoy-gateway.yaml`、`knative-operator.yaml`（`v1.24.2`，内置 Serving 与 `net-gateway-api`）以及子目录 `forgejo/`（Chart `17.3.4` / App `17.0.4`）、`zot/`（Chart `0.2.2` / App `v2.1.24`）、`tekton/`（Operator `v0.78.6` + PaC `v0.55.0`，显式禁用 Chains 与 Triggers，开启 Results PostgreSQL + RustFS 原生 S3 日志归档与 `TektonPruner`）、`argocd/`（Operator `v0.18.0` / Argo CD `v3.3.10`）。执行 `just k8s::bootstrap`（默认 `local`，生产传 `just k8s::bootstrap prod`）即可离线完成全部控制器、CRD 与持久控制面实例安装。日常执行 `just dev-down` 仅停止应用态工作负载，保留全部 Operator、`KnativeServing`、`TektonConfig`、`ArgoCD`、`AppProject`、PVC 与本地根 CA；回退验证配置时仅停用测试 Webhook 或自动同步，切勿删除 `KnativeServing` 或带级联清理的 `ArgoCD` CR。
4. **应用日志**：本地 `just dev` 先启动 ClickHouse 和独立的 `deploy/k8s/otel/`（`otel-application-logs` DaemonSet），再启动 CloudRun。Tilt 注入 `kube-system` 的 UID，按节点运行时补充 OrbStack 只读日志挂载。直接使用 `just k8s::apply` 的 Docker 运行时集群需同样挂载 `/var/lib/docker/containers`。节点按 `pcr-*` 下的 `user-container` 文件采集，经 `k8sattributes` 提取受管工作负载 UID（`plateau.workload.uid`）写入 `logging.otel_logs`。持久状态放在节点 `/var/lib/plateau/otel-application-logs`，每个状态文件最多 128 MiB。默认每实例每秒上限 1000 行、1 MiB（超出部分与未关联受管 UID 的记录直接丢弃）；部署前按磁盘配额、轮转和同节点负载调整 `LOG_LINES`、`LOG_BYTES`。
5. **租户资源**：项目管理资源、PaC 与构建、CD 环境、CloudRun 分别按 `pdo-`、`pdoi-`、`pdod-`、`pcr-` 前缀放置。先用 `kubectl get ns -l plateau.dev/project-id=<项目ID>` 定位；长 ID 以同名注解为准。CloudRun 依赖 Operator 管理的域名模板，更新后同步应用对应 `operators/overlays`。`just dev-reset` 只重置 Tilt 管理的资源，不会按这些前缀删除租户空间。

## 本地集群快速启动（`overlays/local`）

> 如使用 `k3s` 作为集群，请在安装时关闭内置 Traefik（`--disable=traefik`），以便 Envoy Gateway 正常监听 `:80` 与 `:443`。

```bash
# 1. 在当前 kubectl context 离线幂等安装 cert-manager、Envoy Gateway 与 Knative / Tekton / Argo CD 持久控制面
just k8s::bootstrap

# 2. 启动 Tilt 全栈开发环境（默认跳过暂停维护的 blog 与 meilisearch；如需联调预览可执行 just dev -- --blog）
just dev

# 3. 首次启动待 cert-manager 签发本地根 CA 后，将其导入宿主机信任库以消除浏览器证书警告
just k8s::trust-ca

# 4. 暂停开发（停止全部运行态负载，保留 PVC 持久化数据与本地根 CA）
just dev-down

# 5. 停止并重置 Tilt 管理的 PVC，保留本地根 CA，不清扫动态租户命名空间
just dev-reset
```

`just dev-reset` 会丢失 Tilt 管理卷内的数据。再次 `just dev` 后，PostgreSQL 已是空库，但 Tekton Operator 管理的 Results API 可能仍在运行。若流水线成功而归档事件出现 `relation "results" does not exist`，在 `postgres-provision` 成功后通过 `TektonConfig/config` 临时增加 `spec.result.options.deployments.tekton-results-api.spec.replicas`，等新 API 副本就绪并自动建表，再将该字段恢复原状。直接重启 Deployment 可能被 Operator 还原。确认新执行具有 `results.tekton.dev/record` 注解，再验证归档回看。

浏览器直接访问（标准 `:443` 端口，RFC 6761 `*.plateau.localhost` 自动解析至本机）：
- Identity（Plateau Account Center）：`https://id.plateau.localhost`
- Admin 管理后台：`https://admin.plateau.localhost`
- Plateau Cloud Console（租户云控制台）：`https://console.plateau.localhost`
- Blog 博客（Kustomize 部署默认包含；Tilt 开发需 `just dev -- --blog` 开启）：`https://blog.plateau.localhost`
- PCP 云控制面文档（ResourceManager）：`https://api.plateau.localhost/docs/resourcemanager/`
- PCP 云控制面文档（CloudRun）：`https://api.plateau.localhost/docs/cloudrun/`
- PCP 云控制面文档（DevOps）：`https://api.plateau.localhost/docs/devops/`
- Forgejo 内建代码托管（Plateau Identity OIDC 登录）：`https://git.plateau.localhost`
- Zot OCI 镜像与构建缓存仓库（Plateau Identity OIDC PKCE 登录）：`https://registry.plateau.localhost`
- Argo CD GitOps 交付控制台（Plateau Identity OIDC PKCE 登录）：`https://argocd.plateau.localhost`
- Tekton Dashboard（仅限本地 Tilt 只读端口转发调试，不暴露网关路由）：`http://localhost:19097`

## 生产集群部署（`overlays/prod`）

1. **安装持久层控制器**：
   ```bash
   just k8s::bootstrap prod
   ```
2. **配置证书签发器**：参考 `overlays/prod/cluster-issuer.example.yaml` 创建 `ClusterIssuer/letsencrypt-dns01`（或将 `overlays/prod/certificate.yaml` 指向集群现有签发器）。
3. **准备 CloudRun 数据库与生产消息队列**。先在生产 PostgreSQL 实例上创建 `cloudrun` 数据库，确保服务账号有连接数据库和迁移表结构的权限。部署后，`cloudrun-service` 会在启动时迁移表结构。生产 NATS 建议参考官方 [`nats-io/k8s`](https://github.com/nats-io/k8s) 部署 3 节点 JetStream 集群、启用鉴权并预先创建 `PLATEAU_AUDIT` Stream（建议 `R=3`），在 `overlays/prod` 中保持 `AUDIT_NATS_AUTO_CREATE_STREAM: "false"` 并在 `Secret/plateau-secrets` 注入 `NATS_TOKEN`。
   生产的各工作负载集群需单独部署 [`deploy/k8s/otel/`](otel/kustomization.yaml)（纯管理集群无需部署节点采集器）。在 `plateau` 命名空间配置 `otel-cluster.uid` 为本集群 `kube-system` 的 UID，提供 `plateau-env` 中的 `CLICKHOUSE_ADDR` 和 `CLICKHOUSE_USER` 及 `plateau-secrets` 中的 `CLICKHOUSE_PASSWORD`。`logging.otel_logs` 表的结构与物理留存 TTL（默认 `168h` / 7 天）由平台日志基础设施与迁移流程维护，运维可将生产采集器 exporter 设为 `create_schema: false`；业务服务的 `CLOUDRUN_LOG_RETENTION_DAYS` 仅用于控制查询窗口，不执行数据库 DDL。
4. **注入生产密钥**（切勿提交至 Git）：
   - 创建 Namespace：`kubectl apply -f deploy/k8s/apps/namespace.yaml`
   - 参考 `overlays/prod/secret-env.example.yaml` 创建 `Secret/plateau-secrets` 与 `Secret/admin-oidc-client-secret`（确保 `client-secret` 与 `IDENTITY_ADMIN_CLIENT_SECRET` 一致）。在 `Secret/plateau-secrets` 中设置 `CLOUDRUN_DATABASE_DSN`，指向上一步创建的 `cloudrun` 数据库。
   - 使用 `identity-service` 与 `devops-service` 镜像中的 `/app/bin/keygen` 分别生成 Identity OIDC 密钥与 Zot `/v2/token` 换票密钥对，并创建对应 Secret：
     ```bash
     mkdir -p /tmp/plateau-oidc-keys /tmp/plateau-zot-keys
     docker run --rm -u "$(id -u):$(id -g)" -v /tmp/plateau-oidc-keys:/keys plateau/identity-service:dev \
       /app/bin/keygen -signing-key /keys/oidc-signing.pem -crypto-key /keys/oidc-crypto.key
     kubectl -n plateau create secret generic identity-oidc-keys \
       --from-file=oidc-signing.pem=/tmp/plateau-oidc-keys/oidc-signing.pem \
       --from-file=oidc-crypto.key=/tmp/plateau-oidc-keys/oidc-crypto.key

     docker run --rm -u "$(id -u):$(id -g)" -v /tmp/plateau-zot-keys:/keys plateau/devops-service:dev \
       /app/bin/keygen -signing-key /keys/zot-token.key -cert /keys/zot-token.crt
     kubectl -n plateau create secret generic zot-token-keys \
       --from-file=zot-token.key=/tmp/plateau-zot-keys/zot-token.key \
       --from-file=zot-token.crt=/tmp/plateau-zot-keys/zot-token.crt
     rm -rf /tmp/plateau-oidc-keys /tmp/plateau-zot-keys
     ```
5. **替换生产域名并应用**：在部署仓库或派生 Overlay 中将 `overlays/prod/` 内的 `example.com` 替换为实际域名与镜像标签，随后执行：
   ```bash
   just k8s::validate
   just k8s::apply prod
   ```
