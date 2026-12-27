# CRUD 生态

Servora CRUD 是一组显式组合的资源 API 组件（由母框架 `github.com/Servora-Kit/servora` 与 `@servora/proto-utils` 提供，供 Plateau 各微服务统一消费）。它从 Proto resource descriptor 生成类型化资源名、全量字段集与可写字段集，在 service 层规范化 List、FieldMask 与字段生命周期，在 data 层把后端中立查询与掩码清空绑定到持久化实现。

它不是自动生成 repository 的 Active Record 框架，也不接管授权、租户、事务、业务错误或存储模型。

## 组件与职责

| 组件 | 路径 / 包名 | 职责 |
|---|---|---|
| 公共协议 | `buf.build/servora/servora`（`servora/crud/v1`） | CRUD 框架错误 reason（`CrudErrorReason`）、服务端 page-token payload |
| 代码生成器 | `github.com/Servora-Kit/servora/cmd/protoc-gen-servora-crud` | Go `*_crud.pb.go` 与 TS `*.crud.ts`：资源类型、descriptor、`*Fields`、`*UpdateFields`、资源名 helper |
| Go runtime | `github.com/Servora-Kit/servora/crud` | `ResourcePlan`（`plan.go`）、`ListQuery`/`ListResult`（`list.go`）、AIP-160 过滤（`filter.go`）、page token（`page_token.go`） |
| 读映射 | `github.com/Servora-Kit/servora/crud/mapper` | PO -> 资源 PB 的同名映射、`WithEnum`、`WithFlatten`、`WithFieldMapping`、`WithConverters`、`WithResourceName`、`WithPostToDTOHook` |
| Ent adapter | `github.com/Servora-Kit/servora/infra/entgo/crud` | `ListFields`（含 `WithEnum`）、filter/order/keyset/Count、非泛型 `*ClearHelper` |
| TypeScript runtime | `@servora/proto-utils/crud` | `buildUpdatePatch`、`makeUpdateMask`、`buildFilter`、`enumFilterValue`、`buildOrderBy`、双向游标分页状态机、`ResourceNameError` |

标准数据流：

```text
RPC request
  -> service: ParseXxxName + ResourcePlan.{PrepareCreate,PrepareUpdate,PrepareList}
  -> biz: typed Name + PreparedCreate/PreparedUpdate (by value) + ListQuery + business scope
  -> data: Ent predicate + ListFields + scope fingerprint + ClearHelper
  -> ResourceMapper + crud.MapListResult
  -> service: ResourcePlan.{ToResponse,ToResponses}
```

所有静态组件（`ResourcePlan`、`ResourceMapper`、`ListFields`、`ClearHelper`）都在 provider 构造期创建一次；配置不合法在应用启动期立即失败。

## 定义标准资源

资源必须完整声明 `google.api.resource`，且顶层恰有一个 `string name` `IDENTIFIER` 字段，才会进入标准 CRUD 生成路径：

```proto
import "google/api/field_behavior.proto";
import "google/api/resource.proto";
import "google/protobuf/timestamp.proto";

message User {
  option (google.api.resource) = {
    type: "identity.plateau.dev/User"
    pattern: "users/{user}"
    singular: "user"
    plural: "users"
  };

  string name = 1 [(google.api.field_behavior) = IDENTIFIER];
  optional string email = 2 [
    (google.api.field_behavior) = REQUIRED,
    (google.api.field_behavior) = IMMUTABLE
  ];
  optional UserProfile profile = 3 [(google.api.field_behavior) = OPTIONAL];
  optional string temporary_password = 4 [
    (google.api.field_behavior) = OPTIONAL,
    (google.api.field_behavior) = INPUT_ONLY
  ];
  string etag = 5 [(google.api.field_behavior) = OUTPUT_ONLY];
  google.protobuf.Timestamp create_time = 100 [(google.api.field_behavior) = OUTPUT_ONLY];
  google.protobuf.Timestamp update_time = 101 [(google.api.field_behavior) = OUTPUT_ONLY];
}
```

