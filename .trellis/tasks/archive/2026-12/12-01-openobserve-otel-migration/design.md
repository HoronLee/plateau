# 技术设计：Servora 可观测性重构与 Plateau OpenObserve 迁移

## 1. 架构概览与数据流

```text
Go 微服务 (iam / admin / audit / blog)          Traefik v3.6 边缘网关
  ├─ Traces  ── OTLP/gRPC ─────────────────────┐   ├─ Tracing   ── OTLP/gRPC ──┐
  ├─ Logs    ── OTLP/gRPC (+ stdout trace_id) ─┤   ├─ AccessLog ── OTLP/gRPC ──┤
  └─ Metrics ── OTLP/gRPC (+ /metrics pull) ───┼──▶┴─ Metrics   ── OTLP/gRPC ──┼──▶ otel-collector (:4317 / :4318)
                                               │                                       │
                                               │                        memory_limiter + batch + Basic Auth
                                               │                                       ▼
                                               │                          OpenObserve (:5080 /api/default)
                                               │                       (Traces + Logs + Metrics 统一存储与内置 UI)
```

- 业务审计（`Kafka -> audit.service -> ClickHouse`）保持独立不变。
- `otel-collector` 继续作为全平台唯一可观测性入口，负责缓冲、批量发送、后端鉴权头注入与后端解耦。

---

## 2. Servora 可观测性模块设计（`../servora`）

### 2.1 Proto 契约（`api/protos/servora/core/v1/bootstrap.proto`）

将 OTLP 连接配置直接 Proto 化，彻底消除手写内部配置结构体，并支持顶层 `obs.otlp` 公共默认 + 信号级按需覆盖：

```proto
// 可观测性配置
message Observability {
  // 公共默认 OTLP 连接；各信号开启 OTLP 且未显式覆盖时自动继承。
  Otlp otlp = 1;
  Log log = 2;
  Trace trace = 3;
  Metrics metrics = 4;
}

enum OtlpProtocol {
  OTLP_PROTOCOL_UNSPECIFIED = 0;
  OTLP_PROTOCOL_GRPC = 1;
  OTLP_PROTOCOL_HTTP_PROTOBUF = 2;
}

// 统一 OTLP 导出连接配置（复用于 Logs / Traces / Metrics）
message Otlp {
  string endpoint = 1;
  OtlpProtocol protocol = 2;
  bool insecure = 3;
  servora.security.tls.v1.TLS tls = 4;
  map<string, string> headers = 5;
  google.protobuf.Duration timeout = 6 [(buf.validate.field).duration = {
    gt: {seconds: 0}
  }];
}

// 链路追踪配置
message Trace {
  bool enable = 1;
  optional double sampling_ratio = 2 [(buf.validate.field).double = {
    gte: 0
    lte: 1
  }];
  Otlp otlp = 3;
}

// 指标配置（Prometheus Pull 与 OTLP Push 可独立开关或共存）
message Metrics {
  message Prometheus {
    bool enable = 1;
  }

  message OtlpExport {
    bool enable = 1;
    Otlp otlp = 2;
    google.protobuf.Duration export_interval = 3 [(buf.validate.field).duration = {
      gt: {seconds: 0}
    }];
    bool disable_runtime_metrics = 4;
  }

  Prometheus prometheus = 1;
  OtlpExport otlp = 2;
}

// 日志配置
message Log {
  LogLevel level = 1;
  repeated LogBackend backends = 2;

  message LogBackend {
    oneof backend {
      StdoutBackend stdout = 1;
      FileBackend file = 2;
      OtelBackend otel = 3;
      NoopBackend noop = 4;
    }
  }

  message StdoutBackend {
    LogFormat format = 1;
  }

  message FileBackend {
    optional string path = 1 [
      (servora.conf.v1.field) = {required: true},
      (buf.validate.field).string.min_len = 1
    ];
    optional int32 max_size = 2 [(servora.conf.v1.field) = {default: "100"}];
    int32 max_backups = 3;
    int32 max_age = 4;
    bool compress = 5;
    LogFormat format = 6;
  }

  message OtelBackend {
    Otlp otlp = 1;
  }

  message NoopBackend {}
  // LogLevel / LogFormat 保持不变；移除旧嵌套 Log.OtelProtocol
}
```

#### `Otlp` 合并与校验契约（`obs/internal/otelutil`）

