# 外部 IdP 连接器

## Goal

在 Plateau IAM 建立支持外部身份提供商（Social & Enterprise Identity Providers）联邦登录、账号关联与管理台动态配置的完整闭环，基于官方成熟 SDK（`zitadel/oidc/v3/pkg/client/rp`、`golang.org/x/oauth2/endpoints`、`google/go-github`）接入现有 `AuthFlow` 认证状态机、Google 风格个人中心与 Admin 控制台，使平台自身及所有下游 OAuth 客户端无需各自对接第三方登录即可获得安全、统一的外部身份认证能力。

## Confirmed Decisions

- **D1（协议、内置模板与零造轮子 SDK 选型）**：
  - 对标 Logto / ZITADEL 精简落地三类模板：**标准通用 OIDC 连接器（`GENERIC_OIDC`）+ Google 预设（`GOOGLE`，基于标准 OIDC `https://accounts.google.com`）+ GitHub 专用连接器（`GITHUB`，基于 OAuth 2.0）**；不引入 SAML 2.0 或通用任意 JSON 路径映射引擎。
  - **严禁手写协议流与第三方 REST 客户端（统一采用最新正式版依赖）**：OIDC 与 OAuth 2.0 授权地址组装、PKCE S256、`nonce`、Discovery 与换码统一使用升级至最新正式版的 `github.com/zitadel/oidc/v3`（`v3.53.0`；`v4` 目前仅有 `next` 预发布标签，暂不引入未转正版本）与 `golang.org/x/oauth2`（`v0.38.0`，`endpoints.GitHub`、`oauth2.GenerateVerifier`）；GitHub 用户资料与已验证主邮箱拉取直接调用最新官方 SDK `github.com/google/go-github/v93/github`（`v93.0.0`，`Users.Get`、`Users.ListEmails`）；前端品牌图标使用 `@icons-pack/react-simple-icons`（`^13.16.0`，IAM Web）与内置 `@iconify/json`（Admin Web），不手写品牌 SVG；加密握手 Cookie 能力与 `security/oidc` 共用底层 `httphelper.CookieHandler`。
- **D2（纯动态数据库托管、密钥加密与独立 `manage_idps` 权限）**：
  - 连接器采用纯动态数据库托管（仅通过 Admin 控制台在线创建、编辑、启停与删除，不设 YAML 静态配置双源对账与只读锁）。
  - 上游 `client_secret` 使用 IAM 已挂载的 32 字节对称密钥（`oidc.crypto_key_path`）经 HKDF 派生独立子密钥执行 AES-256-GCM 认证加密落库；API 仅支持写入/替换密钥，响应只返回 `has_client_secret` 与脱敏前缀，全程标记 `servora.redact.v3`。
  - OpenFGA 在 `iam.fga` 新增 `define manage_idps: [service]`（静态元组授予 `service:admin`），在 `admin.fga` 新增 `define manage_idps: admin`。
- **D3（首次外部登录自动注册 JIT 与同邮箱关联策略）**：
  - 首次外部登录（未命中 `federated_identities`）要求上游返回非空且 `email_verified = true` 的邮箱（GitHub 取 `Users.ListEmails` 中 `Verified && Primary` 的邮箱；缺失已验证邮箱时明确拒绝自动注册与邮箱关联）。
  - 每个连接器独立配置：
    - `allow_auto_signup`（布尔开关）：当邮箱在 IAM 不存在时，开启则自动创建 `ACTIVE` 状态用户、写入已验证 `login_identifiers` 并绑定外部身份（JIT Provisioning）；关闭则拒绝未注册外部账号登录。
    - `email_linking_policy`（枚举）：当外部已验证邮箱命中 IAM 已有活跃账号时，默认采用 `PROMPT_PASSWORD`（推进当前 `AuthFlow` 进入流内确认绑定状态，展示只读邮箱并校验一次本地密码后完成绑定与登录；若目标账号无本地密码则提示先使用原方式登录后在个人中心绑定），管理员可对高度受信连接器显式切换为 `AUTO_LINK_VERIFIED_EMAIL`（核实 `email_verified = true` 后自动绑定并完成登录）。
