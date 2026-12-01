# 日志、追踪与指标

`obs` 从 Bootstrap Proto 装配 `slog`、OpenTelemetry trace/metric 和 Prometheus handler，见 [`obs/`](../../../../../servora/obs)。配置契约定义在 `servora.core.v1`（[`observability.proto`](../../../../../servora/api/protos/servora/core/v1/observability.proto) 与 [`bootstrap.proto`](../../../../../servora/api/protos/servora/core/v1/bootstrap.proto)），由顶层 `obs.otlp`（`corev1.Otlp` + `OtlpProtocol`）提供公共默认 OTLP 连接，各信号按需覆盖；不要为单个 backend 发明绕过 Bootstrap 的独立配置结构体。

## 1. 适用范围与核心签名

- **共享内部包（`obs/internal/otelutil`）**
  - `MergeOtlp(base, override *corev1.Otlp) *corev1.Otlp`：合并顶层 `obs.otlp` 与信号级覆写（`endpoint`/`protocol`/`insecure`/`tls`/`headers`/`timeout`）。
  - `ResolveTransport(cfg *corev1.Otlp) (Transport, error)`：直接校验 `*corev1.Otlp` 并生成运行时传输配置；TLS 统一委托 [TLS 构造](tls.md) `BuildClientTLS`。
  - `NewResource(app *corev1.App) *resource.Resource`：三信号共享 `service.name`（默认 `"unknown-service"`）、`service.version`、`deployment.environment.name`。
  - `WithShutdownTimeout(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc)`：调用方 `ctx` 无 deadline 时兜底 `DefaultShutdownTimeout`（5s）。
- **日志（`obs/logger`）**：`New(bc *corev1.Bootstrap, opts ...Option) (*slog.Logger, func(context.Context) error, error)`
  - 先调用 `bc.Apply()` 并预校验全部 OTel backend，再构造 handler；任一 backend 失败立即关闭已创建 closer；关闭函数用 `errors.Join` 聚合错误。
  - OTel backend 挂载 `otelutil.NewResource(app)` 并经 `levelFilterHandler` 落实 `obs.log.level`；`stdout`/`file` 外包 `traceContextHandler`，在有效 span 上下文中自动注入 `trace_id`/`span_id`。bootstrap 负责绑定 Kratos v3 默认日志。
- **追踪（`obs/tracing`）**：`New(obs *corev1.Observability, app *corev1.App) (func(context.Context) error, error)`、`Enabled(obs *corev1.Observability) bool`
  - 仅在 `obs.GetTrace().GetEnable()` 时初始化；支持 gRPC（默认）与 HTTP/protobuf、`headers`、`tls`、`timeout`；未启用时返回 noop closer。`transport/middleware.go` 调用 `tracing.Enabled(obs)` 决定是否挂载 tracing 中间件。
- **指标（`obs/metrics`）**：`New(obs *corev1.Observability, app *corev1.App) (*Metrics, func(context.Context) error, error)`
  - `prometheus.enable` 建立私有 Prometheus registry（`GoCollector` + `ProcessCollector`）+ `/metrics` Handler；`otlp.enable` 建立 OTLP PeriodicReader（gRPC/HTTP、`export_interval`），并默认启动官方 `go.opentelemetry.io/contrib/instrumentation/runtime`（`disable_runtime_metrics=true` 可关闭）；两者可独立开关或共存，均关闭时返回 `(nil, noop, nil)`。
  - 业务自定义指标经 `Metrics.Meter(name)` 创建；服务名是 Resource 属性，不是 Meter name。

## 2. 校验与错误矩阵

- `endpoint` 为空或纯空白 -> `ResolveTransport` 返回错误，阻止创建任意 exporter/backend。
- `insecure: true` 与 `tls.enable: true` 同开 -> 返回冲突错误（override 显式同开亦保留冲突并报错）。
- `endpoint` 含 `://` 时 scheme 非 `http`/`https` 或 Host 为空，或 `http` + `tls.enable`、`https` + `insecure` -> 返回错误。
- `headers` 含空白键 -> 返回错误；合法键值自动 `TrimSpace`。
- `timeout <= 0` 或 `export_interval <= 0` -> `Apply()` 触发 Proto 校验报错。

## 3. 典型用例与反例

- **Good**：`bootstrap.yaml` 仅在顶层 `obs.otlp` 声明一次 `endpoint`、`insecure`（或 `tls`/`headers`），`log.backends: [stdout, otel]`、`trace.enable: true`、`metrics.{prometheus,otlp}.enable: true` 自动继承；`bootstrap.Runtime` 托管三支柱生命周期并经 `bootstrap.ProviderSet` 注入 `*metrics.Metrics`。
- **Base**：仅启用 `stdout` 日志且不开启 `trace`/`metrics` 时，`tracing.New` 与 `metrics.New` 均返回 noop closer，不触发任何网络拨号。
- **Bad**：在业务 `internal/server/server.go` 中手动调用 `metrics.New`，或将业务指标注册到原生 Prometheus 默认全局 registry，或为 OTLP 连接在 Go 层手写与 `corev1.Otlp` 重复的配置结构体。

```go
// Wrong: 在服务 Wire 中重复初始化 metrics 或手写 OTLP 配置结构体
var ProviderSet = wire.NewSet(metrics.New, NewHTTPServer, NewGRPCServer)

// Correct: 直接消费 bootstrap.ProviderSet 提供的 *metrics.Metrics（由 Runtime 托管 LIFO 关闭）
var ProviderSet = wire.NewSet(NewHTTPServer, NewGRPCServer)
```

## 4. 必跑验证

- 修改任一子包时运行 `go test -race -count=1 ./obs/... ./core/bootstrap/... ./transport/...`，验证 `MergeOtlp`、非法/冲突配置报错、三信号真实 OTLP gRPC/HTTP 请求头与 Resource、`obs.log.level` 过滤、`stdout` 链路 ID 注入与 `Runtime.Close` LIFO 关闭。
