# 技术设计：本地开发编排优化与容器化部署体系

## 1. 总体架构与目录规划

将开发编排、容器镜像构建、Docker Compose 自托管与 k3s 清单解耦为正交层次，共享同一套无环境硬编码的容器镜像与配置契约：

```text
plateau/
├── .dockerignore                               # 严格过滤构建上下文与敏感文件
├── docker-compose.yaml                         # 共享基础设施 + 可观测性（锁版本、全 healthcheck、无宿主机开发端口、无 mailpit）
├── docker-compose.override.yaml                # 本地开发叠加层（127.0.0.1 端口、mailpit、OpenFGA Playground、开发态 Traefik）
├── process-compose.yaml                        # 本地全栈开发进程编排（Go 改 run、namespace、shutdown、--wait）
├── just/service.just                           # run 改为 build+exec 且不吞退出码；dev 保持 air
├── deploy/
│   ├── docker/                                 # 按框架划分的参数化容器构建模板（统一以仓库根目录 . 为 build context）
│   │   ├── go-service.Dockerfile               # 参数化 Go 服务镜像（ARG SERVICE）
│   │   ├── nextjs-web.Dockerfile               # 参数化 Next.js standalone 镜像（ARG APP/PACKAGE/PORT）
│   │   ├── nuxt-web.Dockerfile                 # 参数化 Nuxt Nitro 镜像（ARG APP/PACKAGE/PORT）
│   │   ├── vben-web.Dockerfile                 # 参数化 Vue Vben Admin SPA 镜像（nginx/nginx-unprivileged）
│   │   ├── spa.nginx.conf                      # 通用非特权 Nginx SPA 配置（缓存、gzip、/healthz）
│   │   ├── openfga-setup.Dockerfile            # alpine:3.24.4 + openfga/cli:v0.9 轻量初始化工具镜像
│   │   └── go-service-entrypoint.sh            # 容器入口（可选加载共享 openfga.env 后 exec server）
│   ├── compose/                                # Docker Compose 自托管生产部署
│   │   ├── docker-compose.prod.yaml            # 4 后端 + 3 前端 + 生产 Traefik + iam-keygen + openfga-setup
│   │   ├── .env.prod.example                   # 生产环境变量模板（带覆写外部中间件说明）
│   │   ├── traefik/
│   │   │   ├── traefik.yaml                    # 生产 Traefik 静态配置（关 api.insecure、80/443、ACME/自定义证书）
│   │   │   └── routes.yaml                     # 生产前端路由（指向容器名 iam-web/admin-web/blog-web）
│   │   └── README.md                           # 自托管启动、外接云服务覆写、演示期升级与清卷重置说明
│   └── k3s/                                    # k3s Kustomize 应用层基础骨架（未来 deploy/k8s Helm 互不冲突）
│       ├── README.md                           # k3s 单机接入指引、中间件配置、更新流程与 Helm 演进说明
│       ├── base/
│       │   ├── kustomization.yaml
│       │   ├── namespace.yaml
│       │   ├── configmap-env.yaml              # 公共非敏感环境变量模板
│       │   ├── secret-env.example.yaml         # 密钥占位模板
│       │   ├── configs/                        # k3s 专用无 Consul 服务配置模板（通过 configMapGenerator 挂载）
│       │   ├── iam-service.yaml
│       │   ├── audit-service.yaml
│       │   ├── admin-service.yaml
│       │   ├── blog-service.yaml
│       │   ├── iam-web.yaml
│       │   ├── admin-web.yaml
│       │   ├── blog-web.yaml
│       │   ├── openfga-setup-job.yaml
│       │   └── ingress.yaml                    # k3s 内置 Traefik Ingress 路由
│       └── overlays/
│           └── single-node/
│               └── kustomization.yaml          # 单机轻量副本与资源限额覆盖
└── app/{iam,admin,blog}/service/internal/assets/assets.go   # //go:embed openapi.yaml
```

---

## 2. 子模块技术设计

### 2.1 OpenAPI 文档 `//go:embed`（`../servora` + Plateau）

#### `../servora/transport/server/http`
- 在 `options.go` 新增：
  ```go
  // WithAPIDocsData 提供默认内嵌的 OpenAPI 文档字节。
  // 仅当 server.http.api_docs.enable 为 true 且配置未显式声明 documents 或 path 时生效；
  // 配置中的显式 path/documents 优先级更高，便于部署方外部覆盖。
  func WithAPIDocsData(data []byte) ServerOption
  ```