- **D4（纯联邦无密码账号生命周期与个人中心绑定防锁死）**：
  - 新增独立表 `federated_identities`（`(idp_id, external_subject)` 与 `(user_id, idp_id)` 双唯一索引），同一用户在同一连接器下至多绑定 1 个外部身份，同一外部身份全站至多绑定 1 个用户。
  - 个人中心 `/account/security/` 支持查看已绑定第三方账号、已登录态发起绑定新连接器、解绑已有连接器（**防锁死**：若用户无本地密码且当前仅剩 1 条外部绑定，拒绝解绑并返回 `LAST_LOGIN_METHOD`）；`GetProfile` 返回 `has_password`，无密码用户展示「设置登录密码」（无需旧密码直接建立 `PasswordAuthenticator`），有密码用户展示「修改密码」。
  - 无密码纯联邦用户同样支持通过「忘记密码」邮件重置（`RequestPasswordReset` / `ConfirmPasswordReset`）与管理员设密（`SetUserPassword`）补建 `PasswordAuthenticator`。
  - `AccountService.DeleteAccount` 兼容两类账号：有本地密码者保持校验 `current_password`；无本地密码的纯联邦账号要求当前 `IAMLoginSession` 处于近期认证窗口（`now - auth_time <= auth_flow.step_ttl`，默认 10 分钟）且提交匹配的本人主邮箱确认（超时引导重新登录刷新 `auth_time`）。
- **D5（非破坏性资料回填与删除连接器级联策略）**：
  - 外部个人资料（`name`、`nickname`、`picture`）仅在 **首次自动创建用户或本地对应字段为空** 时回填（外部头像 URL 须通过 `https://` 或回环 `http://` 安全校验，不合规时仅跳过头像回填而不阻断登录），后续登录不覆盖用户在个人中心修改过的资料；`federated_identities` 表自身在每次外部登录时刷新外部显示名、邮箱、头像与 `last_login_time`。
  - 禁用连接器（`DISABLED`）立即隐藏前端入口并拒绝新发起的联邦跳转与回调，保留既有绑定记录；物理删除连接器时，Admin 展示当前已绑定人数（`linked_user_count`）并经输入 `idp_id` 二次确认后单事务删除连接器及关联 `federated_identities`（失去唯一外部绑定且无本地密码的用户仍可凭已验证主邮箱走忘记密码流程自助设密恢复登录）。
- **D6（全栈闭环交付、标识回调约定与双页入口）**：
  - 一期完整交付 OpenFGA 模型 + IAM `IdentityProviderService` gRPC + `AuthnService` 联邦登录/回调/流内验密绑定 + `AccountService` 账号绑定/解绑/初始设密/双模注销 + Admin BFF `/v1/admin/identity-providers*` + IAM Web（`/login/`、`/register/`、`/account/security/`）+ Admin Web（`/identity-providers` 控制台）。
  - 创建连接器支持可选语义化 `idp_id` slug（`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`，如 `google`、`github`、`corp-sso`；留空自动生成 `idp_` 前缀随机短 ID，创建后 `IMMUTABLE`，资源名 `identityProviders/{identity_provider}`）；回调 URL 由服务端按 IAM `external_url` 自动派生为只读字段 `{external_url}/v1/iam/authn/idp/{idp_id}/callback` 并提供一键复制。
  - IAM Web `/login/` 展示全部 `ACTIVE` 外部连接器按钮；`/register/` 同步展示开启了 `allow_auto_signup` 的 `ACTIVE` 外部连接器快捷注册入口。

## Industry Reference & Simplification (Logto / Casdoor / ZITADEL 对照与精简)

