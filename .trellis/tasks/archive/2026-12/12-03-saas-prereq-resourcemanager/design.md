# Design: ResourceManager 多租户底座与全仓 AIP-191 契约统一

## 1. Architecture Overview

本次任务分为两个协同模块：
1. **全仓 AIP-191 契约规整**：将全部 5 个对外业务域统一为 `proto/plateau/<domain>/v1/<resource>.proto` 单包多 `service` 布局，消除 Go/TS 消费者的目录风格分裂。
2. **多租户控制面 `app/resourcemanager/service`**：作为 Plateau SaaS 侧顶层资源目录，负责维护 `Organization -> Project` 两层层级关系、成员绑定与生命周期状态（`ACTIVE` / `FROZEN` / `DELETED`），并将关系同步至 OpenFGA；下游业务服务直接查询 OpenFGA 做权限判定，仅在需要校验元数据/冻结状态时通过内部 gRPC 访问 `resourcemanager`。

```
                     ┌─────────────────────────────────────────┐
  Future Console /   │       app/resourcemanager/service       │
  CLI / Platform Ops │  HTTP :10040 (jwt.HumanClaims)          │
  ──────────────────►│  gRPC :10041 (jwt.ServiceClaims)        │
                     │                                         │
  Downstream Svcs    │  service -> biz -> data (Ent/Postgres)  │
  (admin/vm/devops)  │                 └─► OpenFGA Tuple Sync  │
  ──────────────────►│                 └─► Kafka Audit Emitter │
                     └───────────────┬───────────────┬─────────┘
                                     │               │
                                     ▼               ▼
                           PostgreSQL (rm DB)     OpenFGA
                                              ┌──────────────────┐
                                              │ platform:default │──► blog:default
                                              └────────┬─────────┘
                                                       │ platform
                                                       ▼
                                              ┌──────────────────┐
                                              │ organization:<id>│
                                              └────────┬─────────┘
                                                       │ organization
                                                       ▼
                                              ┌──────────────────┐
                                              │   project:<id>   │
                                              └──────────────────┘
```

与 `identity` 的解耦关系：`resourcemanager` 仅通过 JWKS 验签 `identity` 签发的 Bearer JWT（与其他所有服务一致），不依赖 `identity` 的 gRPC 接口也不共享数据库；`identity` 对 `resourcemanager` 保持零代码与零运行时依赖。

---

## 2. Part A: 全仓 AIP-191 单包与简洁文件名规整

### 2.1 源 Proto 迁移映射

| 领域 | 迁移前 | 迁移后（Package & `go_package`） |
| :--- | :--- | :--- |
| `identity` | `proto/plateau/identity/v1/*_service.proto`（6 文件） | `proto/plateau/identity/v1/{account,authn,idp,oauth_client,session,user}.proto`（`plateau.identity.v1` / `identityv1`，Go 导入路径不变） |
| `admin` | `proto/plateau/admin/{audit,auth,client,idp,user}/v1/*.proto` | `proto/plateau/admin/v1/{audit,auth,client,idp,user}.proto`（`plateau.admin.v1` / `adminv1`） |
| `audit` | `proto/plateau/audit/event/v1/event.proto` | `proto/plateau/audit/v1/event.proto`（`plateau.audit.v1` / `auditv1`） |
| `blog` | `proto/plateau/blog/{attachment,auth,category,comment,link,page,post,profile,site,tag}/v1/*.proto` | `proto/plateau/blog/v1/{attachment,auth,category,comment,link,page,post,profile,site,tag}.proto`（`plateau.blog.v1` / `blogv1`） |
| `resourcemanager` | 新增 | `proto/plateau/resourcemanager/v1/{organization,project,membership}.proto`（`plateau.resourcemanager.v1` / `resourcemanagerv1`） |

### 2.2 消费者与工具链联动影响
- **跨文件 Proto 引用**：
  - `proto/plateau/admin/v1/audit.proto` 改导入 `plateau/audit/v1/event.proto`（引用 `plateau.audit.v1.Event`）。
  - `proto/plateau/blog/v1/` 内部互引改用 `plateau/blog/v1/<file>.proto` 并去掉跨包限定前缀。
