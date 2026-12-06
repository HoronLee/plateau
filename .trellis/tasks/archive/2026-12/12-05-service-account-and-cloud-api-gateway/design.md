# 技术设计：项目级机器身份与单一控制面网关对齐

## 1. 模块职责与数据流全景

```
Client / CI (sa_<id> + client_secret)
   │  1. POST https://id.<domain>/oauth/token (grant_type=client_credentials)
   ▼
identity.service ──► 校验 OAuthClient(actor_type=service_account, active)
                 ──► 签发短期 JWT: { token_use: "access", actor_type: "service_account", sub: "<sa_id>", client_id: "sa_<sa_id>", aud: ["https://api.<domain>"] }
   │
   │  2. Request https://api.<domain>/v1/resourcemanager/... (Bearer JWT)
   ▼
Envoy Gateway (cloud-api-jwt-policy: 校验 iss & aud="https://api.<domain>")
   │
   ▼
resourcemanager.service (:20030 HTTP)
   ├── jwt.ServerFor[jwt.TenantClaims] ──► 解析 Actor{Type: "service_account", ID: "<sa_id>"}（拒绝 actor_type="service"）
   ├── audit.Server                    ──► 记录 actor_type="service_account", actor_id="<sa_id>", client_id="sa_<sa_id>"
   └── openfga.Server + biz.authorizeActor ──► 检查 OpenFGA tuple (service_account:<sa_id> -> project:<id>)
```

- **职责划分**：
  - `security/`：定义跨服务共享的 `ActorTypeServiceAccount`、`jwt.TenantClaims` 与 OpenFGA `service_account:<id>` 格式化规则。
  - `app/identity/`：保持对 `resourcemanager` 的零业务概念耦合；仅在现有 `OAuthClient` 上最小化支持 `client_credentials` 自定义主体（`service` vs `service_account` + `subject_id`），统一负责哈希密钥存储、常量时间校验、JWT 签发与级联令牌吊销。
  - `app/resourcemanager/`：拥有 `ServiceAccount` 业务资源元数据（项目归属、可读 `account_id`、期望启用态）与升级后的多角色 `ProjectMember`；通过内部 `client_credentials`（`service:resourcemanager`，持有现成的 `platform:default#service_manage_clients`）调用 `identity.v1.OAuthClientService` 编排底层机器凭据与密钥。

---

## 2. 核心契约与数据模型设计

### 2.1 `security/` 共享层
- `security/actor.go`：
  - 新增常量 `ActorTypeServiceAccount ActorType = "service_account"`，`Actor.Valid()` 对 `ActorTypeHuman`、`ActorTypeServiceAccount`、`ActorTypeService` 均要求 `ID != ""`。
- `security/authn/jwt/claims.go`：
  - 新增 `TenantClaims`（内嵌 `AccessClaims`）：`Validate()` 校验 `AccessClaims.Validate()`、`Subject != ""`，且 `ActorType` 只能是 `ActorTypeHuman` 或 `ActorTypeServiceAccount`（对 `ActorTypeService` 显式报错拦截）；`Actor()` 原样返回 `Actor{Type: c.ActorType, ID: c.Subject}`。
- `security/authz/openfga/`：
  - 主体映射函数新增分支：`ActorTypeServiceAccount` $\rightarrow$ `"service_account:" + actor.ID`。

### 2.2 `identity` 最小化扩展（零新表、零新 gRPC Service）
- **Proto 契约（`proto/plateau/identity/v1/oauth_client.proto`）**：
  - 新增枚举 `ClientActorType`：`CLIENT_ACTOR_TYPE_UNSPECIFIED = 0`、`CLIENT_ACTOR_TYPE_SERVICE = 1`（默认，兼容全部既有静态/动态客户端，`subject` 固定等于 `client_id`）、`CLIENT_ACTOR_TYPE_SERVICE_ACCOUNT = 2`（租户机器账号，要求 `allowed_grant_types` 仅含 `client_credentials`、非空 `subject_id` 且禁止配置交互式 `redirect_uris`）。
  - `OAuthClient` 新增字段：
    - `optional ClientActorType actor_type = 21 [(google.api.field_behavior) = IMMUTABLE];`
    - `optional string subject_id = 22 [(google.api.field_behavior) = IMMUTABLE];`
  - `ListOAuthClients` 的 AIP-160 `filter` 增加 `actor_type` 过滤支持（方便超管筛选平台客户端或机器客户端）。
- **持久化与 OIDC 签发（`app/identity/service/internal/`）**：
  - Ent `OAuthClient` 表新增 `actor_type`（默认 `"service"`）与可选 `subject_id` 列；`OAuthAccessToken` 的 `actor_type` 枚举同步支持 `"service_account"`。
  - `internal/oidc/service_token.go`：`serviceTokenRequest` 携带目标 `subject`（当 `actor_type == "service_account"` 时取 `registered.SubjectID`，否则取 `clientID`）与 `actorType`；`GetPrivateClaimsFromRequest` 输出对应的 `"actor_type"`（`"service"` 或 `"service_account"`）；`claims.go` 的 `activeAccessToken` 对 `service` 与 `service_account` 均跳过人类 `OAuthTokenSession` 检查并保留客户端 `ACTIVE` 状态校验（确保禁用或删除 `OAuthClient` 时所有未过期机器令牌立即在内省与刷新路径失效）。

