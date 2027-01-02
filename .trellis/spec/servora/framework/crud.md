# CRUD 运行时与适配契约

适用于 `../servora/crud`、`../servora/crud/slice`、`../servora/crud/mapper` 以及独立子模块 `../servora/infra/{entgo,k8s,clickhouse,gorm}/crud`。应用层组合方式见 [服务 CRUD 规范](../../service/backend/crud.md)，这里定义框架共享运行时与多存储后端适配能力。

## 1. 模块布局与职责

- `crud`（位于根模块，含 `identifier.go`、`plan.go`、`list.go`、`filter.go`、`page_token.go`）：`NewUUIDv7` / `NewETag` 统一资源标识与弱 ETag 生成、`ResourcePlan` 不可变资源计划、Create/Update/List 预处理、`PreparedUpdate.ApplyTo` 局部合并、AIP-160 确定性过滤子集、page token 编解码与响应清理。不处理 URL 编码、事务或 repository 查询编排。
- `crud/slice`（位于根模块，零外部依赖）：面向内存切片（如 Kubernetes CRD 列表、聚合结果与单元测试 Fake 仓储）的 `ListFields[T]` 与 `List`，提供 AIP-160 过滤、确定性 `NULLS LAST` 排序与带上下文指纹的 keyset 游标分页。
- `crud/mapper`（位于根模块）：ORM 无关的读投影 `ResourceMapper[DTO, PO]` 与写向投影 `SpecMapper[DTO, Spec]`（支持同名与缩写大小写无关匹配、点分 Go 路径、前缀展开 `WithStructPrefix`、`WithOptions`、单值嵌套子结构与 `repeated` 结构切片递归映射、`WithEnum`、`WithFlatten`、`WithFieldMapping`、`WithConverters`、`WithResourceName`、`WithPostToDTOHook`）。
- `infra/entgo/crud`（位于 `infra/entgo` 独立子模块）：Ent `ListFields` 查询绑定与执行（含 `WithEnum` 字符串存储枚举游标/SQL 转换）以及非泛型 `*ClearHelper` 更新清空契约。
- `infra/k8s/crud`（位于 `infra/k8s` 独立子模块）：面向 `controller-runtime` `client.Client` 的泛型 CRD/资源读写操作（`Get`、`Create`、`ListNamespace`、`Update`、`Delete`，内置 `ResourceVersion` 并发控制、`WithExpectedEtag`/`WithAllowMissing`/`WithPreDeleteMutate`）、K8s 错误归类（`ClassifyError` 与哨兵错误）以及 `ResourceMapper` 辅助选项（`WithTimeConverters`、`WithConditionStatus`、`WithObjectMeta`）。
- `infra/clickhouse/crud`（位于 `infra/clickhouse` 独立子模块）：ClickHouse 原生 SQL `ListFields[Row]`、`BuildListSQL` 与 `List`（支持显式表列白名单、`FINAL` 表语法、附加 `SETTINGS`、业务 `BaseWhere`、`NULLS LAST` 排序与 keyset 游标分页）。
- `infra/gorm/crud`（位于 `infra/gorm` 独立子模块）：GORM `ListFields[PO]`、`List` 与 `ClearHelper.ClearMap`（输出 `map[string]any` 供 `db.Updates(...)` 安全写零值与 `NULL`）。

## 2. 核心签名与契约

- **资源标识与乐观锁令牌生成**：
  - `NewUUIDv7() (string, error)`：生成时间有序的 RFC 9562 UUIDv7 字符串标识。
  - `NewETag() (string, error)`：基于 12 字节密码学随机源生成不透明 RFC 9110 弱 ETag 并发控制令牌（`W/"<24位hex>"`）。各微服务统一直接调用，不在各自的 `biz` 层重复定义私有副本或透传包装。
