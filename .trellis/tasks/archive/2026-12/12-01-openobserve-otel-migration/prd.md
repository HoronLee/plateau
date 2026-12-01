# 迁移可观测性栈至 OpenObserve 并重构 Servora 可观测性模块

## Goal

1. 对母框架 `../servora` 的可观测性模块（`Bootstrap.obs` Proto 契约、`obs/{logger,tracing,metrics}`、`core/bootstrap` 与 `transport` 消费点）执行一次彻底的破坏性重构，将公共 OTLP 配置 Proto 化、补齐 Logs / Traces / Metrics 三信号对称的 OTLP 能力（含鉴权 Header 与统一 TLS）并将三支柱生命周期统一收拢至 `bootstrap.Runtime`。
2. 将 `plateau` 本地可观测性栈从 5 容器（`jaeger` + `loki` + `prometheus` + `grafana` + `otel-collector`）精简为 2 容器（`openobserve` + `otel-collector`），全平台服务三信号统一走 OTLP 接入 OpenObserve。
3. 顺手统一 `plateau` 的 `docker-compose.yaml`、`.env.example` 与本地 `.env`（消除过时/缺失变量与硬编码混用）。

## Background & Confirmed Facts

- `plateau/api/protos/` 未 import `servora/core/v1/bootstrap.proto`，仅通过 Go 代码消费生成包；跨仓联调直接依托父目录 `../go.work`，无需临时 `buf.yaml`。
- `../servora` 的 `prek.toml`、`.github/workflows/ci.yml`、`.github/workflows/buf-ci.yml` 当前强制自动 `buf breaking` 拦截；`plateau` 在 `0.x` 阶段已关闭这三处自动拦截并保留 `buf.yaml` `FILE` 规则供手动 `just breaking`。
- 平台业务审计走 `Kafka -> audit.service -> ClickHouse`，与可观测性栈解耦。
- 当前 `.env.example` 缺失 `blog` 数据库（`POSTGRES_SERVICE_DATABASES` 漏了 `blog`）、`BLOG_*`、`MEILI_*`、`RUSTFS_*` 与端口变量，且 `docker-compose.yaml` 中部分容器端口/凭据硬编码、部分使用 `${VAR:-default}`，风格不统一；本地 `.env` 存有已生成的 `FGA_STORE_ID`、`FGA_MODEL_ID`、`IAM_CAP_SIGNING_SECRET`、`IAM_TEST_WEB_CLIENT_SECRET`，更新时须无损保留。

## Requirements

### R1. Servora 可观测性模块破坏性重构（`../servora`）

- **R1.1 Proto 契约重构与 `0.x` breaking 策略对齐**：
  - 在 `../servora/api/protos/servora/core/v1/bootstrap.proto` 中定义公共 `Otlp` 消息（`endpoint`、`protocol`、`insecure`、`tls`、`headers`、`timeout`）与顶层 `OtlpProtocol` 枚举，并在 `Observability` 提供顶层默认 `Otlp otlp = 1`，供 `Log.OtelBackend`、`Trace`、`Metrics.OtlpExport` 继承与按需覆盖；移除旧 `Trace.ca_path` 及重复枚举，统一复用 `servora.security.tls.v1.TLS`。
  - 对齐 `plateau`：在 `../servora` 的 `prek.toml`、`.github/workflows/ci.yml`、`.github/workflows/buf-ci.yml` 关闭 `0.x` 自动 `buf breaking` 拦截，保留 `buf.yaml` 的 `FILE` 规则供手动 `just breaking`（`v1.0.0` 前恢复）。
- **R1.2 三信号对称的 OTLP 运行时与缺陷修复**：
  - 共享内部包 `obs/internal/otelutil` 直接消费生成的 `*corev1.Otlp`（不手写重复配置结构体），统一提供 `Otlp` 合并、传输与 TLS 校验（复用 `security/tls`）、OTel Resource 构造（`service.name`、`service.version`、`deployment.environment.name`）与默认关闭超时。
  - **Logs（`obs/logger`）**：修复缺失 OTel Resource、`obs.log.level` 对 OTel 失效、exporter 初始化失败静默吞错及前置 backend 句柄泄漏 4 项缺陷；补齐 `headers`、`tls`、`timeout`；为 `stdout` / `file` 增加轻量 `traceContextHandler`，在 `ctx` 含有效 span 时自动附带 `trace_id` / `span_id`；关闭阶段使用 `errors.Join` 合并错误。
  - **Traces（`obs/tracing`）**：提供 `New(obs, app) (func(context.Context) error, error)` 与 `Enabled(obs) bool`，移除历史 `InitTracerProvider`；支持 gRPC（默认）与 HTTP/protobuf、`headers`、`tls`、`timeout` 与统一 Resource；`transport/middleware.go` 改调 `tracing.Enabled(obs)`。
  - **Metrics（`obs/metrics`）**：支持 `prometheus`（私有 registry + HTTP `/metrics`）与 `otlp`（PeriodicReader + gRPC/HTTP + `headers`/`tls`/`timeout`/`export_interval`）独立开关与共存；启用 OTLP Push 时默认通过官方 `go.opentelemetry.io/contrib/instrumentation/runtime` 上报 Go 运行时指标（支持 `disable_runtime_metrics` 关闭）；复用统一 Resource。
- **R1.3 生命周期收拢至 `bootstrap.Runtime`**：
  - 将 `Metrics` 纳入 `core/bootstrap.Runtime`（`rt.Metrics`，由 `bootstrap.ProviderSet` 导出），按 `config -> logger -> tracing -> metrics` 初始化并在 `Runtime.Close(ctx)` 按 LIFO 顺序带 `ctx` 关闭；任一步失败立即回滚已创建资源。