客户端可写的 singular scalar 应使用 `optional` 明确记录字段是否已设置，以便区分“未提供”“Set 零值”与“FieldMask 选中但值缺省的 Clear”。

生成命令：

```bash
GOWORK=off just api        # 仅公开 Go / TS 契约
GOWORK=off just gen        # 全量生成，含公开契约与服务私有产物
GOWORK=off just gen-check  # 在干净候选版本上校验生成漂移
```

Go 伴随文件 `*_crud.pb.go` 提供：

- `<Resource>ResourceType` 与 `<Resource>CRUDDescriptor()`；
- `<Resource>Fields`（全量字段路径）与 `<Resource>UpdateFields`（客户端可写字段路径，自动剔除 `IDENTIFIER`、`OUTPUT_ONLY`、`IMMUTABLE` 及只读/不可变祖先下的子字段）；
- `<Resource>Name`、`New<Resource>Name`、`Parse<Resource>Name`、`Validate()`、`Format()` 与 `MustFormat()`（解析或校验失败返回 `400 CRUD_ERROR_REASON_INVALID_RESOURCE_NAME`；`MustFormat()` 用于已知合法内部 ID 的零样板格式化）。

## ResourcePlan 与 service 层用法

在 service 构造函数中初始化不可变 `ResourcePlan`：

```go
plan := crud.MustBuildResourcePlan[*identityv1.User](identityv1.UserCRUDDescriptor())
```

### Create

```go
name := identityv1.NewUserName(userID)
if err := name.Validate(); err != nil {
    return nil, err
}
prepared, err := s.plan.PrepareCreate(req.GetUser())
if err != nil {
    return nil, err
}
created, err := s.uc.CreateUser(ctx, name, prepared)
if err != nil {
    return nil, err
}
return s.plan.ToResponse(created)
```

`PrepareCreate` 校验 `REQUIRED` 字段存在且非空，克隆消息并清除客户端写入的 `IDENTIFIER` 与 `OUTPUT_ONLY` 字段，同时保留 `INPUT_ONLY` 字段供 `biz` 消费。

### Update 与 FieldMask

```go
name, err := identityv1.ParseUserName(req.GetUser().GetName())
if err != nil {
    return nil, err
}
prepared, err := s.plan.PrepareUpdate(req.GetUser(), req.GetUpdateMask())
if err != nil {
    return nil, err
}
updated, err := s.uc.UpdateUser(ctx, name, prepared)
if err != nil {
    return nil, err
}
return s.plan.ToResponse(updated)
```

Update 规则：

- 省略 `update_mask` 时，按字段设置状态（`HasPresence` 或非零值）推导隐式掩码；省略掩码不能表达标量字段清空。
- 显式 `update_mask` 使用 Proto `snake_case` 路径；重复路径自动去重排序，祖先/后代重叠、未知路径和非法列表/字典元素遍历返回 `INVALID_FIELD_MASK`；`*` 只能单独出现并展开为全部可写叶子路径。
- 掩码命中存在值表示 Set；命中 optional/message 缺省值表示 Clear；repeated/map 采用整体 Replace（空切片/空字典表示清空集合）。
- `PreparedUpdate.Has(identityv1.UserUpdateFields.ProfileNickname)` 在 `biz` 层以编译期类型安全的方式检查字段或其子字段是否在本次写掩码内。
- 若资源顶层声明 `string etag`，`PrepareUpdate` 自动提取 `req.GetUser().GetEtag()` 到 `prepared.Etag()`；当 RPC 请求外层单独携带 `etag` 或 `allow_missing` 时，可通过 `crud.WithEtag(req.GetEtag())`、`crud.WithAllowMissing(req.GetAllowMissing())` 覆盖。
- `IMMUTABLE` 字段不会进入可变 `WriteMask()`，调用方可在需要同值比对时执行 `prepared.ValidateImmutable(current)`。

### List 与分页语义

```go
query, err := s.plan.PrepareList(crud.ListInput{
    Collection:   "users",
    PageSize:     req.GetPageSize(),
    PageToken:    req.GetPageToken(),
    Skip:         req.GetSkip(),
    Filter:       req.GetFilter(),
    OrderBy:      req.GetOrderBy(),
    IncludeTotal: req.GetIncludeTotal(),
})
```

