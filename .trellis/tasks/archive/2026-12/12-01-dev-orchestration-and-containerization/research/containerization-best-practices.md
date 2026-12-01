# 容器化与 Dockerfile 主流最佳实践调研

## 1. 基础镜像最新稳定版本（2026-12）

| 角色 | 推荐镜像标签 | 依据与说明 |
| --- | --- | --- |
| Go 运行基础镜像 | `alpine:3.24.4` | 当前最新 Alpine 3.24 补丁版，约 ~8–10MB，自带 `wget` 兼顾 Compose `healthcheck` 与 k3s HTTP 探针 |
| Go 构建镜像 | `golang:1.27.4-alpine3.24` | 对齐根 `go.mod`（`go 1.27.3` / `toolchain go1.27.4`）与 Alpine 3.24 |
| Node 构建/运行镜像 | `node:24.22.3-alpine3.24`（或 `node:24-alpine3.24`） | 对齐 `mise.toml` 的 `node = "24.22.3"`；Node 24 LTS 仍内置 Corepack（Node 25+ 移除），建议显式 `corepack enable` 并按 `mise.toml` 固定 `pnpm@12.21.0` |
| 非特权 Nginx 镜像 | `nginx/nginx-unprivileged:1.31-alpine`（或 `alpine`） | **重要**：旧仓库 `nginxinc/nginx-unprivileged` 已归档废弃，官方已迁移至 `nginx/nginx-unprivileged`；原生非 root（UID 101）、默认监听 8080 |
| OpenFGA CLI 工具 | `openfga/cli:v0.9` + `alpine:3.24.4` | 对齐 `mise.toml` `0.9.0`；将 `/fga` 拷贝至 `alpine:3.24.4` 并装 `bash`/`jq`/`curl`，确保初始化脚本可运行且最小化 |
| OTel Collector | `otel/opentelemetry-collector-contrib:0.166.0` | 替换原 `:latest`（2026-11 发布） |
| Kafka | `apache/kafka:4.4.0` | 替换原 `:latest` |
| ClickHouse | `clickhouse/clickhouse-server:26.11` | 替换原 `:latest` |
| Mailpit（仅开发） | `axllent/mailpit:v1.34.0` | 替换原 `:latest`，内置 `/mailpit readyz` 健康检查 |
| RustFS | `rustfs/rustfs:1.0.7` | 替换原 `:latest`（Docker Hub 最新正式版，与既有 `rustfs-data` 卷兼容） |

> 注：以上远程 tag 在实施阶段会通过本机 `docker build` / `docker compose pull` 逐一实测；如 Docker Hub 某个精确补丁 tag 命名有细微差异（如 `node:24-alpine3.24` vs `node:24.22.3-alpine3.24`），以实测可用最新稳定 tag 为准并记录在变更说明中。

## 2. 基础设施容器 Healthcheck 调研

- **OpenFGA (`openfga/openfga:v1.23.0`)**：官方镜像内置 `/usr/local/bin/grpc_health_probe`，支持 `["CMD", "/usr/local/bin/grpc_health_probe", "-addr=127.0.0.1:8081"]`，直接探测 gRPC 服务与底层 Postgres 连通性。
- **Mailpit (`axllent/mailpit:v1.34.0`)**：官方二进制内置 `readyz` 子命令：`["CMD", "/mailpit", "readyz"]`。
- **OpenObserve (`openobserve/openobserve:v1.2.0`)**：暴露 `GET /healthz`（`:5080`），实施时实测镜像内可用探测命令（`curl`/`wget` 或内建工具）。

## 3. 主流项目 Dockerfile 最佳实践要点

### 3.1 通用规范
- 顶部强制声明 `# syntax=docker/dockerfile:1` 启用 BuildKit。
- 标准 OCI 标签：`org.opencontainers.image.title`、`org.opencontainers.image.source`、`org.opencontainers.image.version`、`org.opencontainers.image.revision`。
- 所有运行镜像使用显式固定 UID/GID 的非 root 用户（如 `10001:10001`，Nginx 使用镜像自带 `101:101`），匹配 K8s `securityContext.runAsNonRoot: true`。
- 全部采用 **exec form** `ENTRYPOINT` / `CMD` 与显式 `STOPSIGNAL`（Go/Node 为 `SIGTERM`，Nginx 为 `SIGQUIT`），杜绝 shell 包装进程吞信号。
- 严格维护根 `.dockerignore`，排除 `.git`、`node_modules`、构建缓存、本地 `.env`、`*.key`/`*.pem`、`manifests/traefik/certs`、`.trellis`、`docs` 等。

