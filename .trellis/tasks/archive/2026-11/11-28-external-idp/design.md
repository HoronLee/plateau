# 外部 IdP 连接器技术设计

## 1. 架构总览与职责划分

```mermaid
flowchart LR
    subgraph Browser["浏览器"]
        AdminWeb["Admin Web\n(/identity-providers)"]
        IAMAuthUI["IAM Web\n(/login & /register)"]
        IAMSecUI["IAM Web\n(/account/security)"]
    end

    subgraph External["上游外部身份源"]
        OIDCIdP["Google / 企业 OIDC\n(Discovery + JWKS + UserInfo)"]
        GitHubAPI["GitHub OAuth 2.0\n(Authorize + Token + REST v3)"]
    end

    subgraph AdminSvc["Admin Service (BFF)"]
        AdminIdPSvc["service/idp.go\n/v1/admin/identity-providers*\nAuthZ: admin:global#manage_idps"]
    end

    subgraph IAMSvc["IAM Service"]
        IAMIdPGRPC["service/idp.go (gRPC only)\nIdentityProviderService\nAuthZ: iam:global#manage_idps"]
        IAMAuthnHTTP["service/authn.go + idp/http.go\nAuthFlow + ConfirmIdpLink\nGET /v1/iam/authn/idp/{idp}/start|callback"]
        IAMAccountHTTP["service/account.go\nListExternalIdentities / Unlink\nSetPassword / Dual-mode DeleteAccount"]
        ConnectorMod["internal/idp\nzitadel/oidc/rp + x/oauth2 + go-github/v93\nAEAD Secret Cipher + Handshake Cookie"]
        IdPBiz["internal/biz\nIdentityProviderUsecase (idp.go + idp_auth.go)"]
        DataPG["internal/data (PostgreSQL Ent)\nidentity_providers / federated_identities / auth_flows"]
    end

    AdminWeb -- "HTTP JSON" --> AdminIdPSvc
    AdminIdPSvc -- "gRPC (service:admin JWT)" --> IAMIdPGRPC
    IAMIdPGRPC --> IdPBiz --> DataPG
    IAMAuthUI --> IAMAuthnHTTP --> IdPBiz
    IAMSecUI --> IAMAccountHTTP --> IdPBiz
    IAMAuthnHTTP --> ConnectorMod
    ConnectorMod -- "OIDC RP" --> OIDCIdP
    ConnectorMod -- "OAuth2 + go-github" --> GitHubAPI
```

### 模块职责与代码精简原则

- **复用生成类型与跨包工具去重（零冗余 DTO）**：
  - `IdentityProviderUsecase`、`IdentityProviderRepo` 与 Admin BFF 直接传递并投影生成的 `*iamidpv1.IdentityProvider`、`*accountpb.ExternalIdentity`、`*authnpb.ExternalIdentityProvider`；仅在承载严禁出现在 Proto 中的密文/认证材料（如 `clientSecretCiphertext`、握手载荷、`biz.ExternalIdentity`）时定义最小内部结构。
  - 共享辅助函数提炼：后端将 32B 对称密钥文件加载（原 `internal/oidc/op_key.go` 的 `LoadCryptoKey`）与安全 URL 校验抽取至 `biz` 共用，数据层提炼通用枚举/指针映射器 `data/mapper.go`；Admin Web 将 `users/schemas.ts` 与 `oauth-clients/schemas.ts` 已重复的游标分页状态机（`CursorPaginationState` 等）与安全图片 URL 归一化提炼至 `app/admin/web/apps/web-antd/src/utils/` 供三页复用；严禁无意义判空或测试专用私有方法。
