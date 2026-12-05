# 去 Docker Compose 与 Traefik 化，全面转向 K8s-Native 与 Envoy Gateway

## Goal

彻底移除仓库中的 `docker-compose`、Traefik、Consul、`process-compose`、`air` 与手写 `step` 证书脚本，将 Plateau 的开发调试与集群部署统一为 **Kubernetes-Native（Kustomize + Tilt）+ Servora 内置 K8s 服务发现 + cert-manager + Envoy Gateway**；同时将 `admin` 改造为零本地数据库、由 Envoy Gateway 托管 OIDC 的纯无状态 JWT 服务，并将各 Go 服务配置目录拍平为单一 `configs/`。

## Background & Confirmed Facts

- **待下线历史资产**：
  - Compose 与网关：`docker-compose.yaml`、`docker-compose.override.yaml`、`deploy/compose/`、`manifests/traefik/`、`deploy/k3s/`（重构为通用 `deploy/k8s/`）。
  - 本地进程与证书脚本：`process-compose.yaml`、`.mcp.json` 中的 `process-compose` 声明、各 Go 服务 `.air.toml`、`manifests/scripts/tls/local-tls.{sh,ps1}`，以及 `mise.toml` 中的 `air`、`process-compose`、`smallstep/cli` 与 `NODE_EXTRA_CA_CERTS`。
  - 多套拆分配置与 Consul：5 个 Go 微服务原有的 `configs/{local,docker}/` 双目录、`deploy/k3s/base/configs/*-bootstrap.yaml` 覆盖文件，以及配置中的 `registry.consul` 段和 Traefik Catalog Tags。
- **已核实的最新版本与协议细节**：
  - **控制器稳定版**：`cert-manager` **`v1.21.3`**、Envoy Gateway **`v1.10.0`**（内置 Gateway API `v1.6` CRD，需 `kubectl apply --server-side` 安装）。
  - **Tilt Go 开发流**：采用官方推荐的宿主机增量交叉编译（`local_resource`）+ `ext://restart_process`（`docker_build_with_restart` + `live_update`），同时提供终端 TUI 与本地 `:10350` Web UI，改动 Go 代码仅同步二进制并原地重启容器内进程，无需重建镜像或重调度 Pod。
  - **Envoy Gateway `v1.10.0` OIDC 握手细节**：
    - `SecurityPolicy.spec.oidc` 默认使用 `BASIC_AUTH`（`client_secret_basic`，与 `identity` 默认一致）并默认开启 `refreshToken: true`；
    - 引用客户端密钥的 Opaque `Secret` 键名固定为 `"client-secret"`（Cookie AES-256-GCM 加密 HMAC 密钥由 Envoy Gateway 控制器自动生成维护）；
    - `oidc.provider.backendRefs` 与 `jwt.providers[].remoteJWKS.backendRefs` 原生支持直指同 Namespace K8s `Service`（`identity-service:20000`），配合 `identity` 的 `op.StaticIssuer` 可在集群内部走 HTTP 完成换票与 JWKS 拉取。
  - **Servora K8s 服务发现**：`servora@v0.14.1` 原生支持 `registry.kubernetes.enable: true` + `discovery:///<service>`。
  - **Admin 存储现状**：`app/admin/service/internal/data/schema/http_session.go` 是 `admin.service` 唯一的数据库表，切换至网关 OIDC 后无需保留本地 PostgreSQL 数据库与 Ent 生成层。

## Requirements

- **R1 — 清理旧编排工具并模块化 K8s 命令入口**
  - 删除 `docker-compose*.yaml`、`deploy/compose/`、`manifests/traefik/`、`manifests/scripts/tls/`、`process-compose.yaml`、各服务 `.air.toml` 及 `.mcp.json` 中的 `process-compose` 配置。
  - 更新 `mise.toml`：移除 `air`、`process-compose`、`smallstep/cli` 与 `NODE_EXTRA_CA_CERTS`，纳入 `kubectl` 与 `tilt`。
  - 更新 `justfile` 与 `just/`：`just init` 仅负责宿主机工具链与前后端依赖安装；新增 `mod k8s 'just/k8s.just'`（将 `cert-manager v1.21.3` 与 `envoy-gateway v1.10.0` 官方清单固化下载至 `deploy/k8s/vendor/`，提供 `just k8s::vendor` 按版本号更新本地清单、`just k8s::bootstrap` 直接读取本地 `deploy/k8s/vendor/*.yaml` 秒级幂等安装、`just k8s::apply`、`just k8s::validate`、`just k8s::trust-ca`），顶层 `just dev` 执行 `tilt up`。
- **R2 — 统一切换 Servora 内置 K8s 服务发现并拍平 `configs/`**
  - 将 5 个 Go 微服务原有的 `configs/{local,docker}/` 拍平为单一 `app/<service>/service/configs/`（同步更新 `deploy/docker/go-service.Dockerfile`、`just/service.just` 与各服务 `config_test.go`）。
  - 统一启用 `registry.kubernetes.enable: true` 与 `discovery:///<service>`，并在 K8s Namespace 内配置最小权限 `Role` / `RoleBinding`（仅当前 Namespace `pods` 的 `get/list/watch/patch/update`）。
