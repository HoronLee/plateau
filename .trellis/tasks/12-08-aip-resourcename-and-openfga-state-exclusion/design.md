# 技术设计：基于 einride/aip 的资源名统一与 OpenFGA 租户状态排除

## 1. 架构概览与模块职责

本次变更横跨平台代码生成、运行时安全中间件与多租户资源目录三层，各模块职责单一且单向依赖：

```
proto/plateau/security/authz/v1/annotations.proto  ──▶  api/gen/go/plateau/security/authz/v1
                     │
                     ├──▶ cmd/protoc-gen-plateau-authz (编译期校验 + 单变量归一化)
                     └──▶ security/authz/openfga       (middleware.go 扫描提取 + filter.go 动态放行)

go.einride.tech/aip/{resourcename,reflect/aipreflect}
                     ├──▶ cmd/protoc-gen-plateau-crud  (Go/TS 资源名与字段常量生成)
                     └──▶ crud/plan.go                 (ResourcePlan 模板校验与 ToResponse 匹配)

manifests/openfga/resourcemanager.fga              ──▶  下游云产品直接 Check project#can_{view,edit,admin}
                     ▲
                     └──  app/resourcemanager/service  (权威状态同步 frozen/deleted 通配符元组 + 内部角色鉴权)
```

## 2. 基于 `einride/aip` 的 CRUD 资源名生成与运行时设计

### 2.1 资源发现与严格模板语法（`cmd/protoc-gen-plateau-crud` & `crud/plan.go`）

1. **双来源资源发现**：
   - Message 级 `google.api.resource`（`annotations.E_Resource`）：校验唯一顶层 `string name [(google.api.field_behavior) = IDENTIFIER]`，生成 `<Resource>ResourceType`、`<Resource>CRUDDescriptor()`、`<Resource>FieldPath`、`<Resource>Fields`、`<Resource>UpdateFields` 与 `<Resource>Name`。
   - 文件级 `google.api.resource_definition`（`annotations.E_ResourceDefinition`，AIP-4231）：使用 `aipreflect.ResourceType(desc.GetType()).Validate()` 校验并提取类型名 `<Type>`（如 `locations.plateau.dev/Location` -> `Location`），仅生成 `<Type>ResourceType` 与 `<Type>Name`（TS 对应生成 `<Type>ResourceType`、`<Type>NameParts`、`<Type>Name`），不生成 Message 字段路径；若同一文件/Go 包内 `<Type>` 与 Message 名或其他 `resource_definition` 冲突，编译期直接报错。
2. **严格 AIP-122 / AIP-156 模板解析**：
   - 前置拦截空串与前导/尾随 `/`（弥补 `resourcename.Scanner` 默认跳过单个前导 `/` 的宽松行为），随后调用 `resourcename.ValidatePattern(raw)` 强制变量段为 `snake_case`、字面量段为合法集合标识符、不含通配符 `-` 与 `//` 全量前缀。
   - 使用 `resourcename.Scanner` 扫描各段：首段必须为字面量段，禁止出现相邻两个变量段（如 `projects/{a}/{b}`），禁止同一模板内变量名重复；同资源多模板之间禁止骨架冲突（将变量段替换为 `{}` 后相同）及 Go 导出字段名冲突。
   - 按末段形态区分两类合法 AIP 资源：
     - **集合资源**（末两段为 `literal/{variable}`）：允许标准 `Get` / `List` / `Create` / `Update` / `Delete`。
     - **单例资源**（AIP-156，末段为 `literal`，可为顶层零变量如 `settings` 或嵌套父级如 `projects/{project}/config`）：允许标准 `Get` / `Update`（及按需 `List`），若同包服务声明了针对该单例资源的标准 `Create<Type>` 或 `Delete<Type>`，在 `validate.go` 编译期报错拒绝。
3. **`crud/plan.go` 运行时同步简化**：
   - 删除手写 `compileSingleNamePattern` / `validPatternVariable` / 按 `/` 切分的 `matches`，改为在 `compileNamePatterns` 中复用相对路径检查 + `resourcename.ValidatePattern` + `resourcename.Scanner` 计算唯一骨架，在 `matchNamePatterns` 中前置拦截前导/尾随 `/` 后直接调用 `resourcename.Match(pattern, value)`。

### 2.2 生成产物契约

