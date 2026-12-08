# 基于 einride/aip 的代码生成资源名统一与 OpenFGA 租户状态排除

## Goal

对标 Google Cloud Platform（Cloud Resource Manager 与下游云产品 IAM 协作模型）与 Google AIP-122 / AIP-156 / AIP-159 / AIP-4231 标准，完成 [PCP 业务演进与技术选型路线图](../12-04-cloud-platform-roadmap/prd.md) 阶段二「任务 2.3」的三项平台支撑能力：

1. 将平台 CRUD 代码生成与运行时中的手写资源名解析一次性重构至 `go.einride.tech/aip/resourcename`，补齐严格模板校验、文件级 `resource_definition`、单例资源与标准方法集，不保留历史非标妥协。
2. 扩展 `AuthzRule` 注解、`protoc-gen-plateau-authz` 与 `security/authz/openfga` 中间件，支持按 AIP-122 模板从多段资源路径字段提取目标裸 ID 完成路由级鉴权。
3. 在 `manifests/openfga/resourcemanager.fga` 与 `app/resourcemanager` 生命周期链路落地组织 `frozen` 与项目 `deleted` 的 `but not` 状态排除，使后续云产品（`cloudrun`、`cloudsql` 等）无需跨服务同步回调 `resourcemanager` 即可在中间件层统一阻断软删项目与冻结组织的非法操作。

## Confirmed Facts

- 根 `go.mod` 已包含直接依赖 `go.einride.tech/aip v0.87.0`；当前 `cmd/protoc-gen-plateau-crud/{resource.go,generate_go.go}` 与 `crud/plan.go` 仍各自维护手写资源名模板解析，且暂不支持文件级 `google.api.resource_definition`（`annotations.E_ResourceDefinition`）与 AIP-156 单例资源模板。
- `go.einride.tech/aip/resourcename.Scanner` 默认跳过单个前导 `/`，而 AIP-122 相对资源名与跨语言测试向量 `crud/testdata/resource_names.json` 要求严格拒绝前导/尾随 `/`，需在扫描前显式校验。
- `proto/plateau/security/authz/v1/annotations.proto` 的 `AuthzRule` 目前仅支持静态 `resource_id` 与裸值字段 `resource_id_field`，由 `cmd/protoc-gen-plateau-authz` 生成 `authz_rules.gen.go`，由 `security/authz/openfga/{middleware.go,filter.go}` 消费。
- OpenFGA（`schema: '1.2'`）的 `but not` 为主体集合差集运算，布尔状态标记必须面向 `[user:*, service_account:*]` 写入类型绑定通配符元组，才能同时排除人类用户与租户项目级 `ServiceAccount`。
- `app/resourcemanager/service/internal/server/integration_test.go` 与 `app/console/web/src/api/errors.ts` 已固化 `ResourceManager` 自身的领域状态错误契约：已授权管理员对冻结组织或已软删项目发起变更时返回 `409` 领域错误码（`*_FROZEN`、`PROJECT_DELETED`），且 `UndeleteProject` 与 `show_deleted=true` 查询允许项目管理员/组织所有者操作已软删项目。

## Requirements

### R1 — 基于 `go.einride.tech/aip` 的 CRUD 资源名生成与运行时统一

