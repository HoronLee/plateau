# 外部 IdP 连接器实施计划

## 执行顺序清单

### 阶段 1：依赖引入、OpenFGA 模型与 Proto 契约生成
- [x] 升级并引入最新正式版依赖：`go get github.com/google/go-github/v93@v93.0.0 github.com/zitadel/oidc/v3@v3.53.0 golang.org/x/oauth2@v0.38.0`，并在 IAM Web 安装 `pnpm --filter @plateau/iam-web add @icons-pack/react-simple-icons@^13.16.0`。
- [x] 更新 `manifests/openfga/iam.fga`（新增 `define manage_idps: [service]`）、`manifests/openfga/admin.fga`（新增 `define manage_idps: admin`）、`manifests/openfga/tuples/platform-services.yaml`（授予 `service:admin` `manage_idps`）及对应 `manifests/openfga/*.fga.yaml` 测试用例，通过 `just openfga-model-test`。
- [x] 新增 `api/protos/plateau/iam/idp/v1/idp.proto`（`IdentityProviderService`、`IdentityProvider`、模板/关联策略枚举及 CRUD/AuthZ/Audit/Redact 注解）。
- [x] 新增 `api/protos/plateau/admin/idp/v1/idp.proto`（Admin BFF `/v1/admin/identity-providers*` HTTP + gRPC 契约，直接复用 `plateau.iam.idp.v1.IdentityProvider`）。
- [x] 更新 `api/protos/plateau/iam/authn/v1/authn.proto`（`AuthFlow` 输出可用外部连接器摘要与 `CONFIRM_IDP_LINK` 待绑定上下文；新增公开连接器列表查询供 `/register/` 使用，以及 `ConfirmIdpLink` RPC）。
- [x] 更新 `api/protos/plateau/iam/account/v1/account.proto`（`GetProfileResponse` 增加 `has_password`；新增 `ListExternalIdentities`、`UnlinkExternalIdentity`、`SetPassword`；扩展 `DeleteAccountRequest` 增加 `confirm_email` 及错误原因 `LAST_LOGIN_METHOD`、`IDENTITY_ALREADY_LINKED`、`REAUTH_REQUIRED`）。
- [x] 执行 `GOWORK=off just gen`，通过 `just lint-proto`、`just fmt-proto-check`、`just api-ts-check`。

### 阶段 2：IAM Ent Schema、对称加密与持久层实现
- [x] 新增 `app/iam/service/internal/data/schema/identity_provider.go` 与 `federated_identity.go`；更新 `auth_flow.go` 增加 `pending_idp_*` 可空列，执行 `GOWORK=off just ent`。
- [x] 提炼共享对称密钥加载（`biz/secret_aead.go` `LoadSymmetricKey` 供 `oidc/op_key.go` 与 `idp/handshake.go` 复用）与安全 URL 校验辅助，结合 HKDF + AES-256-GCM（绑定 `idp_id` AAD）实现密文封装，并在 `data/mapper.go` 提炼通用枚举/指针映射器。
- [x] 新增 `app/iam/service/internal/data/idp.go`：接入 `entcrud`（`ListFields`、`ResourceMapper`、`ClearHelper`），实现连接器 CRUD、密文读写、状态切换、`linked_user_count` 批量聚合投影及单事务删除（级联清理关联 `federated_identities` 与在途 `pending_idp_id` Flow）。
- [x] 新增 `app/iam/service/internal/data/idp_auth.go`：实现联邦身份查询、JIT 无密码用户创建、自动/验密绑定、非破坏性空字段资料回填、个人中心绑定/防锁死解绑；同步在 `user.go` `Expunge` 中清理 `federated_identities`。
- [x] 升级 `app/iam/service/internal/data/account.go`、`authn.go` 与 `session.go`：支持无本地密码活跃用户执行 `SetPassword`、密码重置邮件（`RequestPasswordReset` / `ConfirmPasswordReset`）、管理员 `SetPasswordAndRevokeSessions`（自动新建 `Authenticator` + `PasswordAuthenticator`）及双模 `DeleteAccount`。

