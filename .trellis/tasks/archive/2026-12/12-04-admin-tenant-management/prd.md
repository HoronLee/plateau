# Admin 租户管理模块 PRD

## Goal & User Value

在 `app/admin`（后端编排服务、MCP 工具、部署配置与 Vben Admin 前端）对接 `resourcemanager.service` gRPC，为平台运营人员提供统一的多租户治理视图：

- 全平台只读巡检组织（含已软删除组织）、下属项目、组织直属成员与项目直属成员；
- 按需对活跃组织执行冻结与解冻（支持可选填写对外可见的冻结理由、ETag 乐观锁并发校验与完整审计留痕）；
- 同步开放受 OpenFGA 角色过滤保护的 Admin MCP 工具，使 AI 运维助手能够按相同权限体系排查与治理租户；
- 严格恪守平台管理台与租户业务工作台的职责隔离，不向平台管理员常态授予客户业务数据写权限。

## Background & Confirmed Technical Facts

- **OpenFGA 模型与服务元组已就绪**：
  - `manifests/openfga/platform.fga` 已声明平台人类关系 `view_tenants: operator`、`manage_tenants: operator`，以及服务关系 `service_read_resourcemanager: [service]`、`service_manage_tenants: [service]`。
  - `manifests/openfga/tuples/platform-services.yaml` 已向 `service:admin` 授予 `service_read_resourcemanager` 与 `service_manage_tenants`。
- **OAuth2 服务令牌受众已就绪**：
  - `app/identity/service/configs/{local,docker}/oidc.yaml` 已为静态客户端 `admin` 配置三受众 `[identity, audit, ${RESOURCEMANAGER_PUBLIC_ORIGIN}]`；`security/oidc.NewServiceTokenMiddleware` 会自动请求客户端全量受众，因此 `app/admin/service` 的共享 `grpcclient.Dialer` 可直接携带有效服务 JWT 访问 `resourcemanager.service`（`:10041`）。
- **下游 `resourcemanager.service` 行为约束**：
  - `OrganizationService.ListOrganizations`：服务账号全平台可见，支持 `show_deleted`、`include_total`、`page_size`、`page_token`、`filter`（`organization_id`、`slug`、`display_name`、`kind`、`state`、`create_time`、`update_time`、`delete_time`）、`order_by`（默认 `create_time desc`）。存储层 `state` 仅支持 `ORGANIZATION_STATE_ACTIVE` / `ORGANIZATION_STATE_FROZEN`，软删除态由 `delete_time != nil` 派生；查询已软删除组织必须组合 `show_deleted = true` 与 `delete_time != null`，不可在 `filter` 中传 `state = ORGANIZATION_STATE_DELETED`。
  - `OrganizationService.GetOrganization`、`MembershipService.ListOrganizationMembers`、`MembershipService.ListProjectMembers`、`ProjectService.GetProject` 均允许服务账号读取已软删除对象或其成员。
  - `ProjectService.ListProjects` 在 `app/resourcemanager/service/internal/biz/project.go:153` 会使用请求中的 `show_deleted` 检查父组织是否存在，因此查询已软删除组织的下属项目时必须传 `show_deleted = true`。
  - `OrganizationService.FreezeOrganization` / `UnfreezeOrganization` 允许冻结/解冻所有活跃组织（含 `PERSONAL` 与 `TEAM`），`reason` 为可选字段（留空清空 `freeze_reason`，不向组织用户展示具体原因），支持 `etag` 乐观锁校验。
- **Admin 现有前置缺失与联动能力**：
  - `app/admin/service/internal/biz/auth.go` 的 `adminPermissionOrder` 尚缺 `view_tenants` 与 `manage_tenants`。
  - `app/admin/service/configs/{local,docker}/bootstrap.yaml`、`deploy/k3s/base/configs/admin-bootstrap.yaml`、`deploy/compose/docker-compose.prod.yaml`、`process-compose.yaml` 需补充 `resourcemanager.service` 下游端点或启动依赖（`deploy/k3s/base/configmap-env.yaml` 已预置 `RESOURCEMANAGER_GRPC_ENDPOINT`）。
  - `app/admin/web` 已支持 `/users?userId=<id>` 直达用户详情抽屉与 `/audit?resourceName=<name>` 直达资源审计日志；`crud` 与 `@servora/plateau-utils/crud` 原生支持最多 64 项的 `OR` 过滤，`identity.service` 的 `ListUsers` 支持按 `user_id` 过滤与 `show_deleted = true`。

## Resolved Product Decisions