### 3.2 Go Monorepo 多阶段构建（单一根 `go.mod`）
- **零 QEMU 多架构交叉编译**：builder 阶段固定 `FROM --platform=$BUILDPLATFORM golang:...`，重新声明 `ARG TARGETOS` / `ARG TARGETARCH`，交叉编译 `CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH`。
- **双 Cache Mount**：`--mount=type=cache,target=/go/pkg/mod` + `--mount=type=cache,target=/root/.cache/go-build`；先仅拷贝 `go.mod`、`go.sum` 执行 `go mod download` 最大化层缓存命中。
- **精简可复现产物**：`-trimpath -ldflags="-s -w -X main.Version=... -X main.Name=..."`，`COPY --from=builder --chmod=0555` 输出只读可执行二进制。
- 一次编译 `./app/${SERVICE}/service/cmd/...` 至 `/app/bin/`，使 `iam` 镜像自然包含 `server` 与 `keygen`。

### 3.3 pnpm Monorepo + Next.js 16 Standalone（`iam-web`）
- `next.config.ts` 补齐 `output: "standalone"`（已有 `outputFileTracingRoot: workspaceRoot`）。
- 利用 `pnpm fetch --frozen-lockfile`（仅先复制 `pnpm-lock.yaml` + `pnpm-workspace.yaml`）配合 `--mount=type=cache,id=pnpm-root,target=/pnpm/store`，随后复制各包 `package.json` 执行 `pnpm install --frozen-lockfile --offline`。
- 在 Alpine 下安装 `libc6-compat` 保障原生模块（如 `sharp`，`pnpm-workspace.yaml` 中已启用 `allowBuilds.sharp: true`）在 musl 环境下正常加载。
- 生产层仅拷贝 `.next/standalone`、`.next/static` 与 `public`（含 `prebuild` 同步的 CAP wasm）；设置 `NODE_ENV=production`、`NEXT_TELEMETRY_DISABLED=1`、`HOSTNAME=0.0.0.0`、`PORT=10002`。

### 3.4 pnpm Monorepo + Nuxt 4 Nitro（`blog-web`）
- 同样使用 `pnpm fetch` + `--offline` + BuildKit pnpm store cache mount。
- Nuxt 4 `nuxt build` 产出的 `.output/` 已是完全自包含 Nitro 服务端（自带裁剪后的最小依赖），运行层仅需 `node:24-alpine` + `COPY --from=builder .../.output ./.output`，启动 `node .output/server/index.mjs`。
- 运行时通过 Nuxt 官方约定环境变量 `NITRO_HOST=0.0.0.0`、`NITRO_PORT=10032`、`NUXT_INTERNAL_API_BASE`、`NUXT_PUBLIC_SITE_ORIGIN` 动态覆盖，无需为不同环境重打镜像。

### 3.5 独立 Workspace Vue Vben Admin SPA（`admin-web`）
- `app/admin/web` 独立于根 `pnpm-workspace.yaml`，但通过 `link:../../../../../api/gen` 与 `link:../../../../../web/packages/plateau-utils` 依赖根仓共享包；因此构建阶段需先准备根仓共享包依赖（对照 `.github/workflows/ci.yml:330-350` 链路），再安装并构建 `app/admin/web`（`NODE_OPTIONS=--max-old-space-size=8192`）。
- 运行层切换为 `nginx/nginx-unprivileged`：
  - 静态资源 `apps/web-antd/dist` 拷贝至 `/usr/share/nginx/html`；
  - 配置 SPA `try_files $uri $uri/ /index.html;`；
  - 对带指纹的 `/assets/` 设置 `Cache-Control: public, max-age=31536000, immutable`，对 `index.html` 设置 `no-cache`；
  - 暴露 `/healthz` 返回 `200 ok` 供 Compose/k3s 探针使用，开启 `gzip` 压缩，零 Node.js 运行时。