不额外定义与 `corev1.Otlp` 重复的配置结构体，直接以 `*corev1.Otlp` 为输入：
1. `MergeOtlp(base, override *corev1.Otlp) *corev1.Otlp`：
   - 返回新 `*corev1.Otlp`：
   - `endpoint`：override 非空则覆盖 base。
   - `protocol`：override 非 `UNSPECIFIED` 则覆盖 base。
   - `insecure` / `tls`：若 override 显式设置了 `tls`（非 nil），使用 override 的 `tls` 且不再继承 base 的 `insecure`；若 override 显式设置了 `insecure: true`，使用 `insecure: true` 且不再继承 base 的 `tls`（若 override 自身同时设置了 `insecure: true` 与 `tls.enable: true` 则保留冲突供后续校验报错）。
   - `headers`：先拷贝 base 的键值对，再用 override 同名键覆盖。
   - `timeout`：override 非 nil 则覆盖 base。
2. `ResolveTransport(cfg *corev1.Otlp) (Transport, error)`：
   - `Transport` 仅保存解析后的运行时产物（规范化 `Endpoint`、`IsURL`、`Insecure`、`TLSConfig *tls.Config`、`Headers`、`Timeout time.Duration`、`Protocol`），不复制配置层结构体。
   - 校验项：
     - `endpoint` 必填且非空白；
     - `insecure && tls.GetEnable()` 冲突报错；
     - 含 `://` 时经 `url.Parse` 校验必须为 `http` 或 `https` 且 Host 非空：`https` + `insecure` 冲突报错，`http` + `tls.enable` 冲突报错；
     - `tls.enable` 时统一委托 `security/tls.BuildClientTLS(cfg.GetTls())` 构造 `*tls.Config`；
     - `headers` 去除首尾空白并拒绝空键；
     - `timeout` 若显式设置须 `> 0`。
3. `NewResource(app *corev1.App) *resource.Resource`：三信号共享，`service.name`（默认 `"unknown-service"`）、`service.version`、`deployment.environment.name`。
4. `WithShutdownTimeout(ctx, DefaultShutdownTimeout)`：调用方 `ctx` 未设 deadline 时兜底 5s，避免 collector 不可达时卡死退出。

### 2.2 各子包改造

| 子包 | 核心接口与职责 | 关键变更 |
| --- | --- | --- |
| `obs/logger` | `New(bc *corev1.Bootstrap, opts ...Option) (*slog.Logger, func(context.Context) error, error)` | 1. `otel.go` 合并 `obs.otlp` + `otel.otlp`，支持 gRPC/HTTP、`headers`/`tls`/`timeout`、挂载 `otelutil.NewResource(app)`、`levelFilterHandler` 落实 `obs.log.level`、作用域 `"github.com/Servora-Kit/servora/obs/logger"`、失败返回错误。<br>2. `logger.go` 任一 backend 构造失败先关闭前置 `closers`；关闭函数使用 `errors.Join`。<br>3. 为 `stdout` / `file` 外包轻量 `traceContextHandler`，当 `trace.SpanContextFromContext(ctx).IsValid()` 时自动注入 `trace_id` / `span_id`。 |
| `obs/tracing` | `New(obs *corev1.Observability, app *corev1.App) (func(context.Context) error, error)`<br>`Enabled(obs *corev1.Observability) bool` | 1. 移除旧 `InitTracerProvider`。<br>2. 仅当 `obs.GetTrace().GetEnable()` 时初始化；合并 `obs.otlp` + `trace.otlp`，支持 `otlptracegrpc`（默认）与 `otlptracehttp`、`headers`/`tls`/`timeout`。<br>3. 挂载统一 `otelutil.NewResource(app)`；`Enabled(obs)` 供 `transport/middleware.go` 判断是否挂载 tracing 中间件。 |
| `obs/metrics` | `New(obs *corev1.Observability, app *corev1.App) (*Metrics, func(context.Context) error, error)` | 1. 签名收拢为与 `logger`/`tracing` 一致的 `func(context.Context) error`（移除仅用于打一条日志的 `l *slog.Logger` 参数）。<br>2. `prometheus.enable` 构造私有 Prometheus registry（`GoCollector` + `ProcessCollector`）+ `otelprom` reader + `m.Handler`。<br>3. `otlp.enable` 合并 `obs.otlp` + `metrics.otlp.otlp`，构造 `otlpmetricgrpc` / `otlpmetrichttp` + `sdkmetric.NewPeriodicReader`（支持 `export_interval`），挂载至同一 `sdkmetric.MeterProvider`；除非 `disable_runtime_metrics=true`，自动启动官方 `go.opentelemetry.io/contrib/instrumentation/runtime`（`runtime.WithMeterProvider(provider)`）。<br>4. 两者均未启用时返回 `(nil, noop, nil)`。 |
| `core/bootstrap` | `Runtime` 新增 `Metrics *metrics.Metrics`；`ProviderSet` 暴露 `"Bootstrap", "Config", "Logger", "Metrics"` | `NewRuntime` 顺序：`config` -> `logger.New` -> `tracing.New` -> `metrics.New`；任一步失败按逆序清理已初始化资源；`cleanups` 保持 LIFO（`metrics -> tracing -> logger -> config`）。 |
| `transport` | `ServerMiddleware` / `ClientMiddleware` | 将 `obs.GetTrace().GetEndpoint() != ""` 替换为 `tracing.Enabled(obs)`；HTTP server 现有 `o.metrics != nil && o.metrics.Handler != nil` 自动适配纯 OTLP / 纯 Prometheus / 双开三种模式。 |

