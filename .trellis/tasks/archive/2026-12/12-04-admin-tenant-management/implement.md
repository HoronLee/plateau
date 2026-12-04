# Admin 租户管理模块实施计划

## Ordered Implementation Checklist

### 阶段 1：Proto 契约与全仓代码生成

- [x] 新增 `proto/plateau/admin/v1/tenant.proto`（定义 `TenantService` 8 个 RPC、`AdminTenantErrorReason` 与请求/响应消息）。
- [x] 执行 `just fmt-proto`、`just lint-proto`、`just gen`、`just service::admin::openapi` 生成 Go / TypeScript / OpenAPI 产物。
- [x] 验证 `just api-ts-check` 与生成一致性通过（`just gen` 全量重建后无其他目录漂移）。

### 阶段 2：Admin 后端编排、会话权限、MCP 与配置

- [x] 更新 `app/admin/service/internal/biz/auth.go`，新增 `PermViewTenants`、`PermManageTenants` 并加入 `adminPermissionOrder`。
- [x] 新增 `app/admin/service/internal/data/tenant.go`，更新 `internal/data/data.go` 的 `ProviderSet`。
- [x] 新增 `app/admin/service/internal/biz/tenant.go`，更新 `internal/biz/biz.go` 的 `ProviderSet`。
- [x] 新增 `app/admin/service/internal/service/tenant.go`，更新 `internal/service/service.go` 的 `ProviderSet`。
- [x] 更新 `app/admin/service/internal/server/http.go` 与 `internal/server/mcp.go`（注册 `TenantService` HTTP/MCP Server 并更新 `adminMCPInstructions`），执行 `just service::admin::wire`。
- [x] 同步配置与部署编排：
  - `app/admin/service/configs/local/bootstrap.yaml`
  - `app/admin/service/configs/docker/bootstrap.yaml`
  - `deploy/k3s/base/configs/admin-bootstrap.yaml`
  - `deploy/compose/docker-compose.prod.yaml`
  - `process-compose.yaml`
- [x] 补充并更新后端测试：
  - `app/admin/service/cmd/server/config_test.go`
  - `app/admin/service/internal/biz/tenant_test.go`
  - `app/admin/service/internal/service/tenant_test.go`
  - `app/admin/service/internal/server/mcp_test.go`（适配 `NewHTTPServer` / `NewMCPServer` 签名，补充 8 个租户工具、角色过滤与冻结审计校验）
  - `app/admin/service/internal/server/integration_test.go` & `audit_integration_test.go`（适配签名并补充会话权限断言）
  - `app/admin/service/internal/server/tenant_integration_test.go`（真实 Admin HTTP + 真实 ResourceManager gRPC + OpenFGA 全链路集成测试）

### 阶段 3：Admin 前端「租户管理」模块（Vben Admin）

- [x] 更新基础层与总览联动：
  - `app/admin/web/apps/web-antd/src/store/auth.ts`
  - `app/admin/web/apps/web-antd/src/api/client.ts`
  - `app/admin/web/apps/web-antd/src/api/errors.ts`
  - `app/admin/web/apps/web-antd/src/locales/langs/zh-CN/page.json`
  - `app/admin/web/apps/web-antd/src/locales/langs/en-US/page.json`
  - `app/admin/web/apps/web-antd/src/router/routes/modules/tenants.ts`（及顺序微调）
  - `app/admin/web/apps/web-antd/src/views/overview/index.vue`
  - 顺手调整 `app/admin/web/apps/web-antd/src/views/audit/` 与 `overview/index.vue` 中 `AUDIT_CATEGORY_AUTHZ` 的中文文案为「授权与权限」
- [x] 实现租户管理视图与组件：
  - `app/admin/web/apps/web-antd/src/views/tenants/schemas.ts`
  - `app/admin/web/apps/web-antd/src/views/tenants/user-lookup.ts`
  - `app/admin/web/apps/web-antd/src/views/tenants/components/freeze-organization-modal.vue`
  - `app/admin/web/apps/web-antd/src/views/tenants/components/tenant-detail-drawer.vue`
  - `app/admin/web/apps/web-antd/src/views/tenants/index.vue`
- [x] 补充并更新前端单测：
  - `app/admin/web/apps/web-antd/src/api/__tests__/errors.test.ts`
  - `app/admin/web/apps/web-antd/src/store/__tests__/auth.test.ts`
  - `app/admin/web/apps/web-antd/src/views/tenants/__tests__/schemas.test.ts`
  - `app/admin/web/apps/web-antd/src/views/tenants/__tests__/user-lookup.test.ts`

### 阶段 4：代码巡检、全量验证与文档更新

- [x] 执行跨文件代码复用巡检与防御性代码清理（确保无重复结构体、无冗余辅助函数、无无意义判空）。
- [x] 运行后端、前端、生成产物与构建验证命令，同步更新 `.trellis/spec/admin/{backend,frontend}.md` 与 `TODO.md`。

## Validation Commands

```bash
# Proto 与生成产物校验
just fmt-proto-check
just lint-proto
just gen-check
just api-ts-check

# Admin 后端测试、Lint 与无 CGO 构建
GOWORK=off go test -race -count=1 ./app/admin/...
GOWORK=off just lint-go
GOWORK=off CGO_ENABLED=0 go build ./app/admin/service/cmd/server

# Admin 前端 Lint、类型检查、单测与生产构建
just web::admin::lint
just web::admin::test
just web::admin::build
```

## Risky Files & Rollback Points

- `app/admin/service/internal/server/http.go` / `mcp.go` / `cmd/server/wire.go`：构造器参数增加 `*service.TenantService`，需同步更新所有集成测试调用点与 `wire_gen.go`；编辑前需运行 GitNexus `impact` 分析。
- `app/admin/service/internal/biz/auth.go` 与 `app/admin/web/apps/web-antd/src/store/auth.ts`：修改 `GetSession` 返回权限码列表，需核对既有单测（如 `integration_test.go`、`auth.test.ts`）是否硬编码权限长度或列表。
- `app/admin/web/apps/web-antd/src/api/errors.ts`：修改错误分流时不得影响现有 `user`/`client`/`idp`/`audit` 既有测试用例。
- `codebook.toml`：工作区已有未跟踪/无关修改，提交时务必保持排除。

## Pre-Start Checks

- [x] `prd.md` 已完成无损收敛且无阻塞问题。
- [x] `design.md` 与 `implement.md` 已齐备。
- [x] `implement.jsonl` 与 `check.jsonl` 已填入真实筛选的 `.trellis/spec/` 规范条目。
- [x] 已执行 `python3 ./.trellis/scripts/task.py start 12-04-admin-tenant-management`。
