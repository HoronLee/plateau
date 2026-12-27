# Identity（Plateau Account Center）认证与服务调用

Identity HTTP 提供登录、注销、账户与 OIDC 协议入口；`UserService`、`OAuthClientService` 与 `IdentityProviderService` 管理操作只注册到 gRPC。浏览器使用 SCS Cookie，内部管理调用使用服务访问令牌和 OpenFGA 授权。

## 运行配置

开发与交付分别按 [README](../README.md) 准备根 `.env` 和 `deploy/compose/.env.prod`。Caddy 使用独立主机分流；应用读取各自的 `configs/`，开发默认直连宿主机端口，交付由 Compose 注入服务名。下列变量均为应用侧配置，生产值由 `PROD_*` 派生。

| 配置 | 开发值或用途 |
| --- | --- |
| `IDENTITY_PUBLIC_ORIGIN` | `http://id.framework.localhost`，浏览器入口、OIDC issuer 和令牌校验的共同基准 |
| `ADMIN_PUBLIC_ORIGIN` | `http://admin.framework.localhost`，Vben 和后台 API 同源 |
| `ADMIN_OIDC_REDIRECT_URI` | `http://admin.framework.localhost/v1/admin/auth/callback`，必须与 Identity 注册值一致 |
| `IDENTITY_ADMIN_CLIENT_SECRET` | 静态 `admin` 客户端与 Go Admin 共用，不传给浏览器 |
| `ADMIN_OIDC_COOKIE_SECRET` | Admin 的短期握手 Cookie 密钥，至少 32 字节，不复用客户端密钥 |
| `ADMIN_MCP_RESOURCE_URI` | `http://admin.framework.localhost/mcp`，独立的人类访问令牌受众 |
| `IDENTITY_INTERNAL_ORIGIN` / `IDENTITY_JWKS_URI` | `http://127.0.0.1:20000` / `http://127.0.0.1:20000/keys`。仅供后端访问，不代替公开 issuer |
| `IDENTITY_GRPC_ENDPOINT` / `AUDIT_GRPC_ENDPOINT` | `127.0.0.1:20001` / `127.0.0.1:20011`；交付用 `dns:///identity:20001` 和 `dns:///audit:20011` |
| `IDENTITY_DATABASE_SOURCE` / `ADMIN_DATABASE_SOURCE` | 两个独立 PostgreSQL 库的完整 DSN，各自持有会话表 |

## 浏览器登录与撤销

1. 访问后台受保护页面时，Vben 调用 `GET /v1/admin/access`。无有效会话返回 `401`，前端整页跳转到 `GET /v1/admin/auth/login?return_to=<站内相对路径>`。无访问权为 `403`，依赖故障为 `503`，两者都不循环登录。
2. Go Admin 作为 OIDC 客户端发起授权码流程，使用 S256 PKCE、`state`、`nonce`。回调校验握手、issuer 和令牌，检查当前账号及权限；成功后轮换会话 ID，只在服务端会话中存稳定主体标识。失败时回到 `/login?error=<code>`，等待用户操作。
3. 本机 HTTP 通过 `.env` 设置 `SESSION_COOKIE_SECURE=false`，`IDENTITY_SESSION_COOKIE_NAME=identity_session`、`ADMIN_SESSION_COOKIE_NAME=admin_session`。生产环境不传这三个覆盖项，使用 `Secure` 的 `__Host-identity_session` 和 `__Host-admin_session`。两种环境均为 `HttpOnly`、`SameSite=Lax`、`Path=/`，不设置 `Domain`。Admin 从会话生成 Actor，实时校验账号和权限，浏览器不持有服务令牌。

| 操作 | 实际撤销范围 |
| --- | --- |
| 同源 `POST /v1/admin/auth/logout`（`Content-Type: application/json`，正文 `{}`） | 销毁当前 Admin 会话，接口不重定向。Vben 清理内存并停留在 `/login`，再次主动登录可复用账号中心 SSO。 |
| OIDC `/end_session` | 仅对应客户端的 OAuth 会话，不等同于退出账号中心。 |
| `POST /v1/identity/sessions/current:logout` | 当前浏览器的 Identity 登录及关联令牌会话，不保证其他应用本地会话同时结束。 |

### 双源 OAuth 客户端（`STATIC` 与 `DYNAMIC`）

