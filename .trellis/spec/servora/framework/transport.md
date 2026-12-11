# Transport 装配契约

`transport` 负责协议客户端/服务端构造、端点解析与标准中间件链组装；业务处理器与领域规则留在微服务。目录职责见 [`servora/AGENTS.md`](../../../../../servora/AGENTS.md)。

## 1. 适用范围与包结构
- 公开包仅保留 `servora/transport`、`transport/client/{grpc,http}`、`transport/server/{grpc,http}` 与 `transport/server/http/health`；端点索引/注册地址解析位于 `transport/internal/endpoint`，Scalar OpenAPI 与 CORS 位于 `transport/server/http/internal/`。
- 不使用独立 `ChainBuilder` 或命令式路由白名单，所有组件通过声明式 Option 注入可观测性与扩展中间件。

## 2. 核心签名与契约
- **标准中间件链（`servora/transport`）**
  - `ServerMiddleware(obs, m, l, rateLimit, extra...) []middleware.Middleware`：固定顺序 `Recovery -> [Tracing] -> Logging -> [RateLimit] -> ProtoValidate -> [Metrics] -> extra...`。
  - `ClientMiddleware(obs, m, l, circuitBreaker, extra...) []middleware.Middleware`：固定顺序 `Recovery -> [Tracing] -> Logging -> [CircuitBreaker] -> [Metrics] -> extra...`。
- **服务端构造（禁止 `panic`）**
  - `svrgrpc.NewServer(opts ...ServerOption) (*kgrpc.Server, error)`
  - `svrhttp.NewServer(opts ...ServerOption) (*khttp.Server, error)`：通过 `WithObservability(obs, m, l)` 同时装配中间件链与 `/metrics` 路由（无单独 `WithMetrics`）；通过 blank import 注册 Kratos `json`（Proto 消息按 ProtoJSON 将 `int64` 编为字符串，普通结构体保持标准 JSON）与 `protojson` codec；内置位于路由一元超时拦截器外侧的连接上下文 Filter，配合 `svrhttp.StreamContext(stream.Context()) (context.Context, context.CancelFunc)` 为被 Kratos `ServerStream.SetContext`（`context.WithoutCancel`）剥离取消信号的 HTTP SSE / WebSocket 流恢复底层 TCP 断连通知（同时保留中间件注入的键值且免疫一元请求超时，对 gRPC 流自动透传原有取消上下文）；通过 `WithAPIDocsData(data []byte)` 提供 `//go:embed` 默认 OpenAPI 文档字节（仅在 `api_docs.enable == true` 且配置未显式声明 `documents` 或非默认 `path` 时生效，配置显式来源优先，不修改调用方配置，空切片回退原配置）。
- **客户端构造与实例复用（禁止 `panic`）**
  - `clgrpc.NewDialer(opts ...Option) (*Dialer, func(), error)` / `clhttp.NewDialer(opts ...Option) (*Dialer, func(), error)`（配置通过 `WithConfig(*clientv1.Client)` 传入，Proto 定义见 `proto/servora/transport/client/v1/config.proto`）。
  - `Dial(ctx, target)`：同一 `Dialer` 内对 `strings.TrimSpace(target)` 相同的目标并发安全地复用同一个 `*gogrpc.ClientConn` / `*khttp.Client`。gRPC 连接若处于 `connectivity.Shutdown` 自动重建；HTTP 客户端使用随 `Dialer.Close()` 取消的独立后台 `context.Context` 驱动发现协程。
  - `Close() error`：幂等关闭全部已缓存连接并用 `errors.Join` 聚合错误；返回连接由 `Dialer` 统一释放，业务仓储不得单独关闭单条共享连接。

## 3. 端点解析与错误矩阵
- `endpoint.IndexByProtocol` 规范化协议名并拒绝空 `service.name`、空 `endpoint.protocol` 或重复 `(service, protocol)` 配置 -> `NewDialer` 返回 `error`。
- 未命中 `clientv1.Client` 静态配置时：含 `://` 的显式 URI（双端）或 `net.SplitHostPort` 合法的 `host:port`（gRPC）直接作为直连端点；其余服务名回退 `discovery:///<target>`（默认超时 `5s`）。
- `ctx.Err() != nil` -> `Dial` 直接返回 `ctx.Err()`；空白 `target` -> 返回参数错误；`Dialer.Close()` 后再次 `Dial` -> 返回 `ErrClosed`；TLS 证书/CA 读取失败、注册地址 `advertise` 解析失败或启用的 `api_docs` 文件缺失 -> `NewServer` / `Dial` 返回 `error`（严禁 `panic`）。

## 4. 典型用例与反例
- **Good / Base / Bad**：
  - Good：Admin 三个 Identity 仓储共用同一 `Dialer` 拨号 `"identity.service"`，复用单条多路复用连接并在 `NewDialer` cleanup 中集中释放。
  - Base：无静态配置的服务名自动回退 `discovery:///<service>`，无 `Observability` 时仍保留 `Recovery`、`Logging`、`ProtoValidate` 与默认限流/熔断。
  - Bad：重复声明同一服务的 gRPC endpoint、启用 TLS 指向不存在的 PEM、关闭 `Dialer` 后继续 `Dial`，均返回可断言的 `error`。
- **错误写法 vs 正确写法**：
  ```go
  // Wrong: 手工拼装中间件链，或每个下游 Repo 各自返回 conn.Close cleanup
  conn, err := dialer.Dial(ctx, "identity.service")
  return &repo{client: pb.NewUserServiceClient(conn)}, func() { _ = conn.Close() }, nil

  // Correct: NewDialer 统一承载 WithObservability 与生命周期 cleanup，Repo 直接共享连接
  conn, err := data.grpcDialer.Dial(context.Background(), "identity.service")
  if err != nil {
      return nil, err
  }
  return &repo{client: pb.NewUserServiceClient(conn)}, nil
  ```

## 5. 必跑验证
- TLS 统一调用 [TLS 构造](tls.md)，不在 HTTP/gRPC 中重复读取 PEM。
- 改动后执行 `go test -race -count=1 ./transport/...`，断言同 `target` 实例指针相等、并发拨号无竞态、非法配置返回错误不 `panic`、`Close()` 幂等且关闭后返回 `ErrClosed`。
