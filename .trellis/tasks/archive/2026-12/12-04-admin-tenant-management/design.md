# Admin 租户管理模块技术设计

## 1. 架构定位与职责划分

- `app/admin/service` 是面向平台运维人员的管理编排 BFF，不直接访问 `resourcemanager` 数据库或内部包，仅通过公开 gRPC 契约 `plateau.resourcemanager.v1.{OrganizationService,ProjectService,MembershipService}` 进行调用编排。
- 复用 `plateau.resourcemanager.v1` 生成结构体（`Organization`、`Project`、`OrganizationMember`、`ProjectMember`）作为 `Admin` `TenantService` 的输出消息，避免在 `biz` 与 `proto` 层手写重复结构。
- 两层独立鉴权保持不变：
  1. **入口对人鉴权**：浏览器会话（`/v1/admin/*`，SCS Cookie）或人类 Bearer JWT（`/mcp`，`aud == <admin_origin>/mcp`）经 OpenFGA 检查操作者在 `platform:default` 上的 `view_tenants` / `manage_tenants` 关系。
  2. **下游对服务鉴权**：`admin.service` 通过共享 `grpcclient.Dialer` 挂载的 `security/oidc.NewServiceTokenMiddleware` 附带包含 `${RESOURCEMANAGER_PUBLIC_ORIGIN}` 受众的 `client_credentials` 服务 JWT；`resourcemanager.service` 独立校验 `service:admin` 对 `platform:default` 的 `service_read_resourcemanager` / `service_manage_tenants` 关系。

## 2. Proto 契约设计（`proto/plateau/admin/v1/tenant.proto`）

### 2.1 RPC 与安全注解矩阵

| RPC | HTTP 路由 | Authz (`platform:default`) | Audit | MCP Safety | 返回类型 |
| --- | --- | --- | --- | --- | --- |
| `ListOrganizations` | `GET /v1/admin/organizations` | `view_tenants` | `DISABLED` | 默认只读 | `ListOrganizationsResponse` |
| `GetOrganization` | `GET /v1/admin/{name=organizations/*}` | `view_tenants` | `DISABLED` | 默认只读 | `resourcemanager.v1.Organization` |
| `FreezeOrganization` | `POST /v1/admin/{name=organizations/*}:freeze` | `manage_tenants` | `ENABLED` (`RESOURCE`) | `DESTRUCTIVE` | `resourcemanager.v1.Organization` |
| `UnfreezeOrganization` | `POST /v1/admin/{name=organizations/*}:unfreeze` | `manage_tenants` | `ENABLED` (`RESOURCE`) | `IDEMPOTENT` | `resourcemanager.v1.Organization` |
| `ListProjects` | `GET /v1/admin/{parent=organizations/*}/projects` | `view_tenants` | `DISABLED` | 默认只读 | `ListProjectsResponse` |
| `GetProject` | `GET /v1/admin/{name=projects/*}` | `view_tenants` | `DISABLED` | 默认只读 | `resourcemanager.v1.Project` |
| `ListOrganizationMembers` | `GET /v1/admin/{parent=organizations/*}/members` | `view_tenants` | `DISABLED` | 默认只读 | `ListOrganizationMembersResponse` |
| `ListProjectMembers` | `GET /v1/admin/{parent=projects/*}/members` | `view_tenants` | `DISABLED` | 默认只读 | `ListProjectMembersResponse` |

### 2.2 校验与错误码

- `FreezeOrganizationRequest`：
  - `name`：`REQUIRED`，`resource_reference = resourcemanager.plateau.dev/Organization`；
  - `reason`：`OPTIONAL`，`(buf.validate.field).string.max_len = 500`（允许留空，留空即清空 `freeze_reason`）；
  - `etag`：`OPTIONAL`。
- `UnfreezeOrganizationRequest`：`name`（`REQUIRED`）、`etag`（`OPTIONAL`）。
- 列表请求均透传 `page_size`（`0..1000`）、`page_token`、`filter`、`order_by`、`include_total`（以及组织与项目列表的 `show_deleted`），并在注释中完整列出 `snake_case` 过滤与排序字段路径，供 MCP Agent 与 OpenAPI 消费者准确使用。
- `AdminTenantErrorReason`：
  - `ADMIN_TENANT_ERROR_REASON_ORGANIZATION_NOT_FOUND` (`404`)
  - `ADMIN_TENANT_ERROR_REASON_PROJECT_NOT_FOUND` (`404`)
  - `ADMIN_TENANT_ERROR_REASON_INVALID_STATE` (`409`)
  - `ADMIN_TENANT_ERROR_REASON_ETAG_MISMATCH` (`409`)
  - `ADMIN_TENANT_ERROR_REASON_DOWNSTREAM_UNAVAILABLE` (`503`)

## 3. 后端分层设计（`app/admin/service`）

### 3.1 `internal/data/tenant.go`