Identity 同时支持配置文件引导客户端（`source=static`）与管理台在线注册客户端（`source=dynamic`）：

- **静态客户端对账**：[oidc.yaml](../app/identity/service/configs/oidc.yaml) 仅预置 `admin`。`OIDCInitializer` 幂等同步 `source=static`，删除配置时级联撤销相应令牌会话后删除；保留动态客户端，遇到静态/动态 `client_id` 冲突拒绝启动。后台只读展示静态客户端。
- **动态客户端与多密钥轮换**：Go Admin 经 Identity 内部 `OAuthClientService` 管理 `WEB`、`USER_AGENT`（公共客户端，PKCE S256）与 `NATIVE`（支持自定义 Scheme 和 RFC 8252 回环动态端口）应用。动态机密客户端的密钥只在创建时展示，库内仅存摘要与前缀；轮换时先添加新密钥，切换使用者后再撤销旧密钥。
- **第一方免审与第三方授权同意**：`trusted: true` 的第一方应用登录后直接签发授权码；`trusted: false` 的第三方应用在首次授权、请求新增 Scope 或携带 `prompt=consent` 时重定向至 `/consent/?request_id=<id>`，由用户确认后持久化 `oauth_consents` 并支持在个人中心 `/account/applications/` 查看与一键撤销（原子销毁授权同意及该客户端下全部活跃令牌会话）。

### 外部身份提供商连接器（`IdentityProvider`）

Identity 通过内部 `IdentityProviderService` 管理外部 OIDC 与 OAuth 2.0 身份源、联邦登录与账号绑定。浏览器只调用 Admin 同源管理 API。

- **三种内置模板与官方 SDK 驱动**：`GENERIC_OIDC`（标准 OIDC Discovery + JWKS）、`GOOGLE`（固定 `issuer = https://accounts.google.com`）基于 `zitadel/oidc/v3/pkg/client/rp`（PKCE S256 + `nonce`），`GITHUB` 基于 `rp.NewRelyingPartyOAuth`（`endpoints.GitHub` + PKCE S256）与官方 `github.com/google/go-github/v93/github`（`Users.Get` + `Users.ListEmails` 提取已验证主邮箱）。
- **静态加密与安全握手**：上游 `client_secret` 经 `oidc.crypto_key_path` 32 字节主密钥 HKDF 派生子密钥做 AES-256-GCM（绑定 `idp_id` AAD）加密存储，API 只写不回显；浏览器发起 `GET /v1/identity/authn/idp/{idp_id}/start` 与回调 `GET /v1/identity/authn/idp/{idp_id}/callback` 通过短期 HKDF 加密握手 Cookie 绑定 `state`、`nonce`、`code_verifier` 及当前浏览器 SCS `auth_flow_owner` 或登录会话。
- **自动注册、同邮箱关联与无密码账户**：连接器独立控制 `allow_auto_signup`（首次登录自动创建 `ACTIVE` 无密码用户并签发含 `"fed"` 的 `amr`）与 `email_linking_policy`（默认 `PROMPT_PASSWORD` 进入 `CONFIRM_IDP_LINK` 校验一次本地密码后关联，可选 `AUTO_LINK_VERIFIED_EMAIL`）。个人中心 `/account/security/` 支持绑定、防锁死解绑（`LAST_LOGIN_METHOD`）、无密码账户初始 `SetPassword`、邮件找回补建密码以及近期会话 + 邮箱确认注销。

## 账号和密钥初始化

`IDENTITY_BOOTSTRAP_USER_EMAIL` 指定首次用户，创建时要求 `IDENTITY_BOOTSTRAP_USER_PASSWORD`，标记邮箱已验证并要求首次改密。已有记录（包括禁用或软删除）不重置。Identity 不写管理员授权；Go Admin 在 OpenFGA 中没有任何超级管理员时才协调初始资格，已有管理员交接不因重启被撤回。

### OIDC 密钥生成与轮换（`cmd/keygen`）

`app/identity/service/cmd/keygen` 复用 `internal/oidc` 的密钥解析规则，用于生成与校验 RSA-2048 PKCS#8 PEM 签名私钥和 32 字节加密密钥（目录权限 `0700`、文件权限 `0600`，临时文件回读校验后原子替换）：

