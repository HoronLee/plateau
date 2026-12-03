# 子任务 1 实施计划：工程契约解耦、Identity 更名与 Platform 授权收敛

> 关联任务：`12-03-saas-prereq-identity-platform-decouple`
> 里程碑回滚点：本地 Git Tag `v0.2.0`（commit `b8dcdd64`）

## 实施前检查

- 确认所有任务文档（`prd.md`、`design.md`、`implement.md`）已获用户明确批准后，再执行 `python3 ./.trellis/scripts/task.py start 12-03-saas-prereq-identity-platform-decouple`。
- 实施前按 `trellis-before-dev` 加载 `.trellis/spec/plateau/project/index.md`、`.trellis/spec/api/proto/index.md`、`.trellis/spec/service/backend/index.md`、`.trellis/spec/plateau/infra/openfga.md`、`.trellis/spec/iam/index.md`、`.trellis/spec/admin/index.md`、`.trellis/spec/blog/index.md`。

## 分步实施清单（有序执行）

### 阶段 1：Proto 根迁移、私有 `conf` 迁出与 OpenAPI 解耦

1. 将公开 Proto 目录由 `api/protos/plateau/` 迁至仓库根 `proto/plateau/`（此时先不含 5 个服务私有 `conf`）。
2. 将 5 个服务私有 `conf` 迁至各自 `app/<service>/service/internal/conf/`：
   - `app/admin/service/internal/conf/admin.proto`（`package plateau.internal.admin.conf;`）
   - `app/audit/service/internal/conf/audit.proto`（`package plateau.internal.audit.conf;`）
   - `app/blog/service/internal/conf/blog.proto`（`package plateau.internal.blog.conf;`）
   - `app/identity/service/internal/conf/identity.proto`（`message Identity`）+ `identity_oidc.proto`（`message OIDC`）（`package plateau.internal.identity.conf;`）
   - 删除原 `api/protos/` 目录。
3. 更新 `buf.yaml`（v2 多 module Workspace：具名公开 `proto` + 4 个无名私有 `internal/conf` 模块及模块级 lint 覆写），新增 `buf.conf.gen.yaml`（`clean: false`，仅 4 个配置插件）。
4. 更新 `justfile`（`api-go`、`api-ts`、`_gen-go-pb`、`breaking` 限定 `--path proto`；`gen-check` 纳入 `app/*/service/internal/conf/*.pb.go`）与 `prek.toml`（exclude 加入 `app/*/service/internal/conf/*.pb.go`）。
5. 更新 `just/service.just`：
   - 新增 `gen-conf` 并加入 `_gen`（存在 `internal/conf/*.proto` 时自动生成）；
   - 引入 `OPENAPI_PROTO_PATHS := ""` 替换硬编码路径；
   - 在 `app/{identity,admin,blog}/service/justfile` 显式声明 `OPENAPI_PROTO_PATHS`，清理 `app/audit/service/internal/assets/` 中无用 `openapi.yaml`。
6. 更新 `.github/workflows/buf-ci.yml`（排除无名模块推送）与 `.github/workflows/ci.yml`（`proto` 路径过滤改为 `proto/**`）。

### 阶段 2：`iam -> identity` 全仓破坏性更名与 `plateau.identity.v1` 单包整合

7. 按 AIP-191 将原 `iam/{account,authn,session,user,client,idp}/v1` 6 个 Proto 整合为 `proto/plateau/identity/v1/{account,authn,session,user,oauth_client,idp}_service.proto`（`package plateau.identity.v1;`，HTTP 路径 `/v1/identity/*`，资源类型 `identity.plateau.dev/*`）。
8. 目录更名：`app/iam/` -> `app/identity/`，`.trellis/spec/iam/` -> `.trellis/spec/identity/`，`docs/iam.md` -> `docs/identity.md`。
9. 运行 `GOWORK=off just gen-fresh` 重新生成全量 Go/TS/OpenAPI/Conf/Wire/Ent 代码，确认无旧 `api/gen/{go,ts}/plateau/iam` 残留。
10. 全量更新 Go 业务与测试导入及标识：
    - `app/identity/service/**`（含配置 `iam:` -> `identity:`、`IAM_*` -> `IDENTITY_*`、`iam.service` -> `identity.service`、HTTP `/v1/identity/`、外部 IdP 回调路径等）；
    - `app/admin/service/**`、`app/audit/service/**`、`app/blog/service/**`；
    - `security/**`、`infra/**`、`cmd/**`、`crud/**`、`internal/**` 中引用的 `iam` 测试夹具与导入路径。
11. 全量更新前端项目：
    - `app/identity/web/**`（`@plateau/identity-web`、`@plateau/api/plateau/identity/v1`、`/v1/identity/*`、产品品牌文案 **Plateau Account Center**）；
    - `app/admin/web/**`、`app/blog/web/**`（同步类型与错误原因引用）；
    - 运行 `pnpm install` 刷新 `pnpm-lock.yaml`。