- 定义 `const resourceManagerServiceName = "resourcemanager.service"`。
- `NewTenantRepo(data *Data) (biz.TenantRepo, error)`：通过 `data.grpcDialer.Dial(context.Background(), resourceManagerServiceName)` 获取单条 gRPC `ClientConn`，构建 `orgs`、`projects`、`members` 三个生成的 gRPC client。
- 直接透传各请求与响应至 `resourcemanager.service`，不做二次封装。

### 3.2 `internal/biz/tenant.go` 与 `internal/biz/auth.go`

- `auth.go`：新增 `PermViewTenants = "view_tenants"`、`PermManageTenants = "manage_tenants"`，追加至 `adminPermissionOrder`，确保 `GetSession` 返回最新权限集合。
- `tenant.go`：
  - `TenantRepo` 接口定义 8 个方法，入参/出参直接复用 `resourcemanagerv1` 请求与响应结构体；
  - `TenantUsecase` 封装 8 个编排方法：
    - 规范化 `OrganizationName` / `ProjectName`；
    - `FreezeOrganization` 对 `reason` 执行 `strings.TrimSpace`，按 UTF-8 rune 长度校验不超过 500 字符（超过返回 `ErrInvalidTenantReason` -> 400）；
    - 不拦截 `PERSONAL` 组织冻结，保持与下游状态机一致。

### 3.3 `internal/service/tenant.go`

- 实现 `adminv1.TenantServiceServer` 与 `adminv1.TenantServiceHTTPServer`。
- 入口先解析规范资源名（`resourcemanagerv1.ParseOrganizationName` / `ParseProjectName`）；在 `FreezeOrganization`、`UnfreezeOrganization` 中调用 `audit.SetResource(ctx, resourcemanagerv1.OrganizationResourceType, name.MustFormat())`。
- 错误映射 `tenantError(ctx, err)` 统一使用 `terrors.Map`：
  - 保留 `ctx` 取消/超时（`499`/`504`）与下游 `400` 诊断（如无效 AIP-160 filter、非法 `page_token`、超长 `reason`）；
  - 映射 `resourcemanagerv1.IsOrganizationErrorReasonNotFound` / `IsProjectErrorReasonOrganizationNotFound` / `IsMembershipErrorReasonOrganizationNotFound` -> `ORGANIZATION_NOT_FOUND` (404)；
  - 映射 `IsProjectErrorReasonNotFound` / `IsMembershipErrorReasonProjectNotFound` -> `PROJECT_NOT_FOUND` (404)；
  - 映射 `IsOrganizationErrorReasonInvalidState` -> `INVALID_STATE` (409)；
  - 映射 `IsOrganizationErrorReasonEtagMismatch` -> `ETAG_MISMATCH` (409)；
  - 其余下游凭据、服务权限、网络或 5xx 故障统一隔离为 `ADMIN_TENANT_ERROR_REASON_DOWNSTREAM_UNAVAILABLE` (503)。

### 3.4 `internal/server/{http,mcp}.go` 与 Wire

- `NewHTTPServer` 注册 `adminv1.RegisterTenantServiceHTTPServer(s, tenantSvc)`；
- `NewMCPServer` 注册 `adminv1.RegisterTenantServiceMCPServer(s, tenantSvc)`，并在 `adminMCPInstructions` 中补充 `organizations/{organization}`、`projects/{project}` 资源名模式及冻结理由选填说明；
- 重新运行 `just service::admin::wire` 更新 `wire_gen.go`。

## 4. 配置与部署同步

- `app/admin/service/configs/local/bootstrap.yaml`：在 `data.client.services` 新增 `resourcemanager.service`（默认 `${RESOURCEMANAGER_GRPC_ENDPOINT:127.0.0.1:10041}`，timeout `5s`）。
- `app/admin/service/configs/docker/bootstrap.yaml`：在 `data.client.services` 新增 `resourcemanager.service`（默认 `${RESOURCEMANAGER_GRPC_ENDPOINT:discovery:///resourcemanager.service}`，timeout `5s`）。
- `deploy/k3s/base/configs/admin-bootstrap.yaml`：在 `data.client.services` 新增 `resourcemanager.service`（默认 `${RESOURCEMANAGER_GRPC_ENDPOINT:resourcemanager-service:10041}`，timeout `5s`）。
- `deploy/compose/docker-compose.prod.yaml`：为 `admin-service` 补充 `depends_on: resourcemanager-service (service_healthy)` 与 `RESOURCEMANAGER_GRPC_ENDPOINT: "${RESOURCEMANAGER_GRPC_ENDPOINT:-discovery:///resourcemanager.service}"`。
- `process-compose.yaml`：为 `admin-service` 补充 `depends_on: resourcemanager-service (process_healthy)`。
- `app/admin/service/cmd/server/config_test.go`：扩展断言校验 `services` 含 `identity.service`、`audit.service` 与 `resourcemanager.service`。

## 5. 前端设计（`app/admin/web/apps/web-antd`）

### 5.1 路由、权限与 API 基础设施