- **边缘通配符**：字符串字段在 `=` / `!=` 下支持确定性边缘通配（`"foo"` 精确匹配、`"foo*"` 前缀、`"*foo"` 后缀、`"*foo*"` 包含、` "*"` 非空列匹配）；去除边缘 `*` 后仍含未转义 `*` 的内部 glob（如 `"foo*bar"`）返回 `INVALID_FILTER`。字面量 `*` 与 `\` 分别写作 `\*` 与 `\\`。
- **安全上限**：内置固定安全上限（filter 最大 8 KiB / 128 AST 节点 / 8 层深度 / 64 个 OR 分支；order_by 最大 2 KiB / 8 个排序项；page_size 默认 50、最大 1000）。
- **游标令牌绑定**：`page_token` 指纹绑定资源类型、`Collection`、规范化过滤 AST、固定过滤配置 `servora.crud.filter.v1`、最终稳定排序、字段比较配置与业务 `scope`；任一条件变化都会拒绝旧令牌并返回 `INVALID_PAGE_TOKEN`。
- **总数可选计算**：仅 `IncludeTotal: true` 时执行 `COUNT`；服务层统一通过 `result.TotalSizePtr()` 赋值给 Proto `optional int64 total_size`。

### Response 清理

所有单资源与列表响应（含包装消息内的资源字段）均须经过 `plan.ToResponse` / `plan.ToResponses`，完成 canonical `name` 校验、深拷贝隔离以及递归剥离嵌套和列表消息中的 `INPUT_ONLY` 字段。

## ResourceMapper：单向读投影

持久化模型（Ent Entity、ClickHouse Row 等）到资源 PB 的读投影统一使用 `crud/mapper`：

```go
resourceMapper, err := mapper.NewResourceMapper[*identityv1.User, ent.User](
    mapper.WithEnum(biz.UserStatusFromStorage),
    mapper.WithFlatten(identityv1.UserFields.Profile),
    mapper.WithFieldMapping("ID", identityv1.UserFields.UserId),
    mapper.WithResourceName(func(po *ent.User) (string, error) {
        return identityv1.NewUserName(po.ID).Format()
    }),
)
```

- `WithEnum(fromStorage)`：自动注册 `S -> E`、`S -> *E` 与 `*S -> *E` 三种枚举读转换，覆盖必选、proto3 optional 与可空数据库列。
- `WithFlatten`：将扁平 PO 上的同名导出字段按需投影到单值子消息（子消息源字段全为空时保持 `nil`）。
- `WithFieldMapping`：字段改名或显式投影到顶层/嵌套字段路径。
- `WithPostToDTOHook`：补充关联聚合、派生展示字段等后处理逻辑。
- `WithResourceName`：生成 canonical `IDENTIFIER` 名称。

读取时直接调用 `r.mapper.ToDTO(row)` 或 `r.mapper.ToDTOs(rows)`；列表投影后搭配 `crud.MapListResult(result, items)` 直接保留分页令牌与总数指针。

## Ent ListFields 与 ClearHelper

### ListFields 与字符串枚举绑定

```go
fields, err := entcrud.NewListFields[*ent.User](
    entcrud.Columns(entuser.ValidColumn),
    entcrud.Bind(identityv1.UserFields.UserId, entuser.FieldID).Filter().Order(),
    entcrud.WithEnum(
        entcrud.Bind(identityv1.UserFields.Status, entuser.FieldStatus).Filter().Order(),
        biz.UserStatusToStorage,
        biz.UserStatusFromStorage,
    ),
    entcrud.Bind(identityv1.UserFields.Nickname, entuser.FieldNickname).Filter().Order().Nullable(),
    entcrud.Bind(identityv1.UserFields.CreateTime, entuser.FieldCreateTime).Filter().Order(),
    entcrud.DefaultOrder(identityv1.UserFields.CreateTime, crud.OrderDescending),
    entcrud.CursorKey[string](entuser.FieldID, crud.OrderAscending),
)
```

- 仅显式声明 `.Filter()` / `.Order()` 的字段对外开放查询。
- `entcrud.WithEnum` 同时接管过滤值转换、游标编解码与 SQL `CASE` 排序/keyset 比较表达式，确保字符串存储列在多页游标续页时按 Proto 枚举顺序严格比较，无需手写 `QueryConverter` / `CursorConverter`。
- `Nullable()` 统一采用升序和降序均 `NULLS LAST` 的跨方言排序与游标比较规则。

### 非泛型 ClearHelper

当 `WriteMask` 选中某个 optional 字段但消息中该字段未设置时，`*entcrud.ClearHelper` 默认对同名可空 Ent 列调用 `ClearField`，特殊存储语义通过声明式绑定覆盖：

```go
clear, err := entcrud.NewClearHelper(
    entcrud.RenameClear(identityv1.OAuthClientUpdateFields.Description, oauthclient.FieldDescription),
    entcrud.RenameClear(identityv1.OAuthClientUpdateFields.LogoUri, oauthclient.FieldLogoURI),
    entcrud.ClearValue(identityv1.OAuthClientUpdateFields.Trusted, false),
)

