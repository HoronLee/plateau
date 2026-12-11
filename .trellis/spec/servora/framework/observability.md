# 日志、追踪与指标

`obs` 从独立配置 Proto 装配 `slog`、OpenTelemetry trace/metric 和 Prometheus handler，见 [`obs/`](../../../../../servora/obs)。配置契约定义在 `servora.obs.v1`（[`observability.proto`](../../../../../servora/proto/servora/obs/v1/observability.proto)，顶层 `section = true` 且 `section_key = "obs"`）与 `servora.bootstrap.v1`（[`app.proto`](../../../../../servora/proto/servora/bootstrap/v1/app.proto)，顶层 `app:`），由 `obs.otlp`（`obsv1.Otlp` + `OtlpProtocol`）提供公共默认 OTLP 连接，各信号按需覆盖。

## 1. 适用范围与核心签名

- **共享内部包（`obs/internal/otelutil`）**
  - `MergeOtlp(base, override *obsv1.Otlp) *obsv1.Otlp`：合并顶层 `obs.otlp` 与信号级覆写。
  - `ResolveTransport(cfg *obsv1.Otlp) (Transport, error)`：直接校验 `*obsv1.Otlp` 并生成运行时传输配置；TLS 统一委托 [TLS 构造](tls.md) `BuildClientTLS`。
  - `NewResource(app *bootstrapv1.App) *resource.Resource`：三信号共享 `service.name`（默认 `"unknown-service"`）、`service.version`、`deployment.environment.name`。
  - `WithShutdownTimeout(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc)`：调用方 `ctx` 无 deadline 时兜底 `DefaultShutdownTimeout`（5s）。
- **日志（`obs/logger`）**：`New(obs *obsv1.Observability, app *bootstrapv1.App, opts ...Option) (*slog.Logger, func(context.Context) error, error)`
  - 三支柱构造入参完全一致（均接收 `*obsv1.Observability` 与 `*bootstrapv1.App`），分别在非 `nil` 入参上克隆并调用 `Apply()`，预校验全部 OTel backend 后构造 handler；关闭函数用 `errors.Join` 聚合错误。
- **追踪（`obs/tracing`）**：`New(obs *obsv1.Observability, app *bootstrapv1.App) (func(context.Context) error, error)`、`Enabled(obs *obsv1.Observability) bool`。
- **指标（`obs/metrics`）**：`New(obs *obsv1.Observability, app *bootstrapv1.App) (*Metrics, func(context.Context) error, error)`。

## 2. 校验与错误矩阵

- `endpoint` 为空或纯空白 -> `ResolveTransport` 返回错误，阻止创建任意 exporter/backend。
- `insecure: true` 与 `tls.enable: true` 同开 -> 返回冲突错误。
- `endpoint` 含 `://` 时 scheme 非 `http`/`https` 或 Host 为空，或 `http` + `tls.enable`、`https` + `insecure` -> 返回错误。
- `headers` 含空白键 -> 返回错误；合法键值自动 `TrimSpace`。
- `timeout <= 0` 或 `export_interval <= 0` -> `Apply()` 触发 Proto 校验报错。

## 3. 典型用例与反例

- **Good**：`bootstrap.yaml` 仅在顶层 `obs.otlp` 声明一次 `endpoint`、`insecure`，`log`、`trace`、`metrics` 自动继承；`bootstrap.Runtime` 托管三支柱生命周期并经 `servora/wire.ProviderSet` 注入 `*metrics.Metrics`。
- **Base**：仅启用 `stdout` 日志且不开启 `trace`/`metrics` 时，`tracing.New` 与 `metrics.New` 均返回 noop closer，不触发任何网络拨号。
- **Bad**：在业务 `internal/server/server.go` 中手动调用 `metrics.New`，或手写与 `obsv1.Otlp` 重复的配置结构体。

```go
// Wrong: 在服务 Wire 中重复初始化 metrics
var ProviderSet = wire.NewSet(metrics.New, NewHTTPServer, NewGRPCServer)

// Correct: 直接消费 servora/wire.ProviderSet 提供的 *metrics.Metrics（由 Runtime 托管 LIFO 关闭）
var ProviderSet = wire.NewSet(NewHTTPServer, NewGRPCServer)
```

## 4. 必跑验证

- 修改任一子包时运行 `GOWORK=off go test -race -count=1 ./obs/... ./bootstrap/... ./transport/...`。
