# Transport 装配与传输辅助契约

`transport` 负责协议客户端/服务端构造、端点解析、标准中间件链组装、跨服务错误映射与泛型 RPC 路由规则表合并；业务处理器与领域规则留在微服务。目录职责见 [`servora/AGENTS.md`](../../../../../servora/AGENTS.md)。

## 1. 适用范围与包结构

- 根模块公开包：`servora/transport`、`transport/client/{grpc,http}`、`transport/server/{grpc,http}`、`transport/server/http/health`、`transport/errors`、`transport/rules`；端点索引/注册地址解析位于 `transport/internal/endpoint`，Scalar OpenAPI 与 CORS 位于 `transport/server/http/internal/`。
- 独立 `go.mod` 异步消费 `transport.Server` 子模块：`transport/server/kafka`（见 [kafka](kafka.md)）与 `transport/server/nats`（见 [nats](nats.md)）。
- 不使用独立 `ChainBuilder` 或命令式路由白名单，所有组件通过声明式 Option 注入可观测性与扩展中间件。

## 2. 核心签名与契约

- **标准中间件链（`servora/transport`）**
  - `ServerMiddleware(obs, m, l, rateLimit, extra...) []middleware.Middleware`：固定顺序 `Recovery -> [Tracing] -> Logging -> [RateLimit] -> ProtoValidate -> [Metrics] -> extra...`。
  - `ClientMiddleware(obs, m, l, circuitBreaker, extra...) []middleware.Middleware`：固定顺序 `Recovery -> [Tracing] -> Logging -> [CircuitBreaker] -> [Metrics] -> extra...`。
- **服务端构造（禁止 `panic`）**
  - `svrgrpc.NewServer(opts ...ServerOption) (*kgrpc.Server, error)`：除一元 `kgrpc.Middleware` 外，内置 `kgrpc.StreamInterceptor` 为单请求服务端流（`!IsClientStream && IsServerStream`，跳过内建 `/grpc.health.v1.Health/Watch`）预读首帧请求并执行一次相同的中间件链，使 gRPC 服务端流与 HTTP SSE、一元 RPC 享有统一的 AuthN/AuthZ/Audit/Validation/Observability 语义。
  - `svrhttp.NewServer(opts ...ServerOption) (*khttp.Server, error)`：通过 `WithObservability(obs, m, l)` 同时装配中间件链与 `/metrics` 路由；内置位于路由一元超时拦截器外侧的连接上下文 Filter 并在 `srv.RegisterOnShutdown` 注册流停机取消通知，配合 `svrhttp.StreamContext(stream.Context()) (context.Context, context.CancelFunc)` 为 HTTP SSE / WebSocket 流合并客户端 TCP 断连与服务端优雅停机取消信号（不打断在途普通一元请求排空），同时提供 `svrhttp.NewSSEKeepAlive(ctx, stream, interval)` 完成静默流首帧注释握手与周期保活；通过 `WithAPIDocsData(data []byte)` 提供 `//go:embed` 默认 OpenAPI 文档字节。
- **客户端构造、实例复用与泛型强类型构造（禁止 `panic`）**
  - `clgrpc.NewDialer(opts ...Option) (*Dialer, func(), error)` / `clhttp.NewDialer(opts ...Option) (*Dialer, func(), error)`。
  - `Dial(ctx, target)`：同一 `Dialer` 内对 `strings.TrimSpace(target)` 相同的目标并发安全地复用同一个 `*gogrpc.ClientConn` / `*khttp.Client`。
  - `clgrpc.DialClient[T any](dialer *Dialer, serviceName string, newClient func(gogrpc.ClientConnInterface) T) (T, error)`：基于共享 `Dialer` 一步构造生成的 Protobuf gRPC 客户端。
  - `Close() error`：幂等关闭全部已缓存连接并用 `errors.Join` 聚合错误；业务仓储不得单独关闭单条共享连接。
- **跨服务下游错误映射（`transport/errors`）**
  - `DomainMapper`（`BadRequest`、`NotFound`、`Conflict`、`Unavailable`）：`Map(err, DomainMapper, opts...)` 透传 `context.Canceled`/`DeadlineExceeded`、映射下游 `400`/`404`/`409` 为上游领域错误，并将下游 `401`/`403`/`5xx`/网络故障统一隔离为 `503 Unavailable`（附带 `Message(err, fallback)` 安全诊断提取）。
- **泛型 RPC 路由规则合并（`transport/rules`）**
  - `Option[R proto.Message]`、`WithFuncs[R](providers ...func() map[string]R)`、`New[R](opts ...Option[R]) map[string]R`：统一承载 AuthN、AuthZ、Audit、MCP 或自定义 `protoc` 插件生成的 `/pkg.v1.Service/Method` 规则表合并（后注册覆盖同名 operation，`nil` Option 立即 `panic`，`nil` provider 跳过）。

## 3. 端点解析与错误矩阵

- `endpoint.IndexByProtocol` 规范化协议名并拒绝空 `service.name`、空 `endpoint.protocol` 或重复 `(service, protocol)` 配置 -> `NewDialer` 返回 `error`。
- 未命中 `clientv1.Client` 静态配置时：含 `://` 的显式 URI（双端）或 `net.SplitHostPort` 合法的 `host:port`（gRPC）直接作为直连端点；其余服务名回退 `discovery:///<target>`（默认超时 `5s`）。
- `ctx.Err() != nil` -> `Dial` 直接返回 `ctx.Err()`；空白 `target` -> 返回参数错误；`Dialer.Close()` 后再次 `Dial` -> 返回 `ErrClosed`；`DialClient` 传入 `nil` `dialer` 或 `nil` `newClient` -> 返回参数错误。

## 4. 必跑验证

- TLS 统一调用 [TLS 构造](tls.md)，不在 HTTP/gRPC 中重复读取 PEM。
- 改动后执行 `GOWORK=off go test -race -count=1 ./transport/...`。
