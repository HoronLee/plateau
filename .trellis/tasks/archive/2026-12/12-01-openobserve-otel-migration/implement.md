# 实施计划：Servora 可观测性重构与 Plateau OpenObserve 迁移

## 参考规范（实施全程遵循）

- Servora 可观测性：[observability.md](../../spec/servora/framework/observability.md)
- Servora 启动与生命周期：[bootstrap.md](../../spec/servora/framework/bootstrap.md)
- Servora TLS 唯一归口：[tls.md](../../spec/servora/framework/tls.md)
- Servora Transport 装配：[transport.md](../../spec/servora/framework/transport.md)
- Servora Proto 生成门禁：[generation.md](../../spec/servora/proto/generation.md)
- Plateau 协同与目录规范：[boundaries.md](../../spec/plateau/project/boundaries.md)、[structure.md](../../spec/plateau/project/structure.md)、[development.md](../../spec/plateau/project/development.md)

---

## Stage 1：Servora 可观测性模块重构（`../servora`）

- [x] **1.1 对齐 `0.x` breaking 拦截配置**：更新 `../servora/prek.toml`、`../servora/.github/workflows/ci.yml`、`../servora/.github/workflows/buf-ci.yml`，保留手动 `just breaking`。
- [x] **1.2 补齐依赖**：在 `../servora` 引入 `otlpmetricgrpc`、`otlpmetrichttp` 与 `go.opentelemetry.io/contrib/instrumentation/runtime`。
- [x] **1.3 重构 Proto 与生成产物**：拆出同包 `api/protos/servora/core/v1/observability.proto`（公共 `Otlp` / `OtlpProtocol`、顶层 `obs.otlp` 继承、`Trace` / `Metrics` / `Log` 对称结构），在 `bootstrap.proto` 的 `Data.Database` 标注迁移 TODO，并执行 `GOWORK=off just gen-fresh`、`lint-proto`、`fmt-proto-check`。
- [x] **1.4 重构 `obs/internal/otelutil`**：删除草稿 `otelcfg`，直接消费 `*corev1.Otlp`，提供 `MergeOtlp`、`ResolveTransport`（委托 `security/tls.BuildClientTLS`）、`NewResource` 与 `WithShutdownTimeout`。
- [x] **1.5 重构 `obs/logger`、`obs/tracing`、`obs/metrics`**：
  - `obs/logger`：补齐 `Resource`、级别过滤、`headers`/`tls`/`timeout`、错误返回与前置 closer 清理、`errors.Join` 关闭，以及 `stdout`/`file` 的 `trace_id`/`span_id` 自动注入。
  - `obs/tracing`：提供 `New` 与 `Enabled`，移除旧 `InitTracerProvider`。
  - `obs/metrics`：支持 Prometheus Pull 与 OTLP Push 独立/共存、默认挂载官方 Go runtime metrics，统一返回 `func(context.Context) error`。
- [x] **1.6 接入 `core/bootstrap` 与 `transport` 并更新测试**：`Runtime` 新增 `Metrics` 字段与 4 步 LIFO 清理，`ProviderSet` 暴露 `Metrics`；`transport/middleware.go` 改调 `tracing.Enabled(obs)`；补齐全部单测（含内存 gRPC/HTTP 真实请求头与 Resource 验证）并同步 `../servora/README.md`。
- [x] **1.7 Stage 1 独立门禁（`GOWORK=off`）**：在 `../servora` 通过 `go mod tidy`、`just gen-check`、`just lint`、`just test`（含 `-race`）。

## Stage 2：Plateau 迁移至 OpenObserve、全 OTLP 化与环境治理（`plateau`）

- [x] **2.1 删除废弃配置**：清理 `manifests/loki/`、`manifests/prometheus/`、`manifests/grafana/`。
- [x] **2.2 更新 `docker-compose.yaml`、`otel-collector.yaml` 与 `traefik.yaml`**：
  - 移除 `jaeger`、`loki`、`prometheus`、`grafana` 及对应数据卷，新增 `openobserve:v1.2.0`（带本地内存限额与验证过的健康检查），`otel-collector` 改为纯 OTLP 三管线导出至 OpenObserve（`${env:OPENOBSERVE_OTLP_AUTH}`）。
  - `manifests/traefik/traefik.yaml` 全信号走 OTLP（Traces + Metrics + `experimental.otlpLogs`/`accessLog.otlp` + `dualOutput: true`），移除 `:8082`。
  - 统一 `docker-compose.yaml` 所有基础设施端口与默认凭据环境变量（保留 `rustfs` 既有业务语义）。
- [x] **2.3 迁移 4 个 Go 服务配置与 Wire**：更新 `app/{iam,admin,audit,blog}/service/configs/{local,docker}/bootstrap.yaml` 为新 `obs` 契约（`stdout + otel`，去掉 `./logs/*.log`，三信号走 OTLP 并保留 `/metrics`）；清理 4 个服务 `internal/server/server.go` 中冗余的 `metrics.New` 及相关测试，运行 `just wire`。
- [x] **2.4 统一 `.env.example` 与本地 `.env`**：补齐完整分组变量并校对默认值，同步更新本地 `.env` 且无损保留既有 `FGA_STORE_ID`、`FGA_MODEL_ID`、`IAM_CAP_SIGNING_SECRET`、`IAM_TEST_WEB_CLIENT_SECRET`。
- [x] **2.5 文档与规范同步**：更新 `README.md`、`AGENTS.md`、`manifests/AGENTS.md`、`.trellis/spec/plateau/project/structure.md`、`.trellis/spec/servora/framework/observability.md`、`.trellis/spec/servora/framework/bootstrap.md`。

## Stage 3：质量门禁、端到端实测与 Phase 3 收尾

- [x] **3.1 静态检查与全仓测试**：`docker compose config`、父级 `go.work` 下 `go build ./...` 与 `go test -race -count=1 ./...`、执行 `trellis-check` 与 GitNexus `detect_changes` 巡检。
- [x] **3.2 OpenObserve 真实端到端实测**：清理旧观测容器并拉起 `openobserve` + `otel-collector` + `traefik` + 本地服务，通过 OpenObserve API 验证 Traces、Logs（正确 `service.name`、`trace_id` 及级别过滤）与 Metrics（含 RPC 与 Go runtime）均落盘可查，记录 `docker stats` 内存占用。
- [x] **3.3 Phase 3 规范复查与提交计划**：完成 `trellis-update-spec` 核对，汇总两仓提交计划供用户确认（不推送）。

---

## 验证命令

```bash
# Servora（独立门禁）
GOWORK=off go -C ../servora mod tidy
GOWORK=off just -d ../servora -f ../servora/justfile gen-check
GOWORK=off just -d ../servora -f ../servora/justfile lint
GOWORK=off just -d ../servora -f ../servora/justfile test

# Plateau（go.work 联调 + Compose 校验）
just wire
docker compose config >/dev/null
go build ./...
go test -race -count=1 ./...
```

## 风险与回滚点

- 改动分别落在 `../servora` 与 `plateau` 两个独立工作区，任一阶段异常可按仓独立回退。
- `plateau` 的 `GOWORK=off` 独立门禁须在 `servora` 合并发新 tag 并更新 `plateau/go.mod` 后恢复绿灯。