| 能力维度 | Logto (`Social Connector` / `SSO`) | Casdoor (`Provider`) | ZITADEL (`IDP`) | Plateau 定稿方案 |
| --- | --- | --- | --- | --- |
| 协议与连接器实现 | 30+ 独立插件仓库 + 通用 OIDC / SAML | 70+ 手写 OAuth / SAML / Web3 适配器 | 基于 `zitadel/oidc/rp` 的 OIDC + `go-github` 等官方 SDK | 对齐 ZITADEL 技术栈与 Logto 体验：`GENERIC_OIDC` + `GOOGLE` + `GITHUB`，全部基于官方 SDK 零手写协议轮子 |
| 配置托管方式 | 纯数据库动态托管（管理台配置） | 纯数据库动态托管 | 数据库动态托管（API / 控制台） | 纯动态数据库托管 + `client_secret` AES-256-GCM 静态加密且只进不出 |
| 同邮箱冲突关联 | 默认提示关联确认，可选自动关联已验证邮箱 | 命中邮箱默认直接合并绑定 | 支持手动确认关联或按策略自动关联 | 连接器级 `email_linking_policy`：默认 `PROMPT_PASSWORD` 防接管，受信源可选 `AUTO_LINK_VERIFIED_EMAIL` |
| 外部资料同步 | 默认仅注册时同步（可选每次同步） | 默认每次登录覆盖头像与昵称 | 可配仅创建时或每次更新 | 精简为非破坏性回填：仅首次创建或本地字段为空时写入 `users`，绑定记录每次刷新外部快照 |
| 无密码账号自救与防锁死 | 禁止解绑唯一登录方式；支持后补设密与邮件找回 | 允许解绑导致空凭据风险 | 支持无密码联邦身份与邮件设密恢复 | 强制防锁死拦截（`LAST_LOGIN_METHOD`）+ 个人中心初始设密 + 邮件重置密码兼容无密码账号补建凭据 |

## Confirmed Facts

- **认证流、会话与邮箱约束**：
  - `api/protos/plateau/iam/authn/v1/authn.proto:19-165` 与 `app/iam/service/internal/biz/authn_flow.go`：`AuthFlow` 已托管浏览器归属（`iam_auth_flow_owner`）、下游 OIDC `request_id`、`completed_amr` 与步骤超时（`step_ttl` 默认 `10m`）；`IAMLoginSession` 的 `amr` 数组自动透传至 OIDC ID Token 与刷新令牌（RFC 8176 标准联邦认证方法值为 `"fed"`）。
  - `app/iam/service/internal/biz/session.go:49-80` 与 `app/iam/service/internal/data/oauth.go:45-53`：会话校验与 OIDC 令牌签发均强制要求 `User.Status == active`、`required_actions` 为空且存在已验证主邮箱（`login_identifiers.verified_time != nil`）。
- **网关路由与跨站顶层 `GET` 回调兼容性**：
  - `app/iam/service/configs/local/bootstrap.yaml:51` 与 `manifests/traefik/routes.yaml`：Traefik 已将 `/v1/` 全前缀直转 `iam.service:10000`（`app/iam/web/next.config.ts` 同源 rewrite 一致覆盖 `/v1/iam/:path*`）。
  - `security/session/filter.go:83-89,140-156`：`/v1/iam/` 下的 `GET` 请求被视为安全方法，自动注入 `Cache-Control: no-store`、装载 SCS 会话（顶层跨站 `302 GET` 导航携带 `SameSite=Lax` 的 `__Host-iam_session` Cookie），无需额外修改 Traefik 路由规则。
- **现有密码凭据假设与改造锚点**：
  - `app/iam/service/internal/data/account.go:198-320`（`passwordResetTokenRepo.Create` / `Peek` / `ConsumeAndReplacePassword`）与 `app/iam/service/internal/data/authn.go:217-255`（`credentialRepository.SetPasswordAndRevokeSessions`）当前均调用 `ensureActivePasswordAuthenticator` 或查询既有 `AuthenticatorPassword`，若用户尚无本地密码会返回 `ErrUserNotActive` / `ErrUserInvalidState`，实施时须升级为支持无密码活跃账号创建初始密码认证器。
  - `api/protos/plateau/iam/account/v1/account.proto:61-124`：`GetProfileResponse` 当前仅返回 `User`；`DeleteAccountRequest` 当前必填非空 `current_password`，需扩展支持无密码联邦用户的近期会话 + 邮箱确认模式。
- **对称加密材料与官方 SDK 基础**：
  - 仓库基于 `go 1.27.3`（内置标准库 `crypto/hkdf`），并将 `github.com/zitadel/oidc/v3` 升级至最新正式版 `v3.53.0`、`golang.org/x/oauth2` 升级至 `v0.38.0`，新增最新正式版 `github.com/google/go-github/v93`（`v93.0.0`）及 IAM Web 图标包 `@icons-pack/react-simple-icons`（`^13.16.0`）。
  - `app/iam/service/internal/oidc/op_key.go:98-121` 已实现 32 字节对称密钥文件加载（`LoadCryptoKey`），可直接提炼共享密钥加载能力供 OIDC OP 与外部 IdP 密钥加解密/握手 Cookie 共同消费。