### 2.3 `resourcemanager` 契约与表模型设计
- **新增 `proto/plateau/resourcemanager/v1/service_account.proto`（逐行核对 `googleapis` `google/iam/admin/v1/iam.proto` + 现代 AIP 规范）**：
  - 主资源 `ServiceAccount`：`type: "resourcemanager.plateau.dev/ServiceAccount"`，`pattern: "projects/{project}/serviceAccounts/{service_account}"`。
    - 核心字段：`name`、`service_account_id`（不可变全局唯一 ID，对应 GCP `unique_id` 及 JWT `sub`）、`parent`（`projects/{project}`，修正 GCP v1 早期误用 `name` 的历史遗留）、`account_id`（创建时 `REQUIRED`，项目内唯一可读标识，对齐 GCP `iam.proto` L565）、`oauth2_client_id`（只读，`sa_<service_account_id>`，对齐 GCP `iam.proto` L548）、`display_name`（最长 100 字符）、`description`（最长 256 字符）、`state`（`ACTIVE` / `DISABLED`）、`create_time`、`update_time`（补齐 GCP v1 缺失的时间戳）、`etag`。
    - **不内嵌密钥列表**：严格遵循 `iam.proto` 将 `ServiceAccountKey` 独立建模为子资源的做法，避免 `ListServiceAccounts` 触发跨服务 N+1 查询。
  - 子资源 `ServiceAccountKey`：`type: "resourcemanager.plateau.dev/ServiceAccountKey"`，`pattern: "projects/{project}/serviceAccounts/{service_account}/keys/{key}"`。
    - 核心字段：`name`、`key_id`、`display_name`、`secret_prefix`、`expires_time`、`last_used_time`、`create_time`。
  - RPC 集合：
    - 账号生命周期：`CreateServiceAccount`（新建默认 0 把密钥，向 `identity.RegisterOAuthClient` 传 `skip_initial_secret = true`）、`GetServiceAccount`、`ListServiceAccounts`（纯本地 PostgreSQL 分页筛选）、`UpdateServiceAccount`（遵循 AIP-134）、`DisableServiceAccount` & `EnableServiceAccount`（遵循现代 AIP-136 与仓内 `DisableOAuthClient` / `FreezeOrganization` 一致，返回更新后的 `ServiceAccount` 而非旧式 `Empty`）、`DeleteServiceAccount`。
    - 密钥子资源标准 AIP 方法集：`GetServiceAccountKey`、`ListServiceAccountKeys`、`CreateServiceAccountKey`（返回 `ServiceAccountKey` + 一次性明文 `client_secret`）、`DeleteServiceAccountKey`（在 `identity` 侧对机器账号允许删至 0 把活跃密钥）。
  - 短期无状态令牌失效语义（对齐 `iam.proto` L174 & L230 与仓内无状态 JWKS 验签架构）：
    - 禁用账号或删除单把密钥时，`identity` 立即阻断新令牌换取并在 `/oauth/introspect` 标记令牌失效；下游资源服务采用无状态 JWKS 验签（不逐请求回调 `identity` 查库），已签发的短期访问令牌受 `service_access_token_ttl` 自然过期约束。
    - 永久硬删除 `ServiceAccount` 时同步移除 OpenFGA 全部项目角色元组，下游资源授权检查立即返回 `403`。
  - 权限要求：读操作（`GetServiceAccount` / `ListServiceAccounts` / `ListServiceAccountKeys`）要求项目 `can_inspect`（或内部服务 `service_read_resourcemanager`）；写操作（创建/更新/启停/删除账号与密钥）要求项目 `can_admin` 且所属组织未冻结、父项目处于活跃未软删状态。
- **一步到位重构 `ProjectMember`（`proto/plateau/resourcemanager/v1/membership.proto`）**：
  - 新增枚举 `MemberActorType`：`MEMBER_ACTOR_TYPE_UNSPECIFIED = 0`、`MEMBER_ACTOR_TYPE_HUMAN = 1`、`MEMBER_ACTOR_TYPE_SERVICE_ACCOUNT = 2`。
  - `ProjectMember` 资源模式统一为 `projects/{project}/members/{member}`（其中 `{member}` 路径段采用 URL 安全的确定性复合段 `<type>-<actor_id>`，如 `human-<uid>` / `service_account-<uid>`，不含冒号以免与 AIP 自定义动词 `:verb` 冲突）：
    - `string name`（标识符）
    - `MemberActorType actor_type`（必填、不可变）
    - `string actor_id`（必填、不可变）
    - `repeated ProjectRole roles`（必填、去重非空集合）
    - `create_time`、`update_time`
  - Ent `project_members` 表：唯一约束 `(project_id, actor_type, actor_id)`，`roles` 存规范化有序去重角色切片（JSON 列）。
  - 跨项目/组织校验：
    - `HUMAN`：团队组织项目须先存在于 `organization_members`；个人组织项目仅允许组织所有者本人。
    - `SERVICE_ACCOUNT`：查询本库 `service_accounts` 表（连带父项目），必须存在且其父项目的 `organization_id` 等于当前目标项目的 `organization_id`（允许父项目及同组织任意活跃兄弟项目绑定，拒绝跨组织绑定）。
