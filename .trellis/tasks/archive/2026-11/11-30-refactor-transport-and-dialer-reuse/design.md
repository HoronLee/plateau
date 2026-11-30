# 技术设计：重构 Servora 与 Plateau Transport 层及 Dialer 连接复用

## 1. 架构与职责归属

### 1.1 `servora/transport` 目标目录拓扑

将原先 13 个分散公开包精简为职责单一的公开入口与 `internal` 实现包：

```text
servora/transport/
├── middleware.go                      # package transport: ServerMiddleware / ClientMiddleware 纯函数
├── middleware_test.go
├── internal/
│   └── endpoint/
│       ├── client.go                  # IndexByProtocol + ResolveClient（含默认超时、直连/发现回退、BuildClientTLS）
│       ├── client_test.go
│       ├── server.go                  # RegistryInput + ResolveRegistry
│       └── server_test.go
├── client/
│   ├── grpc/
│   │   ├── dialer.go                  # Dialer, ErrClosed, Option, NewDialer, Dial, Close（0 私有辅助函数）
│   │   └── dialer_test.go
│   └── http/
│       ├── dialer.go                  # Dialer, ErrClosed, Option, NewDialer, Dial, Close（含 JSON/protojson codec 注册）
│       └── dialer_test.go
└── server/
    ├── grpc/
    │   ├── options.go                 # ServerOption: WithConfig, WithObservability, WithoutRateLimit, WithMiddleware, WithServices
    │   ├── server.go                  # NewServer(opts ...ServerOption) (*kgrpc.Server, error)
    │   └── server_test.go
    └── http/
        ├── options.go                 # ServerOption: WithConfig, WithObservability, WithoutRateLimit, WithMiddleware, WithFilter, WithCORS, WithHealthCheck, WithServices
        ├── server.go                  # NewServer(opts ...ServerOption) (*khttp.Server, error)
        ├── server_test.go
        ├── filter_test.go
        ├── health/
        │   ├── health.go              # Handler, Checker, Pinger, NewHandler, PingChecker（删除 builder.go / defaults.go）
        │   └── health_test.go
        └── internal/
            ├── apidocs/               # Scalar OpenAPI Handler（仅 svrhttp 内部消费）
            └── cors/                  # Middleware(cfg)（未启用返回 nil；删除 GetAllowedOrigins / effectiveOrigins / IsEnabled）
```

**整包/整文件移除清单**：
- `servora/transport/client/middleware/`
- `servora/transport/client/endpoint/`（迁入 `transport/internal/endpoint`）
- `servora/transport/server/middleware/`（含 `ChainBuilder` 与零调用的 `WhiteList`）
- `servora/transport/server/endpoint/`（迁入 `transport/internal/endpoint`）
- `servora/transport/server/accept/`
- `servora/transport/server/server.go`
- `servora/transport/server/http/health/builder.go`、`defaults.go`

### 1.2 `plateau` 侧职责对齐

- `plateau/transport/server/mcp`：复用 `servora/transport.ServerMiddleware` 构建默认服务端中间件前缀链，提供与 `svrgrpc` / `svrhttp` 同名的 `WithObservability` 与 `WithoutRateLimit`（移除独立的 `WithLogger`），并清理 `if opt != nil` 判空。
- `plateau/transport/server/kafka`：保持批次消费与显式偏移提交逻辑不变，仅移除 `NewServer`、`Start`、`Stop` 中无意义的 `if opt != nil` 与 `if ctx == nil` 过度判空。
- `plateau/app/{iam,admin,audit}/service/internal/server/`：6 个服务端装配文件全部移除 `ChainBuilder`、`append` 拼接样板与外层 `if c.GetHttp() != nil` / `if c.GetGrpc() != nil` 判断，适配 `(*kgrpc.Server, error)` / `(*khttp.Server, error)` 返回签名。
- `plateau/app/admin/service/internal/data/`：移除 `TODO(servora-grpc)` 与 `dialService`，`NewDialer` 组合 `clgrpc.NewDialer` 返回的 `dialerCleanup` 与 OIDC 令牌中间件 `tokenCleanup`，4 个下游仓储构造函数直接调用 `data.grpcDialer.Dial` 且仅返回 `(biz.XxxRepo, error)`。

---

## 2. 核心契约与数据流

### 2.1 标准中间件链纯函数（`servora/transport`）

```go
package transport

// ServerMiddleware 按固定顺序构建服务端中间件链：
// Recovery -> [Tracing] -> Logging -> [RateLimit] -> ProtoValidate -> [Metrics] -> extra...
func ServerMiddleware(
	obs *corev1.Observability,
	m *metrics.Metrics,
	l *slog.Logger,
	rateLimit bool,
	extra ...middleware.Middleware,
) []middleware.Middleware

// ClientMiddleware 按固定顺序构建客户端中间件链：
// Recovery -> [Tracing] -> Logging -> [CircuitBreaker] -> [Metrics] -> extra...
func ClientMiddleware(
	obs *corev1.Observability,
	m *metrics.Metrics,
	l *slog.Logger,
	circuitBreaker bool,
	extra ...middleware.Middleware,
) []middleware.Middleware
```