## Requirements

1. **R1（`IdentityProvider` 与 `FederatedIdentity` 存储模型及密钥加密）**：
   - 新增 Ent Schema `IdentityProvider`（表 `identity_providers`）：维护 `id`（不可变 slug 或 `idp_` 短 ID）、`template`（`generic_oidc` | `google` | `github`，不可变）、`status`（`active` | `disabled`）、`display_name`、`description`（可选）、`logo_uri`（可选）、`issuer`（OIDC 必填，GitHub 为空）、`client_id`、`client_secret_ciphertext`（AES-256-GCM 密文，`Sensitive`）、`client_secret_prefix`（脱敏前缀）、`scopes`（JSON `[]string`）、`allow_auto_signup`（`bool`）、`email_linking_policy`（`prompt_password` | `auto_link_verified_email`）、`etag`、`create_time`、`update_time`。
   - 新增 Ent Schema `FederatedIdentity`（表 `federated_identities`）：维护 `id`（UUIDv7）、`user_id`、`idp_id`、`external_subject`、`external_email`（可选）、`external_name`（可选）、`external_avatar`（可选）、`create_time`、`last_login_time`；建立 `(idp_id, external_subject)` 与 `(user_id, idp_id)` 唯一索引；在 `UserRepo.Expunge` 与 `IdentityProviderRepo.Delete` 单事务内同步清理。
   - 基于 IAM 32 字节对称主密钥经 HKDF（独立 info 标签 `plateau/iam/idp/secret-aead-v1`）派生 AES-256-GCM 密钥，每次加密生成随机 12 字节 nonce 并绑定 `idp_id` 作为 AAD（防止跨连接器密文搬运替换攻击）。
2. **R2（IAM `IdentityProviderService` 内部管理契约与 Admin BFF 编排）**：
   - OpenFGA `iam.fga` 新增 `define manage_idps: [service]`（`platform-services.yaml` 授予 `service:admin`），`admin.fga` 新增 `define manage_idps: admin`（补充 `.fga.yaml` 单测）。
   - 新增 `api/protos/plateau/iam/idp/v1/idp.proto`（仅注册到 IAM gRPC，`AUTHN_MODE_REQUIRED` + `iam:global#manage_idps` + `AUDIT_CATEGORY_RESOURCE`），复用 `protoc-gen-plateau-crud` 提供 `CreateIdentityProvider`、`GetIdentityProvider`、`ListIdentityProviders`、`UpdateIdentityProvider`（支持可选更新 `client_secret`；未包含在 `update_mask` 时保留原密文）、`DisableIdentityProvider`、`EnableIdentityProvider`、`DeleteIdentityProvider`；输出资源包含服务端计算的只读 `callback_url` 与 `linked_user_count`。
   - 新增 `api/protos/plateau/admin/idp/v1/idp.proto`（暴露 `/v1/admin/identity-providers` 与 `/v1/admin/{name=identityProviders/*}` HTTP + gRPC，直接复用 `plateau.iam.idp.v1.IdentityProvider` 消息，零重复 DTO）。