- **外层非泛型 `Adapter` 接口 + 内层 SDK 泛型调用（`app/iam/service/internal/idp/`，对标 `zitadel/zitadel` `internal/idp`）**：
  - 由于连接器由数据库动态配置并在运行期按 `idp_id` 异构路由与缓存（`map[string]cachedAdapter`），顶层定义极简**非泛型接口 `Adapter`**（仅 `AuthURL(state, nonce, codeVerifier string) string` 与 `Exchange(ctx context.Context, code, nonce, codeVerifier string) (*biz.ExternalIdentity, error)` 两个方法），统一使用 `biz.ExternalIdentity`，避免顶层泛型导致的异构容器类型擦除套娃与双名割裂。
  - `oidc_adapter.go`（同时承载 `GENERIC_OIDC` 与预设 `issuer` 的 `GOOGLE`）：内部调用 `rp.NewRelyingPartyOIDC`、`rp.AuthURL` 及 SDK 泛型函数 `rp.CodeExchange[*oidc.IDTokenClaims]`、`rp.Userinfo[*oidc.UserInfo]`，不手写 Discovery、JWKS 解析或 JWT 验签逻辑。
  - `github_adapter.go`（承载 `GITHUB`）：内部调用 `rp.NewRelyingPartyOAuth`（配 `endpoints.GitHub` 与 `rp.WithCodeChallenge`）+ `github.com/google/go-github/v93/github` 的 `github.NewClient`（`github.WithHTTPClient` + `github.WithAuthToken`）调用 `Users.Get` 与 `Users.ListEmails`，不手写 GitHub HTTP URL 或响应 JSON 结构体。
  - `biz/secret_aead.go` + `idp/handshake.go` + `idp/http.go`：基于 IAM 32B 对称主密钥经 Go 1.27 标准库 `crypto/hkdf` 派生独立子密钥，分别用于 `client_secret` 的 AES-256-GCM（带 `idp_id` AAD）加解密，以及复用 `zitadel/oidc/v3/pkg/http.CookieHandler` 管理短期加密握手 Cookie；原生 `302` 重定向路由通过 `idp.RegisterHTTPServer(s, handler, auditor)` 在 `server/http.go` 独立注册，保持 `internal/service/` 纯粹为 Proto RPC 转换层。

---

## 2. 数据模型与加密设计

### 2.1 Ent Schema 设计

1. **`IdentityProvider`（表 `identity_providers`）**：
   - `id` (`string`, Immutable)：`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`（留空生成 `idp_` + 16 字符随机串）。
   - `template` (`string`, Immutable)：`generic_oidc` | `google` | `github`。
   - `status` (`string`, Default `active`)：`active` | `disabled`。
   - `display_name` (`string`, NotEmpty)。
   - `description` (`*string`, Optional, Nillable)。
   - `logo_uri` (`*string`, Optional, Nillable)。
   - `issuer` (`*string`, Optional, Nillable)：`generic_oidc` 必填，`google` 固定 `https://accounts.google.com`，`github` 为空。
   - `client_id` (`string`, NotEmpty)。
   - `client_secret_ciphertext` (`[]byte`, NotEmpty, Sensitive)：`nonce(12B) || AES-256-GCM(plaintext, AAD=id)`。
   - `client_secret_prefix` (`string`, NotEmpty)：展示用脱敏前缀（前 4～8 字符掩码）。
   - `scopes` (`JSON []string`)。
   - `allow_auto_signup` (`bool`, Default `true`)。
   - `email_linking_policy` (`string`, Default `prompt_password`)：`prompt_password` | `auto_link_verified_email`。
   - `etag` (`string`, NotEmpty)。
   - `create_time` / `update_time` (`time.Time`)。
   - 索引：`index.Fields("status")`、`index.Fields("template")`、`index.Fields("create_time")`。

2. **`FederatedIdentity`（表 `federated_identities`）**：
   - `id` (`string`, UUIDv7, Immutable)。
   - `user_id` (`string`, NotEmpty, Immutable)。
   - `idp_id` (`string`, NotEmpty, Immutable)。
   - `external_subject` (`string`, NotEmpty, Immutable)。
   - `external_email` (`*string`, Optional, Nillable)。
   - `external_name` (`*string`, Optional, Nillable)。
   - `external_avatar` (`*string`, Optional, Nillable)。
   - `create_time` (`time.Time`, Immutable)。
   - `last_login_time` (`time.Time`)。
   - 唯一索引：`index.Fields("idp_id", "external_subject").Unique()`、`index.Fields("user_id", "idp_id").Unique()`；普通索引：`index.Fields("user_id")`。

3. **`AuthFlow` 扩展（表 `auth_flows`）**：
   - 为支撑 `PROMPT_PASSWORD` 同邮箱冲突时的流内验密确认绑定，在 `auth_flows` 增加可选可空列：
     - `pending_idp_id` (`*string`)
     - `pending_external_subject` (`*string`)
     - `pending_external_email` (`*string`)
     - `pending_external_name` (`*string`)
     - `pending_external_avatar` (`*string`)
   - `AuthFlowState` 新增 `AUTH_FLOW_STATE_CONFIRM_IDP_LINK`，前端直接渲染只读邮箱 + 本地密码确认框 + `pending_idp_link`，避免污染持久在 `users.required_actions` 里的用户级持久必做动作。