- **Go `*_crud.pb.go`**：
  - `type <Type>Name struct`：包含按首次出现顺序排列的导出变量字段（零变量单例为空结构体，多模板资源附带私有 `pattern` 枚举字段）。
  - `New<Type>Name(...)`（单模板）或 `New<Type>NameFor<Suffix>(...)`（多模板）。
  - `Parse<Type>Name(value string) (<Type>Name, error)`：拒绝前导/尾随 `/`，单模板直接调用 `resourcename.Sscan(value, pattern, &candidate.Field...)` + `candidate.Validate()`；多模板先以 `resourcename.Match(pattern, value)` 定位分支再 `Sscan` + `Validate()`；失败统一返回 `crudv1.ErrorCrudErrorReasonInvalidResourceName(...)`。
  - `(n <Type>Name) Validate() error`：校验模板已选定、所属变量非空且不含 `'/'`、非当前模板变量为空；失败返回 `ErrorCrudErrorReasonInvalidResourceName`。
  - `(n <Type>Name) String() string`：调用 `resourcename.Sprint(pattern, ...)`（多模板未选定时返回 `""`），实现 `fmt.Stringer`。
  - `(n <Type>Name) Format() (string, error)` / `MustFormat() string`：先 `Validate()` 再返回 `n.String()`。
  - `(n <Type>Name) ContainsWildcard() bool`：任一所属变量等于 `resourcename.Wildcard`（`"-"`）时返回 `true`。
  - `(n <Type>Name) Type() string` 与 `(n <Type>Name) Pattern() string`：返回资源类型常量与当前匹配的模板字符串。
  - `(n <Type>Name) MarshalText() ([]byte, error)` 与 `(n *<Type>Name) UnmarshalText(text []byte) error`：委托 `Format()` 与 `Parse<Type>Name`。
  - **同包父资源强类型提取器**：对单模板资源，在生成阶段用 `resourcename.RangeParents(pattern, ...)` 匹配同一 Proto package 内已声明的单模板父资源（含 `google.api.resource` 与 `google.api.resource_definition`），在不与结构体字段名或自身类型名冲突时生成 `func (name <Child>Name) <Parent>Name() <Parent>Name`（例如 `ServiceAccountKeyName.ProjectName()`、`ServiceAccountKeyName.ServiceAccountName()`）。
- **TypeScript `*.crud.ts`**：
  - 支持文件级 `resource_definition` 与零变量/带父级变量的单例模板；在 `parse(value)` 中显式拒绝前导/尾随 `/`；在 `<Type>Name` 对象新增 `containsWildcard(parts: <Type>NameParts): boolean`。

## 3. `AuthzRule` 多段资源名提取与中间件鉴权设计

### 3.1 Proto 注解契约（`proto/plateau/security/authz/v1/annotations.proto`）

```protobuf
// ResourceNameTarget extracts a bare OpenFGA resource ID from an AIP-122 resource name request field.
message ResourceNameTarget {
  // Dot-separated protobuf field path on the RPC request message (terminal field must be singular string).
  string field = 1;
  // AIP-122 relative resource name pattern (e.g. "projects/{project}/locations/{location}/services/{service}").
  string pattern = 2;
  // Variable name inside pattern whose segment value is checked as bare OpenFGA resource_id (e.g. "project").
  // Optional when pattern declares a single variable; required when pattern declares multiple variables.
  string variable = 3;
}

message AuthzRule {
  AuthzMode mode = 1;
  string action = 2;
  string resource_type = 3;

  oneof target {
    string resource_id = 4;
    string resource_id_field = 5;
    ResourceNameTarget resource_name = 6;
  }
}
```

### 3.2 编译期校验与归一化（`cmd/protoc-gen-plateau-authz`）

- 当合并后 `rule.GetMode() == AUTHZ_MODE_REQUIRED` 时，`target` 三分支（`resource_id`、`resource_id_field`、`resource_name`）必须且只能有一个非空。
- 对 `resource_name` 分支：
  1. `field`、`pattern`、`variable` 均不得含首尾空白；`field` 沿 RPC 输入 `MessageDescriptor` 逐段校验：禁止空段、`repeated`、`map` 与非合成 `oneof`，且**终点字段必须是 `protoreflect.StringKind`**（拒绝整数/布尔/枚举/子消息）。
  2. `pattern` 不得以 `/` 开头或结尾，必须通过 `resourcename.ValidatePattern(pattern)`，通过 `resourcename.Scanner` 提取变量列表：变量数必须 `>= 1` 且无重复变量名。
  3. 若 `variable == ""`：仅当变量数为 `1` 时自动取唯一变量名，并在生成 `authz_rules.gen.go` 时将推导出的 `Variable` 字面量直接固化输出；若变量数 `> 1` 则报错拒绝生成。
  4. 若 `variable != ""`：必须存在于 `pattern` 变量列表中，否则报错拒绝生成。

