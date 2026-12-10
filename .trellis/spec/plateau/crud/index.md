# CRUD 运行时与适配契约

适用于 `crud`、`crud/mapper` 和 `infra/entgo/crud`。应用层组合方式见 [服务 CRUD 规范](../../service/backend/crud.md)，这里仅定义共享运行时与 ORM 适配能力。

## 1. 模块布局与职责

- `crud`（5 个核心文件：`identifier.go`、`plan.go`、`list.go`、`filter.go`、`page_token.go`）：`NewUUIDv7` / `NewETag` 统一资源标识与弱 ETag 生成、`ResourcePlan` 不可变资源计划、Create/Update/List 预处理、AIP-160 确定性过滤子集、page token 编解码与响应清理。不处理 URL 编码、事务或 repository 查询编排。
- `crud/mapper`：ORM 无关的 PO → 资源 PB 单向读投影（同名字段复制、`WithEnum`、`WithFlatten`、`WithFieldMapping`、`WithConverters`、`WithResourceName`、`WithPostToDTOHook`）。
- `infra/entgo/crud`：`ListFields` 查询绑定与执行（含 `WithEnum` 字符串存储枚举游标/SQL 转换）以及非泛型 `*ClearHelper` 更新清空契约。

## 2. 核心签名与契约

- **资源标识与乐观锁令牌生成**：
  - `NewUUIDv7() (string, error)`：生成时间有序的 RFC 9562 UUIDv7 字符串标识。
  - `NewETag() (string, error)`：基于 12 字节密码学随机源生成不透明 RFC 9110 弱 ETag 并发控制令牌（`W/"<24位hex>"`）。各微服务统一直接调用，不在各自的 `biz` 层重复定义私有副本或透传包装。
- **ResourcePlan 构建与读写预处理**：
  - `MustBuildResourcePlan[R proto.Message](descriptor)`：只接受与泛型资源一致、声明非空 `google.api.resource` `type` 与至少一个 `pattern`、且顶层恰有一个 singular `string` `IDENTIFIER` 的消息（嵌套 `OUTPUT_ONLY` / `IMMUTABLE` 子消息内的 `IDENTIFIER` 不计入宿主主键；只读/不可变祖先下的子字段在 `ResourcePlan` 与 `<Resource>UpdateFields` 中统一归为非可写）。保留全部 pattern 进行匹配，不任选首项。
  - `plan.PrepareCreate(resource) (PreparedCreate[R], error)`：校验 `REQUIRED` 非空、克隆并清理客户端传入的 `IDENTIFIER` / `OUTPUT_ONLY`，保留 `INPUT_ONLY`。
  - `plan.PrepareUpdate(resource, mask, opts ...UpdateOption) (PreparedUpdate[R], error)`：显式 mask 去重并按 canonical `snake_case` 排序，拒绝 `*` 混用及父子路径重叠；省略 mask 时仅按 Proto presence 或非零值选择可写字段（省略 mask 不能表达 scalar clear）。排除系统字段，将可变叶子写入 `WriteMask()`，`IMMUTABLE` 转为 `ValidateImmutable(current)` 比较意图；`PreparedUpdate.Has(FieldPath)` 判断字段或后代是否进入写掩码。若资源顶层声明 `string etag`，自动提取为 `PreparedUpdate.Etag()`，亦可通过 `WithEtag` / `WithAllowMissing` 显式覆盖。
  - `plan.PrepareList(ListInput) (ListQuery, error)`：以固定安全上限（filter 8 KiB / 128 AST 节点 / 8 层深度 / 64 个 OR 项；order_by 2 KiB / 8 项；page_size 默认 50、上限 1000）解析列表查询并解码 page token。
  - `MapListResult(source ListResult[S], items []T) ListResult[T]`：转换列表元素类型并无损保留 `NextPageToken()` 与 `TotalSizePtr()`（`include_total=false` 时为 `nil`）。
  - `plan.ToResponse(R)` / `plan.ToResponses([]R)`：校验 canonical `name`、克隆消息并递归清除嵌套与列表消息中的 `INPUT_ONLY` 字段。
