# 工程契约解耦、Identity 更名与 Platform 授权收敛

> 父任务：`12-03-saas-prereq-refactor`（本任务为子任务 1，无前置子任务依赖；完成后将解锁子任务 2 `12-03-saas-prereq-resourcemanager`）。

## Goal

完成 Plateau 进入多租户 SaaS 架构前的第一阶段底座整理：解除 `app` 与公开 Proto 域的 1:1 工具链耦合，将 `iam` 干净更名为 `identity`（品牌名 **Plateau Account Center**），并将现有散落的 OpenFGA 全局单例模型收敛到统一的双顶层 `platform:default` 平台根（同时完成 `admin`、`audit`、`blog` 适配）。

## Confirmed Facts

- 当前有 5 个服务私有配置 Proto 位于公开 BSR 模块 `api/protos/plateau/` 下：`admin/conf/v1/config.proto`、`audit/conf/v1/config.proto`、`blog/conf/v1/blog.proto`、`iam/conf/v1/config.proto`、`iam/oidc/conf/v1/config.proto`。
- 平台共享基础设施/安全配置位于 `api/protos/plateau/{infra,security}/.../config.proto`，被多服务跨模块复用。
- `just/service.just:48-49` 的 `openapi` 目标固定以 `--path "api/protos/plateau/{{ SERVICE_NAME }}"` 生成 `internal/assets/openapi.yaml`。
- 当前 OpenFGA 模块列表为 `manifests/openfga/{iam,admin,audit,blog}.fga` 及平台静态元组 `manifests/openfga/tuples/platform-services.yaml`（存在 `iam:global`、`admin:global`、`audit:global`、`blog:default`）。
- 端口分配规范（`AGENTS.md`）固定了 `10000–10009` 归身份服务，不重排已有编号。
- 仓库处于 `0.x` 阶段，已在 `b8dcdd64` 创建里程碑标签 `v0.2.0`，允许干净的破坏性重构。

## Requirements

- **C1-R1（公开 Proto 根目录简化与服务私有配置迁出）**：将公开源 Proto 根路径由 `api/protos/plateau/` 简化为仓库根 `proto/plateau/`（`api/gen/` 保持不变）；将上述 5 个服务私有 `conf` Proto 迁至各自服务的 `app/<service>/service/internal/conf/` 目录，使其脱离公开 BSR 模块 `buf.build/servora/plateau`、TS 客户端生成与 OpenAPI 生成，同时保留 `protoc-gen-servora-conf` 的代码生成与校验能力；平台共享 `infra`/`security` 配置保留在公共模块 `proto/plateau/{infra,security}/` 中。
- **C1-R2（解除 OpenAPI 与服务的 1:1 路径假设）**：改造 `just/service.just` 及各服务 `justfile`，允许每个服务显式声明其负责暴露的零个、一个或多个公开 Proto 路径用于生成 OpenAPI（纯内部服务可跳过 OpenAPI 生成），不再强制要求路径名与 `SERVICE_NAME` 一致。
- **C1-R3（`iam -> identity` 全仓破坏性更名与 AIP-191 整合）**：将技术域 `iam` 完整切换为 `identity`，并将原 6 个子包按 Google AIP-191 整合为单包多 `service` 的 `plateau.identity.v1`（`proto/plateau/identity/v1/`），覆盖目录（`app/identity`、`proto/plateau/identity/v1`、`.trellis/spec/identity`）、资源类型（`identity.plateau.dev/*`）、生成产物（Go/TS/OpenAPI/Wire/Ent）、服务名（`identity.service`）、域名（`id.plateau.localhost`）、环境变量（`IDENTITY_*`）、本地 DB/凭据配置、Just/Compose/Traefik/K3s/process-compose/CI 配置与 `admin`/`audit`/`blog` 的调用方引用；端口段继续保持 `10000–10009`；前端与文档中的产品展示名称统一为 **Plateau Account Center**；不保留旧 `IAM_*` 兼容别名。
- **C1-R4（OpenFGA `platform` 顶层模型收敛）**：建立统一的 `platform` 顶层类型（单实例 `platform:default`），承接平台运营角色（`super_admin`、`operator`）与平台内部系统服务权限（`service:*`），替代现有散落的 `iam:global`、`admin:global`、`audit:global`；将保留的 `blog` 站点权限显式挂接在 `platform:default` 下，与未来 SaaS 租户树完全隔离；同步更新所有 Proto `authz` 注解、静态元组清单、OpenFGA 单测与各服务鉴权逻辑。
- **C1-R5（规范与仓库文档同步）**：同步更新根 `AGENTS.md`、`api/AGENTS.md`、`app/AGENTS.md` 及 `.trellis/spec/` 下所有受影响规范（含私有 `conf/` 归属、OpenAPI 多/零路径约定、`identity` 规范目录与 `platform` 授权模型约定）。

## Acceptance Criteria

- [ ] **C1-AC1**：公开源 Proto 统一位于 `proto/plateau/` 且不再存在 `api/protos/` 或任何服务私有 `conf/` 文件；各服务均从自身 `internal/conf` 加载由 `protoc-gen-servora-conf` 生成的配置代码；`@plateau/api` 与各服务 `openapi.yaml` 不包含私有运行配置结构。
- [ ] **C1-AC2**：`just/service.just` 的 `openapi` 目标支持服务自定义零个、一个或多个 Proto 路径；纯内部服务可不生成多余 OpenAPI；`just gen-check` 在 `GOWORK=off` 下零漂移通过。
- [ ] **C1-AC3**：仓库活跃源码、配置、Proto、OpenFGA、脚本与规范中无残留失效的 `iam` 命名引用（仅保留合理历史归档如 `.trellis/tasks/archive/` 或 journal）；`identity` 服务与前端仍运行于 `10000–10009` 端口段并指向 `id.plateau.localhost`，界面品牌呈现为 Plateau Account Center。
- [ ] **C1-AC4**：`just openfga-model-test` 通过，且 OpenFGA 模型与测试用例明确验证：`platform:default` 的 `super_admin`/`operator`/内部 `service` 权限生效，`admin` 对 `identity`/`audit` 的受保护操作鉴权正确，`blog` 仅受 `platform:default` 管理且不暴露给普通非平台用户。
- [ ] **C1-AC5**：全量质量门禁全部通过：`just lint`、`just fmt-proto-check`、`just test`、`just web::lint`、`just web::test`、`just web::build` 以及 `CGO_ENABLED=0` 全服务编译。

## Out of Scope

- `resourcemanager`（`Organization` / `Project` / `Membership`）Proto 契约、OpenFGA 多租户类型及后端服务实现（归子任务 2 `12-03-saas-prereq-resourcemanager`）。
- 统一云 API 网关对外域名（如 `api.plateau.localhost`）的新业务路径编排（待子任务 2 及首个云业务域引入时按需落地）。
- 旧 `IAM_*` 环境变量兼容层或存量数据库在线迁移脚本。
