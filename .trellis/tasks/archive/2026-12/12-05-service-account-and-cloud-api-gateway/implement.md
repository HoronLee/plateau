# 执行计划：项目级机器身份与单一控制面网关对齐

## 1. 有序实施清单

### 阶段 A：共享安全层、Proto 契约与 OpenFGA 模型
1. **更新 OpenFGA 模型与静态元组（`manifests/openfga/`）**
   - 在 `platform.fga` 增加 `type service_account`；在 `resourcemanager.fga` 将 `project` 的 `admin`/`editor`/`viewer` 扩展为 `[user, service_account]`。
   - 在静态元组配置中增加 `service:resourcemanager` 对 `platform:default` 的 `service_manage_clients` 关系，并在 `.fga.yaml` 补充 `service_account` 单元测试。
   - 验证：`just openfga-model-validate && just openfga-model-test`。
2. **更新公开 Proto 契约并重新生成代码（`proto/` -> `api/gen/`）**
   - `proto/plateau/identity/v1/oauth_client.proto`：新增 `ClientActorType`、`OAuthClient.{actor_type,subject_id}` 与 `RegisterOAuthClientRequest.skip_initial_secret`。
   - `proto/plateau/resourcemanager/v1/membership.proto`：重构 `ProjectMember` 为 `MemberActorType` + `actor_id` + `repeated ProjectRole roles`（路径 `projects/{project}/members/{member}`）。
   - 新增 `proto/plateau/resourcemanager/v1/service_account.proto`：定义 `ServiceAccountService`、`ServiceAccount` 与 `ServiceAccountKey` 完整契约及安全/审计注解，同步更新 `justfile` / `just/registry.just`（若显式枚举了 `OPENAPI_PROTO_PATHS`）。
   - 验证：`GOWORK=off just gen && just fmt-proto-check`。
3. **扩展 `security/` 共享认证与授权包**
   - `security/actor.go`：新增 `ActorTypeServiceAccount` 并更新测试。
   - `security/authn/jwt/claims.go`：新增 `TenantClaims`（接纳 `human` 与 `service_account`，拒绝 `service`）并补齐单测。
   - `security/authz/openfga/`：支持 `ActorTypeServiceAccount` 转换 `service_account:<id>` 并补齐单测。
   - 验证：`GOWORK=off go test -race -count=1 ./security/...`。

### 阶段 B：`identity` 机器凭据扩展
4. **实现 `app/identity/service` 机器主体凭据与签发支持**
   - Ent Schema：在 `oauth_clients` 增加 `actor_type`（默认 `"service"`）与可选 `subject_id` 字段；在 `oauth_access_tokens` 的 `actor_type` 枚举加入 `"service_account"`。
   - 业务与仓储层（`internal/biz/oauth_client.go`、`internal/data/oauth_client.go`）：校验 `CLIENT_ACTOR_TYPE_SERVICE_ACCOUNT` 约束（仅限 `client_credentials`、必填 `subject_id`、无 `redirect_uris`），支持 `skip_initial_secret` 及 `SERVICE_ACCOUNT` 类型删空最后一把握持密钥（允许 0 把活跃密钥），支持 `ListOAuthClients` 按 `actor_type` 过滤。
   - OIDC 协议层（`internal/oidc/service_token.go`、`claims.go`）：根据客户端 `actor_type` 签出 `actor_type="service_account"` 与 `sub=subject_id`，并在令牌活跃校验中统一校验所属客户端 `ACTIVE` 状态。
   - 配置文件（`app/identity/service/configs/oidc.yaml`）：将原 `RESOURCEMANAGER_PUBLIC_ORIGIN` 替换为 `CLOUD_API_PUBLIC_ORIGIN`（默认 `https://api.plateau.localhost`），并新增静态客户端 `resourcemanager`（`client_credentials` -> `audiences: [identity]`）。
   - 验证：`GOWORK=off go test -race -count=1 ./app/identity/service/...` 与 `GOWORK=off just service::identity::lint-go`。