12. 更新运行与部署编排：
    - `just/services.just`、`just/webs.just`、`process-compose.yaml`；
    - `docker-compose.yaml`、`docker-compose.override.yaml`、`.env.example`；
    - `manifests/traefik/routes.yaml`、`manifests/scripts/postgres/create-databases.sh`、`manifests/scripts/ci/setup-integration-env.sh`、`manifests/scripts/tls/local-tls.{sh,ps1}`；
    - `deploy/compose/*`、`deploy/k3s/base/*`（`iam-service.yaml` -> `identity-service.yaml` 等）、`deploy/k3s/overlays/*`、`deploy/docker/*`；
    - `.trellis/config.yaml`。

### 阶段 3：OpenFGA 双顶层 `platform:default` 模型收敛与全服务适配

13. 重构 `manifests/openfga/`：
    - 新增 `platform.fga` 与完整单测 `platform.fga.yaml`（覆盖人类 `super_admin`/`operator` 继承、高危操作隔离、内部 `service:*` 独立授权、人类与服务互不冒充）；
    - 更新 `blog.fga` 与 `blog.fga.yaml`（通过 `platform: [platform]` 挂接 `platform:default`，验证未挂接站点隔离）；
    - 更新 `fga.mod` 与 `tuples/platform-services.yaml`；
    - 删除旧 `admin.fga`、`iam.fga`、`audit.fga` 及对应旧 `.fga.yaml`。
14. 更新 Proto `authz` 注解并重新生成：
    - `proto/plateau/identity/v1/{user,oauth_client,idp}_service.proto` -> `platform:default` + `service_*`；
    - `proto/plateau/audit/event/v1/event.proto` -> `platform:default` + `service_read_audit`；
    - `proto/plateau/admin/*/v1/*.proto` -> `platform:default` + `access_admin`/`manage_users`/`expunge_users`/`manage_clients`/`manage_idps`/`read_audit`。
15. 更新 `app/admin/service`（`auth.go`、`auth_seed.go`、OpenFGA repo 与集成测试）、`app/admin/web`（检查并同步 `access_admin` 权限码）、`app/identity/service`（gRPC 集成测试）、`app/audit/service`、`app/blog/service`（测试夹具）。

### 阶段 4：文档、规范同步与全量质量门禁

16. 同步更新根 `AGENTS.md`、`api/AGENTS.md`、`app/AGENTS.md`、`manifests/AGENTS.md`、`README.md`、`CONTEXT.md`、`docs/crud.md`、`docs/mcp.md`、`docs/identity.md` 与 `.trellis/spec/**`（含私有 `conf/`、`proto/plateau/`、`OPENAPI_PROTO_PATHS`、`identity` 规范目录与 `platform:default` 授权模型）。
17. 全局巡检：
    - 检索活跃源码/配置确认无失效 `iam`、`api/protos`、`admin:global`、`iam:global`、`audit:global` 残留；
    - 巡检新增/改动代码无重复私有辅助函数与过度防御判空。
18. 执行全部验证命令。

## 验证命令

```bash
# Proto、代码生成与一致性
GOWORK=off just lint-proto
GOWORK=off just fmt-proto-check
GOWORK=off just gen-check

# OpenFGA 模型与测试
just openfga-model-validate
just openfga-model-test

# Go 构建、Lint 与测试
GOWORK=off CGO_ENABLED=0 go build ./...
GOWORK=off just lint-go
GOWORK=off just test

# 前端检查、测试与构建
just api-ts-check
just web::lint
just web::test
just web::build
# 含独立 Vben workspace (app/admin/web)
pnpm --dir app/admin/web run lint
pnpm --dir app/admin/web run check
pnpm --dir app/admin/web run test:unit
pnpm --dir app/admin/web run build
```

## 高风险点与回滚点

- **Buf Workspace 推送与无名模块**：`buf.yaml` 引入无名 `internal/conf` 模块后，必须核对 `.github/workflows/buf-ci.yml` 的 `buf push --exclude-unnamed` 行为，避免合并到 `main` 后 BSR 推送失败。
- **`plateau.identity.v1` 单包整合后前端 `@plateau/api` 导入**：`app/identity/web` 与 `app/admin/web` 的所有客户端和错误原因导入路径都要同步从 6 个子包切到 `plateau/identity/v1`，需通过 `just api-ts-check` 与两端构建+单测双重验证。
- **`admin` 权限码 `access` -> `access_admin`**：确认 `app/admin/web` 路由守卫/权限 store 与后端 `PermAccessAdmin` 一致，防止管理员登录后台被误判无权限。
- **本地环境重建提醒**：由于采用破坏性切换（库名 `iam -> identity`、OpenFGA 模型变更、域名 `id.plateau.localhost`），实施验证或本地启动时需执行 `just compose-reset` + `just compose-up` + `just openfga-setup`。
- **回滚保障**：里程碑标签 `v0.2.0`（`b8dcdd64`）完整保留重构前状态。