### 阶段 3：官方 SDK 连接器适配、IAM 领域层与 HTTP/gRPC 服务层
- [x] 新增 `app/iam/service/internal/idp/`（顶层采用非泛型 `Adapter` 接口 `AuthURL` + `Exchange` 输出 `*biz.ExternalIdentity`）：
  - 基于 `zitadel/oidc/v3/pkg/client/rp` 实现 `oidcAdapter`（承载 `GENERIC_OIDC` 与 `GOOGLE`，按 `id + etag` 缓存 RP 实例、PKCE S256、`nonce` 校验、内部调用 SDK 泛型 `rp.CodeExchange[*oidc.IDTokenClaims]` + `rp.Userinfo[*oidc.UserInfo]`）。
  - 基于 `rp.NewRelyingPartyOAuth` + `golang.org/x/oauth2/endpoints.GitHub` + `github.com/google/go-github/v93/github` 实现 `githubAdapter`（PKCE S256、`Users.Get` + `Users.ListEmails` 提取已验证主邮箱）。
  - 复用 `zitadel/oidc/v3/pkg/http.CookieHandler` 实现短期加密握手 Cookie 编解码，并在 `internal/idp/http.go` 提供 `idp.RegisterHTTPServer` 注册原生 `302` 跳转与回调路由。
- [x] 新增 `app/iam/service/internal/biz/idp.go` 与 `idp_auth.go`，扩展 `authn_flow.go` 与 `account.go`（全程直接复用 `.pb.go` 消息类型与统一 `biz.ExternalIdentity`，不造冗余 DTO）。
- [x] 新增 `app/iam/service/internal/service/idp.go`（仅挂载 gRPC，保持 `service/` 纯 Proto RPC 转换），更新 `service/authn.go`、`service/account.go` 与 `server/{http,grpc}.go`（挂载 `idp.RegisterHTTPServer`），运行 `just wire`。

### 阶段 4：Admin BFF 连接器管理编排层
- [x] 更新 `app/admin/service/internal/data/idp.go` 接入 `iamidpv1.IdentityProviderServiceClient`（复用既有 `recoverConnTransientFailure`）。
- [x] 新增 `app/admin/service/internal/biz/idp.go` 与 `internal/service/idp.go`（提炼共享 `formatForHumanActor` 与 `service/errors.go`），挂载 HTTP 路由并完成错误码翻译与脱敏测试，运行 `just wire`。

### 阶段 5：IAM Web 联邦登录、一键注册与个人中心安全页升级
- [x] 更新 `app/iam/web/app/login/page.tsx`：渲染已启用外部连接器按钮组（使用 `@icons-pack/react-simple-icons` 的 `SiGoogle` / `SiGithub` + 通用 `AppLogo`）、处理回调错误提示，并支持 `CONFIRM_IDP_LINK` 同邮箱验密确认绑定步骤。
- [x] 更新 `app/iam/web/app/register/page.tsx`：展示开启 `allow_auto_signup` 的外部连接器一键注册入口。
- [x] 更新 `app/iam/web/app/account/security/page.tsx`：新增「第三方登录账号」卡片（展示绑定状态、新增绑定跳转、防锁死解绑提示），密码卡片按 `hasPassword` 自适应「设置初始密码 / 修改当前密码」，删除账户卡片按 `hasPassword` 自适应「密码确认 / 邮箱确认 + 超时重登引导」。