if err != nil {
    return err
}
if err := clear.Apply(prepared.Resource(), prepared.WriteMask(), upd.Mutation()); err != nil {
    return err
}
```

注意：`ClearValue` / `RenameClearValue` 传入的默认值类型必须与 Ent Schema 列类型严格一致（例如 `field.Int32` 必须传 `int32(0)`）。已设置字段与 repeated/map 空集合替换仍由仓储显式 setter 处理。

## 框架错误与业务错误

`servora.crud.v1.CrudErrorReason` 仅用于框架自身的输入与契约校验（`INVALID_RESOURCE_NAME`、`INVALID_PAGE_TOKEN`、`INVALID_FILTER`、`INVALID_ORDER_BY`、`INVALID_FIELD_MASK`、`INVALID_FIELD_VALUE`、`INTERNAL`）。资源不存在、唯一约束冲突、ETag 冲突、软删除状态及权限策略均由各微服务自身的领域错误定义并映射。

## TypeScript 客户端

`protoc-gen-servora-crud target=ts` 生成 `*.crud.ts`，配合 `@servora/proto-utils/crud` 完成类型安全的筛选、排序、差量更新补丁构建与双向游标分页：

```ts
import type { UserStatus } from "@plateau/api/plateau/identity/v1"
import { OAuthClientUpdateFields } from "@plateau/api/plateau/identity/v1/oauth_client.crud"
import { UserFields, UserName } from "@plateau/api/plateau/identity/v1/user.crud"
import {
  applyCursorPage,
  buildFilter,
  buildOrderBy,
  buildUpdatePatch,
  createCursorPagination,
  enumFilterValue,
  filterContains,
  nextCursorPage,
} from "@servora/proto-utils/crud"

const resourceName = UserName.format({ user: "u_01" })
const filter = buildFilter(UserFields, {
  and: [
    { field: UserFields.email, operator: "=", value: filterContains("alice") },
    { field: UserFields.status, operator: "=", value: enumFilterValue<UserStatus>("USER_STATUS_ACTIVE") },
  ],
})
const orderBy = buildOrderBy(UserFields, [{ field: UserFields.createTime, direction: "desc" }])

const patch = buildUpdatePatch(OAuthClientUpdateFields, initialValues, nextValues, {
  clearableFields: ["description", "logoUri"],
})
// patch.hasChanges / patch.body / patch.updateMask

const page1 = applyCursorPage(createCursorPagination(20), {
  itemCount: response.users?.length ?? 0,
  nextPageToken: response.nextPageToken,
  totalSize: response.totalSize,
})
const page2 = nextCursorPage(page1.state)
```

## 验证命令

```bash
export GOWORK=off
just gen-check
just lint
just test
just web::lint
just web::test
just web::build
```

仓储映射及可空字段清理见 [Identity OAuth 客户端](../app/identity/service/internal/data/oauth_client.go)。需要验证真实 PostgreSQL 行为时，按 [Identity 集成测试](identity.md#验证) 配置独立测试库。