- **R1.1 严格 AIP-122 编译期校验**：`cmd/protoc-gen-plateau-crud` 与 `crud.BuildResourcePlan` 统一采用 `resourcename.ValidatePattern` 校验资源名模板（强制 `snake_case` 变量名与合法字面量段，拒绝前导/尾随 `/`、空段、相邻变量段、通配符 `-`、全量资源名 `//...`、单模板重复变量与同资源歧义骨架），清理旧手写非标容忍逻辑与过时单测。
- **R1.2 文件级 `resource_definition` 与 AIP-156 单例支持**：`protoc-gen-plateau-crud` 同时扫描 Message 级 `google.api.resource` 与文件级 `google.api.resource_definition`（后者仅生成 `<Type>ResourceType` 与 `<Type>Name` 辅助类型，不生成字段路径符号），并支持以固定字面量段结尾的 AIP-156 单例资源模板（单例资源禁止声明标准 `Create` / `Delete` 方法）。
- **R1.3 Go 与 TypeScript 生成方法集完善**：
  - Go `*_crud.pb.go` 底层统一委托 `resourcename.Sscan`、`resourcename.Sprint` 与 `resourcename.Match`（前置拦截前导/尾随 `/`，解析与校验失败统一返回 `CRUD_ERROR_REASON_INVALID_RESOURCE_NAME`）；在 `New*`、`Parse*`、`Validate`、`Format`、`MustFormat` 基础上补齐 `String()`（`fmt.Stringer`）、`ContainsWildcard() bool`、`Type() string`、`Pattern() string`、`MarshalText` / `UnmarshalText` 以及同包单模板父资源强类型提取方法（如 `ServiceAccountName.ProjectName()`）。
  - TypeScript `*.crud.ts` 同步支持 `resource_definition`、AIP-156 单例模板，并在 `<Resource>Name` 对象补齐 `containsWildcard(parts)` 方法。
- **R1.4 全仓生成产物同步**：重新生成 `api/gen/go`、`api/gen/ts` 及 `crud/`、`web/packages/plateau-utils/` 下的受控测试夹具，通过 `just gen-check` 零漂移校验。

### R2 — `AuthzRule` 多段 AIP 资源路径提取与路由中间件鉴权

- **R2.1 结构化注解契约**：在 `proto/plateau/security/authz/v1/annotations.proto` 的 `AuthzRule.target` `oneof` 中新增 `ResourceNameTarget resource_name = 6`（包含 `field`、`pattern`、`variable`）。
- **R2.2 编译期校验与单变量归一化**：`cmd/protoc-gen-plateau-authz` 在 `AUTHZ_MODE_REQUIRED` 下校验 `resource_name.field` 必须指向单值非 `oneof` 的 `string` 终点字段，`resource_name.pattern` 必须通过相对路径与 `resourcename.ValidatePattern` 校验且至少含一个变量；当模板仅含单一变量且省略 `variable` 时，编译期自动填充该变量名并写入 `authz_rules.gen.go`；当模板含多个变量且省略 `variable`，或 `variable` 不存在于模板中时，编译期直接报错拒绝生成。
- **R2.3 运行时提取与前置拒绝**：`security/authz/openfga/middleware.go` 对 `resource_name` 目标基于 `resourcename.Scanner` 单次扫描校验请求字段值；凡字段缺失/为空、含前导或尾随 `/`、与 `pattern` 不匹配、或提取出的目标变量值为 AIP-159 通配符 `"-"` 时，立即返回 `400 SECURITY_ERROR_REASON_INVALID_ARGUMENT`（不发起 OpenFGA 请求）；允许非目标路径段携带 `"-"`（满足 AIP-159 跨子集合如 `projects/{project}/locations/-` 的父项目鉴权）。
- **R2.4 MCP 能力发现适配**：`security/authz/openfga/filter.go`（`NewOperationFilter`）将 `resource_name` 与 `resource_id_field` 一致作为动态目标处理，在工具发现阶段放行并交由调用期中间件对具体请求参数执行鉴权。

### R3 — OpenFGA 租户状态排除与 `ResourceManager` 元组同步

- **R3.1 OpenFGA 状态排除模型**：在 `manifests/openfga/resourcemanager.fga` 中：
  - `organization` 新增 `define frozen: [user:*, service_account:*]`，令 `can_manage`、`can_manage_members`、`can_delete`、`can_create_project` 排除 `frozen`，保留 `can_view`、`can_inspect`、`can_freeze` 不受 `frozen` 阻断；
  - `project` 新增 `define deleted: [user:*, service_account:*]` 与 `define write_blocked: deleted or frozen from organization`，令 `can_view` 排除 `deleted`，令 `can_edit`、`can_admin`、`can_manage_members`、`can_delete` 排除 `write_blocked`，保留 `can_inspect` 不受状态阻断。