- **聚合生成文件**：
  - `admin` 与 `blog` 合并为单包后，`authn_rules.gen.go`、`authz_rules.gen.go`、`audit_rules.gen.go` 各在包根生成唯一一份，覆盖包内全部 service；`server/http.go` 与 `server/grpc.go` 中 `security.WithRulesFuncs(...)` 只需传一次 `adminv1.AuthnRules` / `blogv1.AuthnRules`。
  - `protoc-gen-plateau-mcp` 按文件生成 `*_mcp.pb.go`，方法 `Operation` 同步更新为 `/plateau.admin.v1.<Service>/<Method>`，需同步更新 `app/admin/service`、`cmd/protoc-gen-plateau-mcp/main_test.go` 与相关集成测试中的硬编码 operation 路径。
- **OpenAPI 路径**：
  - `app/admin/service/justfile`：`OPENAPI_PROTO_PATHS := "proto/plateau/admin/v1"`
  - `app/blog/service/justfile`：`OPENAPI_PROTO_PATHS := "proto/plateau/blog/v1"`
  - `app/resourcemanager/service/justfile`：`OPENAPI_PROTO_PATHS := "proto/plateau/resourcemanager/v1"`
- **Web 前端（TS）**：
  - `app/identity/web`：更新 `*.crud` / `*.errors` 伴随导入路径（去掉 `_service`）。
  - `app/admin/web`：更新 `@plateau/api/plateau/admin/*/v1` -> `@plateau/api/plateau/admin/v1`、`@plateau/api/plateau/audit/event/v1` -> `@plateau/api/plateau/audit/v1` 及 `*.errors` 路径。
  - `app/blog/web`：更新 `@plateau/api/plateau/blog/*/v1` -> `@plateau/api/plateau/blog/v1` 及 `*.crud`/`*.errors` 路径。

---

## 3. Part B: OpenFGA 多租户授权模型

### 3.1 `manifests/openfga/platform.fga` 增量扩展
在 `type platform` 下新增 4 个受控关系，保持人类与服务主体严格隔离：
```fga
    define view_tenants: operator
    define manage_tenants: operator
    ...
    define service_read_resourcemanager: [service]
    define service_manage_tenants: [service]
```

### 3.2 新增 `manifests/openfga/resourcemanager.fga`
```fga
module resourcemanager

type organization
  relations
    define platform: [platform]
    define owner: [user]
    define admin: [user] or owner
    define member: [user] or admin

    define platform_viewer: view_tenants from platform
    define can_view: member
    define can_inspect: member or platform_viewer
    define can_manage: admin
    define can_manage_members: admin
    define can_delete: owner
    define can_create_project: admin
    define can_freeze: manage_tenants from platform

type project
  relations
    define organization: [organization]
    define admin: [user] or admin from organization
    define editor: [user] or admin
    define viewer: [user] or editor

    define can_view: viewer
    define can_inspect: viewer or platform_viewer from organization
    define can_edit: editor
    define can_admin: admin
    define can_manage_members: admin
    define can_delete: admin
```

### 3.3 关键安全不变量
1. **客户业务权限与平台元数据巡检分离**：`can_view` / `can_edit` / `can_admin` 严格只授予租户成员；下游业务服务（未来 `vm`/`cluster`/`devops`）只绑定 `project#viewer`/`editor`/`admin`（或 `can_view`/`can_edit`/`can_admin`），平台 `operator`/`super_admin` 永远不会隐式获得客户项目业务数据的读写权。
2. **普通 Org 成员不越权窥探项目**：仅具备 `organization#member` 的用户对下属未显式授权的 `project` 不具备 `can_view` / `can_inspect`，只有 Org `owner`/`admin` 自动继承下属全部项目的 `admin` 权限。
3. **冻结权归平台运营**：`can_freeze` 仅来源于 `manage_tenants from platform`，租户 `owner` 无法自行解冻被冻结组织。
4. **`blog` 与租户树隔离**：`blog:default` 与 `organization:*` 仅共享只读上游 `platform:default`，横向零路径连通。
5. **静态服务元组（`manifests/openfga/tuples/platform-services.yaml`）**：为 `service:admin` 补充 `service_read_resourcemanager` 与 `service_manage_tenants` 于 `platform:default`。

