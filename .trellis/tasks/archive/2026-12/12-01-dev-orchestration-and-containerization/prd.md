# 本地开发编排优化与容器化部署体系

## Goal

优化本地全栈开发编排体验（`process-compose` 与 `just`），将 Docker Compose 拆分为清晰的开发与自托管生产层次，通过协同迭代 `servora` 与 `//go:embed` 实现 Go 服务 OpenAPI 自包含交付，补齐全平台主流实践级 Dockerfile、`.dockerignore` 与 k3s 部署基础骨架。

## Confirmed Repository Facts

- 根 Go module 统一管理 4 个 Go 服务：`iam`、`admin`、`audit`、`blog`（`go.mod`，`go 1.27.3` / `toolchain go1.27.4`）；生产构建门禁为 `CGO_ENABLED=0` 与 `GOWORK=off`。
- 数据库初始化现状：
  - `iam`（`app/iam/service/internal/data/data.go:76`）、`admin`（`app/admin/service/internal/data/data.go:103`）、`blog`（`app/blog/service/internal/data/data.go:122`）均在启动时执行幂等 `client.Schema.Create(ctx)`（Ent 自动迁移）；
  - `audit`（`app/audit/service/internal/data/data.go:70`）在启动时执行幂等 `schema.EnsureEventsTable`（ClickHouse 建表与 TTL 同步）；
  - `openfga` 通过 `openfga-migrate` 容器自动迁移存储结构。
- 前端包含 3 个不同技术栈应用：
  - `app/iam/web`：Next.js 16（根 pnpm workspace，已有 `outputFileTracingRoot`，缺 `output: "standalone"`）；
  - `app/blog/web`：Nuxt 4 Nitro（根 pnpm workspace，产物 `.output/` 自包含）；
  - `app/admin/web`：Vue Vben Admin（独立 pnpm workspace，通过 `link:` 引用根仓 `api/gen` 与 `web/packages/plateau-utils`，产物为静态 SPA）。
- CI 集成测试（`.github/workflows/ci.yml:222`）直接执行 `docker compose up -d --wait postgres redis openfga` 并通过 `127.0.0.1` 端口访问依赖。
- 同级目录 `../servora`（已加入父级 `go.work`）：
  - `../servora/transport/server/http/internal/apidocs/apidocs.go:144-175` 已原生支持 `apidocsv1.Document_Data{Data: []byte}`；
  - `../servora/core/registry/registry.go:12-38` 已支持 Kubernetes 服务发现，且 `registry` 配置为空时安全降级为无注册运行。
- 现有 `app/*/service/configs/docker/` 存在生产硬编码：
  - `app/iam/service/configs/docker/mail.yaml:3-8` 硬编码 `port: 1025`、`tls: false`、`skip_verify_ssl: false`；
  - `iam`/`admin`/`blog` 的 `configs/docker/bootstrap.yaml` 硬编码 `entrypoints=web` 与 `*.plateau.local`。
- `.dockerignore` 当前未排除 `node_modules/`、前端/Go 构建产物、`.env`、`*.key`/`*.pem` 与 `manifests/traefik/certs/`。

## Requirements

### R1. 本地开发编排与 `just` 优化
- `just/service.just`：
  - 保留 `dev` 为 `@air` 热重载行为不变（供单服务调试）。
  - 改进 `run`：移除会吞掉非零退出码的 `-` 前缀，改为先编译至服务临时目录再 `exec` 执行，确保信号直达业务进程以便优雅停机与 Consul 反注册。
- `process-compose.yaml`：
  - 4 个 Go 后端改调用 `just service::<name>::run`（不再默认套 `air`）。
  - 补齐基础设施 `healthcheck` 后，使用 `docker compose up -d --wait` 替代手写 35 行 `docker inspect` 轮询与 `openfga-setup` 二次等待循环。
  - 增加 `namespace` 分组（`infra`/`iam`/`admin`/`blog`）、显式 `shutdown` 优雅停机配置、移除 `admin-service` 对 `iam-web` 的多余强依赖、放宽冷启动探针窗口。
- 同步修正 `AGENTS.md` 与 `.trellis/spec/plateau/project/development.md` 中的过时描述。

### R2. OpenAPI 文档 `//go:embed`（协同更新 `servora`）
- 在 `../servora/transport/server/http` 新增公开选项 `WithAPIDocsData(data []byte) ServerOption`，支持“配置显式 `path`/`documents` 优先，缺省时使用内嵌字节”，并配齐单元测试。
- 在 Plateau 中为 `iam`、`admin`、`blog` 三个有 OpenAPI 的服务新增 `internal/assets/assets.go`（`//go:embed openapi.yaml`）并接入 `svrhttp.WithAPIDocsData`，删除各服务 `bootstrap.yaml` 中硬编码的磁盘路径 `path: "./internal/assets/openapi.yaml"`。
- `plateau/go.mod` 支持以最新 `servora` commit pseudo-version 锁定依赖，确保 `GOWORK=off` 与 `go.work` 均可稳定通过。

### R3. Docker Compose 分层拆分与演示态更新流
- 不单独拆出 `compose.obs.yaml`；可观测栈（`openobserve` + `otel-collector`）保留在共享基础基础设施层。
- 采用官方约定三文件结构：
  - 根 `docker-compose.yaml`：共享基础设施 + 可观测性，锁定最新稳定镜像版本、补全 `healthcheck`、不含 `mailpit`、不暴露开发宿主机端口；
  - 根 `docker-compose.override.yaml`：本地开发叠加层（`127.0.0.1` 宿主机端口、`mailpit`、OpenFGA Playground、开发态 `traefik`），保持 `.github/workflows/ci.yml` 与 `just dev` / `just compose-up` 零破坏兼容；
  - `deploy/compose/docker-compose.prod.yaml`：自托管生产应用与生产网关叠层，默认一键全栈自托管，同时通过环境变量与独立文件结构保留对接外部托管中间件的覆写能力。