### 阶段 C：`resourcemanager` 项目级 `ServiceAccount` 与多角色绑定
5. **实现 `app/resourcemanager/service` 升级**
   - Ent Schema 与仓储层：新增 `service_accounts` 表（唯一键 `(project_id, account_id)` 及全局唯一 `client_id`）；升级 `project_members` 表为 `(project_id, actor_type, actor_id)` 唯一键与多角色 `roles` 列；更新 `internal/data/authz.go` 支持单主体多角色幂等差异同步及 `service_account:<id>` 元组写入/批量清理。
   - 下游 gRPC 客户端与 Wire 注入：新增 `configs/client.yaml` 与 `internal/data/` 下对 `identityv1.OAuthClientServiceClient` 的薄封装（复用 `securityoidc.NewServiceTokenMiddleware`），运行 `just wire`。
   - 业务与服务层：
     - `server/http.go` 切换为 `jwt.ServerFor[jwt.TenantClaims]`，并将 `configs/` 中 `api_docs.path` 更新为 `/docs/resourcemanager`、JWT 受众对齐 `CLOUD_API_AUDIENCE`。
     - `biz/authz.go`：让 `authorizeActor` 与列表过滤同时支持 `ActorTypeHuman` 与 `ActorTypeServiceAccount`（组织创建与个人空间初始化仍维持 `requireHumanActor`）。
     - `biz/membership.go`：实现 `Actor`（`human` / `service_account`）+ 多角色绑定与同组织归属校验。
     - `biz/service_account.go` & `biz/project.go`：实现 `ServiceAccount` CRUD、启停、永久删除、独立子资源 `ServiceAccountKey`（`ListServiceAccountKeys` / `CreateServiceAccountKey` / `DeleteServiceAccountKey`），以及 `DeleteProject` / `UndeleteProject` 对活跃机器账号换票状态的联动暂停与恢复。
   - 补齐覆盖多主体角色授权、跨组织拒绝、软删联动与内部服务令牌拒绝的集成测试。
   - 验证：`GOWORK=off go test -race -count=1 ./app/resourcemanager/service/...` 与 `GOWORK=off just service::resourcemanager::lint-go`。

### 阶段 D：K8s 单一控制面网关切换、全量门禁与规范沉淀
6. **切换 K8s 网关清单、环境变量与文档**
   - 更新 `deploy/k8s/apps/configmap-env.yaml`、`deploy/k8s/gateway/{httproutes,security-policies}.yaml`、`deploy/k8s/overlays/{local,prod}/`（含 `secrets.yaml` 中 `IDENTITY_RESOURCEMANAGER_CLIENT_SECRET` 注入），彻底移除 `rm.plateau.*`。
   - 检查全仓（如 `app/admin`、`AGENTS.md` 等）对 `RESOURCEMANAGER_PUBLIC_ORIGIN` 或 `rm.plateau.localhost` 的引用并同步对齐为 `CLOUD_API_PUBLIC_ORIGIN` / `api.plateau.localhost`。
   - 巡检跨文件代码，消除任何重复私有辅助函数或无意义判空。
7. **全仓质量门禁与本地集群实测**
   - 执行：`GOWORK=off just gen-check && just openfga-model-validate && just openfga-model-test && just k8s::validate && just api-ts-check && GOWORK=off just lint && GOWORK=off just test`。
   - 在本地 OrbStack 集群应用更新，端到端实测 `ServiceAccount` 创建 $\rightarrow$ 签发密钥 $\rightarrow$ `/oauth/token` 换票 $\rightarrow$ 访问 `https://api.plateau.localhost/v1/resourcemanager/...` 鉴权闭环。
8. **同步 `.trellis/spec/` 规范（Phase 3.3）**
   - 更新 `.trellis/spec/plateau/security/`、`.trellis/spec/identity/` 与 `.trellis/spec/resourcemanager/` 中涉及三主体、`TenantClaims`、`ServiceAccount` 及 `api.plateau.*` 入口的规范描述。

## 2. 风险点与回滚策略
- **跨服务写失败补偿**：`resourcemanager` 创建/删除/联动启停 `ServiceAccount` 跨越自身 PostgreSQL、远程 `identity` gRPC 与 OpenFGA 三处状态；严格按 `design.md §2.4` 顺序执行尽力回滚补偿并返回 `503`，杜绝孤儿凭据或残留权限元组。
- **GitNexus 影响面检查**：修改 `security.Actor`、`jwt`、`OAuthClientUsecase` 与 `MembershipUsecase` 前必须执行 GitNexus `impact` 分析，提交前执行 `detect_changes({scope: "all"})`。