---

## 4. Part C: `plateau.resourcemanager.v1` Proto 契约设计

资源命名遵循 Google Cloud Resource Manager v3（AIP-122）模式：`Organization` 为顶层 `organizations/{organization}`，`Project` 为顶层 `projects/{project}` 并携带不可变 `parent = "organizations/{organization}"`。这样下游服务只需保存单个 `project_id` / `projects/{project}`，OpenFGA 对象键为简洁的 `project:<project_id>`，项目成员资源名为简洁的 `projects/{project}/members/{user}`。

### 4.1 `organization.proto`
- 资源 `Organization`（`type: "resourcemanager.plateau.dev/Organization"`, `pattern: "organizations/{organization}"`）：
  - `name` (`IDENTIFIER`)、`organization_id` (`OUTPUT_ONLY`, UUIDv7)、`slug` (`OPTIONAL`, 全局活跃唯一)、`display_name` (`REQUIRED`)、`description` (`OPTIONAL`)、`kind` (`OUTPUT_ONLY`: `PERSONAL`/`TEAM`)、`state` (`OUTPUT_ONLY`: `ACTIVE`/`FROZEN`/`DELETED`)、`owner_user_id` (`OUTPUT_ONLY`, 仅个人组织填充)、`freeze_reason` (`OUTPUT_ONLY`)、`etag` (`OPTIONAL`)、`create_time`/`update_time`/`delete_time` (`OUTPUT_ONLY`)。
- `OrganizationService` RPCs：
  - `EnsurePersonalOrganization`：`POST /v1/resourcemanager/organizations:ensurePersonal`（仅人类主体）
  - `CreateOrganization`：`POST /v1/resourcemanager/organizations`（仅人类主体，创建 `TEAM` 组织）
  - `GetOrganization`：`GET /v1/resourcemanager/{name=organizations/*}`（人类 `can_inspect` / 服务 `service_read_resourcemanager`）
  - `ListOrganizations`：`GET /v1/resourcemanager/organizations`（支持 AIP-158 分页、AIP-160 确定性 filter/order_by、`show_deleted`；人类基于 OpenFGA `ListAllowed(..., "can_inspect", "organization")` 过滤，服务需 `service_read_resourcemanager`）
  - `UpdateOrganization`：`PATCH /v1/resourcemanager/{organization.name=organizations/*}`（人类 `can_manage`，乐观锁 `etag` + `update_mask`）
  - `DeleteOrganization`：`DELETE /v1/resourcemanager/{name=organizations/*}`（人类 `can_delete`，AIP-164 软删；拒绝 `PERSONAL`、`FROZEN`、存在未删 Project）
  - `UndeleteOrganization`：`POST /v1/resourcemanager/{name=organizations/*}:undelete`（人类 `can_delete`）
  - `FreezeOrganization`：`POST /v1/resourcemanager/{name=organizations/*}:freeze`（人类 `can_freeze` / 服务 `service_manage_tenants`）
  - `UnfreezeOrganization`：`POST /v1/resourcemanager/{name=organizations/*}:unfreeze`（人类 `can_freeze` / 服务 `service_manage_tenants`）

### 4.2 `project.proto`
- 资源 `Project`（`type: "resourcemanager.plateau.dev/Project"`, `pattern: "projects/{project}"`）：
  - `name` (`IDENTIFIER`)、`project_id` (`OUTPUT_ONLY`, UUIDv7)、`parent` (`OUTPUT_ONLY`, `organizations/{organization}`)、`slug` (`OPTIONAL`, 同组织活跃唯一)、`display_name` (`REQUIRED`)、`description` (`OPTIONAL`)、`state` (`OUTPUT_ONLY`: `ACTIVE`/`DELETED`)、`etag` (`OPTIONAL`)、`create_time`/`update_time`/`delete_time` (`OUTPUT_ONLY`)。