1. **成员与归属者用户信息呈现（D1）**：Admin 后端保持纯透传，直接复用 `resourcemanagerv1` Proto 消息，不在 `TenantService` 中引入 Identity gRPC 跨服务依赖；前端在当前管理员具备 `manage_users` 权限时，复用现有 `users.ListUsers`（按当前页 `user_id` 集合构建 AIP-160 `OR` 过滤且 `show_deleted = true`）异步富化展示邮箱与显示姓名，并支持点击跳转 `/users?userId=<id>`；缺少 `manage_users` 权限或 Identity 暂时不可用时优雅降级展示 `user_id` 与复制按钮。
2. **组织冻结治理规则（D2）**：Admin 侧（HTTP API、MCP 与前端弹窗）冻结组织时**允许冻结理由 `reason` 留空**（去除首尾空白后最长 500 字符；留空即清空 `freeze_reason`，不向该组织用户展示具体原因；填写则保存并可能对组织成员可见）；允许对全部活跃组织（含 `PERSONAL` 与 `TEAM`）执行冻结与解冻，与 `resourcemanager` 状态机保持一致。

## Requirements

### R1. Admin 租户管理公开 Proto 契约与生成产物

- 新增 `proto/plateau/admin/v1/tenant.proto`（同属 AIP-191 单包 `plateau.admin.v1`），定义 `TenantService` 与 `AdminTenantErrorReason`。
- `TenantService` 全量启用 `AUTHN_MODE_REQUIRED` 与 `MCP_MODE_ENABLED`，默认权限为 `platform:default#view_tenants`，默认关闭读接口审计；写操作覆写为 `platform:default#manage_tenants` 且启用 `AUDIT_CATEGORY_RESOURCE` 审计：
  - `ListOrganizations` (`GET /v1/admin/organizations`) — 返回 `repeated plateau.resourcemanager.v1.Organization`、`next_page_token`、`total_size`。
  - `GetOrganization` (`GET /v1/admin/{name=organizations/*}`) — 直接返回 `plateau.resourcemanager.v1.Organization`。
  - `FreezeOrganization` (`POST /v1/admin/{name=organizations/*}:freeze`, `body: "*"`) — 权限 `manage_tenants`，MCP safety `TOOL_SAFETY_DESTRUCTIVE`，接收 `name`、`reason`（可选，最长 500 字符）、`etag`（可选），返回 `plateau.resourcemanager.v1.Organization`。
  - `UnfreezeOrganization` (`POST /v1/admin/{name=organizations/*}:unfreeze`, `body: "*"`) — 权限 `manage_tenants`，MCP safety `TOOL_SAFETY_IDEMPOTENT`，接收 `name`、`etag`（可选），返回 `plateau.resourcemanager.v1.Organization`。
  - `ListProjects` (`GET /v1/admin/{parent=organizations/*}/projects`) — 返回 `repeated plateau.resourcemanager.v1.Project`、`next_page_token`、`total_size`。
  - `GetProject` (`GET /v1/admin/{name=projects/*}`) — 直接返回 `plateau.resourcemanager.v1.Project`。
  - `ListOrganizationMembers` (`GET /v1/admin/{parent=organizations/*}/members`) — 返回 `repeated plateau.resourcemanager.v1.OrganizationMember`、`next_page_token`、`total_size`。
  - `ListProjectMembers` (`GET /v1/admin/{parent=projects/*}/members`) — 返回 `repeated plateau.resourcemanager.v1.ProjectMember`、`next_page_token`、`total_size`。
- 重新运行 `just gen` 与 `just service::admin::openapi`，生成 Go / TypeScript / MCP / Authn / Authz / Audit / OpenAPI 产物。

### R2. Admin 后端编排、会话权限、MCP 与错误处理

- **会话权限**：在 `app/admin/service/internal/biz/auth.go` 补充 `PermViewTenants = "view_tenants"` 与 `PermManageTenants = "manage_tenants"`，纳入 `adminPermissionOrder`，由 `GetSession` 按实时 OpenFGA 状态返回。
- **三层实现**：
  - `internal/data/tenant.go`：通过共享 `data.grpcDialer.Dial(..., "resourcemanager.service")` 复用单条 gRPC 连接，封装 `OrganizationServiceClient`、`ProjectServiceClient`、`MembershipServiceClient` 实现 `biz.TenantRepo`。
  - `internal/biz/tenant.go`：定义 `TenantRepo` 与 `TenantUsecase`，零重复结构体直接复用 `resourcemanagerv1` 消息；`FreezeOrganization` 规范裁剪 `reason` 首尾空白并校验最大长度（500 字符）。
  - `internal/service/tenant.go`：校验规范资源名（`ParseOrganizationName` / `ParseProjectName`）；在 `FreezeOrganization` / `UnfreezeOrganization` 中显式设置 `audit.SetResource(ctx, resourcemanagerv1.OrganizationResourceType, name.MustFormat())`；使用 `terrors.Map` 保留 400 诊断与 499/504 取消超时，精准映射 `ORGANIZATION_NOT_FOUND`、`PROJECT_NOT_FOUND`、`INVALID_STATE`、`ETAG_MISMATCH`，并将其余下游网络/凭据/5xx 故障隔离为 `ADMIN_TENANT_ERROR_REASON_DOWNSTREAM_UNAVAILABLE` (503)。