3. **R3（基于官方 SDK 的连接器运行时与安全握手）**：
   - 定义精简连接器接口：
     - `GENERIC_OIDC` 与 `GOOGLE`（自动固定 `issuer = "https://accounts.google.com"`，默认 `scopes = ["openid", "profile", "email"]`）统一基于 `zitadel/oidc/v3/pkg/client/rp.NewRelyingPartyOIDC` 实现（按连接器 `id + etag` 缓存活跃 RP 实例并经 `singleflight` 懒加载 Discovery，配置变更或禁用后自动失效），开启 PKCE S256 与 `nonce` 校验，通过 `rp.CodeExchange` 验签 ID Token 并在需要时调 `rp.Userinfo` 补齐标准声明。
     - `GITHUB`（默认 `scopes = ["read:user", "user:email"]`）基于 `rp.NewRelyingPartyOAuth` + `golang.org/x/oauth2/endpoints.GitHub`（开启 `rp.WithPKCE`）完成换码，随后使用 `github.com/google/go-github/v93/github` 调用 `Users.Get(ctx, "")` 与 `Users.ListEmails(ctx, nil)` 提取不可变数字 `ID`（转十进制字符串作为 `external_subject`）、显示名/登录名、头像及已验证主邮箱（优先 `Primary && Verified`，其次首个 `Verified` 邮箱）。
   - 发起跳转与回调统一挂载在 IAM HTTP `/v1/iam/authn/idp/{idp_id}/start`（`GET`，携带 `?flow=<flow_id>` 登录模式或 `?intent=link` 个人中心绑定模式）与 `/v1/iam/authn/idp/{idp_id}/callback`（`GET`）：
     - `start` 校验目标连接器处于 `ACTIVE` 状态、核验当前浏览器 SCS 会话对 `flow_id` 的归属（或 `intent=link` 下的活跃已登录会话），签发短期（默认复用 `auth_flow.step_ttl` 10m）HKDF 加密绑定 Cookie（内含 `idp_id`、`intent`、`flow_id`/`user_id`、`owner_hash`、`state`、`nonce`、`code_verifier`）并 `302` 跳转上游授权地址。
     - `callback` 先消费并核验加密握手 Cookie、`idp_id`、`state` 与当前浏览器 SCS `owner_hash`/会话一致性；若上游返回 `error=access_denied` 等取消错误，优雅跳回 `/login/?flow=<flow_id>&error=idp_cancelled`（或 `/account/security/?error=link_cancelled`）而不污染原 `AuthFlow`。
4. **R4（`AuthFlow` 联邦认证、JIT 自动注册与流内验密确认绑定）**：
   - `AuthFlow` 快照与公开查询接口向 `/login/` 与 `/register/` 返回当前 `ACTIVE` 连接器的公开展示列表（`idp_id`、`display_name`、`template`、`logo_uri`、`allow_auto_signup`）。
   - 外部回调在登录模式（`intent=login`）下按单事务处理身份决议：
     1. **已绑定（命中 `(idp_id, external_subject)`）**：锁定目标 `User`，校验账号非软删除且 `ACTIVE`，刷新 `federated_identities` 快照并对本地空资料字段做非破坏性回填；若无待完成 `required_actions`，消费 `AuthFlow`、轮换 SCS 令牌并建立 `amr=["fed"]` 的 `IAMLoginSession`，重定向至 `continue_url`（`/authorize/callback?id=...` 或 `/account/`）；若有 `required_actions`（如管理员标记的 `UPDATE_PASSWORD`），推进 `AuthFlow` 进入 `REQUIRED_ACTION` 并重定向回 `/login/?flow=<flow_id>`。
     2. **未绑定但邮箱命中已有活跃账号**：要求外部邮箱 `email_verified == true`（否则跳回 `/login/?flow=<flow_id>&error=email_unverified`）。若连接器策略为 `AUTO_LINK_VERIFIED_EMAIL`，校验该用户尚未绑定此 `idp_id` 后直接插入 `federated_identities` 并完成登录；若策略为 `PROMPT_PASSWORD` 且目标用户拥有本地密码，则在 `AuthFlow` 保存待绑定联邦身份摘要与 `step_expires_time`，推进至流内确认绑定状态并跳回 `/login/?flow=<flow_id>`，由用户调用新增 RPC `ConfirmFederationLink(flow_id, password)` 验密成功后在同一事务写入绑定并建立 `amr=["fed", "pwd"]` 的 `IAMLoginSession`（若目标用户本身无本地密码，则返回明确错误提示先使用原已绑定的外部方式登录后前往个人中心添加绑定）。
     3. **未绑定且邮箱不存在**：要求外部邮箱 `email_verified == true` 且连接器 `allow_auto_signup == true`（否则跳回 `/login/?flow=<flow_id>&error=signup_disabled`），在单事务内创建 `ACTIVE` 用户（无 `PasswordAuthenticator`）、写入已验证 `login_identifiers`、写入 `federated_identities`、消费 `AuthFlow` 并建立 `amr=["fed"]` 的 `IAMLoginSession`。