- `ProjectService` RPCs：
  - `CreateProject`：`POST /v1/resourcemanager/{parent=organizations/*}/projects`（人类 `organization#can_create_project`，拒绝冻结/已删组织）
  - `GetProject`：`GET /v1/resourcemanager/{name=projects/*}`（人类 `project#can_inspect` / 服务 `service_read_resourcemanager`）
  - `ListProjects`：`GET /v1/resourcemanager/{parent=organizations/*}/projects`（人类先校验 `organization#can_inspect`，再按 `ListAllowed(..., "can_inspect", "project")` 限定可见项目；服务需 `service_read_resourcemanager`）
  - `UpdateProject`：`PATCH /v1/resourcemanager/{project.name=projects/*}`（人类 `project#can_admin`，拒绝冻结组织与已删项目）
  - `DeleteProject`：`DELETE /v1/resourcemanager/{name=projects/*}`（人类 `project#can_delete`，AIP-164 软删，拒绝冻结组织）
  - `UndeleteProject`：`POST /v1/resourcemanager/{name=projects/*}:undelete`（人类 `project#can_delete`，拒绝冻结/已删组织）

### 4.3 `membership.proto`
- 资源 `OrganizationMember`（`pattern: "organizations/{organization}/members/{user}"`）与 `ProjectMember`（`pattern: "projects/{project}/members/{user}"`），使用 `OrganizationRole`（`OWNER`/`ADMIN`/`MEMBER`）与 `ProjectRole`（`ADMIN`/`EDITOR`/`VIEWER`）。
- `MembershipService` RPCs：
  - `ListOrganizationMembers`：`GET /v1/resourcemanager/{parent=organizations/*}/members`
  - `AddOrganizationMember`：`POST /v1/resourcemanager/{parent=organizations/*}/members`
  - `UpdateOrganizationMember`：`PATCH /v1/resourcemanager/{member.name=organizations/*/members/*}`
  - `RemoveOrganizationMember`：`DELETE /v1/resourcemanager/{name=organizations/*/members/*}`
  - `ListProjectMembers`：`GET /v1/resourcemanager/{parent=projects/*}/members`
  - `AddProjectMember`：`POST /v1/resourcemanager/{parent=projects/*}/members`
  - `UpdateProjectMember`：`PATCH /v1/resourcemanager/{member.name=projects/*/members/*}`
  - `RemoveProjectMember`：`DELETE /v1/resourcemanager/{name=projects/*/members/*}`

### 4.4 认证、授权与审计注解矩阵
- 全部 3 个 service 声明 `authn.service_default = {mode: AUTHN_MODE_REQUIRED}` 与 `audit.service_default = {mode: AUDIT_MODE_ENABLED, category: AUDIT_CATEGORY_RESOURCE}`（读接口 `Get*`/`List*` 覆写 `AUDIT_MODE_DISABLED`）。
- 全部 RPC 显式声明 `authz` 注解；路由层在 HTTP 与 gRPC 均装配 `openfga.Server` 中间件防未注解漏配，资源实例级（解析 `organizations/{id}` / `projects/{id}`）与双主体（HTTP `HumanClaims` / gRPC `ServiceClaims`）授权在 `biz` 统一通过共享辅助函数 `authorizeOrganization` / `authorizeProject` 执行，避免规则漏判。

---

## 5. Part D: `app/resourcemanager/service` 内部设计