- **R3 — 建立简洁通用的 `deploy/k8s/` Kustomize 分层（不含任何个人机器名）**
  - 基础目录：`deploy/k8s/{infra,apps,gateway}`；
  - 环境目录仅保留两个标准通用 Overlay（严禁出现个人主机名）：
    - `deploy/k8s/overlays/local`：面向本地单机 K8s（OrbStack / 本地 k3s），聚合 `infra` + `apps` + `gateway`，使用 `*.plateau.localhost` 与 `cert-manager` 自签根 CA `Issuer` 开箱即用；
    - `deploy/k8s/overlays/prod`：面向标准 K8s 集群（如关闭内置 Traefik 的 `k3s`、云厂商 K8s），去除本地开发态专属组件（`mailpit` 与自签 localhost CA），对接集群 `ClusterIssuer`（如 Let's Encrypt DNS-01 模板示例）。
- **R4 — 落地 Envoy Gateway 安全策略与 `admin` 彻底无状态/无数据库化**
  - **Admin 无状态与无库化**：
    - 删除 `app/admin/service/internal/data/ent/`、`schema/`、`generate.go`、数据库连接配置、`http_session.yaml`、`scs.SessionManager` 及 OIDC 浏览器回调处理器；
    - 将 `proto/plateau/admin/v1/auth.proto` 替换为无状态语义的 `proto/plateau/admin/v1/access.proto`（`AccessService.GetAccess` `GET /v1/admin/access`）并重新生成 Go/TS/OpenAPI 契约（`AUTHZ_MODE_NONE` + `AUTHN_MODE_REQUIRED`，负责冷启动超管补齐、查询实时权限码、缺失 `access_admin` 时返回 `403`）；
    - `admin.service` 北向 HTTP 入口切换为 `jwt.ServerFor[jwt.HumanClaims]`（直接复用 `oidcCfg.GetClientId()` 校验 `aud = "admin"`），与独立 `HTTPRoute` 的 `/mcp`（`aud = ADMIN_MCP_RESOURCE_URI`）严格隔离；
    - `app/admin/web` 适配 `AccessService.GetAccess`、网关托管登录与跳转 `/oauth2/logout` 退出。
  - **Identity / ResourceManager / Blog 路由与网关配置**：
    - `identity` 更新 `oidc.yaml` 中 `admin` 客户端配置（回调改为 `/oauth2/callback`、补充 `post_logout_redirect_uris`、开启 `offline_access` scope 与 `refresh_token` grant 以配合 Envoy 自动续期）；
    - `resourcemanager` 的 `/v1/*` `HTTPRoute` 挂载 Envoy Gateway `SecurityPolicy.jwt`；
    - `identity` 与 `blog` 保持现有会话代码不变，入口完整迁至 `HTTPRoute`。
- **R5 — 引入 `Tiltfile` 提供 TUI / Web UI 与秒级热更新**
  - 根目录提供 `Tiltfile`（支持可选 gitignored `tilt_config.json` 覆盖远端 context 或启用资源子集）：Go 服务采用宿主机 `local_resource` 增量编译 + `docker_build_with_restart` 原地同步重启，前端默认在 K8s 内跑轻量生产镜像（单调前端时保留 `just web::<name>::dev`）。
- **R6 — CI 脱离 Compose 与全仓文档规范同步**
  - 更新 `.github/workflows/ci.yml`：移除 `docker compose`，`integration` 改用 GitHub Actions 原生容器服务，新增 `just k8s::validate` 静态渲染检查。
  - 同步更新 `AGENTS.md`、`app/AGENTS.md`、`manifests/AGENTS.md`、`just/AGENTS.md`、`README.md`、`TODO.md` 与 `.trellis/spec/**`。

## Acceptance Criteria

- [ ] **AC1（历史包袱清零）**：全仓不存在 `docker-compose*.yaml`、`deploy/compose/`、`manifests/traefik/`、`manifests/scripts/tls/`、`process-compose.yaml`、`.air.toml`、`deploy/k3s/`、`app/*/service/configs/{local,docker}/` 及 `app/admin/service/internal/data/ent/`，且无任何个人机器名硬编码、无残留 `registry.consul` 或 Traefik 标签。
- [ ] **AC2（K8s 与 Envoy Gateway 清单有效）**：`just k8s::validate` 对 `deploy/k8s/overlays/local` 与 `deploy/k8s/overlays/prod` 执行 `kubectl kustomize` 均零错误输出完整资源。
- [ ] **AC3（Admin 纯无状态无库运行）**：`admin.service` 零数据库依赖，HTTP `/v1/admin/*`（`aud="admin"`）与 `/mcp`（`aud="<origin>/mcp"`）受众严格隔离，`AccessService.GetAccess` 覆盖正常授权、无 `access_admin` 返回 403 与冷启动超管补齐，前后端单测与构建全部通过。
- [ ] **AC4（全仓门禁绿灯）**：`GOWORK=off just gen-check`、`CGO_ENABLED=0 go build ./...`、`just lint`、`just test`、`just web::lint`、`just web::test`、`just web::build` 与 `prek` 钩子全部通过。

## Out of Scope

- 对外私有化分发的通用 Helm Chart（留待后续按需扩展）。
- 重写 `blog` 服务的可选登录会话逻辑。
- 新建 `Plateau Dashboard` 前端应用（归属路线图后续独立任务）。