- **HTTP 与 MCP 注册**：更新 `data.ProviderSet`、`biz.ProviderSet`、`service.ProviderSet`、`server/http.go`、`server/mcp.go`（同步更新 `adminMCPInstructions` 补充 `organizations/{organization}` 与 `projects/{project}` 约定）与 Wire 生成代码。

### R3. 配置与部署编排同步

- 在 `app/admin/service/configs/local/bootstrap.yaml`、`app/admin/service/configs/docker/bootstrap.yaml`、`deploy/k3s/base/configs/admin-bootstrap.yaml` 的 `data.client.services` 中新增 `resourcemanager.service`。
- 在 `process-compose.yaml` 与 `deploy/compose/docker-compose.prod.yaml` 中为 `admin-service` 补充 `resourcemanager-service` 健康依赖及 `RESOURCEMANAGER_GRPC_ENDPOINT` 环境变量。
- 更新 `app/admin/service/cmd/server/config_test.go` 校验 `resourcemanager.service` 配置扫描。

### R4. Admin 前端「租户管理」页面与总览联动

- **权限、API 与错误解析**：
  - `src/store/auth.ts` 补充 `view_tenants`、`manage_tenants`；
  - `src/api/client.ts` 注册 `tenants: createTenantServiceClient(transport)`；
  - `src/api/errors.ts` 新增 `isAdminTenantErrorReason` 错误提示与自动刷新标记（503 保持本地会话）；
  - `src/views/overview/index.vue` 补充两项权限标签与「租户管理」快捷入口卡片；
  - `src/locales/langs/{zh-CN,en-US}/page.json` 与 `src/router/routes/modules/tenants.ts` 新增 `/tenants` 路由（受 `authority: ['view_tenants']` 保护）。
- **组织列表页（`src/views/tenants/index.vue` + `schemas.ts`）**：
  - 使用 `useVbenVxeGrid` 与 `@servora/plateau-utils/crud` 游标分页状态机；
  - 顶部 `Segmented` 区分「正常与冻结组织」（`showDeleted: false`，可按 `ACTIVE` / `FROZEN` 筛选）与「已删除组织（回收站）」（`showDeleted: true` + `delete_time != null`）；
  - 支持按显示名称、Slug、组织类型、状态、组织 ID 与排序方式查询；支持 URL query `?view=deleted` 与 `?organizationId=<id>`；
  - 行内展示组织名称/Slug、类型、状态（冻结态悬停或标签展示冻结原因）、个人组织归属者（按 D1 富化并支持跳用户详情）、时间戳与操作按钮（详情、受 `manage_tenants` 控制的冻结/解冻）。
- **组织详情抽屉（`src/views/tenants/components/tenant-detail-drawer.vue`）**：
  - 顶部状态摘要（冻结态以提示条醒目展示冻结原因或“未设置对外展示原因”）、快捷冻结/解冻按钮（需 `manage_tenants` 且未删除）与「查看组织变更审计」按钮（需 `read_audit`，跳 `/audit?resourceName=organizations/<id>`）；
  - **基本信息 Tab**：完整只读元数据与归属者链接；
  - **下属项目 Tab**：调用 `tenants.ListProjects`，正常/冻结组织支持切换「显示已删除项目」，已软删除组织自动以 `showDeleted: true` 查询并给出说明；支持展开/查看单个项目的直属成员列表（调用 `tenants.ListProjectMembers`）与跳转项目审计（`/audit?resourceName=projects/<id>`）；
  - **组织成员 Tab**：调用 `tenants.ListOrganizationMembers`，支持按角色筛选与游标翻页，按 D1 异步批量反查用户邮箱/姓名并支持点击跳 `/users?userId=<id>`，无 `manage_users` 权限或失败时优雅降级显示 `userId` + 复制按钮。
