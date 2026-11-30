# 重构 Servora 与 Plateau Transport 层及 gRPC Dialer 连接复用

## Goal

重构 `servora/transport` 与 `plateau/transport` 的客户端/服务端装配契约：让客户端 `Dialer` 按目标标识（`target`）单实例共享底层连接/客户端并统一管理关闭生命周期，彻底移除双端 `ChainBuilder`、零调用死代码、构造期 `panic` 以及仅为单元测试拆出的冗余辅助函数与包级变量，并在 `plateau` 的 `transport/server` 及 `iam`、`admin`、`audit` 三个微服务中同步落地。

## Confirmed Facts

- `../servora/transport/client/grpc/dialer.go:86-95` 的 `Dialer.Dial` 每次调用均无条件新建独立的 `*grpc.ClientConn` 与服务发现 Watcher，未命中静态配置时一律强拼 `discovery:///`（导致显式 `host:port` 或带 scheme 的直连地址无法直接拨通），且无 `Close()` 方法；`../servora/transport/client/http/dialer.go:84-123` 同样每次新建客户端且缺失 `Endpoint.tls` 解析。
- `app/admin/service/internal/data/data.go:71-82` 记录了 `TODO(servora-grpc)`：Admin 访问 `iam.service` 的三个下游仓储（`user.go:17-23`、`oauth_client.go:15-21`、`idp.go:15-21`）重复建立了 3 个 `*grpc.ClientConn`，且连同 `audit.go:17-23` 在内的 4 个仓储构造函数均被迫各自返回独立的 `func()` cleanup。
- `iam`、`admin`、`audit` 共 6 处服务端入口（`app/admin/service/internal/server/{http,mcp}.go`、`app/iam/service/internal/server/{http,grpc}.go`、`app/audit/service/internal/server/{http,grpc}.go`）与 1 处客户端入口（`app/admin/service/internal/data/data.go:146-158`）均需手工调用 `ChainBuilder` 再 `append` 业务中间件，并在 HTTP/MCP 入口重复传递 `metrics` 或 `logger`。
- `../servora/transport/` 当前暴露 13 个公开包，包含多处双仓零生产调用的死代码与仅服务于单测的内部拆解：
  - 零调用死代码：`server/middleware/whitelist.go`（`WhiteList`）、`server/accept/accept.go`、`server/server.go`、`server/http/health/{builder,defaults}.go`；
  - 外部零直接引用的内部子包：`client/endpoint`、`server/endpoint`、`server/http/apidocs`、`server/http/cors`；
  - 仅为单测拦截或测试直接调用而拆出的变量与函数：`client/grpc/dialer.go:63,98,142,155`（`newGRPCClient`、`BuildClientConfigIndex`、`dialConnection`、`resolveConnectionConfig`）、`client/http/dialer.go:126,130,156`（`BuildClientConfigIndex`、`resolveConnectionConfig`、`resolveDefaultHTTPEndpoint`）、`server/http/cors/cors.go:26,76,81`（`effectiveOrigins`、`IsEnabled`、`GetAllowedOrigins`）；
  - 构造期 `panic`：`client/{grpc,http}/dialer.go` 在索引构建失败时 `panic`，`server/{grpc,http}/server.go` 在 TLS、注册地址或 OpenAPI 文档配置非法时 `panic`。
- `plateau/go.mod:32` 当前固定依赖 `github.com/Servora-Kit/servora v0.12.0`；`plateau` 仓库独立门禁（`GOWORK=off`）要求 `servora` 变更提交推送后同步更新 `plateau/go.mod` 与 `go.sum`。

## Requirements

- **R1 — `servora/transport` 包结构收敛与死代码清除**
  - 公开包仅保留 `servora/transport`、`servora/transport/client/{grpc,http}`、`servora/transport/server/{grpc,http}` 与单文件 `servora/transport/server/http/health`。
  - 删除 `client/middleware`、`server/middleware`（含双端 `ChainBuilder` 与 `WhiteList`）、`server/accept`、`server/server.go`、`server/http/health/{builder,defaults}.go`。
  - 将客户端/服务端端点解析收归 `transport/internal/endpoint`，将 `apidocs` 与 `cors` 收归 `transport/server/http/internal/`。

- **R2 — 移除全部测试专用钩子与无复用私有辅助函数**
  - 删除 `newGRPCClient` 可变包级变量及仅为单测或单处调用拆出的 `dialConnection`、`createConnection`、两处 `BuildClientConfigIndex`、两处 `resolveConnectionConfig`、`resolveDefaultHTTPEndpoint`，以及 `cors` 中零生产调用的 `GetAllowedOrigins`、`effectiveOrigins`、`IsEnabled`。
  - 删除 `client/{grpc,http}` 的 `WithLogger` 与构造噪音日志，清理 `if ctx == nil`、`if opt != nil` 等过度防御判空。
  - 所有单元测试改为直接通过公开构造与调用入口验证真实行为。