### 5.1 目录结构与命名（严格遵循 `.trellis/spec/service/backend/layout.md`）
```
app/resourcemanager/service/
├── .air.toml
├── justfile                        # import "../../../just/service.just" + OPENAPI_PROTO_PATHS + ent: gen-ent
├── cmd/server/
│   ├── main.go                     # bootstrap.NewRuntime + Scan + wireApp
│   ├── wire.go                     # wireinject
│   └── wire_gen.go                 # generated
├── configs/
│   ├── local/{bootstrap,resourcemanager,jwt_authn,openfga,kafka,audit_emitter}.yaml
│   └── docker/{bootstrap,resourcemanager,jwt_authn,openfga,kafka,audit_emitter}.yaml
└── internal/
    ├── assets/{assets.go,openapi.yaml}
    ├── conf/{resourcemanager.proto,gen/*.pb*.go}
    ├── server/{server.go,http.go,grpc.go,integration_test.go}
    ├── service/{service.go,organization.go,project.go,membership.go}
    ├── biz/{biz.go,organization.go,project.go,membership.go,*_test.go}
    └── data/
        ├── generate.go
        ├── data.go                 # SQL/Ent/OpenFGA/Kafka + ProviderSet
        ├── authz.go                # OpenFGA 幂等元组同步仓储（原生 Conflict Ignore 选项）
        ├── organization.go         # Ent 仓储 + entcrud.ListFields + crudmapper + ClearHelper
        ├── project.go              # Ent 仓储 + entcrud.ListFields + crudmapper + ClearHelper
        ├── membership.go           # 组织与项目成员事务仓储（含 last-owner 锁与级联清理）
        ├── schema/{organization.go,project.go,organization_member.go,project_member.go}
        └── ent/                    # generated
```

### 5.2 数据库 Schema（Ent + PostgreSQL）
1. **`organizations` (`schema/organization.go`)**：
   - `id` (string UUIDv7, immutable)、`slug` (string, 活跃唯一索引)、`display_name` (string)、`description` (optional nillable)、`kind` (string: `personal`/`team`, immutable)、`state` (string: `active`/`frozen`)、`owner_user_id` (optional nillable, immutable, 活跃唯一索引确保单用户最多 1 个个人组织)、`freeze_reason` (optional nillable)、`etag` (string)、`create_time`、`update_time` + `mixin.SoftDeleteMixin{}`。
   - 注：软删态由 `delete_time != nil` 与 `state` 一致派生（DTO 中 `delete_time != nil` 映射为 `ORGANIZATION_STATE_DELETED`，保留原 `active`/`frozen` 状态以便 `Undelete` 无损恢复）。
2. **`projects` (`schema/project.go`)**：
   - `id` (string UUIDv7, immutable)、`organization_id` (string, immutable, index)、`slug` (string, 同 `organization_id` 活跃唯一)、`display_name` (string)、`description` (optional nillable)、`etag` (string)、`create_time`、`update_time` + `mixin.SoftDeleteMixin{}`。
3. **`organization_members` (`schema/organization_member.go`)**：
   - `id` (string UUIDv7)、`organization_id` (string, immutable)、`user_id` (string, immutable)、`role` (string: `owner`/`admin`/`member`)、`create_time`、`update_time`；唯一索引 `(organization_id, user_id)`，索引 `(user_id)`。
4. **`project_members` (`schema/project_member.go`)**：
   - `id` (string UUIDv7)、`organization_id` (string, immutable, 冗余便于移出组织成员时单查询清理)、`project_id` (string, immutable)、`user_id` (string, immutable)、`role` (string: `admin`/`editor`/`viewer`)、`create_time`、`update_time`；唯一索引 `(project_id, user_id)`，索引 `(organization_id, user_id)`。

### 5.3 关键并发安全与 DB ↔ OpenFGA 一致性机制
- **个人组织幂等初始化（`EnsurePersonalOrganization`）**：
  - 优先查询 `owner_user_id == caller.ID && kind == personal`；未命中时插入组织 + `owner` 成员记录（若并发碰撞唯一约束则回查已存在记录）；无论新建还是复用，均幂等执行 `SyncOrganizationPlatformAndOwner(ctx, platformID, orgID, caller.ID)` 确保 OpenFGA 元组存在。
- **团队组织最后 `owner` 保护**：
  - 在 DB 事务内锁定该组织记录（`ForUpdate`），统计当前 `role == owner` 成员数量，若 `<= 1` 且操作试图降级或移除该 `owner`，直接返回 `FAILED_PRECONDITION`。
- **移出组织成员联动清理项目成员**：
  - 在同一 DB 事务内删除该用户在 `organization_members` 的记录，并查出且删除该用户在该组织下全部 `project_members` 记录，提交后批量从 OpenFGA 删除对应 `organization` 角色元组与所有涉及 `project` 的角色元组。
