# 项目级机器身份与单一控制面网关对齐

## Goal

作为 PCP（Plateau Cloud Platform）阶段二的首个公共支撑任务，对标 GCP IAM `ServiceAccount` 模型落地租户项目级机器身份（`projects/{project}/serviceAccounts/{service_account}`）、共享认证层 `TenantClaims`（同时接纳自然人 `human` 与租户机器账号 `service_account`，严格拒绝平台内部特权 `service`），一步到位将项目级成员绑定升级为 `Actor` 多角色模型，并将公开云控制面入口统一迁移至 `https://api.<domain>` 与单条 `cloud-api-jwt-policy`。

## Background & Confirmed Facts

- **认证与主体现状（`security/`）**：`security/actor.go` 当前仅定义 `human`、`service`、`anonymous` 三类 `ActorType`；`security/authn/jwt/claims.go` 仅提供 `HumanClaims` 与 `ServiceClaims`；`app/resourcemanager/service/internal/server/http.go` 当前绑定 `jwt.ServerFor[jwt.HumanClaims]`。
- **网关与受众现状（`deploy/k8s/gateway/` & `app/identity/`）**：`resourcemanager` 当前独立暴露于 `https://rm.plateau.localhost`（策略 `rm-jwt-policy`），其所有公开 HTTP 路由已带有正交服务前缀 `/v1/resourcemanager/...`。
- **OpenFGA 与成员模型现状（`manifests/openfga/` & `app/resourcemanager/`）**：`platform.fga` 当前仅声明 `type user` 与 `type service`（已有内部客户端管理关系 `service_manage_clients: [service]`）；`resourcemanager.fga` 中 `project` 角色仅允许 `[user]`；`membership.proto` 的 `ProjectMember` 当前仅支持人类 `user_id` 与单角色枚举。
- **凭据与令牌签发底座（`app/identity/`）**：`identity` 的 `OAuthClientService` 已完整实现动态客户端注册、多密钥常量时间比对轮换、启停级联吊销活跃令牌及永久删除，仅需最小化扩展机器账号 `actor_type` 与 `subject_id` 即可直接复用。

## Requirements

1. **三主体正交认证模型（`security/`）**
   - 新增 `security.ActorTypeServiceAccount = "service_account"`。
   - 新增 `jwt.TenantClaims`：仅接受 `token_use="access"` 且 `actor_type` 为 `human` 或 `service_account` 的访问令牌并还原对应 `security.Actor`；拒绝 `actor_type="service"` 内部服务令牌及 ID Token。
   - 扩展 `security/authz/openfga` 主体转换，将 `ActorTypeServiceAccount` 映射为 `service_account:<id>`。

2. **项目级 `ServiceAccount` 与凭据轮换（`identity` + `resourcemanager`）**
   - **严格归属 `Project`**：`ServiceAccount` 仅在具体项目下创建（资源名 `projects/{project}/serviceAccounts/{service_account}`，支持个人组织与团队组织下的项目，创建时必填项目内唯一可读短标识 `account_id`），不挂接顶层 `Organization`。
   - **极简复用 `identity` 凭据引擎**：不在 `identity` 新增表、gRPC 服务或 OpenFGA 关系名；最小化扩展现有 `OAuthClient` 支持 `service_account` 主体类型与关联 `subject_id`（生成的客户端 ID 统一带 `sa_` 前缀，支持 `ListOAuthClients` 过滤），并为 `resourcemanager` 授予现成的 `platform:default#service_manage_clients` 权限调用 `OAuthClientService`。
   - **生命周期与多密钥管理**：支持 `ServiceAccount` 创建、查询、分页筛选列表、更新显示名/描述、显式 `Disable` / `Enable`（返回更新后的 `ServiceAccount`）与**直接永久硬删除**（不做软删除），以及独立子资源 `ServiceAccountKey` 的创建（一次性返回明文 `Secret`）、单条查询、列表与删除；通过 `POST /oauth/token` 签发 `actor_type="service_account"`、`sub=<sa_id>` 的短期 JWT。
   - **父项目、组织状态联动与短期令牌失效语义**：所属 `Organization` 处于 `FROZEN` 时拒绝所有 `ServiceAccount`、密钥及项目绑定的写操作；禁用 `ServiceAccount` 或软删除父 `Project`（`DeleteProject`）时，立即在 `identity` 侧暂停换取新令牌并吊销令牌表状态（`/oauth/introspect` 立即失效，下游无状态 JWKS 资源服务上已签发的短期 JWT 受 `service_access_token_ttl` 自然约束，与 GCP `iam.proto` 短期凭证语义一致；`UndeleteProject` 时恢复原启用状态）；永久硬删除 `ServiceAccount` 时同步清理 OpenFGA 项目角色元组，使下游资源权限校验立即拒绝（`403`）。