- **R3 — 废除 `ChainBuilder` 并统一声明式可观测与去 `panic` 契约**
  - `servora/transport` 根包导出无状态纯函数 `ServerMiddleware` 与 `ClientMiddleware` 组装固定前缀链（服务端：`Recovery -> [Tracing] -> Logging -> [RateLimit] -> ProtoValidate -> [Metrics]`；客户端：`Recovery -> [Tracing] -> Logging -> [CircuitBreaker] -> [Metrics]`）。
  - `svrgrpc`、`svrhttp`、`clgrpc`、`clhttp` 及 `plateau/transport/server/mcp` 统一采用 `WithObservability(obs, metrics, logger)` 与保护开关（服务端 `WithoutRateLimit()`，客户端 `WithoutCircuitBreaker()`）；`svrhttp` 自动挂载 `/metrics`（移除 `svrhttp.WithMetrics`），`platmcp` 默认挂载标准服务端前缀链并用 `WithObservability` 取代独立的 `platmcp.WithLogger`；`WithMiddleware(mw...)` 统一表示在固定前缀之后追加调用方中间件。
  - 全面消除构造期 `panic`：`svrgrpc.NewServer` 返回 `(*kgrpc.Server, error)`，`svrhttp.NewServer` 返回 `(*khttp.Server, error)`；客户端选项统一为 `WithConfig(*corev1.Data_Client)`，`NewDialer` 返回 `(*Dialer, func(), error)`。

- **R4 — 客户端 `Dialer` 按 `target` 共享实例、统一回退规则与关闭生命周期**
  - `clgrpc.Dialer` 与 `clhttp.Dialer` 以单一互斥锁维护规范化 `target` 到共享连接/客户端的映射：`Dial(ctx, target)` 先检查 `ctx.Err()` 与非空 `target`，命中有效连接直接复用（`clgrpc` 若检测到已缓存连接处于 `connectivity.Shutdown` 则自动重建；`clhttp` 使用随 `Dialer.Close()` 取消的独立后台 `context.Context` 驱动内部服务发现协程，并补齐 `Endpoint.tls` 支持）；建连失败不缓存。
  - 未命中静态 `Data_Client` 配置时：若 `target` 显式带 `://`（双端）或 `clgrpc` 侧满足 `net.SplitHostPort(target)` 成功（显式 `host:port`），直接作为直连 endpoint 使用；其余纯服务名拼为 `discovery:///<target>`。
  - 提供幂等的 `Close() error`（并与 `NewDialer` 返回的 `cleanup` 绑定），统一关闭全部已创建实例并用 `errors.Join` 聚合错误；关闭后再次调用 `Dial` 统一返回公开哨兵错误 `ErrClosed`。

- **R5 — `plateau` 传输层、微服务装配、文档规范与跨仓依赖同步**
  - `plateau/transport/server/mcp` 与 `plateau/transport/server/kafka` 完成契约对齐及无意义 `nil` 判空清理。
  - `iam`、`admin`、`audit` 的全部 `internal/server/{http,grpc,mcp}.go` 迁移至新契约并刷新 `just wire`。
  - `app/admin/service/internal/data/` 移除 `TODO(servora-grpc)`、`dialService` 及 4 个下游仓储的独立 `cleanup`，统一由 `NewDialer` cleanup 管理释放。
  - `servora` 验证通过后提交并推送远端，更新 `plateau/go.mod` 与 `go.sum`，同步更新 `servora/README.md`、`plateau/docs/mcp.md` 及 `plateau/.trellis/spec/` 相关规范。

## Acceptance Criteria

- [ ] `servora/transport` 公开包收敛为 `transport`、`transport/client/{grpc,http}`、`transport/server/{grpc,http}`、`transport/server/http/health`；`ChainBuilder`、`WhiteList`、`accept`、`server/server.go`、`health/{builder,defaults}.go`、`newGRPCClient`、`GetAllowedOrigins` 及冗余解析辅助函数已彻底移除。
- [ ] 对同一 `clgrpc.Dialer` / `clhttp.Dialer` 多次（含并发）拨号相同 `target` 返回同一实例，不同 `target` 返回独立实例，未配静态项时支持显式 URI / `host:port` 直连与服务名 `discovery:///` 回退，建连失败不写入缓存，重复 `Close()` 幂等，`Close()` 后拨号返回 `errors.Is(err, ErrClosed)`。
- [ ] `svrgrpc.NewServer`、`svrhttp.NewServer`、`clgrpc.NewDialer`、`clhttp.NewDialer` 对非法配置（TLS、注册端点、OpenAPI 文档、重复客户端端点）均返回 `error` 而非 `panic`。
- [ ] `platmcp.NewServer` 支持 `WithObservability` 与 `WithoutRateLimit`（移除 `WithLogger`）并默认执行标准服务端前缀链；`app/admin/service/internal/data/` 中 `dialService` 与 `TODO(servora-grpc)` 已移除，4 个下游仓储构造函数签名为 `(biz.XxxRepo, error)`，`iam`、`admin`、`audit` 的 `just wire` 无漂移。
- [ ] `servora` 通过 `GOWORK=off just lint` 与 `GOWORK=off just test-all`；`plateau` 更新 `go.mod` 后通过 `GOWORK=off just gen-check`、`GOWORK=off just lint`、`CGO_ENABLED=0 GOWORK=off go build ./...` 与 `GOWORK=off just test`。

## Out of Scope

- 构建多连接借出/归还/淘汰式的连接池。
- 修改任何业务领域逻辑、Proto 消息定义、OpenFGA 模型或前端代码。
- 改动 `plateau/transport/server/kafka` 的批次缓冲与手动偏移提交状态机。
