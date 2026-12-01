# 可观测性现状与 OpenObserve / Servora 调研记录

## 1. Plateau 当前可观测性现状

- `docker-compose.yaml`（L101-L174）包含 5 个可观测性容器 + 3 个数据卷：`jaeger`、`otel-collector`、`loki`、`prometheus`、`grafana`（`loki-data`、`prometheus-data`、`grafana-data`）。
- `manifests/otel/otel-collector.yaml`：接收 OTLP gRPC (`:4317`) 与 HTTP (`:4318`)；`traces` 导出至 `jaeger:4317`，`logs` 附加 `loki.attribute.labels` 导出至 `http://loki:3100/otlp`；无 `metrics` 管线。
- `manifests/prometheus/prometheus.yml`：仅抓取 `otel-collector:8888`、`loki:3100`、`jaeger:8888`、`grafana:3000`、`traefik:8082`，尚未抓取业务微服务 `/metrics`。
- `manifests/grafana/`：3 个数据源（Prometheus / Loki / Jaeger）与 3 张看板（`traefik.json`、`logs.json`、`traces.json`）。
- 4 个 Go 微服务（`iam`、`admin`、`audit`、`blog`）的 `configs/{local,docker}/bootstrap.yaml`：
  - `obs.trace` 已指向 `localhost:4317` / `otel-collector:4317`（`insecure: true`、`sampling_ratio: 1.0`）。
  - `obs.log.backends` 当前仅配置 `stdout` 与本地 `file`（`./logs/<svc>.log`），尚未接入 `otel`。
  - `obs.metrics.enable: true` 通过 Servora HTTP `/metrics` 暴露 Prometheus Pull 指标。
- `manifests/traefik/traefik.yaml`：已开启 `tracing.otlp.grpc`（`otel-collector:4317`）与 `metrics.prometheus`（`:8082`），`accessLog: {}` 目前仅输出到标准输出。
- 平台审计链路（`Kafka -> audit.service -> ClickHouse`）与可观测性完全解耦。

## 2. Servora `obs/` 现状缺陷盘点（重构前）

- **Proto 契约（`../servora/api/protos/servora/core/v1/bootstrap.proto`）**：
  - `Trace` 仅支持 `endpoint`、`insecure`、`sampling_ratio`、`ca_path`；缺少 `headers`（无法对接需要认证头的 OTLP 服务端）、`protocol`（固定 gRPC）与统一的 `servora.security.tls.v1.TLS`。
  - `Log.OtelBackend` 仅支持 `endpoint`、`protocol`、`insecure`；缺少 `headers` 与 `tls`。
  - `../servora/prek.toml` 与 CI 强制执行 `buf breaking --use FILE`，Proto 演进须注意兼容约束。
- **Resource 构造分裂**：
  - `obs/metrics/metrics.go` 构造 `service.name`（默认 `unknown-service`）、`service.version`、`deployment.environment.name`。
  - `obs/tracing/tracing.go` 单独构造 `service.name`（默认 `unknown.service`）、`deployment.environment.name`，漏了 `service.version`，附加了非标准 `exporter="otlp"`。
  - `obs/logger/otel.go` 构造 `sdklog.NewLoggerProvider` 时完全未传 `sdklog.WithResource(...)`，导致 OTLP 日志丢失服务标识。
- **OTel 日志后端缺陷（`obs/logger/otel.go`）**：
  - `buildOtelHandler` 丢弃 `lvl slog.Level`，`otelslog.NewHandler` 无最低级别过滤，导致 `obs.log.level` 对 OTel 日志失效。
  - exporter 构造失败仅打印默认日志并返回 `nil, nil`，静默降级且未释放前置 backend 资源。
  - instrumentation scope 传空字符串 `""`。
- **生命周期与错误处理不统一**：
  - `obs/tracing.InitTracerProvider` 返回 `func()` 吞掉 `tp.Shutdown(ctx)` 错误，且未传 `app.Version`。
  - `obs/logger.New` 关闭阶段仅保留第一个 error，初始化中途失败未释放已打开的 closer。

## 3. OpenObserve 与 OTel Collector 接入要点

- 镜像：`public.ecr.aws/zinclabs/openobserve:v1.2.0`（Rust 单二进制，镜像约 170–225 MB，单机端口 `:5080` HTTP/UI、`:5081` gRPC）。
- 认证：无法关闭认证；OTLP/HTTP 写入端点 `http://openobserve:5080/api/default`（`otlphttp` 自动拼接 `/v1/traces`、`/v1/logs`、`/v1/metrics`），要求 `Authorization: Basic <base64(email:password)>`；OTLP/gRPC 需同时带 `authorization` 与 `organization` metadata。
- 内存控制：本地可通过 `ZO_MEMORY_CACHE_ENABLED=false`、`ZO_MEMORY_CACHE_MAX_SIZE`、`ZO_MEMORY_CACHE_DATAFUSION_MAX_SIZE`、`ZO_DISK_CACHE_ENABLED=false`、`ZO_MAX_FILE_SIZE_IN_MEMORY`、`ZO_MEM_TABLE_MAX_SIZE` 将轻载常驻内存控制在约 150–300 MB。
- Metrics：OpenObserve 不内置 Prometheus Scraper，仅接受 Push（OTLP / Prometheus `remote_write`）；保留 `otel-collector` 后可用 `prometheus` receiver 抓取 Traefik 与各服务 `/metrics` 转 OTLP 推送。
- Traefik v3.6：支持 `experimental.otlpLogs: true` + `accessLog.otlp`（配 `dualOutput: true` 可同时保留控制台日志），自动携带 `trace_id`/`span_id`。