### 3.3 运行时中间件与发现过滤（`security/authz/openfga`）

- **`middleware.go`**：
  - 按 `rule.GetTarget()` 分派：
    - `*authzpb.AuthzRule_ResourceId`：直接使用静态 `ResourceId`。
    - `*authzpb.AuthzRule_ResourceIdField`：沿用现有字符串/整数裸字段读取逻辑。
    - `*authzpb.AuthzRule_ResourceName`：
      1. 校验规则自身配置完整性（`field`、`pattern` 非空且非首尾 `/`；若未经过生成器直传且 `variable == ""`，仅在单变量模板下回退取唯一变量，否则视作规则配置错误返回 `500 INTERNAL`）。
      2. 从 Proto 请求消息按 `field` 读取单值 `string`（字段不存在、类型不符、未设置或空白均包装 `ErrInvalidInput` -> `400 SECURITY_ERROR_REASON_INVALID_ARGUMENT`）。
      3. 使用 `resourcename.Scanner` 同步扫描 `pattern` 与请求值（前置拒绝前导/尾随 `/`）：字面量段必须严格相等；变量段必须非空且非 `{...}` 模板字面量；匹配结束后请求值不得剩余额外段。
      4. 提取目标 `variable` 对应的段值：若该值为空或等于 `resourcename.Wildcard`（`"-"`），包装 `ErrInvalidInput` 返回 `400 INVALID_ARGUMENT`（非目标变量段允许为 `"-"`，从而原生支持 `projects/my-proj/locations/-` 这类 AIP-159 跨地域列表鉴权）。
      5. 将提取出的裸 ID 传入 `authorizer.Check(ctx, actor, rule.GetAction(), rule.GetResourceType(), resourceID)`。
- **`filter.go`（`NewOperationFilter`）**：
  - 在 `AUTHZ_MODE_REQUIRED` 分支中，按 `switch t := rule.GetTarget().(type)` 清晰分派：`*authzpb.AuthzRule_ResourceId`（非空时入批 `BatchCheck`）、`*authzpb.AuthzRule_ResourceIdField`（非空时返回 `true`）、`*authzpb.AuthzRule_ResourceName`（`t.ResourceName != nil && t.ResourceName.GetField() != ""` 时返回 `true`），其余缺失目标返回 `false`。

## 4. OpenFGA 租户状态排除与 `ResourceManager` 同步设计

### 4.1 OpenFGA 模型（`manifests/openfga/resourcemanager.fga`）

由于 OpenFGA `but not` 计算同一主体在左右关系上的差集，状态标记必须对 `[user:*, service_account:*]` 声明类型绑定通配符：

```fga
module resourcemanager

type organization
  relations
    define platform: [platform]
    define frozen: [user:*, service_account:*]
    define owner: [user]
    define admin: [user] or owner
    define member: [user] or admin

    define platform_viewer: view_tenants from platform
    define can_view: member
    define can_inspect: member or platform_viewer
    define can_manage: admin but not frozen
    define can_manage_members: admin but not frozen
    define can_delete: owner but not frozen
    define can_create_project: admin but not frozen
    define can_freeze: manage_tenants from platform

type project
  relations
    define organization: [organization]
    define deleted: [user:*, service_account:*]
    define write_blocked: deleted or frozen from organization
    define admin: [user, service_account] or admin from organization
    define editor: [user, service_account] or admin
    define viewer: [user, service_account] or editor

    define can_view: viewer but not deleted
    define can_inspect: viewer or platform_viewer from organization
    define can_edit: editor but not write_blocked
    define can_admin: admin but not write_blocked
    define can_manage_members: admin but not write_blocked
    define can_delete: admin but not write_blocked
```