### 阶段 6：Admin Web 外部身份源控制台
- [x] 提炼 `app/admin/web/apps/web-antd/src/utils/cursor-pagination.ts`（及安全图片 URL 校验工具），消除 `users`、`oauth-clients`、`identity-providers` 三处重复分页状态机代码。
- [x] 在 `app/admin/web/apps/web-antd` 同步 `manage_idps` 权限码，新增一级菜单 `身份提供商`（`order: 4`，图标 `lucide:globe-lock`，`审计日志` 顺延 `order: 5`）、`/identity-providers` 路由、API 封装与视图组件（列表筛选、Google / GitHub / 通用 OIDC 三预设新建抽屉 + 实时只读 Callback URL 预览复制、详情编辑与按需更换密钥抽屉、展示 `linked_user_count` 的删除二次确认弹窗）。

### 阶段 7：代码精简自审、全链路测试与文档同步
- [x] **主动代码质量巡检**：逐文件检查确认第三方 SDK 内置能力已充分复用、无多余 `biz` 重复结构体、跨文件私有辅助函数已提炼共用、无接收者/上下文等过度防御 `nil` 判断，并统一三服务（`audit`、`admin`、`iam`）三层文件命名。
- [x] 补充 IAM 数据层、加密/握手单测、模拟 OIDC OP + 模拟 GitHub API 的端到端协议集成测试、无密码账号设密/找回/注销测试、Admin BFF 权限与审计脱敏测试、前后端组件/表单单测。
- [x] 更新 `docs/iam.md` 及 `.trellis/spec/iam/{identity,auth-flows,frontend,authorization}.md`、`.trellis/spec/admin/{backend,frontend}.md`。

---

## 高风险文件与防护措施

| 文件/区域 | 风险点 | 防护措施 |
| --- | --- | --- |
| `app/iam/service/internal/idp/` | 跨站回调被伪造 `state` 或攻击者诱导受害者绑定攻击者外部账号（Login/Link CSRF） | 加密握手 Cookie 内同时绑定随机 `state`、`idp_id`、`intent`（`login` vs `link`）及当前浏览器 SCS `owner_hash` / `login_session_id`，回调核对不一致立即拒绝 |
| `app/iam/service/internal/data/idp_auth.go` | 未验证邮箱或 `PROMPT_PASSWORD` 策略被绕过导致同邮箱账号接管 | 后端统一拒绝 `email_verified != true` 的外部邮箱参与自动注册或关联；`PROMPT_PASSWORD` 未通过本地密码核验前绝不写入 `federated_identities` 或 `IAMLoginSession` |
| `app/iam/service/internal/data/{account,authn,session}.go` | 纯联邦无密码用户执行邮件重置密码、管理员设密或注销账号时报 `NotFound` 卡死 | 升级密码重置与管理员设密事务支持无密码账号新建 `PasswordAuthenticator`；`DeleteAccount` 支持近期认证窗口 + 主邮箱核验，且软删除保留 `federated_identities`、仅 `Expunge` 物理删除 |
| `api/protos/plateau/{iam,admin}/idp/v1/idp.proto` | 上游 `client_secret` 在查询响应或审计 CloudEvents 中泄露 | 请求字段标注 `(servora.redact.v3.value).string = ""`，输出消息不含明文字段（仅输出 `has_client_secret` 与 `client_secret_prefix`），并编写 `service_redact_test.go` 断言 |

## 验证命令

```bash
just openfga-model-test
GOWORK=off just fmt-proto-check
GOWORK=off just gen-check
GOWORK=off just lint
GOWORK=off CGO_ENABLED=0 go build ./...
GOWORK=off IAM_TEST_POSTGRES_DSN=postgres://postgres:postgres@127.0.0.1:5432/iam?sslmode=disable go test -race -count=1 ./app/iam/service/internal/...
GOWORK=off just test
just web::lint
just web::iam::test
pnpm --filter @servora/plateau-utils run test
pnpm --dir app/admin/web exec vitest run --dom apps/web-antd
just web::build
```

## 启动实施前检查

- [x] 用户已明确批准最新规划摘要
- [x] `python3 ./.trellis/scripts/task.py validate 11-28-external-idp` 校验通过
- [x] 用户批准后执行 `python3 ./.trellis/scripts/task.py start 11-28-external-idp` 再修改业务代码
