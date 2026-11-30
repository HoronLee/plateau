# 实施计划：重构 Servora 与 Plateau Transport 层及 Dialer 连接复用

## 1. 前置检查（实施前必读与影响分析）

- [ ] 加载 `trellis-before-dev` 技能，核对 `.trellis/spec/servora/framework/{index,architecture,transport}.md`、`.trellis/spec/service/backend/{index,data,server,bootstrap}.md`、`.trellis/spec/plateau/project/{boundaries,development}.md`。
- [ ] 在修改符号前，按 GitNexus 规范对 `servora` 与 `plateau` 受影响公开符号执行 `impact` 分析（对 `UNKNOWN` 结果辅以 `rg` 全文确认）。

## 2. 分阶段实施清单

### 阶段 A：重构 `../servora/transport` 与示例文档
- [ ] **A1. 内部端点解析包**：创建 `../servora/transport/internal/endpoint/{client.go,client_test.go,server.go,server_test.go}`，实现 `IndexByProtocol`、`ResolveClient`（含 `5s` 默认超时、`svrtls.BuildClientTLS`、显式 URI / `host:port` 直连与 `discovery:///` 回退）及 `ResolveRegistry`；删除旧 `transport/client/endpoint/` 与 `transport/server/endpoint/`。
- [ ] **A2. 根包中间件纯函数**：创建 `../servora/transport/{middleware.go,middleware_test.go}`，实现 `ServerMiddleware` 与 `ClientMiddleware`；删除旧 `transport/client/middleware/` 与 `transport/server/middleware/`（含双端 `ChainBuilder` 与死代码 `WhiteList`），同步删除死代码 `transport/server/accept/` 与 `transport/server/server.go`。
- [ ] **A3. 客户端 `Dialer` 重构**：
  - 重写 `../servora/transport/client/grpc/dialer.go`（`ErrClosed`、`WithConfig`、`WithDiscovery`、`WithObservability`、`WithoutCircuitBreaker`、`WithMiddleware`、`NewDialer` 返回 `(*Dialer, func(), error)`、按 `target` 单锁共享复用与 `Shutdown` 自愈、幂等 `Close() error`；移除 `newGRPCClient` 及全部多余私有辅助函数）；重写 `dialer_test.go`（删除旧 `conn_test.go`）覆盖真实本地 gRPC 共享连接调用、并发拨号、失败不缓存、TLS 错误、幂等关闭与关闭后 `ErrClosed`。
  - 重写 `../servora/transport/client/http/{dialer.go,dialer_test.go}`，对齐同构 API、独立后台 `ctx` 共享复用、TLS 支持与 `Close()` 契约。
- [ ] **A4. 服务端 `Server` 与内部 HTTP 组件重构**：
  - 将 `apidocs` 与 `cors` 移入 `../servora/transport/server/http/internal/{apidocs,cors}`；精简 `cors.go` 仅保留 `Middleware(cfg)`（未启用返回 `nil`，删除 `GetAllowedOrigins`、`effectiveOrigins`、`IsEnabled`）并更新单测。
  - 删除 `../servora/transport/server/http/health/{builder.go,defaults.go}`，更新 `health_test.go` 仅测保留的 `NewHandler` / `PingChecker`。
  - 更新 `../servora/transport/server/grpc/{options.go,server.go,server_test.go}` 与 `../servora/transport/server/http/{options.go,server.go,server_test.go,filter_test.go}`：接入 `WithObservability`、`WithoutRateLimit`（移除 `svrhttp.WithMetrics`），将 `NewServer` 改为返回 `(*kgrpc.Server, error)` / `(*khttp.Server, error)` 并补充错误返回单测。
- [ ] **A5. 更新 `../servora/README.md`**：同步服务端与客户端示例代码至新 `NewServer` / `NewDialer` 签名与 `defer cleanup()` 用法。

### 阶段 B：同步改造 `plateau` 传输层与微服务装配
- [ ] **B1. `plateau/transport/server` 对齐**：
  - 更新 `transport/server/mcp/{options.go,server.go,server_test.go}`：新增 `WithObservability` 与 `WithoutRateLimit`，移除 `WithLogger` 与 `if opt != nil` 判空，内部调用 `servora/transport.ServerMiddleware`。
  - 更新 `transport/server/kafka/server.go`：清理 `if opt != nil` 与 `if ctx == nil` 过度判空。