**权限矩阵验证**：
- **正常态**：与原模型完全等价。
- **组织冻结态（`organization:<org>#frozen` 含 `user:*`、`service_account:*`）**：
  - `organization`：`can_view`、`can_inspect`、`can_freeze` 保持 `true`；`can_manage`、`can_manage_members`、`can_create_project`、`can_delete` 变为 `false`。
  - 下属 `project`：`can_view`、`can_inspect` 保持 `true`（冻结期间租户仍可只读查看云产品配置）；`can_edit`、`can_admin`、`can_manage_members`、`can_delete` 对人类与 `service_account` 全部变为 `false`（下游云产品写请求直接被中间件拦截返回 `403 PERMISSION_DENIED`）。
- **项目软删态（`project:<proj>#deleted` 含 `user:*`、`service_account:*`）**：
  - `project`：`can_view`、`can_edit`、`can_admin`、`can_manage_members`、`can_delete` 对人类与 `service_account` 全部变为 `false`（下游云产品常规读写全部返回 `403 PERMISSION_DENIED`）；`can_inspect` 与底层角色 `admin` / `editor` / `viewer` 保持原有归属，供 `ResourceManager` 与 `Admin` 巡检墓碑及恢复项目。

### 4.2 `ResourceManager` 内部角色鉴权映射

为保持 `ResourceManager` 作为租户目录权威源对 `Plateau Cloud Console` 返回精确的 `409` 状态冲突错误码（`*_FROZEN`、`PROJECT_DELETED`）以及支持已软删项目的恢复与查询，`app/resourcemanager/service/internal/biz` 内部自管操作按以下底层角色关系执行 `authorizeActor` / `listAllowedIDs`：

| 用例方法 | 原校验关系 | 调整后校验关系 | 行为保障 |
| --- | --- | --- | --- |
| `GetOrganization` / `ListOrganizations(active)` / `ListOrganizationMembers` | `organization#can_inspect` | `organization#can_inspect`（不变） | 冻结态仍可读；软删态由 `canSeeDeletedOrganization` 二次把关 |
| `UpdateOrganization` | `organization#can_manage` | `organization#admin` | 非管理员 `403`；管理员在冻结态命中 DB 检查返回 `409 ORGANIZATION_ERROR_REASON_FROZEN` |
| `DeleteOrganization` / `UndeleteOrganization` / `canSeeDeletedOrganization` / `listDeletedVisibleOrgIDs` | `organization#can_delete` | `organization#owner`（及 `can_freeze`） | 非所有者 `403`；所有者在冻结态删除返回 `409 FROZEN`，软删后可查看与恢复 |
| `FreezeOrganization` / `UnfreezeOrganization` | `organization#can_freeze` | `organization#can_freeze`（不变） | 平台运营始终可冻结与解冻 |
| `CreateProject` | `organization#can_create_project` | `organization#admin` | 非管理员 `403`；管理员在冻结态返回 `409 PROJECT_ERROR_REASON_ORGANIZATION_FROZEN` |
| `GetProject` / `ListProjects(active)` / `ListProjectMembers` / `Get,ListServiceAccount*` | `project#can_inspect` | `project#can_inspect`（不变） | 冻结态可读；软删项目由 `ensureVisibleProject` / `canSeeDeletedProject` 把关 |
| `UpdateProject` / `DeleteProject` / `UndeleteProject` / `canSeeDeletedProject` / `ListProjects(showDeleted)` | `project#can_admin` / `can_delete` | `project#admin` | 非管理员 `403`；管理员在父组织冻结时返回 `409 ORGANIZATION_FROZEN`，在项目软删时可查看墓碑与执行 `UndeleteProject` |
| `Add,Update,RemoveOrganizationMember` | `organization#can_manage_members` | `organization#admin` | 非管理员 `403`；冻结态返回 `409 MEMBERSHIP_ERROR_REASON_ORGANIZATION_FROZEN` |
| `Add,Update,RemoveProjectMember` | `project#can_manage_members` | `project#admin` | 非管理员 `403`；冻结态返回 `409 MEMBERSHIP_ERROR_REASON_ORGANIZATION_FROZEN` |
| `Create,Update,Disable,Enable,DeleteServiceAccount` / `Issue,DeleteServiceAccountKey` | `project#can_admin` | `project#admin` | 非管理员 `403`；冻结态返回 `409 ORGANIZATION_FROZEN`，项目软删态返回 `409 PROJECT_DELETED` |