- Kratos `logging.Server(l)` 与 `logging.Client(l)` 内部对 `l == nil` 已原生回退 `slog.Default()`，无需重复判空。
- `obs.GetTrace().GetEndpoint() != ""` 时启用 `tracing.Server()` / `tracing.Client()`；`m != nil` 时启用 `kmetrics.Server` / `kmetrics.Client`。
- `extra` 中非空中间件按传入顺序追加在固定前缀之后，保证 `Recovery`、`Tracing`、`Logging` 始终包裹外层，认证/审计/鉴权位于 `ProtoValidate` 与 `Metrics` 之后。

### 2.2 客户端端点索引与统一回退规则（`transport/internal/endpoint`）

```go
type ResolvedClient struct {
	Endpoint     string
	Timeout      time.Duration
	TLSConfig    *stdtls.Config
	UseDiscovery bool
}

func IndexByProtocol(clientCfg *corev1.Data_Client, protocol string) (map[string]*corev1.Data_Client_Endpoint, error)
func ResolveClient(index map[string]*corev1.Data_Client_Endpoint, protocol, target string) (ResolvedClient, error)
```

解析规则（`defaultTimeout = 5 * time.Second`）：
1. **默认端点推导**：
   - 若 `strings.Contains(target, "://")`（显式 URI，如 `http://127.0.0.1:8080`、`https://...`、`dns:///...`、`passthrough:///...`、`unix://...`），默认端点为 `target`；
   - 若 `protocol == "grpc"` 且 `_, _, err := net.SplitHostPort(target); err == nil`（显式 `host:port`，如 `127.0.0.1:10001`），默认端点为 `target`；
   - 其余纯服务名（如 `"iam.service"`）默认端点为 `"discovery:///" + target`。
2. **静态配置覆盖**：命中 `index[target]` 时，非空 `Endpoint` 覆盖默认端点，正数 `Timeout` 覆盖 `5s`，并通过 `svrtls.BuildClientTLS(cfg.GetTls())` 一步构造 `*tls.Config`（证书读取失败直接返回 `error`）。
3. **服务发现挂载判定**：`UseDiscovery = strings.HasPrefix(ep, "discovery:///")`。仅当 `UseDiscovery && discovery != nil` 时向 Kratos Client 注入 `WithDiscovery(discovery)`。

### 2.3 `clgrpc.Dialer` 与 `clhttp.Dialer` 共享连接与生命周期

```go
var ErrClosed = errors.New("grpc dialer is closed") // http 包对应 "http dialer is closed"

func WithConfig(cfg *corev1.Data_Client) Option
func WithDiscovery(d registry.Discovery) Option
func WithObservability(obs *corev1.Observability, m *metrics.Metrics, l *slog.Logger) Option
func WithoutCircuitBreaker() Option
func WithMiddleware(mw ...middleware.Middleware) Option

func NewDialer(opts ...Option) (*Dialer, func(), error)
func (d *Dialer) Dial(ctx context.Context, target string) (*gogrpc.ClientConn, error) // http 返回 (*khttp.Client, error)
func (d *Dialer) Close() error
```

并发与生命周期状态流转：
1. **构造期（`NewDialer`）**：
   - 调用 `endpoint.IndexByProtocol(o.cfg, Type)` 校验并构建配置索引，错误直接返回 `(nil, nil, err)`，绝不 `panic`。
   - 调用 `transport.ClientMiddleware(o.obs, o.metrics, o.logger, !o.disableCircuitBreaker, o.middleware...)` 预构建不可变中间件切片。
   - `clhttp.Dialer` 额外创建 `bgCtx, bgCancel := context.WithCancel(context.Background())` 作为内部共享客户端的服务发现生命周期上下文。
   - 返回 `dialer, func() { _ = dialer.Close() }, nil`。
2. **拨号期（`Dial(ctx, target)`）**：
   - 校验 `if err := ctx.Err(); err != nil { return nil, err }`；`target = strings.TrimSpace(target)`，为空返回错误。
   - 加互斥锁 `d.mu.Lock(); defer d.mu.Unlock()`：
     - 若 `d.closed` 为真，返回 `ErrClosed`；
     - 若 `conn := d.conns[target]` 存在：
       - `clgrpc`：若 `conn.GetState() != connectivity.Shutdown`，直接返回缓存的 `conn`；若已处于 `Shutdown`（外部误关自愈），从 map 删除后继续重建；
       - `clhttp`：直接返回缓存的 `client`；
     - 调用 `endpoint.ResolveClient` 与 `kgrpc.NewClient(ctx, ...)` / `khttp.NewClient(d.bgCtx, ...)`（均为内存级非阻塞构造）；失败直接返回错误且不写入 `d.conns`；成功后写入 `d.conns[target]` 并返回。
