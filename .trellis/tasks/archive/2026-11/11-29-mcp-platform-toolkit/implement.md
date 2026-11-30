# 实施计划：MCP 平台工具包

## 1. 有序实施清单（按模块依赖自底向上）

### 阶段一：依赖引入、基础安全上下文与 Audit `client_id` 全链路
- [x] **1.1 引入外部依赖**：在根 `go.mod` 引入 `github.com/modelcontextprotocol/go-sdk` 与 `github.com/doyensec/safeurl`。
- [x] **1.2 `security` 客户端上下文与 JWT/Audit 贯通**：
  - 在 `security/actor.go` 扩展 `WithClientID` / `ClientIDFrom` 及单测；
  - 扩展 `security/authn/jwt` 支持在验签成功后向 `ctx` 注入 `AccessClaims.ClientID`，并提供面向 Bearer Token 字符串的验证入口；
  - 扩展 `security/audit` 增加 `ExtClientID = "clientid"`，在 `NewEvent` 中自动提取写入并补充单测。
- [x] **1.3 Audit Proto、ClickHouse 与 Admin 审计页同步**：
  - 在 `api/protos/plateau/audit/event/v1/event.proto` 与 `api/protos/plateau/admin/audit/v1/audit.proto` 增加 `client_id` 字段，执行 `just gen`；
  - 更新 `app/audit/service/internal/{data/schema/event.go,data/event.go,biz/event.go,biz/event_page_token.go,service/event.go}` 与 `app/admin/service/internal/{data/audit.go,biz/audit.go,service/audit.go}`，补齐 ClickHouse 幂等 `ADD COLUMN IF NOT EXISTS` 与单测；
  - 更新 `app/admin/web/apps/web-antd/src/views/audit/{schemas.ts,components/audit-detail-drawer.vue}` 支持按 `client_id` 筛选与详情展示，通过前端校验。

### 阶段二：共享防 SSRF HTTP 包、IAM CIMD 子包与协议升级
- [x] **2.1 `security/safehttp` 共享包**：封装 `doyensec/safeurl` 与 `ReadBounded`，编写覆盖私网/回环拦截、本地回环开关、超限响应拦截的单元测试。
- [x] **2.2 `app/iam/service/internal/oidc/cimd` 子包**：组合 `security/safehttp`、`infra/cache`（`MemoryStore` + `Singleflight`）与 `go-sdk/oauthex`，实现 `IsMetadataURL` 与 `Resolver.Resolve`（精确匹配 `client_id`、强制公开无密钥客户端、遵循 `Cache-Control` 且不缓存错误），编写完整单元测试。
- [x] **2.3 IAM OAuth 2.1 + RFC 8707 + CIMD 集成**：
  - 扩展 `api/protos/plateau/iam/oidc/conf/v1/config.proto`（`allowed_resources`、`cimd_enabled`）与 IAM Ent schema（`oidc_authorization_requests.resources`、`oauth_token_sessions.resources`），执行 `just gen`；
  - 更新 `app/iam/service/internal/oidc/`：支持无 `nonce`/`openid` 的纯 OAuth 2.1 授权流、RFC 8707 `resource` 捕获/校验/`aud` 签发、`/.well-known/oauth-authorization-server` 路由、`client_id_metadata_document_supported` 声明以及 `cimd` 客户端加载；
  - 更新 `app/iam/service/internal/data/oauth_consent.go` 兼容 CIMD 客户端在 Consent 同意页与个人中心已授权应用列表的读取和撤销（含远程不可达时的名称降级）；
  - 更新 `app/iam/service/configs/{local,docker}/oidc.yaml`，编写覆盖 8707、纯 OAuth 2.1、CIMD Consent/撤销及存量 OIDC 回归的集成测试。

### 阶段三：`protoc-gen-plateau-mcp` 插件与 `transport/server/mcp` 工具包
- [x] **3.1 MCP Proto 注解与代码生成插件**：
  - 新增 `api/protos/plateau/security/mcp/v1/annotations.proto`（扩展号 `50400`/`50401`）；
  - 实现 `cmd/protoc-gen-plateau-mcp/`（复用 `internal/codegen/ruleplan` 与 `optionmerge`，生成 `<prefix>_mcp.pb.go`，含默认命名、`ToolSafety` 推导与 Draft 2020-12 `InputSchema`），注册至根 `go.mod` `tool` 与 `buf.go.gen.yaml`；
  - 使用 `internal/codegen/plugintest` 编写生成器测试（覆盖合并规则、GET 只读推导、默认 `destructiveHint=false`、`OUTPUT_ONLY` 剔除、Well-Known Types Schema）。
- [x] **3.2 OpenFGA 批量操作过滤与 `transport/server/mcp`**：
  - 在 `security/authz/openfga` 新增 `NewOperationFilter`（静态 `resource_id` 去重 `BatchCheck`，保留 `AUTHZ_MODE_NONE` 与动态 `resource_id_field`）及单测；
  - 实现 `transport/server/mcp/`（封装 `go-sdk` 无状态 `StreamableHTTPHandler`、`RequireBearerToken`、`ProtectedResourceMetadataHandler`、`RegisterHTTPServer`、内建 `whoami`、双轨工具注册、`tools/list` 权限过滤、Kratos 中间件链调用与 `IsError: true` 错误包装）及单元测试。

### 阶段四：Admin 全模块试点装配、端到端测试与规范文档
- [x] **4.1 Admin Proto 注解与服务挂载**：
  - 为 `api/protos/plateau/admin/{user,client,idp,audit}/v1/*.proto` 添加 `MCP_MODE_ENABLED` 及高危/幂等 `ToolSafety` 注解，运行 `just gen`；
  - 新增 `app/admin/service/configs/{local,docker}/jwt_authn.yaml`，更新 `bootstrap.yaml` Traefik 路由标签，在 `app/admin/service/internal/server/` 装配 `jwt.Authenticator` 与 `*platmcp.Server`（通过 `platmcp.RegisterHTTPServer` 统一挂载），运行 `just wire`。
- [x] **4.2 端到端集成测试**：编写基于 `go-sdk` 客户端的集成测试，串联 RFC 9728 发现 -> IAM CIMD + PKCE + RFC 8707 换码 -> Admin `/mcp` `tools/list`（不同 OpenFGA 角色可见性对比） -> 读写 `tools/call` -> 403 越权拦截 -> 审计 `client_id` 与敏感字段脱敏断言，以及 MCP Token 访问 `/v1/admin/*` 被拒断言。
- [x] **4.3 文档与规范同步**：新增 `docs/mcp.md` 平台接入指南，按 Phase 3.3 检查并同步 `.trellis/spec/` 相关规范索引。

---

## 2. 验证门禁命令

```bash
just fmt-proto-check
just gen
just wire
just gen-check
just test
just lint
CGO_ENABLED=0 go build ./...
just api-ts-check
just web::lint
just web::test
```

---

## 3. 关键风险文件与回滚点

- **`app/iam/service/internal/oidc/provider.go` & `op_auth_storage.go`**：触及核心登录与换码路径；修改前后必须跑通 `go test -race ./app/iam/...` 确保 Admin Web 登录与服务间 `client_credentials` 零回归。
- **`app/audit/service/internal/data/schema/event.go` & `biz/event_page_token.go`**：涉及 ClickHouse DDL 与分页指纹计算；确保新增空 `client_id` 筛选条件时行为兼容。
- **`app/admin/service/internal/server/http.go`**：严格确认 `/v1/admin/*` 与 `/mcp` 的中间件和凭据隔离，绝不能将 Bearer JWT 混入浏览器会话路由。