5. **R5（个人中心账号绑定/解绑、无密码账号初始设密与双模注销）**：
   - 扩展 `AccountService`（`api/protos/plateau/iam/account/v1/account.proto`）：
     - `GetProfileResponse` 新增 `bool has_password`；新增 `ListFederatedIdentities`（`GET /v1/iam/account/identities`，返回已绑定外部身份列表与可新增绑定的 `ACTIVE` 连接器列表）与 `UnlinkFederatedIdentity`（`DELETE /v1/iam/account/identities/{idp_id}`，单事务加锁用户：若无活跃本地密码且剩余绑定数 `<= 1` 则返回 409 `LAST_LOGIN_METHOD` 拒绝解绑）。
     - 新增 `SetPassword`（`POST /v1/iam/account/set-password`，仅对尚无本地密码的活跃用户开放，创建 `Authenticator` + `PasswordAuthenticator` 并保持当前登录会话有效；已有密码者调用返回 409 `INVALID_STATE`）。
     - 升级 `DeleteAccount`：有本地密码者校验 `current_password`；无本地密码者校验 `confirm_email` 与本人主邮箱一致且当前 `IAMLoginSession` 满足 `now - auth_time <= auth_flow.step_ttl`（超时返回 403/409 `REAUTH_REQUIRED` 引导重新认证）。
   - 升级 `data/account.go`（密码重置）与 `data/authn.go`（管理员 `SetPasswordAndRevokeSessions`）：当目标活跃用户无 `PasswordAuthenticator` 时自动创建密码认证器记录，确保纯联邦无密码账号可通过忘记密码邮件或管理员设密顺畅补建本地密码。
6. **R6（IAM Web 与 Admin Web 前端体验及审计合规）**：
   - IAM Web：
     - `/login/` 在主认证阶段渲染已启用连接器的品牌按钮（使用 `@icons-pack/react-simple-icons` 的 `SiGoogle` / `SiGithub` + 通用连接器 `AppLogo` 回退），并在进入 `PROMPT_PASSWORD` 联邦绑定确认态时展示「该邮箱已注册，请输入本地密码确认绑定 `<Provider>`」表单（含切换账号与取消按钮）。
     - `/register/` 顶部展示开启了 `allow_auto_signup` 的外部连接器一键注册按钮（点击先建 `AuthFlow` 再跳转 `/v1/iam/authn/idp/{idp_id}/start?flow=...`）。
     - `/account/security/` 新增「第三方登录绑定」卡片（展示已绑定账号头像/名称/邮箱、绑定与解绑按钮，最后唯一登录方式禁用解绑并给出提示），密码卡片按 `has_password` 自动切换「设置登录密码」与「修改密码」，删除账户卡片按 `has_password` 自动切换「输入当前密码」与「输入当前账户邮箱确认（超时提示重新登录）」。
   - Admin Web：
     - 新增 `/identity-providers` 管理页（受 `manage_idps` 权限控制）：列表支持按关键字、模板类型与状态过滤；新建向导提供 Google、GitHub、通用 OIDC 三张场景预设卡片（自动预填默认 Scopes 与推荐策略）；创建成功与详情抽屉醒目展示只读 Callback URL 一键复制；支持编辑配置、轮换替换 `client_secret`、启停切换及展示 `linked_user_count` 的二次确认删除。
   - 审计与脱敏：所有 `client_secret`、密码字段强制标注 `servora.redact.v3`；联邦回调登录、流内确认绑定、个人中心绑定/解绑、初始设密与管理台连接器变更完整输出 CloudEvents 审计记录且零敏感明文泄露。

## Out of Scope

- SAML 2.0、LDAP / Active Directory 及非标准私有小程序协议。
- 上游外部 IdP 的 Access Token / Refresh Token 长期托管与代表用户调用外部业务 API（IAM 仅在登录/绑定瞬时消费用户信息，不落库上游令牌）。
- 上游 IdP 联动单点登出（Upstream Federated Logout）与 SCIM 目录同步。
- 二期多因素认证（TOTP / WebAuthn / Passkey / 恢复码）。

## Acceptance Criteria