- 早期演示阶段升级与更新体验：
  - OpenFGA Model/Tuple 更新通过可重复执行的幂等 `openfga-setup` init 容器刷新版本化 `FGA_MODEL_ID` 并补齐新增 Tuples，重启应用容器即可生效；
  - 数据库 Schema 增量变更依托现有 Ent `Schema.Create` 与 ClickHouse `EnsureEventsTable` 启动自动同步，不引入重型 SQL 迁移工具；破坏性变更在文档中明确提供演示环境清卷重建命令。

### R4. 主流实践级容器镜像、`.dockerignore` 与 `configs/docker/` 参数化
- 在 `deploy/docker/` 集中维护按技术栈/框架划分的参数化 Dockerfile（不硬编码业务应用名，使用最新基础镜像：`alpine:3.24.4`、`golang:1.27.4-alpine3.24`、`node:24-alpine3.24`、`nginx/nginx-unprivileged` 最新 alpine）：
  - `go-service.Dockerfile`：参数化 Go 服务模板（`ARG SERVICE`），`--platform=$BUILDPLATFORM` 原生交叉编译、BuildKit cache mount、固定非 root UID/GID；
  - `nextjs-web.Dockerfile`：参数化 Next.js standalone 模板（`ARG APP` / `ARG PACKAGE` / `ARG PORT`）+ `pnpm fetch` cache mount + `libc6-compat` + 非 root；
  - `nuxt-web.Dockerfile`：参数化 Nuxt Nitro 模板（`ARG APP` / `ARG PACKAGE` / `ARG PORT`）+ `pnpm fetch` cache mount + 自包含 `.output` + 非 root；
  - `vben-web.Dockerfile` + `spa.nginx.conf`：参数化 Vben Admin 独立 workspace SPA 模板 + `nginx/nginx-unprivileged` 静态托管（SPA fallback、缓存头、`/healthz`）；
  - `openfga-setup.Dockerfile`：OpenFGA 初始化工具镜像。
- 完善根 `.dockerignore`，排除 `node_modules/`、构建产物、临时文件、`.env`、`*.key`/`*.pem`、`manifests/traefik/certs/` 等。
- 全面参数化 `app/*/service/configs/docker/`（SMTP 端口/TLS、Traefik 域名/entrypoint、各连接串与密钥路径）。
- 补齐生产态 `deploy/compose/traefik/` 配置（关闭 `api.insecure`，支持 ACME 或自定义证书，路由直指容器服务名）与容器化 `iam-keygen` / `openfga-setup` 初始化链路。

### R5. k3s 部署基础骨架
- 在 `deploy/k3s/` 提供原生 Kustomize 基础骨架（`base/` + `overlays/single-node/`），涵盖：
  - Namespace、ConfigMap / Secret 模板；
  - 4 个 Go 后端 + 3 个前端 Deployment 与 Service（含 `/healthz`、`/readyz` 探针与非 root `securityContext`）；
  - OpenFGA 初始化 Job 与 IAM 密钥生成 Job/指引；
  - k3s 内置 Traefik 路由清单（`IngressRoute` / `Ingress`）；
  - 利用 k3s 原生 Service DNS 直连（不部署 Consul）；
  - README 说明中间件接入、演示期更新方式以及与未来 `deploy/k8s/` Helm Chart 的演进关系。

## Out of Scope

- 不在本次任务中新增 GitHub Actions 自动构建并推送多架构镜像到 GHCR 的发布流水线。
- 不在早期演示阶段引入 Atlas/Flyway 等版本化 SQL 迁移框架。
- 不在 `deploy/k3s/` 中手写生产级分布式有状态数据库/消息队列 StatefulSet。
- 不触碰与本次任务无关的工作区未提交文件（`11-27-blog-service`、`12-01-blog-phase3-comments-stats`）。

## Acceptance Criteria

- [x] `../servora` 新增 `svrhttp.WithAPIDocsData` 并通过 `go test -race -count=1 ./transport/...`。
- [x] Plateau 3 个服务完成 `//go:embed openapi.yaml` 接入并移除 `bootstrap.yaml` 磁盘路径；全仓 `just test`、`just lint`、`just gen-check` 与 `CGO_ENABLED=0 go build ./...` 通过。
- [x] `just web::build` 与 `just web::lint` 通过（含 `app/iam/web/next.config.ts` 开启 `output: "standalone"`）。
- [x] `process-compose.yaml` 与 `just/service.just` 改造到位：`just dev` / `just dev-up` 使用 `run` 而非 `air`，单服务 `just service::<name>::dev` 保持 `air`，`docker compose up -d --wait` 健康检查完整生效。
- [x] 开发组合（`docker compose config`）与生产组合（`docker compose -f docker-compose.yaml -f deploy/compose/docker-compose.prod.yaml config`）校验通过，确认生产组合不含 `mailpit` 与开发宿主机端口，且 CI `docker compose up -d --wait postgres redis openfga` 路径兼容。
- [x] 本机 `docker build` 实测全部 7 个应用镜像（4 Go 后端 + 3 前端）及 `openfga-setup` 工具镜像构建成功，验证镜像内产物与非 root 用户正确。
- [x] `deploy/k3s/` Kustomize 清单通过 `kubectl kustomize`（或等效校验）且无语法与引用错误。