### 2.3 `../servora` `0.x` breaking 拦截对齐

对齐 `plateau` 的 `0.x` 约定：
- `../servora/prek.toml`：注释 `buf-breaking` pre-push hook，注明 `0.x` 关闭自动拦截、保留手动 `just breaking`、`v1.0.0` 恢复。
- `../servora/.github/workflows/ci.yml`：移除/注释 `proto` 任务中的自动 `Check breaking changes` 步骤（保留 `lint-proto` 与 `fmt-proto-check`）。
- `../servora/.github/workflows/buf-ci.yml`：给 `bufbuild/buf-action@v1` 增加 `breaking: false`。

---

## 3. Plateau 迁移与环境治理设计（`plateau`）

### 3.1 Docker Compose 与 OpenObserve（`docker-compose.yaml`）

- 移除 `jaeger`、`loki`、`prometheus`、`grafana` 及卷 `loki-data`、`prometheus-data`、`grafana-data`。
- 新增 `openobserve`：
  - 镜像：`openobserve/openobserve:v1.2.0`（官方 Docker Hub 镜像；AWS ECR Public 存在匿名拉取限流）
  - 端口：`127.0.0.1:${OPENOBSERVE_HTTP_PORT:-5080}:5080`、`127.0.0.1:${OPENOBSERVE_GRPC_PORT:-5081}:5081`
  - 账号密码：`ZO_ROOT_USER_EMAIL: "${OPENOBSERVE_ROOT_EMAIL:-root@plateau.local}"`、`ZO_ROOT_USER_PASSWORD: "${OPENOBSERVE_ROOT_PASSWORD:-Plateau@2026}"`
  - 数据目录与卷：`ZO_DATA_DIR: "/data"` + `openobserve-data:/data`
  - 本地内存限额环境变量：
    - `ZO_MEMORY_CACHE_ENABLED: "false"`
    - `ZO_MEMORY_CACHE_MAX_SIZE: "128"`
    - `ZO_MEMORY_CACHE_DATAFUSION_MAX_SIZE: "128"`
    - `ZO_DISK_CACHE_ENABLED: "false"`
    - `ZO_MAX_FILE_SIZE_IN_MEMORY: "32"`
    - `ZO_MEM_TABLE_MAX_SIZE: "128"`
  - 健康检查：实测 `openobserve/openobserve:v1.2.0` 为无 `/bin/sh`、`curl`、`wget` 的精简静态镜像且 `/openobserve` 无健康子命令，故省略容器 `healthcheck`（与 `openfga`/`mailpit` 一致），依赖 `otel-collector` 内置 OTLP 重试与 `depends_on: [openobserve]`。
- 更新 `otel-collector`：
  - 端口：`127.0.0.1:${OTEL_COLLECTOR_GRPC_PORT:-4317}:4317`、`127.0.0.1:${OTEL_COLLECTOR_HTTP_PORT:-4318}:4318`
  - 环境变量：`OPENOBSERVE_OTLP_AUTH: "${OPENOBSERVE_OTLP_AUTH:-Basic cm9vdEBwbGF0ZWF1LmxvY2FsOlBsYXRlYXVAMjAyNg==}"`（即 `root@plateau.local:Plateau@2026` 的 Base64）
  - `depends_on: openobserve`

### 3.2 `manifests/otel/otel-collector.yaml`

纯 OTLP 三管线配置：
- `receivers`: `otlp`（gRPC `0.0.0.0:4317` + HTTP `0.0.0.0:4318`）
- `processors`: `memory_limiter`（`limit_mib: 256`、`spike_limit_mib: 64`）+ `batch`
- `exporters`: `otlphttp/openobserve`：
  - `endpoint: http://openobserve:5080/api/default`
  - `headers.Authorization: ${env:OPENOBSERVE_OTLP_AUTH}`
  - `compression: gzip`