- `src/store/auth.ts`：`ADMIN_PERMISSION_CODES` 新增 `'view_tenants'`、`'manage_tenants'`。
- `src/api/client.ts`：`AdminApi` 新增 `tenants: TenantService`。
- `src/api/errors.ts`：新增 `isAdminTenantErrorReason` 映射分支（`ORGANIZATION_NOT_FOUND`、`PROJECT_NOT_FOUND`、`INVALID_STATE`、`ETAG_MISMATCH`、`DOWNSTREAM_UNAVAILABLE`），并将未命中特定 reason 的通用 404 文案调整为中性“目标资源不存在或状态已变更”。
- `src/router/routes/modules/tenants.ts`：路由 `/tenants`，`meta: { authority: ['view_tenants'], icon: 'lucide:building-2', order: 3, title: $t('page.tenants.title') }`（同步将 `oauth-clients`、`identity-providers`、`audit` 顺序微调为 `4`、`5`、`6`）。
- `src/views/overview/index.vue`：补充 `view_tenants`、`manage_tenants` 权限目录项，并新增「租户管理」快捷入口卡片。

### 5.2 页面模块结构（`src/views/tenants/`）

```text
src/views/tenants/
├── index.vue                                   # 组织列表主页面（正常/回收站视图、筛选、游标分页、操作入口）
├── schemas.ts                                  # 筛选/排序构造器、列定义、状态与角色映射辅助函数
├── user-lookup.ts                              # 按 manage_users 权限批量 OR 反查用户邮箱/姓名的轻量缓存工具
├── components/
│   ├── tenant-detail-drawer.vue                # 组织详情抽屉（基本信息 / 下属项目含项目成员 / 组织成员只读 Tab）
│   └── freeze-organization-modal.vue           # 冻结/解冻治理弹窗（选填原因 + 对外可见性提示 + ETag 提交）
└── __tests__/
    ├── schemas.test.ts
    └── user-lookup.test.ts
```

### 5.3 关键数据流与降级设计

1. **列表查询与已删除视图**：
   - `active` 视图：`showDeleted = false`，可选按 `state = ORGANIZATION_STATE_ACTIVE` 或 `ORGANIZATION_STATE_FROZEN`、`kind`、`display_name`（`filterContains`）、`slug`（`filterContains`）、`organization_id` 组合过滤；
   - `deleted` 视图：`showDeleted = true` 且必带 `delete_time != null`，隐藏 `state` 筛选框，避免误传 `ORGANIZATION_STATE_DELETED` 触发下游 400。
2. **已软删除组织的下属项目查询**：
   - 详情抽屉的「下属项目」Tab 判断 `Boolean(detailOrg.deleteTime)`：若父组织已软删除，自动强制 `showDeleted: true` 并锁定/隐藏切换开关且展示说明提示，规避 `resourcemanager` 在 `show_deleted=false` 下返回 `ORGANIZATION_NOT_FOUND`。
3. **成员与归属者用户信息异步富化（`user-lookup.ts`）**：
   - 仅当 `authStore.hasPermission('manage_users')` 时触发；
   - 提取当前页未缓存的去重 `userId` 列表，按每批最多 50 个（低于 `crud` 64 项 `OR` 限制）调用 `users.ListUsers({ filter: buildFilter(UserFields, { or: ... }), pageSize: batch.length, showDeleted: true })`；
   - 支持 `AbortSignal` 取消过期请求，缓存已查到的用户信息（以 `userId` 为键，驻留页面/抽屉组件生命周期内存，不持久化）；
   - 无权限或请求失败时静默降级展示 `userId` + 复制图标，绝不阻断租户列表或成员表渲染；点击用户链接（仅具备 `manage_users` 时激活）导航至 `/users?userId=<id>`。
4. **项目成员只读巡检**：
   - 在详情抽屉的「下属项目」Tab 中，每一行项目提供「查看成员」按钮与「审计」跳转；点击「查看成员」在项目列表下方或折叠面板/二级区域按需加载 `tenants.ListProjectMembers`（支持按 `ProjectRole` 筛选与游标翻页，共享同一 `user-lookup` 缓存），不阻塞项目列表初次渲染。

## 6. 权衡与回滚策略

- **为何前端按页批量反查而非后端跨服务聚合**：保持 `TenantService` 纯净、零重复 DTO 且仅依赖 `resourcemanager.service`，避免 Identity 服务抖动拖慢或影响租户核心巡检链路；前端按权限优雅降级，满足最小权限原则。
- **为何允许冻结原因留空**：`Organization.freeze_reason` 会随租户查询返回给组织成员，平台运营有时不希望向终端用户披露内部风控细节，允许留空可清空该字段同时保留完整审计记录。
- **回滚策略**：新增模块完全增量、无数据库 Schema 变更（Admin 本地仍仅维护 `http_sessions` 表）；回滚仅需撤销新增文件与 `auth.go` / `bootstrap.yaml` / `router` / `overview` 增量改动，对存量业务无破坏性影响。