3. **关闭期（`Close()`）**：
   - 加锁检查 `if d.closed { return nil }`，标记 `d.closed = true`，取出 `conns := d.conns` 并置 `d.conns = nil`（`clhttp` 同步调用 `d.bgCancel()`），解锁后逐一关闭连接并用 `errors.Join` 聚合错误返回，保证幂等与无锁死。

### 2.4 服务端装配契约（`svrgrpc`、`svrhttp`、`platmcp`）

- **`svrgrpc.NewServer(opts ...ServerOption) (*kgrpc.Server, error)`**：
  - `o.conf` 非空时通过 `svrtls.BuildServerTLS` 构造服务端 TLS、通过 `endpoint.ResolveRegistry` 解析注册端点，任一失败返回 `error`。
  - 通过 `transport.ServerMiddleware(o.obs, o.metrics, o.logger, !o.disableRateLimit, o.middleware...)` 统一挂载中间件链。
- **`svrhttp.NewServer(opts ...ServerOption) (*khttp.Server, error)`**：
  - 除上述 TLS、注册端点与标准中间件链外，通过 `apidocs.NewHandler(o.conf.GetApiDocs())` 构造文档处理器（失败返回 `error`）；
  - `o.metrics != nil && o.metrics.Handler != nil` 时自动挂载 `srv.Handle("/metrics", o.metrics.Handler)`（不再需要单独的 `svrhttp.WithMetrics`）；
  - `cors.Middleware(o.cors)` 非空时挂载于最外层 Filter。
- **`platmcp.NewServer(opts ...ServerOption) (*Server, error)`**：
  - 新增 `WithObservability(obs *corepb.Observability, m *metrics.Metrics, l *slog.Logger)` 与 `WithoutRateLimit()`，删除 `WithLogger`；
  - 内部日志取 `o.logger`（为空回退 `slog.Default()`）附加 `"scope", "transport/server/mcp"`，并通过 `servora/transport.ServerMiddleware` 构建与 HTTP/gRPC 完全一致的 Kratos 中间件链。

### 2.5 Admin 数据层 Wire 关闭顺序

在 `app/admin/service/internal/data/data.go` 中：
1. `NewDialer` 先后构造 `securityoidc.NewServiceTokenMiddleware`（返回 `tokenCleanup`）与 `clgrpc.NewDialer`（返回 `dialerCleanup`），合并返回 `func() { dialerCleanup(); tokenCleanup() }`。
2. `NewIAMUserRepo`、`NewIAMOAuthClientRepo`、`NewIAMIdentityProviderRepo` 均拨号 `"iam.service"` 并共享同一个 `*grpc.ClientConn`（仅 1 条多路复用通道与 1 套发现协程）；`NewAuditEventRepo` 拨号 `"audit.service"`。
3. 若启动期任一后续 Provider 构造失败，或进程正常停止（Kratos 先停 HTTP/MCP Server，再逆序执行 Wire cleanup），`NewDialer` 的 cleanup 都会先调用 `dialer.Close()` 关闭全部下游 gRPC 连接，再清理令牌源。

---

## 3. 重要取舍与跨仓兼容推演

| 决策点 | 选择方案 | 取舍原因 |
| --- | --- | --- |
| 并发控制方式 | `Dialer` 内单 `sync.Mutex` | `kgrpc.NewClient` 与 `khttp.NewClient` 均为纯内存非阻塞构造，单锁既消除并发重复建连又比 `singleflight` 更简单直观 |
| 包层级划分 | 保留 `client/{grpc,http}` 与 `server/{grpc,http}`，其余收敛至根包或 `internal` | 避免同包内 Server 与 Dialer 的 `WithConfig` / `WithMiddleware` 命名冲突，同时将公开包数量从 13 个压减至 5 个 |
| 中间件复用方式 | 根包导出 `ServerMiddleware` / `ClientMiddleware` 纯函数 | 消除双端 `ChainBuilder` 样板类，同时让跨仓的 `plateau/transport/server/mcp` 可直接复用同一标准链 |
| 破坏性变更同步 | 双仓协同修改 -> `servora` 提交推送 -> 更新 `plateau/go.mod` | Servora 处于 `0.x` 演进期，全生态仅 `plateau` 消费；先在 `go.work` 下完成双仓联调验证，再推送 `servora` 并升级 `plateau/go.mod` 通过 `GOWORK=off` 门禁 |

### 回滚策略
- `servora` 变更集中在 `transport/` 与 `README.md`，作为单一原子提交合入；若验证受阻，在推送前可直接回退工作区而不影响 `plateau` 既有 `v0.12.0` 依赖。
- `plateau` 侧先不改业务领域代码，仅调整 `transport/server`、`internal/server`、`admin/internal/data` 与 Wire 生成文件，任一环节门禁未过均可在提交前原地修正。
