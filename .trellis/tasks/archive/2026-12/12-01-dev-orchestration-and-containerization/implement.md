# 实施计划：本地开发编排优化与容器化部署体系

## 执行阶段总览

按依赖顺序分 6 个阶段推进，每完成一阶段即做定向验证，最终跑全量验收门禁。

---

### 阶段 1：`../servora` 协同迭代 + Plateau OpenAPI `//go:embed`

- [x] **1.1 阅读 `../servora` 对应规范**：读取 `.trellis/spec/servora/framework/transport.md` 与 `../servora/transport/server/http/` 相关实现。
- [x] **1.2 更新 `../servora/transport/server/http`**：
  - `options.go` 新增 `WithAPIDocsData(data []byte) ServerOption`。
  - `server.go` 在构造 `apidocs.NewHandler` 前实现“配置显式 `path`/`documents` 优先，缺省时使用内嵌字节”逻辑。
  - `server_test.go` 补充 4 组覆盖场景单测（内嵌生效、未启用跳过、显式配置优先、空数据回退）。
- [x] **1.3 验证 `../servora`**：在 `../servora` 执行 `go test -race -count=1 ./transport/...`。
- [x] **1.4 接入 Plateau OpenAPI 内嵌**：
  - 新增 `app/iam/service/internal/assets/assets.go`、`app/admin/service/internal/assets/assets.go`、`app/blog/service/internal/assets/assets.go`（`//go:embed openapi.yaml`）。
  - 在 `app/{iam,admin,blog}/service/internal/server/http.go` 添加 `svrhttp.WithAPIDocsData(assets.OpenAPI)`。
  - 移除 `app/{iam,admin,blog}/service/configs/{local,docker}/bootstrap.yaml` 中的 `api_docs.path`。
- [x] **1.5 跨仓依赖锁定节点**：
  - 在 `go.work` 下先跑通 `just test`；
  - 提示用户确认/提交并推送 `../servora` 的改动，随后在 Plateau 执行 `GOWORK=off go get github.com/Servora-Kit/servora@<commit>` 与 `GOWORK=off go mod tidy`，验证 `GOWORK=off` 构建与测试通过。

---

### 阶段 2：本地开发编排优化（`just` + `process-compose` + Compose 拆分）

- [x] **2.1 优化 `just/service.just`**：
  - 改进 `run`：去掉 `-` 前缀，Unix 改为 `mkdir -p ./tmp && go build ... -o ./tmp/server ./cmd/server && exec ./tmp/server -conf "{{ CONF }}"`；Windows 编译并运行 `./tmp/server.exe`。
  - 保留 `dev` 为 `@air` 不变。
- [x] **2.2 拆分 `docker-compose.yaml` 与 `docker-compose.override.yaml`**：
  - 根 `docker-compose.yaml`：保留共享基础设施 + 可观测性，锁定最新稳定镜像版本（消除 `:latest`），补齐 `openfga`、`openobserve`、`otel-collector` 等 `healthcheck`，移除宿主机端口映射、`mailpit` 与开发态 `traefik`。
  - 根 `docker-compose.override.yaml`：补回全部 `127.0.0.1` 宿主机开发端口、OpenFGA Playground 端口、`mailpit`（锁定 `v1.34.0` + `readyz` 健康检查）与开发态 `traefik`。
  - 调整 `justfile` 中 `COMPOSE_FILES` 与 `compose-up *args`（支持透传 `--wait --wait-timeout 90`，并默认自动加载 `docker-compose.yaml` + `docker-compose.override.yaml`）。
- [x] **2.3 优化 `process-compose.yaml`**：
  - 4 个 Go 服务切换为 `just service::<name>::run`。
  - `compose-up` 改为 `just compose-up --wait --wait-timeout 90`，精简 `openfga-setup`。
  - 增加 `namespace` 分组、`shutdown` 优雅停机配置、放宽冷启动探针窗口、移除 `admin-service` 对 `iam-web` 的多余强依赖。

---

### 阶段 3：`configs/docker/` 参数化、前端 Standalone 与 `.dockerignore`

- [x] **3.1 修复 `app/*/service/configs/docker/` 硬编码**：
  - `app/iam/service/configs/docker/mail.yaml` 参数化 `IAM_SMTP_PORT`、`IAM_SMTP_TLS`、`IAM_SMTP_SKIP_VERIFY_SSL`。
  - `app/{iam,admin,blog}/service/configs/docker/bootstrap.yaml` 参数化 Traefik 入口点、TLS 与域名、日志级别及 `app.env`。
  - `app/audit/service/configs/docker/bootstrap.yaml` 参数化日志级别与 `app.env`。
  - `app/blog/service/configs/docker/s3.yaml` 修正默认 `public_endpoint` 为 `https://s3.plateau.local`。
- [x] **3.2 更新 `app/iam/web/next.config.ts`**：启用 `output: "standalone"`（并核对 `IAM_BACKEND_ORIGIN` 构造与本地/容器兼容）。
- [x] **3.3 补全根 `.dockerignore`**：排除 `.git`、`.trellis`、`docs`、`node_modules`、前端与 Go 构建产物、`.env`、`*.key`/`*.pem`、`manifests/traefik/certs/` 等。