- **ResourcePlan 构建与读写预处理**：
  - `MustBuildResourcePlan[R proto.Message](descriptor)`：只接受与泛型资源一致、声明非空 `google.api.resource` `type` 与至少一个 `pattern`、且顶层恰有一个 singular `string` `IDENTIFIER` 的消息（嵌套 `OUTPUT_ONLY` / `IMMUTABLE` 子消息内的 `IDENTIFIER` 不计入宿主主键；只读/不可变祖先下的子字段在 `ResourcePlan` 与 `<Resource>UpdateFields` 中统一归为非可写）。保留全部 pattern 进行匹配，不任选首项。
  - `plan.PrepareCreate(resource) (PreparedCreate[R], error)`：校验 `REQUIRED` 非空、克隆并清理客户端传入的 `IDENTIFIER` / `OUTPUT_ONLY`，保留 `INPUT_ONLY`。
  - `plan.PrepareUpdate(resource, mask, opts ...UpdateOption) (PreparedUpdate[R], error)`：显式 mask 去重并按 canonical `snake_case` 排序，拒绝 `*` 混用及父子路径重叠；省略 mask 时仅按 Proto presence 或非零值选择可写字段（省略 mask 不能表达 scalar clear）。排除系统字段，将可变叶子写入 `WriteMask()`，`IMMUTABLE` 转为 `ValidateImmutable(current)` 比较意图；当可选子消息在请求中显式置 `nil` 且处于更新掩码中时，跳过其内部子字段的 `REQUIRED` 校验并记录清零意图。若资源顶层声明 `string etag`，自动提取为 `PreparedUpdate.Etag()`，亦可通过 `WithExpectedEtag` / `WithAllowMissing` 显式覆盖。
  - `PreparedUpdate.Has(FieldPath)`：判断目标字段或任意后代路径是否进入写掩码（或被清零）。
  - `PreparedUpdate.IsCleared(FieldPath)`：判断目标字段或其外层可选子消息在本次更新中是否被显式清空。
  - `PreparedUpdate.ApplyTo(current R) (R, error)`：先执行 `ValidateImmutable(current)`，克隆 `current` 后按 `WriteMask()` 与清零子消息集合合并 `Resource()` 的变更并返回新的资源副本（包含真实 `oneof` 空子消息分支切换），消除各服务手写 `mergeXxx` 样板。
  - `plan.PrepareList(ListInput) (ListQuery, error)`：以固定安全上限（filter 8 KiB / 128 AST 节点 / 8 层深度 / 64 个 OR 项；order_by 2 KiB / 8 项；page_size 默认 50、上限 1000）解析列表查询并解码 page token。
  - `MapListResult(source ListResult[S], items []T) ListResult[T]`：转换列表元素类型并无损保留 `NextPageToken()` 与 `TotalSizePtr()`（`include_total=false` 时为 `nil`）。
  - `plan.ToResponse(R)` / `plan.ToResponses([]R)`：校验 canonical `name`、克隆消息并递归清除嵌套与列表消息中的 `INPUT_ONLY` 字段。
- **读写投影 `crud/mapper`**：
  - `WithEnum[S any, E ~int32](fromStorage func(S) (E, error))`：一次性注册 `S -> E`、`S -> *E` 与 `*S -> *E` 转换器。
  - `WithStructPrefix(prefixes ...string)` 与点分源路径（如 `WithFieldMapping("Spec.DisplayName", ...)`）：直接从 `Spec` / `Status` 嵌套结构体展开映射到 Proto 顶层或嵌套消息；`WithOptions(opts ...Option)` 支持组合共享选项包（如 `k8scrud.WithObjectMeta(...)`）。
  - 递归嵌套结构与切片映射：同名或映射目标为 Proto 子消息或 `repeated` 子消息切片时自动递归投影，子消息所有源字段为空时保持 `nil`。
  - `NewSpecMapper[DTO proto.Message, Spec any](opts ...SpecOption)`：构建期预检 DTO -> 目标 Go `Spec` 结构体的字段映射，`TryToSpec` 返回错误，`ToSpec` 遇错 panic；支持 Proto `enum` / `string` / `optional` / 嵌套结构体与子切片写向投影。