---

## 3. 核心交互与安全时序

### 3.1 联邦登录、JIT 注册与同邮箱验密绑定时序

```mermaid
sequenceDiagram
    actor U as 浏览器用户
    participant W as IAM Web (/login or /register)
    participant A as IAM Service (IdP + AuthFlow)
    participant P as 上游 IdP (Google / GitHub / OIDC)
    participant DB as PostgreSQL

    U->>W: 打开 /login/?flow=f1 (或 /register 点第三方注册先建 Flow)
    U->>A: GET /v1/iam/authn/idp/{idp_id}/start?flow=f1
    A->>DB: 校验 Flow 归属(iam_auth_flow_owner)与连接器 ACTIVE
    A-->>U: Set-Cookie __Host-iam_idp_hs (HKDF 加密绑定 flow_id/owner_hash/state/nonce/pkce) + 302 上游授权页
    U->>P: 完成第三方认证与授权
    P-->>U: 302 /v1/iam/authn/idp/{idp_id}/callback?code=...&state=...
    U->>A: GET /v1/iam/authn/idp/{idp_id}/callback
    A->>A: 校验并清除握手 Cookie + 核对当前 SCS owner_hash + state
    A->>P: 官方 SDK 换取 Token (PKCE S256) + 验签 IDToken(nonce) / 拉取 User & Verified Email
    A->>DB: 单事务查询 federated_identities(idp_id, sub)
    alt 已绑定既有活跃用户
        A->>DB: 刷新外部快照 + 空字段回填 + 建 IAMLoginSession(amr=["fed"])
        A-->>U: 轮换 SCS Token + 302 continue_url (/authorize/callback 或 /account/)
    else 未绑定但已验证邮箱命中本地账号 (PROMPT_PASSWORD)
        A->>DB: 写入 AuthFlow pending_idp_* + state=CONFIRM_IDP_LINK + step_expires_time
        A-->>U: 302 /login/?flow=f1
        U->>W: 输入本地密码确认绑定
        W->>A: POST /v1/iam/authn/flows/f1:confirmIdpLink {password}
        A->>DB: 锁用户 + 验密 + 写 federated_identities + 建 IAMLoginSession(amr=["fed","pwd"])
        A-->>U: 200 {state: COMPLETED, continue_url}
    else 未绑定且新邮箱 (allow_auto_signup = true)
        A->>DB: 创建 ACTIVE 无密码 User + 已验证 LoginIdentifier + FederatedIdentity + IAMLoginSession(amr=["fed"])
        A-->>U: 轮换 SCS Token + 302 continue_url
    end
```

### 3.2 已登录个人中心绑定与解绑（`intent=link`）

1. **发起绑定**：在 `/account/security/` 点击「绑定 Google / GitHub」，浏览器导航至 `GET /v1/iam/authn/idp/{idp_id}/start?intent=link`。
2. **会话绑定**：服务端解析当前有效 `IAMLoginSession`（要求账号 `ACTIVE`），检查该 `user_id` 尚未绑定该 `idp_id`，签发加密握手 Cookie（记录 `intent="link"`、`user_id`、`login_session_id`、`state`、`nonce`、`code_verifier`）。
3. **回调落库**：`callback` 校验当前浏览器仍持有同一活跃 `login_session_id`；若 `(idp_id, external_subject)` 已被其他用户占用，重定向回 `/account/security/?link_error=already_linked`；否则写入 `federated_identities`（并对空资料字段非破坏性回填），重定向回 `/account/security/?linked={idp}`。
4. **防锁死解绑**：`DELETE /v1/iam/account/identities/{idp_id}` 在 `lockUser` 事务内检查用户是否存在活跃 `PasswordAuthenticator` 以及当前 `federated_identities` 总数；若 `!hasPassword && count <= 1`，返回 `409 ACCOUNT_ERROR_REASON_LAST_LOGIN_METHOD`。

### 3.3 无密码纯联邦用户的密码补建与注销兼容