---

### 阶段 4：主流实践级 Dockerfile 与生产 Compose 自托管

- [x] **4.1 编写 `deploy/docker/` 构建文件（按框架命名、参数化复用）**：
  - `go-service.Dockerfile`（`alpine:3.24.4` + `golang:1.27.4-alpine3.24` + `--platform=$BUILDPLATFORM` + BuildKit cache mount + 非 root UID 10001）与 `go-service-entrypoint.sh`。
  - `nextjs-web.Dockerfile`（`ARG APP`/`PACKAGE`/`PORT` + `node:24-alpine3.24` + `pnpm fetch` + `libc6-compat` + standalone + 非 root）。
  - `nuxt-web.Dockerfile`（`ARG APP`/`PACKAGE`/`PORT` + `node:24-alpine3.24` + `pnpm fetch` + Nitro `.output` + 非 root）。
  - `vben-web.Dockerfile` + `spa.nginx.conf`（`ARG APP`/`VBEN_APP_DIR` + Vben 独立 workspace 构建 + `nginx/nginx-unprivileged` 非 root）。
  - `openfga-setup.Dockerfile`（`alpine:3.24.4` + `openfga/cli:v0.9` + `manifests/openfga/` 幂等初始化入口脚本）。
- [x] **4.2 编写 `deploy/compose/` 生产自托管配置**：
  - `docker-compose.prod.yaml`（4 后端 + 3 前端 + 生产 `traefik` + `iam-keygen` + `openfga-setup`，支持一键全栈及外接中间件覆写）。
  - `traefik/traefik.yaml` 与 `traefik/routes.yaml`（关闭 `api.insecure`，80/443，支持 ACME/自定义证书，指向容器服务名）。
  - `.env.prod.example` 与 `README.md`（包含启动、外接托管中间件覆写、演示期 OpenFGA/DB 升级与清卷重置说明）。

---

### 阶段 5：k3s Kustomize 基础骨架

- [x] **5.1 编写 `deploy/k3s/base/`**：
  - `namespace.yaml`、`configmap-env.yaml`、`secret-env.example.yaml`、无 Consul 的 `configs/` 配置模板。
  - 7 个应用工作负载与 Service（`iam-service`、`audit-service`、`admin-service`、`blog-service`、`iam-web`、`admin-web`、`blog-web`），附非 root `securityContext` 与 `/healthz`/`/readyz` 探针。
  - `openfga-setup-job.yaml`、`ingress.yaml`、`kustomization.yaml`。
- [x] **5.2 编写 `deploy/k3s/overlays/single-node/kustomization.yaml` 与 `deploy/k3s/README.md`**（含单机轻量限额、有状态中间件接入指引、演示期更新方式与未来 `deploy/k8s` Helm 演进说明）。

---

### 阶段 6：文档同步与全量质量验证（Phase 2.2）

- [x] **6.1 同步文档**：更新 `AGENTS.md`、`.trellis/spec/plateau/project/development.md`、`.trellis/spec/plateau/project/structure.md`、`README.md` 中的过时描述与新增 `deploy/` 目录说明。
- [x] **6.2 执行全量验证门禁**：
  - `servora` 单测：`go test -race -count=1 ./transport/...`
  - Plateau Go 门禁（`GOWORK=off`）：`CGO_ENABLED=0 GOWORK=off go build ./...`、`GOWORK=off just test`、`GOWORK=off just lint`、`GOWORK=off just gen-check`
  - 前端门禁：`just web::lint`、`just web::build`、`just web::test`
  - Compose 校验：
    - `docker compose config >/dev/null`（开发叠加）
    - `docker compose -f docker-compose.yaml -f deploy/compose/docker-compose.prod.yaml --env-file deploy/compose/.env.prod.example config`（生产全栈，断言不含 `mailpit` 且无中间件宿主机开发端口）
    - `docker compose -f deploy/compose/docker-compose.prod.yaml --env-file deploy/compose/.env.prod.example config`（独立应用层校验）
  - 镜像实测构建（全部 8 个镜像：`iam`/`admin`/`audit`/`blog` 后端、`iam-web`/`blog-web`/`admin-web` 前端、`openfga-setup`）并检查运行用户（非 root）与产物路径。
  - k3s 清单校验：`kubectl kustomize deploy/k3s/overlays/single-node`（或本机等效 YAML/Kustomize 校验工具）。
  - `prek` 格式检查：`just --fmt --check --unstable` 等。

## 风险文件与回滚点

- `docker-compose.yaml` / `docker-compose.override.yaml`：若影响 `ci.yml` 集成测试路径，可立即回退 `override` 拆分并核对 `docker compose config` 输出端口。
- `app/iam/web/next.config.ts`：开启 `output: "standalone"` 若与现有 `next start` 或 `just web::build` 产生告警/冲突，立即核对 Next 16 行为并调整。
- `../servora/transport/server/http/`：独立仓库修改，需先通过 `../servora` 自身全量测试再接入 `plateau/go.mod`。