- **读投影 `crud/mapper`**：
  - `WithEnum[S any, E ~int32](fromStorage func(S) (E, error))`：一次性注册 `S -> E`、`S -> *E` 与 `*S -> *E` 转换器。
  - `WithFlatten` 与 `WithFieldMapping`：支持单层/多层单值嵌套子消息映射（拒绝列表、字典、WKT 遍历、同名歧义与父子路径重叠；子消息所有源字段为空时保持 `nil`）。`TryToDTO` 返回错误，`ToDTO`/`ToDTOs` 遇映射错误直接 panic。
- **Ent 适配 `infra/entgo/crud`**：
  - `WithEnum[E ~int32, S ~string](binding FieldBinding, toStorage func(E) (S, error), fromStorage func(S) (E, error)) FieldBinding`：同时绑定枚举过滤转换、keyset 游标编解码、比较 profile 与 SQL `CASE` 表达式（保证字符串列按枚举数值语义或显式比较规则分页，并在 SQLite/MySQL 字符串比较上强制 UTF-8 binary 排序规则以对齐PostgreSQL）。
  - `NewClearHelper(bindings ...ClearBinding) (*ClearHelper, error)`：支持同名可空列默认 `ClearField`、`RenameClear(path, column)`、`ClearValue(path, value)`、`RenameClearValue(path, column, value)` 与 `ClearCustom[M](path, fn)`。

## 3. 校验与错误矩阵

- 框架仅在输入/契约违规时返回 `plateau.crud.v1.CrudErrorReason`：
  - 非法资源名或段含 `/` -> `INVALID_RESOURCE_NAME`
  - page token 版本、查询指纹（含 `plateau.crud.filter.v1`、排序、collection、业务 scope）或游标类型失配 -> `INVALID_PAGE_TOKEN`
  - 未开放字段、内部通配 `"foo*bar"`、超限 AST -> `INVALID_FILTER` / `INVALID_ORDER_BY`
  - 未知/只读/重叠/非法遍历路径 -> `INVALID_FIELD_MASK`
  - `REQUIRED` 缺失或 `IMMUTABLE` 变更 -> `INVALID_FIELD_VALUE`
  - 仓储返回空指针或非法 canonical `name` -> `INTERNAL`
- 存储事实（NotFound、唯一冲突、ETag 不匹配）与授权策略均由各服务业务错误表达，不由 CRUD 框架推导。

## 4. 易错约束与反例对比

> **Warning**: `entcrud.ClearValue(path, value)` 底层调用生成的 `mutation.SetField(column, value)`，传入的 `value` 动态类型必须与 Ent Schema 字段类型严格一致（例如 `field.Int32("sort_order")` 必须传 `int32(0)`，传入无类型 `0` 会被推导为 `int` 导致运行时类型断言失败）。列表/字典字段（`IsList` / `IsMap`）的空集合替换由仓储显式 setter 处理，不放入 `ClearHelper`。

#### Wrong
```go
// 错误 1：手拼资源名与裸字符串判断写掩码
dto.Name = "users/" + po.ID
if slices.Contains(mask.GetPaths(), "display_name") { ... }
// 错误 2：Int32 列使用 untyped 0 配置 ClearValue
entcrud.ClearValue(pagev1.PageUpdateFields.SortOrder, 0)
```

#### Correct
```go
// 正确：使用生成伴随符号与精确列类型
dto.Name = userv1.NewUserName(po.ID).MustFormat()
if prepared.Has(clientv1.OAuthClientUpdateFields.DisplayName) { ... }
entcrud.ClearValue(pagev1.PageUpdateFields.SortOrder, int32(0))
```

## 5. 必测检查项

- 运行 `go test -race -count=1 ./crud/... ./infra/entgo/crud/...`（覆盖内存 SQLite live contract；PostgreSQL 契约通过 `PLATEAU_ENT_POSTGRES_DSN` 在隔离 Schema 验证）。
- 跨 Go/TS 一致性向量位于 [string_matches.json](../../../../crud/testdata/string_matches.json) 与 [resource_names.json](../../../../crud/testdata/resource_names.json)，修改规则时必须双端同步验证。