1. **个人中心初始设密（`SetPassword`）**：在 `lockUser` 事务内确认用户尚无 `AuthenticatorPassword` 记录，插入 `Authenticator` + `PasswordAuthenticator`（Argon2id 哈希），不撤销当前登录会话。
2. **忘记密码邮件重置（`data/account.go`）**：
   - `passwordResetTokenRepo.Create` 与 `Peek` 移除“必须已存在 `PasswordAuthenticator`”的前置限制；当无本地密码时，`PasswordResetProof.Credential` 允许为空快照。
   - `ConsumeAndReplacePassword` 在事务内：若用户已有 `PasswordAuthenticator` 则按原 CAS 快照校验并替换哈希；若尚无 `PasswordAuthenticator` 则直接新建 `Authenticator` + `PasswordAuthenticator`，轮换 `User.etag` 并撤销旧会话。
3. **管理员设密（`data/authn.go:SetPasswordAndRevokeSessions`）**：若目标用户尚无 `PasswordAuthenticator`，在事务内直接新建 `Authenticator` + `PasswordAuthenticator` 并撤销会话，而非报错 `ErrUserInvalidState`。
4. **注销账号（`DeleteAccount`）**：
   - 若用户存在活跃 `PasswordAuthenticator`：必须提交非空 `current_password` 并验密通过。
   - 若用户无 `PasswordAuthenticator`：校验 `now.Sub(loginSession.AuthTime) <= authFlowStepTTL`（默认 `10m`，超时返回 `403 ACCOUNT_ERROR_REASON_REAUTH_REQUIRED`），且请求提交的规范化 `confirm_email` 与用户主邮箱完全一致，随后在事务内执行软删除并清理会话（软删除保留 `federated_identities` 防止身份抢注并在恢复账号时保留原绑定，`Expunge` 永久擦除时物理删除 `federated_identities`）。

---

## 4. 前端菜单与页面布局约定

### 4.1 IAM Web（Next.js）
- **`/login/` 与 `/register/`**：当存在可用外部连接器时，在 `AuthShell` 顶部展示全宽纵向描边品牌按钮列表（`SiGoogle` / `SiGithub` + 通用 `AppLogo` 回退），中间以 `─── 或使用邮箱登录/注册 ───` 分割线与原邮箱密码表单隔开；无可用连接器时自动隐藏按钮区与分割线。`CONFIRM_IDP_LINK` 状态沿用「修改初始密码」同构卡片（只读展示邮箱与待关联提供商 + 当前密码输入框 + 忘记密码链接 + 验证关联主按钮 + 切换账号/取消登录双列次按钮）。
- **`/account/` 个人中心**：左侧导航维持既有 3 项（`个人信息`、`安全性与登录`、`第三方应用与服务`）不变；`/account/security/` 从上到下依次排布 4 张 `AccountCard`：
  1. `登录密码`（按 `has_password` 自动切换「修改当前密码」与「设置初始密码」）；
  2. `第三方登录账号`（已绑定展示外部账号信息与防锁死解绑按钮，未绑定展示 `ACTIVE` 连接器的关联按钮）；
  3. `会话管理`（退出当前设备登录）；
  4. `危险区域 — 删除账户`（按 `has_password` 自动切换密码确认与近期会话 + 邮箱匹配确认）。

### 4.2 Admin Web（Vben Antd）
- **一级扁平菜单**：新增 `身份提供商`（`Identity Providers`，路径 `/identity-providers`，图标 `lucide:globe-lock`，权限 `manage_idps`，`order: 4`），将 `审计日志` 调整为 `order: 5`。
- **视图与抽屉拆分（`views/identity-providers/`）**：
  - `index.vue` + `schemas.ts`：对齐 `/oauth-clients` 的 `VbenVxeGrid` 筛选栏与游标分页（并将公共游标分页与安全头像 URL 工具提炼至 `src/utils/` 共用）。
  - `create-identity-provider-drawer.vue`：顶部 `Google` / `GitHub` / `通用 OIDC` 三张预设卡片，实时预览只读 Callback URL 供一键复制（留空 `idp_id` 创建成功后打开详情抽屉高亮复制）。
  - `identity-provider-detail-drawer.vue`：顶部固定只读 Callback URL 一键复制框，支持基础信息与策略更新；`client_secret` 默认仅展示脱敏前缀，点击「更换密钥」才纳入 `update_mask`。
  - `delete-identity-provider-modal.vue`：展示 `linked_user_count` 并校验手动输入 `idp_id` 一致后才可确认删除。