- **冻结/解冻交互（`src/views/tenants/components/freeze-organization-modal.vue`）**：
  - 冻结弹窗展示目标组织信息（个人组织额外提示影响个人空间），提供**选填**的冻结原因输入框（上限 500 字，明确告知填写内容将保存于组织状态并可能对组织成员可见，留空则不向组织用户展示具体原因），提交携带最新 `etag`；
  - 解冻确认弹窗展示当前冻结原因（如有），携带最新 `etag` 提交；
  - 命中 `ETAG_MISMATCH` / `INVALID_STATE` 时提示并自动刷新详情与列表。

### R5. 测试、规范与 TODO 收尾

- 后端单测与集成测试：覆盖 `biz/tenant_test.go`、`service/tenant_test.go`、`server/mcp_test.go`（含 40 个工具全量校验、`view_tenants` / `manage_tenants` 角色过滤、冻结/解冻审计事件与资源标识验证）及 `server/tenant_integration_test.go`（真实 `admin` HTTP -> 真实 `resourcemanager` gRPC -> OpenFGA 鉴权与冻结解冻全链路）。
- 前端单测：`api/__tests__/errors.test.ts`、`store/__tests__/auth.test.ts`、`views/tenants/__tests__/schemas.test.ts`、`views/tenants/__tests__/user-lookup.test.ts` 与核心组件/页面行为测试。
- 同步更新 `.trellis/spec/admin/{backend,frontend}.md` 并移除 `TODO.md` 中已完成的「租户管理」待办项。

## Out of Scope

- 不向平台管理员常态开放租户写操作（不创建/编辑/软删除/恢复组织或项目，不增删改组织/项目成员角色）。
- 不实现极端合规/应急操作（唯一 Owner 失联恢复、违规 Slug 强制重置、合规强制下架、Break-Glass 临时提权）。
- 不修改 `resourcemanager.service` 既有领域状态机或存储模型。

## Acceptance Criteria

- [x] **AC-1（契约与生成一致性）**：`proto/plateau/admin/v1/tenant.proto` 通过 `just lint-proto`、`just fmt-proto-check`、`just gen` 与 `just api-ts-check`，且 `app/admin/service/internal/assets/openapi.yaml` 包含全部 8 个新端点。
- [x] **AC-2（会话与双层授权）**：`GetSession` 正确下发 `view_tenants` 与 `manage_tenants`；仅有 `view_tenants` 的操作者可调用全部 6 个只读接口但调用 `FreezeOrganization` / `UnfreezeOrganization` 被 OpenFGA 返回 `403`；具备 `manage_tenants` 的操作者可通过 `admin.service` 服务令牌成功调用 `resourcemanager.service` 完成冻结（含留空 `reason` 与非空 `reason`）与解冻。
- [x] **AC-3（错误处理与审计）**：下游 `resourcemanager` 不可达/超时/凭据故障时隔离返回 `503 ADMIN_TENANT_ERROR_REASON_DOWNSTREAM_UNAVAILABLE` 且不破坏会话；`ETAG_MISMATCH` 与 `INVALID_STATE` 精准返回 `409`；`FreezeOrganization` / `UnfreezeOrganization` 产出 `AUDIT_CATEGORY_RESOURCE` 审计事件且携带 `resource_type = resourcemanager.plateau.dev/Organization` 与 `resource_name = organizations/{id}`。
- [x] **AC-4（MCP 工具与权限隔离）**：`/mcp` 暴露 8 个新增 `admin_*` 租户工具（总计 40 个），`tools/list` 按操作者 `view_tenants` / `manage_tenants` 实时过滤，工具执行与拒绝均正确记录审计日志；浏览器会话与 MCP Bearer 令牌隔离不被破坏。
- [x] **AC-5（配置与部署）**：`app/admin/service/cmd/server/config_test.go` 验证 `local` / `docker` 配置均包含 `resourcemanager.service`；`deploy/k3s`、`deploy/compose` 与 `process-compose.yaml` 同步完成。
- [x] **AC-6（前端功能与降级）**：`/tenants` 页面完整实现正常/回收站视图切换、多条件筛选与游标分页、组织详情 3 Tab（含已软删除组织查项目传 `showDeleted: true`、项目下属成员巡检、跳转审计日志）、按 `manage_users` 权限异步反查成员/归属者用户信息及无权限优雅降级、冻结（理由选填且带可见性提示）与解冻弹窗。
- [x] **AC-7（全仓质量门禁）**：`GOWORK=off go test -race -count=1 ./app/admin/...`、`GOWORK=off just lint-go`、`just lint-proto`、`just fmt-proto-check`、`just api-ts-check`、`just web::admin::lint`、`just web::admin::test`、`just web::admin::build` 与 `CGO_ENABLED=0` 构建门禁全部通过。