3. **统一 `Actor` 多角色项目绑定与 OpenFGA 授权（`resourcemanager` + `manifests/openfga/`）**
   - **默认零权限**：新建 `ServiceAccount` 默认不自动获得任何角色。
   - **升级 `ProjectMember` 契约**：统一使用全仓领域术语 `Actor`（`actor_type` + `actor_id`）及多角色集合 `repeated ProjectRole roles`（当前支持 `ADMIN` / `EDITOR` / `VIEWER`）。对 `human` 保持组织成员校验，对 `service_account` 校验其存在且父项目归属**同一 `Organization`**（支持本父项目及同组织兄弟项目授权，严禁跨组织授权，严禁加入顶层 `Organization` 成员列表）。
   - **OpenFGA 模型扩展**：在 `platform.fga` 新增 `type service_account`，在 `resourcemanager.fga` 将 `project` 的 `admin`/`editor`/`viewer` 扩展为 `[user, service_account]`，并使 `resourcemanager` 业务鉴权与列表过滤对 `human` 和 `service_account` 一致生效（创建组织、个人空间初始化等专属人类操作仍限 `human`）。

4. **单一控制面网关一步到位切换（`deploy/k8s/` & 配置）**
   - 下线 `rm.plateau.*`、`rm-api-route`、`rm-docs-route` 与 `rm-jwt-policy`，切换为环境变量驱动的统一云控制面域名（`CLOUD_API_PUBLIC_ORIGIN` / `CLOUD_API_AUDIENCE`，本地默认 `https://api.plateau.localhost`）与单条 `cloud-api-jwt-policy`。
   - 在统一云 API 域名下转发 `/v1/resourcemanager/*`，并将免认证 OpenAPI 文档隔离暴露于 `/docs/resourcemanager`。

## Acceptance Criteria

- [x] `GOWORK=off just gen-check`、`just openfga-model-validate`、`just openfga-model-test`、`just k8s::validate`、`just lint`、`just api-ts-check` 与 `GOWORK=off go test -race -count=1 ./...` 全部通过。
- [x] 在个人或团队组织的活跃项目下创建 `ServiceAccount` 并生成密钥后，可经 `POST /oauth/token`（`client_credentials`）换取 `actor_type="service_account"`、`sub=<sa_id>`、`aud` 含 `CLOUD_API_AUDIENCE` 的 JWT；未绑定角色时访问受保护资源返回 `403`，在父项目或同组织兄弟项目绑定角色（含单主体多角色）后按角色准确放行，跨组织绑定及加入 `Organization` 成员的请求被拒绝。
- [x] 平台内部服务令牌（`actor_type="service"`）请求公开 HTTP 控制面路由被 `TenantClaims` 拦截拒绝；内部 gRPC 端口继续仅接受 `ServiceClaims`。
- [x] 禁用 `ServiceAccount` 或软删除父 `Project` 后，立即无法通过 `/oauth/token` 换取新令牌且 `/oauth/introspect` 立即报告失效，`UndeleteProject` 后原处于启用状态的 `ServiceAccount` 恢复换票能力；永久删除 `ServiceAccount` 后因凭据销毁且 OpenFGA 项目元组清除，换票与资源访问均立即被拒绝。
- [x] K8s 本地与生产 Overlay 清单完成切换，`https://api.plateau.localhost/v1/resourcemanager/...` 与 `https://api.plateau.localhost/docs/resourcemanager/` 可用，仓库内无残留 `rm.plateau.*` 网关路由或策略。

## Out of Scope

- 前端页面开发（归入紧随其后的阶段二任务 2.2 `Plateau Cloud Console` 初版搭建）。
- 客户端本地 RSA 私钥签名断言（`private_key_jwt`）。
- 子云产品细分项目角色（随阶段三起各云产品上线时经 OpenFGA `extend type project` 按需增量扩充）。