- **私有配置与内部服务身份**：
  - 为 `app/resourcemanager/service` 增加与 `admin` 一致的 `configs/client.yaml`（配置 `data.client` 超时与 `oidc_client`：`client_id: resourcemanager`），并在 `app/identity/service/configs/oidc.yaml` 预置静态客户端 `resourcemanager`（`allowed_grant_types: [client_credentials]`，`audiences: [identity]`），在静态 OpenFGA 元组中同步 `service:resourcemanager -> service_manage_clients -> platform:default`。

### 2.4 父项目软删联动与跨服务一致性不变量
- **期望态与有效态分离**：
  - `resourcemanager` 的 `service_accounts` 表保存用户设定的期望状态 `state`（`ACTIVE` / `DISABLED`）。
  - 当执行 `DeleteProject`（软删项目）时：查询该项目下所有 `state == ACTIVE` 的 `ServiceAccount`，调用 `identity.DisableOAuthClient` 立即暂停换票并吊销活跃 Token，但**保留** `service_accounts.state = ACTIVE` 不变；若中途某次调用失败则回滚补偿并报 `503`。
  - 当执行 `UndeleteProject`（恢复项目）时：仅对该项目下 `state == ACTIVE` 的 `ServiceAccount` 调用 `identity.EnableOAuthClient` 恢复换票（原本已被用户手动 `DISABLED` 的机器账号保持禁用不变！）。
- **创建与硬删除补偿顺序**：
  - `CreateServiceAccount`：先校验项目权限与 `account_id` 唯一性 $\rightarrow$ 写本库 `service_accounts` $\rightarrow$ 调 `identity.RegisterOAuthClient`（`client_id = "sa_" + uid, skip_initial_secret = true`）；若下游失败则硬删本库新建记录并返回 `503`。
  - `DeleteServiceAccount`：先调 `identity.DeleteOAuthClient` 永久销毁凭据并吊销全部活跃令牌（若 `NOT_FOUND` 幂等视作成功）$\rightarrow$ 单事务删除本库 `service_accounts` 及该账号在同组织所有项目下的 `project_members` 行 $\rightarrow$ 批量清理 OpenFGA 中对应的 `service_account:<uid>` 项目角色元组。

---

## 3. OpenFGA 模型与网关路由设计

### 3.1 OpenFGA 模型（`manifests/openfga/`）
- `platform.fga`：新增顶层类型声明 `type service_account`。
- `resourcemanager.fga`：`project` 的三个角色扩展为：
  ```fga
  define admin: [user, service_account] or admin from organization
  define editor: [user, service_account] or admin
  define viewer: [user, service_account] or editor
  ```
  （`organization` 的 `owner` / `admin` / `member` 保持仅 `[user]`，从模型根源杜绝机器账号混入组织级人类角色）。
- `manifests/openfga/tuples/` + `.fga.yaml` 测试：补充 `service:resourcemanager` 静态元组及 `service_account` 项目级鉴权与跨组织拒绝测试用例。

### 3.2 单一控制面网关（`deploy/k8s/` & `AGENTS.md`）
- 环境变量收敛：将 `RESOURCEMANAGER_PUBLIC_ORIGIN` / `RESOURCEMANAGER_AUDIENCE` 统一替换为 `CLOUD_API_PUBLIC_ORIGIN` / `CLOUD_API_AUDIENCE`（本地默认 `https://api.plateau.localhost`，生产 Overlay 示例 `https://api.example.com`）。
- `app/resourcemanager/service/configs/`：将 HTTP `api_docs.base_path` 设为 `/docs/resourcemanager`（直接复用 Servora `apidocsv1.APIDocs.base_path` 原生路由挂载能力，无需网关复杂路径重写）。
- `deploy/k8s/gateway/`：
  - `httproutes.yaml`：移除 `rm-api-route` 与 `rm-docs-route`；新增 `cloud-api-route`（域名 `api.plateau.localhost`，转发 `/v1/resourcemanager` 至 `resourcemanager-service:20030`）与免认证 `cloud-api-docs-route`（转发 `/docs/resourcemanager` 至 `resourcemanager-service:20030`）。
  - `security-policies.yaml`：移除 `rm-jwt-policy`；新增 `cloud-api-jwt-policy` 绑定 `cloud-api-route`，校验 `audiences: ["https://api.plateau.localhost"]`。
  - 同步更新 `deploy/k8s/overlays/{local,prod}/`、`app/identity/service/configs/oidc.yaml` 与仓库文档中的域名说明。