- **本地初始化**：执行 `just service::identity::keygen`（默认读取 `./configs/` 中的 `oidc.yaml`）。目标密钥文件已存在且合法时幂等跳过，保护当前登录态与未过期令牌；若文件损坏且未传 `-force` 则直接报错退出，拒绝静默覆盖；需要轮换密钥时传入 `just service::identity::keygen -force`。
- **单机交付**：`identity-keygen` 一次性任务在专用卷内生成或校验密钥，Identity 以只读方式挂载。不要把开发密钥打进镜像，不要将强制轮换当作重启步骤；加密密钥还用于保护已保存的外部身份源凭据，应与数据库一起妥善备份。

## 显式授权

授权由 [platform.fga](../manifests/openfga/platform.fga) 定义，统一作用于 `platform:default`：

- **服务**：`service:admin` 按[静态元组](../manifests/openfga/tuples/platform-services.yaml)获得 `service_manage_users`（含读取）、`service_expunge_users`、`service_manage_clients`、`service_manage_idps` 与 `service_read_audit`。注册 OAuth 客户端不等于获得权限。
- **人员**：`operator` 可进入后台、管理用户和查看审计；`super_admin` 还可永久删除用户、管理客户端和身份源。人员与服务主体互不冒充。

OpenFGA 采用三层分离管理：Store（`init`）、授权模型（`init` / `apply`）与平台服务静态关系元组（`sync-tuples`，读取 `manifests/openfga/tuples/platform-services.yaml`）。`openfga-init` 与 `openfga-model-apply` 保持零预设元组以保障集成测试隔离：

```bash
# 开发环境：just dev 已执行此步骤
just openfga-setup

# 修改开发模型后：先验证，再显式应用并同步元组
just openfga-model-validate
just openfga-model-test
just openfga-model-apply
just openfga-tuple-sync
```

更新后重启受影响服务，使其读取新的 `FGA_MODEL_ID`。Just 默认加载根 `.env` 并覆盖同名环境变量；使用独立测试 Store 时，同时指定 `--dotenv-path` 和 `ENV_FILE`，不要向开发或生产 Store 写测试关系：

```bash
test_env=$(mktemp)
bash manifests/scripts/openfga/openfga.sh init --api-url http://127.0.0.1:18080 --store-name identity-test --env-file "$test_env"
just --dotenv-path "$test_env" ENV_FILE="$test_env" openfga-model-apply
```

Identity 与 Admin 在开发和交付中都于启动期执行 Ent `Schema.Create` 建表，再启用自己的 PostgreSQL 会话存储。这不是版本化数据迁移：已有库遇到不兼容的列变更时，应先备份并明确数据迁移方案，不要把删除表或数据卷作为初始化步骤。

## 调用方与接收方

Admin 的 `security/oidc.NewServiceTokenMiddleware` 用 `client_credentials` 取得受众为 `[identity, audit]` 的令牌，并通过 `transport/client/grpc` 调用两个服务。令牌源复用，并发续期合并；业务调用取消会中止当前等待。服务令牌没有 refresh token。

接收方使用 `security/authn/jwt.ServiceClaims` 验证签名、issuer、自己的 audience、时间与 `token_use=access`、`actor_type=service`、`sub=client_id`，再独立执行 OpenFGA 检查。下游凭据、权限或网络故障不能向用户误报为浏览器会话失效。[/mcp](mcp.md) 使用独立的资源令牌和工具授权链，不接受服务令牌或浏览器 Cookie。

## 验证

集成测试使用独立测试数据库 schema 与 OpenFGA Store，不要指向生产环境。`manifests/scripts/ci/setup-integration-env.sh` 等待 OpenFGA 就绪，用临时文件初始化测试模型，并输出 `IDENTITY_TEST_POSTGRES_DSN`、`ADMIN_TEST_POSTGRES_DSN`、`FGA_API_URL` 与 `IDENTITY_TEST_FGA_*`。未提供所需依赖时部分用例会跳过，不代表通过了集成验证。

在开发依赖已启动并使用默认端口和测试凭据时，可在 Bash 子 shell 运行：

```bash
(
  set -e
  vars=$(bash manifests/scripts/ci/setup-integration-env.sh)
  eval "$vars"
  GOWORK=off go test -count=1 ./app/identity/service/internal/server ./app/admin/service/internal/server
)
```

浏览器验证和停止步骤见 [README](../README.md)。