- 在 `server.go` 装配 `apidocs.NewHandler` 前：
  - 若 `o.conf.GetApiDocs().GetEnable()` 为 true，且 `len(o.apiDocsData) > 0`，且 `len(apiDocsCfg.GetDocuments()) == 0` 且 `apiDocsCfg.Path == nil`（或 `strings.TrimSpace(apiDocsCfg.GetPath()) == ""`）：
    - `proto.Clone` 一份 `*apidocsv1.APIDocs`，设置 `Documents = []*apidocsv1.Document{{Source: &apidocsv1.Document_Data{Data: bytes.Clone(o.apiDocsData)}}}`，再传入 `apidocs.NewHandler`。
    - **关键点**：判断 `apiDocsCfg.Path == nil` 之前必须尚未调用 `Apply()`，因为 `Apply()` 会给空 `Path` 填充默认磁盘路径 `api/internal/assets/openapi.yaml`！在 `NewHandler` 内部调用 `Apply()` 之前把 `Documents` 填好，即可绕过默认磁盘路径（`apidocs.go:82-85` 仅在 `len(documents) == 0` 时回退到 `Path`）。
- 单元测试（`server_test.go`）：
  1. 启用 `api_docs.enable: true` 且未配 `path`/`documents` + `WithAPIDocsData(yaml)` -> 返回内嵌文档；
  2. 未启用 `api_docs.enable: false` + `WithAPIDocsData(yaml)` -> 返回 404，不暴露文档；
  3. 启用且配置显式提供 `path` 或 `documents` + `WithAPIDocsData(yaml)` -> 配置优先覆盖内嵌数据；
  4. `WithAPIDocsData(nil)` 或空切片 -> 不覆盖，按原契约回退默认 `path` 校验。

#### Plateau 消费方
- `app/{iam,admin,blog}/service/internal/assets/assets.go`：
  ```go
  package assets

  import _ "embed"

  // OpenAPI embeds the generated OpenAPI specification for this service.
  //go:embed openapi.yaml
  var OpenAPI []byte
  ```
- 各服务 `internal/server/http.go` 调用 `svrhttp.WithAPIDocsData(assets.OpenAPI)`。
- 删除 `app/{iam,admin,blog}/service/configs/{local,docker}/bootstrap.yaml` 中 `api_docs.path: "./internal/assets/openapi.yaml"`（保留 `enable: true`）。
- 注意 `just/service.just` 中 `_clean-files` 会删除 `internal/assets/openapi.yaml`，`just gen` / `just build` 会重新生成它，因此 `go build` 前确保 `openapi.yaml` 存在（仓库已跟踪提交 `openapi.yaml` 并在 `gen-check` 校验一致）。
- **跨仓依赖衔接**：
  - 开发与本地验证阶段依靠父级 `../go.work` 直接联动 `../servora`；
  - `../servora` 修改并测试通过后，提示用户在 `../servora` 提交并推送 commit，随后在 `plateau` 执行 `GOWORK=off go get github.com/Servora-Kit/servora@<commit>` + `GOWORK=off go mod tidy`，确保脱离 `go.work` 也能通过 `GOWORK=off` 门禁。

---

### 2.2 本地开发编排优化（`just/service.just` & `process-compose.yaml`）

1. **`just/service.just`**：
   - `dev`：保持 `@air` 不变。
   - `run`（区分 `[unix]` 与 `[windows]`）：
     - Unix：先 `mkdir -p ./tmp && go build {{ GOFLAGS }} -ldflags "{{ LDFLAGS }}" -o ./tmp/server ./cmd/server`，再 `exec ./tmp/server -conf "{{ CONF }}"`。去掉 `-` 前缀，非零退出码如实上报给 `process-compose`。
     - Windows：编译 `./tmp/server.exe` 并执行（保留跨平台兼容）。