- **OpenFGA 原生幂等同步与失败回补（`data/authz.go`）**：
  - 直接复用 OpenFGA Go SDK (`v0.8.4`) 内置的 `ClientWriteConflictOptions`（`OnDuplicateWrites: CLIENT_WRITE_REQUEST_ON_DUPLICATE_WRITES_IGNORE`、`OnMissingDeletes: CLIENT_WRITE_REQUEST_ON_MISSING_DELETES_IGNORE`），不再手写「先 Read 再 Diff」样板，避免读写竞态并省掉一次网络往返：
    - 绑定组织/项目结构元组：单次 `Write` 写入 `platform` / `organization` / 初始 `owner`（重复写入自动忽略）；
    - 设置或变更成员角色：因组织角色（`owner`/`admin`/`member`）与项目角色（`admin`/`editor`/`viewer`）均为小而固定的集合，单次 `Write` 原子写入目标角色并删除其余 2 个角色（重复写与缺失删均由 OpenFGA 服务端自动忽略）；
    - 移除成员（含移出组织时联动清理下属项目成员）：单次 `Write` 批量删除对应角色元组（缺失删自动忽略）。
  - 对 `CreateOrganization` / `CreateProject` / 成员增删改，若 DB 提交后 OpenFGA 写入失败，执行尽最大努力的 DB 补偿回滚（或恢复原角色）并返回 `503 Unavailable`（不静默返回成功），避免假成功掩盖权限漂移；调用方重试时因原生冲突忽略选项而完全幂等。
- **软删保留授权元组**：
  - 软删 Organization/Project 时不清除 OpenFGA 元组，保证 `Undelete` 可正常鉴权；业务层拦截所有对已软删资源的常规读写。
- **slug 活跃唯一**：
  - 在 SQLite 测试与 PostgreSQL 生产均通过「删除时不做物理唯一冲突」或显式活跃唯一检查 + PostgreSQL 部分唯一索引保障软删后 slug 语义一致；同时 `Undelete` 前校验目标 slug 未被新活跃资源占用。

### 5.4 Transport 与运行装配
- **HTTP (`:10040`)**：`svrhttp.WithHealthCheck(health.NewHandler())` + `svrhttp.WithAPIDocsData(assets.OpenAPI)` + `jwt.ServerFor[jwt.HumanClaims]` + `openfga.Server` + `audit.Server`，注册 `OrganizationService`、`ProjectService`、`MembershipService` HTTP handlers。
- **gRPC (`:10041`)**：`jwt.ServerFor[jwt.ServiceClaims]` + `openfga.Server` + `audit.Server`，注册 `OrganizationService`、`ProjectService`、`MembershipService` gRPC servers。
- **Consul/Traefik 路由**：本地 `configs/local/bootstrap.yaml` 注册 `Host(\`rm.plateau.localhost\`) && (PathPrefix(\`/v1/\`) || Path(\`/docs\`) || PathPrefix(\`/docs/\`))`，复用已有 `*.plateau.localhost` 本地通配符证书。

---

## 6. Trade-offs & Operational Notes

- **为什么合并存量 `admin`/`blog`/`audit` Proto 一起做**：当前处于 `0.x` 且刚完成 `identity` 的单包改造，一次性统一全部 5 个业务域可避免两套目录风格长期并存；`admin`/`blog` 无任何符号与枚举值冲突，风险可控。
- **为什么暂不引入事务 Outbox 后台守护进程**：MVP 阶段使用「DB 事务 + OpenFGA 原生 Conflict Ignore 幂等写 + 失败补偿回滚」已能覆盖常规故障与并发重试，避免过早引入额外的后台轮询与死信运维复杂度；后续高并发演进时可在 `data/authz.go` 后平滑接入 Outbox。
- **回滚策略**：建议分 3–4 笔独立提交（1. 存量 Proto AIP-191 整理与消费者适配；2. OpenFGA 模型与 `resourcemanager` Proto 契约；3. `app/resourcemanager/service` 实现与测试；4. 部署配置与文档规范同步），每一阶段均可独立编译测试与回滚。