- **多后端适配**：
  - `crud/slice`：`NewListFields[T]`（普通结构体 `Bind` / `BindEnum` / `CursorKey`，`proto.Message` 零闭包反射绑定 `BindProto` / `FilterProtoFields` / `OrderProtoFields` / `FilterOrderProtoFields` / `ProtoCursorKey`，以及 `DefaultOrder`）+ `List(items, query, fields, scopeFingerprint)`。
  - `infra/entgo/crud`：`WithEnum` 同时绑定枚举过滤转换、keyset 游标编解码、比较 profile 与 SQL `CASE` 表达式；`NewClearHelper` 支持 `RenameClear`、`ClearValue`、`RenameClearValue` 与 `ClearCustom`。
  - `infra/k8s/crud`：`Get` / `Create` / `ListNamespace` / `Update` / `Delete` 与 `WithTimeConverters` / `WithConditionStatus` / `WithObjectMeta` / `ClassifyError`。
  - `infra/clickhouse/crud`：`NewListFields[Row]`（`Columns`、`Bind`、`WithEnum`、`DefaultOrder`、`CursorKey`）+ `BuildListSQL` / `List`（参数化 `?` 绑定与 `TableSpec`）。
  - `infra/gorm/crud`：`NewListFields[PO]` + `List` 与 `NewClearHelper` / `ClearMap`（输出 `map[string]any` 避免 GORM `Updates(struct)` 忽略零值）。

## 3. 校验与错误矩阵

- 框架仅在输入/契约违规时返回 `servora.crud.v1.CrudErrorReason`：
  - 非法资源名或段含 `/` -> `INVALID_RESOURCE_NAME`
  - page token 版本、查询指纹（含 `servora.crud.filter.v1`、排序、collection、业务 scope）或游标类型失配 -> `INVALID_PAGE_TOKEN`
  - 未开放字段、内部通配 `"foo*bar"`、超限 AST -> `INVALID_FILTER` / `INVALID_ORDER_BY`
  - 未知/只读/重叠/非法遍历路径 -> `INVALID_FIELD_MASK`
  - `REQUIRED` 缺失或 `IMMUTABLE` 变更 -> `INVALID_FIELD_VALUE`
  - 仓储返回空指针或非法 canonical `name` -> `INTERNAL`
- 存储事实（NotFound、唯一冲突、ETag 不匹配）与授权策略均由各服务业务错误表达，不由 CRUD 框架推导；`infra/k8s/crud` 提供独立的哨兵错误（`ErrNotFound`、`ErrAlreadyExists`、`ErrConflict`、`ErrEtagMismatch`、`ErrInvalid`、`ErrForbidden`、`ErrQuotaExceeded`、`ErrUnavailable`）供业务层映射。

## 4. 易错约束

> **Warning**: `entcrud.ClearValue(path, value)` 底层调用生成的 `mutation.SetField(column, value)`，传入的 `value` 动态类型必须与 Ent Schema 字段类型严格一致（例如 `field.Int32("sort_order")` 必须传 `int32(0)`，传入无类型 `0` 会被推导为 `int` 导致运行时类型断言失败）。列表/字典字段（`IsList` / `IsMap`）的空集合替换由仓储显式 setter 处理，不放入 `ClearHelper`。

## 5. 必测检查项

- 在 `../servora` 运行 `GOWORK=off go test -race -count=1 ./crud/...` 及在 `../servora/infra/{entgo,k8s,clickhouse,gorm}` 分别运行 `GOWORK=off go test -race -count=1 ./...`。
- 跨 Go/TS 一致性向量位于 [`../servora/crud/testdata/string_matches.json`](../../../../../servora/crud/testdata/string_matches.json) 与 [`../servora/crud/testdata/resource_names.json`](../../../../../servora/crud/testdata/resource_names.json)，修改规则时必须双端同步验证。