- **AC-1（契约、权限与生成物零漂移）**：OpenFGA `manage_idps` 模型测试通过；`plateau.iam.idp.v1`、`plateau.admin.idp.v1` 及扩展后的 `authn.proto`、`account.proto` 通过 `just lint-proto`、`just fmt-proto-check`、`just gen-check`、`just api-ts-check`。
- **AC-2（密钥静态加密与脱敏保护）**：`identity_providers.client_secret_ciphertext` 使用 HKDF + AES-256-GCM（绑定 `idp_id` AAD）加密存储，数据库无明文；篡改密文或跨连接器替换密文解密失败；API 响应与 CloudEvents 审计日志零泄露明文 `client_secret` 或密码。
- **AC-3（三种模板基于官方 SDK 端到端闭环）**：在集成测试中使用模拟 OIDC OP 与模拟 GitHub API 验证 `GENERIC_OIDC`、`GOOGLE`、`GITHUB` 均能通过 PKCE S256 + 加密握手 Cookie 完成授权跳转、回调校验（防跨站 `state` 伪造、防跨浏览器 `owner_hash` 窃取、防 `nonce` 不匹配）并准确提取外部身份与已验证邮箱，成功建立 `amr` 含 `"fed"` 的登录会话并透传至下游 OIDC ID Token。
- **AC-4（JIT 自动注册与双策略邮箱关联）**：
  - 未验证邮箱或缺失邮箱的外部账号被拒绝自动注册/自动关联；`allow_auto_signup=false` 时拒绝新外部用户创建账号。
  - `allow_auto_signup=true` 时新外部用户自动创建 `ACTIVE` 无密码账号并直接完成登录（含续接下游 OIDC 客户端 `/consent/` 或授权码签发）。
  - 外部已验证邮箱命中已有本地密码账号时：`PROMPT_PASSWORD` 策略必须验对本地密码才写入绑定并登录（密码错误保留原 Flow 可重试，绝不越权登录）；`AUTO_LINK_VERIFIED_EMAIL` 策略直接完成绑定并登录。
- **AC-5（个人中心多绑定、防锁死、初始设密与找回）**：
  - 已登录用户可在 `/account/security/` 绑定与解绑外部连接器；尝试用已被其他用户绑定的外部账号绑定当前用户时返回冲突错误（`IDENTITY_ALREADY_LINKED`）；无本地密码且仅剩最后 1 个外部绑定时拒绝解绑（`LAST_LOGIN_METHOD`）。
  - 无本地密码用户可通过 `SetPassword`、忘记密码邮件重置（`RequestPasswordReset` + `ConfirmPasswordReset`）或管理员 `SetUserPassword` 成功建立本地密码，此后即可同时使用邮箱密码与外部 IdP 登录。
  - 无本地密码用户在近期登录窗口内输入匹配邮箱可成功软删除注销账号，超过窗口期拒绝并提示重新认证。
- **AC-6（非破坏性资料同步与连接器删除级联）**：外部登录仅回填本地为空的 `name` / `nickname` / `picture`，不覆盖用户已设置的非空资料；禁用连接器立即阻断新登录与回调；删除连接器准确清理关联 `federated_identities` 且原无密码用户仍可通过密码重置邮件恢复账号。
- **AC-7（前端交互与工程质量门禁）**：IAM Web（`/login/`、`/register/`、`/account/security/`）与 Admin Web（`/identity-providers`）通过类型检查、Lint、单测与生产构建；后端通过 `CGO_ENABLED=0 go build ./...`、`just lint` 与全仓竞态测试（`just test` + PostgreSQL 集成测试）。

## Risks & Deferred Items

- **上游 OIDC Discovery 网络抖动与 SSRF 防护**：管理台配置 `GENERIC_OIDC` 的 `issuer` 时，须复用 `biz.NormalizeOIDCIssuer` 强制要求 `https://`（仅本地回环开发允许 `http://`），且连接器 HTTP Client 固定超时（如 `10s`），不在服务启动期阻塞拉取外部 Discovery。
- **GitHub 隐私邮箱场景**：很多 GitHub 用户在公开资料隐藏了邮箱（`/user` 的 `email` 为 `null`），连接器必须默认请求 `user:email` scope 并通过 `Users.ListEmails` 选取 `Verified` 邮箱，避免误判为无邮箱。