### 4.3 状态元组幂等同步与逆序补偿回滚

1. **`AuthzRepo` 扩展（`internal/biz/authz.go` & `internal/data/authz.go`）**：
   - 新增 `SetOrganizationFrozen(ctx context.Context, orgID string, frozen bool) error` 与 `SetProjectDeleted(ctx context.Context, projectID string, deleted bool) error`。
   - 底层共享同一个私有辅助方法 `setWildcardState(ctx, object, relation, active)`：构造 `user:*` 与 `service_account:*` 两条元组，`active=true` 时走 `Writes`（`OnDuplicateWrites: IGNORE`），`active=false` 时走 `Deletes`（`OnMissingDeletes: IGNORE`），单次 `r.write` 幂等完成。
2. **冻结/解冻链路（`OrganizationRepo.SetFrozen` & `OrganizationUsecase`）**：
   - `OrganizationRepo.SetFrozen` 签名扩展为 `(updated *resourcemanagerv1.Organization, prevFreezeReason string, err error)`，在事务内读取 `current.FreezeReason` 并返回。
   - `FreezeOrganization`：`repo.SetFrozen(..., true, ...)` -> `authz.SetOrganizationFrozen(ctx, orgID, true)`；若失败，使用 `context.WithoutCancel(ctx)` 调用 `repo.SetFrozen(cleanupCtx, orgID, false, "", updated.GetEtag(), rollbackEtag)` 回滚并返回 `503 ErrDownstreamUnavailable`。
   - `UnfreezeOrganization`：`repo.SetFrozen(..., false, ...)` -> `authz.SetOrganizationFrozen(ctx, orgID, false)`；若失败，使用 `context.WithoutCancel(ctx)` 调用 `repo.SetFrozen(cleanupCtx, orgID, true, prevFreezeReason, updated.GetEtag(), rollbackEtag)` 精确恢复原冻结态与原冻结原因，返回 `503 ErrDownstreamUnavailable`。
3. **项目软删/恢复链路（`ProjectUsecase.DeleteProject` & `UndeleteProject`）**：
   - `DeleteProject`：
     1) `deleted, err := uc.projects.SoftDelete(...)`
     2) `uc.authz.SetProjectDeleted(ctx, name.Project, true)` —— 失败则回滚 `uc.projects.Undelete(cleanupCtx, ...)` 并返回 `503`。
     3) 循环调用 `uc.identityClients.DisableOAuthClient` —— 若中途失败，逆序执行：重新 `EnableOAuthClient` 已暂停的客户端 -> `uc.authz.SetProjectDeleted(cleanupCtx, name.Project, false)` -> `uc.projects.Undelete(cleanupCtx, ...)`，返回 `503`。
   - `UndeleteProject`：
     1) `restored, err := uc.projects.Undelete(...)`
     2) `uc.authz.SetProjectDeleted(ctx, name.Project, false)` —— 失败则回滚 `uc.projects.SoftDelete(cleanupCtx, ...)` 并返回 `503`。
     3) 循环调用 `uc.identityClients.EnableOAuthClient` —— 若中途失败，逆序执行：重新 `DisableOAuthClient` 已恢复的客户端 -> `uc.authz.SetProjectDeleted(cleanupCtx, name.Project, true)` -> `uc.projects.SoftDelete(cleanupCtx, ...)`，返回 `503`。

## 5. 兼容性、风险与运维考量

- **本地/集群 OpenFGA 模型升级顺序**：合入代码后，运行环境通过 `just openfga-model-apply`（或 Tilt 自动初始化）升级 `resourcemanager.fga` 模型。若本地开发库中存在升级前已处于 `FROZEN` 的组织或已处于软删态的项目，再次执行一次解冻/冻结或恢复/软删（或 `just dev-reset`）即可对齐状态元组。
- **回滚策略**：Proto 变更为 `AuthzRule.target` 新增字段号 `6`（向前向后兼容，既有使用 `resource_id` 和 `resource_id_field` 的所有 `.proto` 无需改动即可重新生成）；若需回滚，按逆序还原 `app/resourcemanager` + `resourcemanager.fga`、`security/authz` + `protoc-gen-plateau-authz`、`crud` + `protoc-gen-plateau-crud` 并执行 `just gen` 即可。