2. **`process-compose.yaml`**：
   - `compose-up`：改为 `just compose-up --wait`（或在 `justfile` 中为 `compose-up` 支持传参 `*args`，由 `process-compose.yaml` 传 `--wait --wait-timeout 90`），彻底删除 35 行 `docker inspect` 轮询；
   - `openfga-setup`：因 `openfga` 已在 `docker-compose.yaml` 具备 `grpc_health_probe` 健康检查，`compose-up --wait` 完成时 `openfga` 已就绪，大幅精简 `openfga-setup` 为直接执行 `just openfga-setup`（保留短超时防御性探测或直接依赖 `compose-up`）；
   - 4 个 Go 服务：`command` 全部从 `just service::<name>::dev` 改为 `just service::<name>::run`；
   - `namespace` 分组：`infra`（`compose-up`、`iam-keygen`、`openfga-setup`）、`iam`（`iam-service`、`iam-web`）、`audit`（`audit-service`）、`admin`（`admin-service`、`admin-web`）、`blog`（`blog-service`、`blog-web`）；
   - `shutdown` 配置：为所有常驻前后端进程配置 `shutdown: { signal: 15, timeout_seconds: 10 }`；
   - 依赖精简：移除 `admin-service` 对 `iam-web` 的依赖（仅保留 `iam-service` 与 `audit-service`）；
   - 探针优化：适当提高首次冷启动窗口（如 `failure_threshold: 40` × `period_seconds: 2` = 80s，避免首次编译或 Vben/Nuxt 冷启动误判超时）。
   - 环境变量刷新：保持通过 `just service::<name>::run` 调用，继续利用 `just/settings.just` 的 `dotenv-load` 确保 `openfga-setup` 回写 `.env` 后下游 Go 服务能立即读到 `FGA_STORE_ID` / `FGA_MODEL_ID`。

---

### 2.3 Docker Compose 分层拆分与演示态更新流

#### 三文件职责
1. **根 `docker-compose.yaml`（共享基础设施 + 可观测性）**：
   - 包含：`postgres`、`postgres-provision`、`openfga-migrate`、`openfga`、`consul`、`openobserve`、`otel-collector`、`kafka`、`kafka-provision`、`clickhouse`、`redis`、`meilisearch`、`rustfs`。
   - 补全所有 `healthcheck`：
     - `openfga`：`["CMD", "/usr/local/bin/grpc_health_probe", "-addr=127.0.0.1:8081"]`
     - `openobserve`：实测容器内工具（`curl`/`wget` 等）探测 `http://127.0.0.1:5080/healthz`
     - `otel-collector`：保留配置校验或探测 `:13133` 健康扩展（`otel-collector.yaml` 已开启 `health_check: endpoint: 0.0.0.0:13133`）
   - 锁定版本（消除 `:latest`），移除全部宿主机端口映射（仅通过 Docker 内部网络通信），移除 `mailpit` 与开发态 `traefik`。
   - 外部化配置支持：不硬编码不可覆盖的连接地址，所有密码/名称均带环境变量占位符。

2. **根 `docker-compose.override.yaml`（仅本地开发自动叠加）**：
   - 为基础设施补上 `127.0.0.1:<port>:<container_port>` 宿主机映射（保证宿主机 `process-compose` 与 `.github/workflows/ci.yml:222` 的 `docker compose up -d --wait postgres redis openfga` 完全零破坏兼容）。
   - 仅在开发环境为 `openfga` 额外暴露 Playground 端口 `3002:3000`。
   - 加入 `mailpit`（锁定 `axllent/mailpit:v1.34.0`，带 `["CMD", "/mailpit", "readyz"]` 健康检查）。
   - 加入开发态 `traefik`（挂载 `./manifests/traefik`，`extra_hosts: host.docker.internal:host-gateway`，`:8080`/`:8443`/`:8081`）。