- **R1.4 单测覆盖**：
  - 覆盖 `Otlp` 继承合并、非法配置/TLS 冲突/空 Header 键校验、三信号真实 gRPC/HTTP 传输头与 Resource、日志级别过滤、`stdout` 链路 ID 注入、Metrics 双 Reader 共存与 `Runtime` 生命周期关闭。

### R2. Plateau 可观测性迁移与全 OTLP 化（`plateau`）

- **R2.1 容器精简（5 → 2）**：
  - 移除 `docker-compose.yaml` 中 `jaeger`、`loki`、`prometheus`、`grafana` 及 `loki-data`、`prometheus-data`、`grafana-data` 卷。
  - 新增锁定版本 `openobserve/openobserve:v1.2.0`（数据卷 `openobserve-data`），配置本地内存缓存限额与账号密码变量，默认随 `just compose-up` 启动。
  - 保留 `otel-collector` 作为唯一可观测性统一入口（`:4317` / `:4318`），配置纯 OTLP 三管线（`traces` / `logs` / `metrics`）转发至 `http://openobserve:5080/api/default`，通过 `${env:OPENOBSERVE_OTLP_AUTH}` 注入 Basic Auth。
- **R2.2 全服务三信号 OTLP 接入与 Wire 清理**：
  - 4 个 Go 后端服务（`iam`、`admin`、`audit`、`blog`）的 `configs/{local,docker}/bootstrap.yaml` 迁移至新 `obs` 配置：声明共享 `obs.otlp`，日志改为 `stdout + otel`（去掉 `./logs/*.log` 本地文件落盘），Traces 与 Metrics 均启用 OTLP Push（同时保留 `metrics.prometheus.enable: true` 供 `/metrics` 抓取）。
  - 清理 4 个服务 `internal/server/server.go` 中冗余的 `metrics.New` 并刷新 `just wire`。
  - 更新 `manifests/traefik/traefik.yaml`：Traces、Metrics（`metrics.otlp.grpc`）与 Access Logs（`experimental.otlpLogs: true` + `accessLog.otlp.grpc` + `dualOutput: true`）全部走 OTLP 推送至 `otel-collector:4317`，移除废弃 `:8082` Prometheus metrics 入口。
- **R2.3 废弃清理与文档同步**：
  - 删除 `manifests/loki/`、`manifests/prometheus/`、`manifests/grafana/`（OpenObserve 仅使用内置 UI，不维护看板导入脚本）。
  - 同步更新 `README.md`、`AGENTS.md`、`manifests/AGENTS.md`、`.trellis/spec/plateau/project/structure.md`、`.trellis/spec/servora/framework/observability.md` 与 `.trellis/spec/servora/framework/bootstrap.md`。

### R3. `.env.example`、本地 `.env` 与 `docker-compose.yaml` 统一治理（`plateau`）

- 梳理并统一 `docker-compose.yaml` 中所有服务的端口映射与本地默认凭据变量（本地中间件统一使用 `127.0.0.1:${VAR:-default}:container_port` 与环境变量默认值，不再硬编码与环境变量混用，保留未提交的 `rustfs` 配置不动或仅修正明显变量不一致前先核对）。
- 完整更新 `.env.example`，按服务分组补齐所有当前实际生效的环境变量（包含 `blog`、`meilisearch`、`rustfs`、`openobserve`、`otel-collector` 与端口配置），确保默认值与 `docker-compose.yaml` 和各服务 `configs/local/*.yaml` 一致。
- 同步更新本地 `.env`，补齐完整变量结构的同时**严格保留**现有已生成的 `FGA_STORE_ID`、`FGA_MODEL_ID`、`IAM_CAP_SIGNING_SECRET` 与 `IAM_TEST_WEB_CLIENT_SECRET`。

## Out of Scope

- 不改动平台审计链路（`Kafka -> audit.service -> ClickHouse`）。
- 不将前端开发进程（Next.js / Vite）及第三方基础容器日志纳入 OTel 化。
- 不编写 OpenObserve 看板/告警初始化脚本。
- 不改动未提交的 `blog` Phase 2 业务代码与 Proto。
- 不直接发布 `servora` 新 Git tag 或升级 `plateau/go.mod`（留待 `servora` 合并发版后再升级以通过 `plateau` 的 `GOWORK=off` 门禁）。

## Acceptance Criteria

- [x] **AC1（Servora 独立门禁）**：`../servora` 在 `GOWORK=off` 下 `just gen-check`、`just lint`、`just test`（含 `-race`）全部通过。
- [x] **AC2（Plateau 联调构建与测试）**：在父级 `go.work` 联调下，`plateau` 的 `go build ./...`、`go test -race -count=1 ./...`、`just wire` 与 `docker compose config` 全部通过，且无残留 `jaeger` / `loki` / `prometheus` / `grafana` 引用。
- [x] **AC3（OpenObserve 端到端实测）**：本地拉起 `openobserve` + `otel-collector` 与 `traefik` / 业务 Go 服务后，在 OpenObserve API/UI 中查到真实的 Traces、Logs（带正确 `service.name`、`trace_id` 且级别过滤生效）与 Metrics（含 RPC 与 Go runtime 指标），且 `docker stats` 验证 OpenObserve 常驻内存可控。
- [x] **AC4（环境配置一致性）**：`.env.example` 与 `docker-compose.yaml` 及 `app/*/service/configs/local/*.yaml` 的变量名和默认值一致，本地 `.env` 无损保留既有密钥与 OpenFGA ID，`docker compose config` 无未定义变量警告。