- [ ] **B2. 改造 `iam`、`admin`、`audit` 服务端装配**：
  - 更新 `app/admin/service/internal/server/{http.go,mcp.go}`、`app/iam/service/internal/server/{http.go,grpc.go}`、`app/audit/service/internal/server/{http.go,grpc.go}`：移除 `ChainBuilder` 与多余判空，切换至 `WithObservability` 与 `(srv, err)` 返回签名；更新单元测试中可能的构造调用。
- [ ] **B3. 改造 Admin 数据层连接复用并刷新全仓 Wire**：
  - 更新 `app/admin/service/internal/data/data.go`：删除 `TODO(servora-grpc)` 与 `dialService`，`NewDialer` 切换至 `clgrpc.NewDialer`（`WithConfig(dataCfg.GetClient())`、`WithObservability`、`WithoutCircuitBreaker`、`WithMiddleware(tokenMW)`）并合并 `dialerCleanup()` 与 `tokenCleanup()`。
  - 更新 `app/admin/service/internal/data/{user.go,oauth_client.go,idp.go,audit.go}`：构造函数签名改为 `(biz.XxxRepo, error)`，直接调用 `data.grpcDialer.Dial(context.Background(), ...)`。
  - 运行 `just wire` 刷新 `iam`、`admin`、`audit` 的 `wire_gen.go`。

### 阶段 C：双仓验证、跨仓依赖升级、规范同步与门禁检查
- [ ] **C1. 本地 `go.work` 联调验证**：在 `../servora` 与 `plateau` 运行竞态测试，确保双仓代码编译与测试全绿。
- [ ] **C2. `../servora` 独立门禁与提交推送**：
  - 在 `../servora` 执行 `GOWORK=off go mod tidy`、`GOWORK=off just gen-check`、`GOWORK=off just lint`、`GOWORK=off just test-all` 及 GitNexus `detect_changes`；
  - 经确认后提交 `../servora` 变更并推送到 `origin/main` 获取最新提交哈希。
- [ ] **C3. `plateau` 依赖升级与规范文档同步**：
  - 执行 `GOWORK=off go get github.com/Servora-Kit/servora@<commit>` 与 `GOWORK=off go mod tidy` 更新 `plateau/go.mod` 与 `go.sum`；
  - 加载 `trellis-update-spec` 更新 `.trellis/spec/servora/framework/transport.md`、`.trellis/spec/admin/backend.md` 与 `docs/mcp.md`。
- [ ] **C4. `plateau` 全量 `GOWORK=off` 质量门禁**：
  - 加载 `trellis-check` 执行全套检查与 GitNexus `detect_changes`，准备批量提交计划。

## 3. 验证命令清单

```bash
# 1. Servora 仓库门禁（在 ../servora 下执行）
GOWORK=off go mod tidy
GOWORK=off just gen-check
GOWORK=off just lint
GOWORK=off just test-all

# 2. Plateau 跨仓依赖同步与全量门禁（在 plateau 根下执行）
GOWORK=off go get github.com/Servora-Kit/servora@<servora-main-commit>
GOWORK=off go mod tidy
GOWORK=off just gen-check
just fmt-proto-check
GOWORK=off just lint
CGO_ENABLED=0 GOWORK=off go build ./...
GOWORK=off just test
```

## 4. 风险文件与回滚点

- **`../servora/transport/server/http/server_test.go`**：注意原测试直接忽略了 `NewServer()` 单返回值并测试了 `recover()` 捕获 `api_docs` panic，需同步改为断言返回 `error`。
- **`app/{admin,iam,audit}/service/cmd/server/wire_gen.go`**：`svrgrpc.NewServer`、`svrhttp.NewServer` 改为返回 `(*Server, error)` 且 Admin 下游仓储移除 `cleanup` 后，必须通过 `just wire` 自动重生成，严禁手工编辑 `wire_gen.go`。
- **`plateau/go.mod` / `go.sum`**：必须在 `../servora` 独立门禁全绿并推送 `origin/main` 后再执行 `GOWORK=off go get`，防止写入未推送的本地伪版本。