3. **`deploy/compose/docker-compose.prod.yaml`（自托管生产应用叠层）**：
   - 显式 `-f docker-compose.yaml -f deploy/compose/docker-compose.prod.yaml` 启动时，Compose 官方机制不加载 `docker-compose.override.yaml`（天然隔离 `mailpit` 与宿主机开发端口）。
   - 也可单独 `-f deploy/compose/docker-compose.prod.yaml` 并配置外部环境变量，实现对接外部托管数据库/Redis/Kafka/S3。
   - 编排服务：
     - `iam-keygen`（init 容器，复用 `iam-service` 镜像执行 `/app/bin/keygen -conf /app/configs`，向共享 `iam-secrets` 卷幂等写入 `/run/secrets/oidc-signing.pem` 与 `oidc-crypto.key`）；
     - `openfga-setup`（init 容器，基于 `deploy/docker/openfga-setup.Dockerfile`，挂载 `manifests/openfga/`，幂等执行 Store/Model/Tuples 同步并将 `FGA_STORE_ID` / `FGA_MODEL_ID` 写入共享 `openfga-runtime` 卷的 `/run/plateau/openfga.env`）；
     - `iam-service`、`audit-service`、`admin-service`、`blog-service`（挂载 `openfga-runtime` 只读卷，入口脚本若未显式传入 `FGA_STORE_ID`/`FGA_MODEL_ID` 则自动 source `/run/plateau/openfga.env` 后 `exec /app/bin/server -conf /app/configs`；`iam-service` 额外只读挂载 `iam-secrets` 到 `/run/secrets`）；
     - `iam-web`、`admin-web`、`blog-web`；
     - 生产态 `traefik`（挂载 `deploy/compose/traefik/`，关闭 `api.insecure`，暴露 `80`/`443`，前端指向容器名 `iam-web:10002` / `admin-web:8080` / `blog-web:10032`，后端走 Consul Catalog 自动发现）。
   - 根 `justfile` 补充便捷封装命令（如 `compose-up *args` 透传参数，以及文档中给出 `docker compose -f docker-compose.yaml -f deploy/compose/docker-compose.prod.yaml ...` 明确命令）。

#### 演示期升级与数据更新流（不引入重型 SQL 迁移框架）
- **OpenFGA Model / Tuples 更新**：
  - `openfga-setup` 幂等：按 `store_name` 复用已有 Store，将最新 `manifests/openfga/fga.mod` 写入生成新 `model_id` 并刷新 `/run/plateau/openfga.env`，再以 `--on-duplicate ignore` 补齐所有新增静态服务 tuples。
  - 更新流程：拉取/重建镜像后执行 `docker compose -f docker-compose.yaml -f deploy/compose/docker-compose.prod.yaml up -d --force-recreate openfga-setup`，随后重启依赖服务即可生效新模型与新 tuples（若遇极少见的废弃 tuple 删减，通过 `fga tuple delete` 或演示环境清卷重置处理）。
- **数据库 Schema 更新**：
  - 增量变更（新增表、列、索引）：各 Go 服务启动时内置 Ent `Schema.Create` 与 ClickHouse `EnsureEventsTable` 自动幂等同步，直接重建并重启应用容器即可；
  - 破坏性结构变更（改列类型、删约束或演示数据重置）：执行 `docker compose -f docker-compose.yaml -f deploy/compose/docker-compose.prod.yaml down -v && docker compose ... up -d` 一键清卷冷启动重建。

---

### 2.4 主流实践级 Dockerfile 与 `configs/docker/` 参数化

所有镜像版本及实践细节详见 [research/containerization-best-practices.md](research/containerization-best-practices.md)：

1. **`deploy/docker/go-service.Dockerfile`**（共享模板，`ARG SERVICE` ∈ `{iam,admin,audit,blog}`）：
   - `# syntax=docker/dockerfile:1`
   - `FROM --platform=$BUILDPLATFORM golang:1.27.4-alpine3.24 AS builder`（原生宿主架构交叉编译，消除 QEMU 耗时）
   - `ARG TARGETOS TARGETARCH SERVICE VERSION=dev REVISION=unknown`
   - 先拷贝 `go.mod`、`go.sum`，使用 `--mount=type=cache,target=/go/pkg/mod` 执行 `go mod download`；再拷贝源码，双 cache mount 执行 `CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w -X main.Version=${VERSION} -X main.Name=${SERVICE}.service" -o /out/bin/ ./app/${SERVICE}/service/cmd/...`
   - `FROM alpine:3.24.4 AS runtime`：安装 `ca-certificates`、`tzdata`，创建固定 UID/GID `10001:10001` 的非 root 用户 `plateau`；`COPY --chmod=0555` 二进制与 `go-service-entrypoint.sh`；`COPY` 默认 `configs/docker/` 至 `/app/configs`；`USER 10001:10001`；`STOPSIGNAL SIGTERM`；`ENTRYPOINT ["/app/entrypoint.sh"]` + `CMD ["/app/bin/server", "-conf", "/app/configs"]`。
   - 为避免空壳包装影响信号，entrypoint 脚本严格以 `exec "$@"` 移交 PID 1。