- **R3.2 `ResourceManager` 内部角色鉴权与既有 `409` 契约保持**：`app/resourcemanager` 内部自身治理写操作、`UndeleteProject` / `UndeleteOrganization` 恢复操作及 `show_deleted=true` 软删可见性检查切换为校验底层角色关系（`admin` / `owner`），确保未授权主体仍返回 `403 PERMISSION_DENIED`，而已获角色授权的主体在组织冻结或项目软删除时继续返回既有 `409` 领域错误码（`*_FROZEN`、`PROJECT_DELETED`）并可正常恢复软删资源。
- **R3.3 四条状态切换链路幂等元组同步与逆序回滚**：
  - `FreezeOrganization` / `UnfreezeOrganization`：DB 切换冻结状态后，幂等写入或删除 `organization:<id>#frozen` 的 `user:*` 与 `service_account:*` 元组；若 OpenFGA 写入失败，补偿恢复 DB 原冻结状态与原 `freeze_reason`，返回 `503 DOWNSTREAM_UNAVAILABLE`。
  - `DeleteProject` / `UndeleteProject`：DB 切换软删状态后，幂等写入或删除 `project:<id>#deleted` 的 `user:*` 与 `service_account:*` 元组，再执行期望 `ACTIVE` `ServiceAccount` 的 Identity 客户端启停级联；任一步骤失败均逆序补偿回滚已执行的 Identity 变更、OpenFGA `deleted` 元组与 DB 软删状态，返回 `503 DOWNSTREAM_UNAVAILABLE`。

## Acceptance Criteria

- [ ] `go test -race -count=1 ./cmd/protoc-gen-plateau-crud/... ./crud/... ./infra/entgo/crud/...` 与 `pnpm --filter @horonlee/plateau-utils test` 全部通过，覆盖严格 `ValidatePattern`、文件级 `resource_definition`、AIP-156 单例模板、`String`/`ContainsWildcard`/父资源提取方法及 `crud/testdata/resource_names.json` 跨语言一致性向量。
- [ ] `go test -race -count=1 ./cmd/protoc-gen-plateau-authz/... ./security/authz/...` 全部通过，覆盖 `ResourceNameTarget` 单变量自动推导、多变量显式指定与编译期错误拒绝、运行时多段路径（如 `projects/{project}/locations/{location}/services/{service}` 与 `projects/{project}/locations/-`）裸 ID 提取、模板失配/前导斜杠/目标通配符 `"-"` 返回 `400 INVALID_ARGUMENT`（零 OpenFGA 调用）以及 `NewOperationFilter` 动态目标放行。
- [ ] `just openfga-model-test` 通过，`manifests/openfga/resourcemanager.fga.yaml` 新增断言覆盖组织 `frozen` 与项目 `deleted` 对 `user` 和 `service_account` 两类主体的 `but not` 权限排除、同组织兄弟项目与跨组织隔离，以及 `can_inspect` / `can_freeze` 保留可见与解冻权限。
- [ ] `GOWORK=off go test -race -count=1 ./app/resourcemanager/service/...` 通过，集成测试验证冻结/解冻、项目软删/恢复时 OpenFGA 通配符状态元组实时同步生效（下游 `can_view` / `can_edit` / `can_admin` 检查按预期阻断与恢复），失败逆序补偿回滚无残留，且 `resourcemanager` 全部既有 `409` 冻结/软删错误码与 `UndeleteProject` 流程无退化。
- [ ] `just gen-check`、`just lint`、`just fmt-proto-check` 与全仓测试通过，生成产物无漂移。

## Out of Scope

- 不改写 `identity`、`admin`、`audit`、`blog`、`resourcemanager` 既有已稳定的服务路由鉴权装配结构（新增的 `AuthzRule.resource_name` 供后续云产品如 `cloudrun`、`cloudsql` 直接使用）。
- 不引入后台定时全量 DB-OpenFGA 状态对账任务。
- 不涉及多集群连接池、`Locations` Mixin 与 Knative 数据面网关（归属路线图任务 2.4）。