- `service.pipelines`: `traces` / `logs` / `metrics` 全部 `receivers: [otlp]` → `processors: [memory_limiter, batch]` → `exporters: [otlphttp/openobserve]`。

### 3.3 `manifests/traefik/traefik.yaml`

- 开启 `experimental.otlpLogs: true`
- `tracing.otlp.grpc` → `otel-collector:4317`（`insecure: true`）
- `metrics.otlp.grpc` → `otel-collector:4317`（`insecure: true`，`addEntryPointsLabels/addRoutersLabels/addServicesLabels: true`）
- `log`: `level: INFO` + `otlp.grpc` → `otel-collector:4317`（`insecure: true`）
- `accessLog`: `dualOutput: true` + `otlp.grpc` → `otel-collector:4317`（`insecure: true`）+ `otlp.serviceName: traefik`（`docker-compose.yaml` 同步升级 `traefik:v3.7`）
- 移除旧 `entryPoints.metrics`（`:8082`）与 `metrics.prometheus`。

### 3.4 4 个 Go 服务配置与 Wire 清理

- `app/{iam,admin,audit,blog}/service/configs/local/bootstrap.yaml` 与 `docker/bootstrap.yaml` 统一采用新 `obs` 块：
  ```yaml
  obs:
    otlp:
      endpoint: "localhost:4317" # docker 配置为 "otel-collector:4317"
      insecure: true
    log:
      level: LOG_LEVEL_DEBUG
      backends:
        - stdout: {}
        - otel: {}
    trace:
      enable: true
      sampling_ratio: 1.0
    metrics:
      prometheus:
        enable: true
      otlp:
        enable: true
        export_interval: 15s
  ```
- 4 个服务的 `internal/server/server.go` 移除 `metrics.New`（改为直接消费 `bootstrap.ProviderSet` 提供的 `*metrics.Metrics`），执行 `just wire` 刷新 `wire_gen.go`。

### 3.5 `.env.example`、本地 `.env` 与 `docker-compose.yaml` 统一治理

- `docker-compose.yaml` 统一规则：
  - 所有本地基础设施端口统一使用 `127.0.0.1:${<SVC>_PORT:-<default>}:<container>`（Traefik HTTP/HTTPS 保持 `8080:80` / `8443:443` 支持外部/回环入口并参数化 `TRAEFIK_HTTP_PORT`、`TRAEFIK_HTTPS_PORT`、`TRAEFIK_DASHBOARD_PORT`）。
  - 所有默认凭据、端口、Topic、数据库列表均通过 `${VAR:-default}` 与 `.env.example` 一一对应；`rustfs` 区块如发现与 `app/blog/service/configs/local/s3.yaml` 默认值冲突仅同步对齐、不改动其业务语义。
- `.env.example`：按「公开入口 / PostgreSQL / Redis / OpenFGA / Kafka / ClickHouse / Meilisearch / RustFS / Consul / Mailpit / Traefik / OpenObserve & OTel / IAM 密钥」清晰分组，保证零遗漏（修正 `POSTGRES_SERVICE_DATABASES=openfga,iam,admin,blog`）。
- 本地 `.env`：以 `.env.example` 为模板补齐完整本地开发配置，并无损保留既有 `FGA_STORE_ID`、`FGA_MODEL_ID`、`IAM_CAP_SIGNING_SECRET`、`IAM_TEST_WEB_CLIENT_SECRET`。

---

## 4. 风险与回滚点

- **破坏性变更影响面**：`../servora` 内部所有引用 `InitTracerProvider`、`metrics.New`、`Log.OtelProtocol`、`obs.GetTrace().GetEndpoint()` 的代码与测试均同步更新；`plateau` 在 `go.work` 联调下同步更新 4 个服务与 `just wire`，但 `plateau` 的 `GOWORK=off` 门禁须等 `servora` 打新 tag 并更新 `plateau/go.mod` 后才会再次绿灯。
- **OpenObserve 镜像健康检查**：精简 Rust 镜像可能不含 `curl`/`wget`，实施时先实测容器内工具再落最终 healthcheck 命令，避免容器启动卡在 unhealthy。
- **回滚点**：两仓变更均在未提交工作区，可按仓独立回退；OpenObserve 数据卷独立为 `openobserve-data`，不影响任何业务数据库卷。