2. **`deploy/docker/nextjs-web.Dockerfile`**（参数化 Next.js standalone 模板，当前用于 `iam-web`）：
   - 构建参数：`ARG APP=iam`、`ARG PACKAGE=@plateau/iam-web`、`ARG PORT=10002`、`ARG IAM_BACKEND_ORIGIN=http://iam-service:10000`。
   - `app/iam/web/next.config.ts` 新增 `output: "standalone"`（保留已有 `outputFileTracingRoot: workspaceRoot`；生产下 Traefik 拦截 API/OIDC 路径直转 `iam-service`，同时以容器内默认值避免把 `127.0.0.1` 固化进镜像）。
   - `pnpm fetch --frozen-lockfile` + `--mount=type=cache,id=pnpm-root,target=/pnpm/store` + `pnpm install --frozen-lockfile --offline --filter "${PACKAGE}..."`，按 `app/${APP}/web` 参数化拷贝源码与构建。
   - Runtime：`node:24-alpine3.24`（补 `libc6-compat` 适配 musl 下的 `sharp`），固定 UID/GID `10001:10001`，仅拷贝 `.next/standalone`、`.next/static`、`public/`；构建期写入 2 行 `/app/start.sh`（`exec node "/app/app/${APP}/web/server.js"`）以保持 PID 1 exec 语义且零业务名硬编码。

3. **`deploy/docker/nuxt-web.Dockerfile`**（参数化 Nuxt Nitro 模板，当前用于 `blog-web`）：
   - 构建参数：`ARG APP=blog`、`ARG PACKAGE=@plateau/blog-web`、`ARG PORT=10032`。
   - 同样基于 `node:24-alpine3.24` + `pnpm fetch` cache mount + `--filter "${PACKAGE}..."` 构建 `app/${APP}/web`；
   - Runtime 仅拷贝自包含 `.output/`，零 `node_modules`，固定 UID/GID `10001:10001`，`NITRO_HOST=0.0.0.0`、`NITRO_PORT=${PORT}`、`CMD ["node", ".output/server/index.mjs"]`。
   - 核对 `app/blog/web/nuxt.config.ts`：`runtimeConfig.internalApiBase` 与 `runtimeConfig.public.siteOrigin` 在 Nuxt Nitro 中可由 `NUXT_INTERNAL_API_BASE`、`NUXT_PUBLIC_SITE_ORIGIN` 运行时覆盖，同时兼容 `BLOG_INTERNAL_API_BASE` / `BLOG_PUBLIC_ORIGIN`。

4. **`deploy/docker/vben-web.Dockerfile`**（参数化 Vue Vben Admin 独立 workspace SPA 模板，当前用于 `admin-web`）：
   - 构建参数：`ARG APP=admin`、`ARG VBEN_APP_DIR=apps/web-antd`、`ARG VBEN_BUILD_SCRIPT=build`。
   - Builder：在仓库根上下文先准备根 workspace 共享包依赖（`api/gen` + `web/packages/plateau-utils`），再在 `app/${APP}/web` 用 BuildKit cache mount 安装并执行 `pnpm run ${VBEN_BUILD_SCRIPT}`（设置 `NODE_OPTIONS=--max-old-space-size=8192`）；
   - Runtime：`nginx/nginx-unprivileged:1.31-alpine`（原生 UID `101` 非 root，监听 `8080`），拷贝 `app/${APP}/web/${VBEN_APP_DIR}/dist` 到 `/usr/share/nginx/html`，使用通用 `deploy/docker/spa.nginx.conf`（SPA `try_files`、`/assets/` 不可变缓存、`index.html` no-cache、`/healthz` 探针、`gzip`）。

5. **`deploy/docker/openfga-setup.Dockerfile`**：
   - 多阶段：`FROM openfga/cli:v0.9 AS fga-cli`，`FROM alpine:3.24.4`，安装 `bash`、`jq`、`curl`，拷贝 `/fga`、脚本与 `manifests/openfga/`，固定非 root 用户运行。

6. **`configs/docker/` 参数化修复**：
   - `app/iam/service/configs/docker/mail.yaml`：参数化 `port`（`${IAM_SMTP_PORT:587}`）、`tls`（`${IAM_SMTP_TLS:true}`）、`skip_verify_ssl`（`${IAM_SMTP_SKIP_VERIFY_SSL:false}`）；
   - `app/{iam,admin,blog}/service/configs/docker/bootstrap.yaml`：将 Consul Traefik tags 中的入口点与域名改为环境变量（`${TRAEFIK_ENTRYPOINT:websecure}`、`${IAM_TRAEFIK_HOST:iam.plateau.local}` 等），且当使用 TLS 时补齐 `tls=true`；移除 `api_docs.path` 磁盘路径；将 `app.env` 与 `obs.log.level` 参数化（如 `${APP_ENV:prod}`、`${LOG_LEVEL:LOG_LEVEL_INFO}`）。
   - `app/blog/service/configs/docker/s3.yaml`：`public_endpoint` 默认值从 `https://s3.plateau.localhost:8443` 改为 `${BLOG_S3_PUBLIC_ENDPOINT:https://s3.plateau.local}`。

7. **根 `.dockerignore`**：
   - 排除 `.git`、`.trellis`、`docs/`、`node_modules/`、`**/.next/`、`**/.nuxt/`、`**/.output/`、`**/dist/`、`app/*/service/bin/`、`app/*/service/tmp/`、`.env`、`.env.*`（保留 `.env.example` 如需）、`*.key`、`*.pem`、`*.crt`、`*.cert`、`manifests/traefik/certs/`、`coverage.out`、`*.log`、`go.work`、`go.work.sum`。

---

### 2.5 k3s 部署基础骨架（`deploy/k3s/`）

- 采用纯原生 Kustomize（`base/` + `overlays/single-node/`），可直接 `kubectl apply -k deploy/k3s/overlays/single-node`，与未来 `deploy/k8s/` Helm Chart 互不冲突。
- **核心轻量化设计**：
  - 利用 k3s 内置 CoreDNS Service 发现（`IAM_GRPC_ENDPOINT=iam-service:10001`、`AUDIT_GRPC_ENDPOINT=audit-service:10021`）+ k3s 默认自带的 Traefik Ingress Controller，**完全不部署 Consul**（`configs/bootstrap.yaml` 中省略 `registry` 段，Servora `NewRegistrar`/`NewDiscovery` 安全返回 `nil`）。
  - 所有 Deployment 配置非 root `securityContext`（`runAsNonRoot: true`、`allowPrivilegeEscalation: false`、`capabilities.drop: [ALL]`）、`/healthz`（liveness）与 `/readyz`（readiness）探针、以及合理资源 requests/limits。
  - `openfga-setup-job.yaml` 与 `secret-env.example.yaml` 演示标准 K8s Job + Secret/ConfigMap 挂载模式（`/run/secrets/oidc-signing.pem` 与 `/run/secrets/oidc-crypto.key` 经 Secret volume 注入）。
  - `ingress.yaml` 使用标准 `networking.k8s.io/v1` `Ingress`（按路径前缀将 API/OIDC/MCP/`/docs` 路由至对应 Go Service，页面流量路由至对应 Web Service），天然兼容 k3s 默认 Traefik 及其他标准 Ingress Controller。

---

## 3. 兼容性、风险与回滚策略

| 风险点 | 缓解措施 |
| --- | --- |
| CI 集成测试（`ci.yml:222`）直接跑 `docker compose up -d --wait postgres redis openfga` | 开发端口映射放在 `docker-compose.override.yaml`，不带 `-f` 时自动生效；并在本机实测该命令连通性 |
| `openfga-setup` 动态写 `.env` 时序 | `process-compose` 继续经 `just service::<name>::run` 启动，触发 `dotenv-load` 读取最新 `FGA_STORE_ID`/`FGA_MODEL_ID` |
| `../servora` 新 Option 未 push 前 `GOWORK=off` 失败 | 先在 `../servora` 实现并跑通测试，显式暂停/提示用户提交推送 `../servora` 后再更新 `plateau/go.mod` pseudo-version 并跑完整 `GOWORK=off` 验证 |
| Docker Hub 个别精确 patch tag 与预期有细微命名差（如 `node:24-alpine3.24` / `rustfs`） | 实施阶段本机实测 `docker build` 与 `docker compose config`/镜像可用性，确保每个 tag 真实可拉取 |
| Next.js `output: "standalone"` 影响本地 `just web::iam::build` / `preview` | 实测 `just web::iam::build` 与 `just web::lint` 通过（`next start` 与 standalone 构建产物需确认兼容；Next.js 16 中 `output: "standalone"` 仅额外输出 `.next/standalone`，需实测 `just web::build` 与 `ci.yml` 的 `web` job 命令全绿） |
| 历史工作区 3 个无关 `blog` 任务未提交文件 | 全程严禁修改或暂存这些路径 |
