# CRUD 生态重构技术方案（Design）

## 1. 架构概览与模块划分

重构后的 CRUD 生态保持显式组合与“无隐式事务/授权”的核心原则，将分散、重复与零调用的浅层抽象压缩为四个职责清晰的深模块：

| 模块 | 文件结构 | 核心职责 |
| --- | --- | --- |
| `cmd/protoc-gen-plateau-crud` | 现有 6 个生成器文件（增强 `generate_go.go`） | 编译期生成资源类型常量、Descriptor、`<Resource>Fields`、`<Resource>UpdateFields` 与带 `MustFormat()` 的强类型 `<Resource>Name` |
| `crud/` | `plan.go`、`list.go`、`filter.go`、`page_token.go`（4 个生产文件 + 4 个测试文件） | 存储无关的 `ResourcePlan[R]`（含 `PrepareCreate` / `PrepareUpdate` / `PrepareList` / `ToResponse(s)`）、`FieldPath`、AIP-160/132 解析、`ListResult` 与游标令牌编解码/指纹校验 |
| `crud/mapper/` | `mapper.go`、`converter.go` | ORM 无关的 PO → Proto DTO 读投影，新增 `WithEnum` 一次覆盖值与指针目标类型 |
| `infra/entgo/crud/` | `list_fields.go`、`list_execution.go`、`query_binding.go`、`clear.go` | Ent 查询适配（内聚排序组装逻辑，新增修复双向 Keyset 闭环的 `WithEnum`）与基于 `ent.Mutation` 的无泛型噪音 `ClearHelper` |

---

## 2. 核心接口与契约设计

### 2.1 `crud/`（归并为 4 个生产文件）

#### (1) `crud/plan.go`（整合原 `plan.go`、`lifecycle.go`、`mask.go`、`response.go`、`name.go`、`errors.go`）
- **统一字段身份与协议错误导出**：
  ```go
  type FieldPath interface {
      String() string
      Descriptor() protoreflect.FieldDescriptor
  }
  ```
  `crud/mapper` 与 `infra/entgo/crud` 直接复用 `type FieldPath = crud.FieldPath`（或直接引用 `crud.FieldPath`），消除重复接口定义。协议错误构造函数收敛于 `plan.go`（导出必要构造器供 `infra/entgo/crud` 复用，删除 `infra/entgo/crud` 重复的错误拼装函数）。
- **`ResourcePlan[R]` 构造与选项**：
  ```go
  func BuildResourcePlan[R proto.Message](descriptor protoreflect.MessageDescriptor, opts ...PlanOption) (*ResourcePlan[R], error)
  func MustBuildResourcePlan[R proto.Message](descriptor protoreflect.MessageDescriptor, opts ...PlanOption) *ResourcePlan[R]

  func WithPageSize(defaultSize, maxSize int32) PlanOption
  func WithPageTokenCodec(codec PageTokenCodec) PlanOption
  ```
  - 内置固定安全常量：`filterMaxBytes = 8192`、`filterMaxNodes = 128`、`filterMaxDepth = 8`、`filterMaxORTerms = 64`、`orderMaxBytes = 2048`、`orderMaxTerms = 8`、`defaultPageSize = 50`、`defaultMaxPageSize = 1000`。
  - 移除 `ListPreparer`、`FilterLimits`、`OrderLimits`、`ListSettings`、`ListResource` 及全部 20+ 个 Limit/Override Option。
  - 移除导出的动态 `ResourceNameMatcher`、`ResourceName`、`plan.ParseName`、`ListOptions`、`DeleteOptions`、`crud.WriteMask`、`NormalizeWriteMask`；保留非导出的 `compiledNamePatterns` 在启动期验证多模式骨架无歧义，并在 `ToResponse` 校验资源 `name` 合法。
- **生命周期与更新掩码**：
  ```go
  func (p *ResourcePlan[R]) PrepareCreate(resource R) (PreparedCreate[R], error)
  func (p *ResourcePlan[R]) PrepareUpdate(resource R, mask *fieldmaskpb.FieldMask, opts ...UpdateOption) (PreparedUpdate[R], error)
  func (p *ResourcePlan[R]) PrepareList(input ListInput) (ListQuery, error)
  func (p *ResourcePlan[R]) ToResponse(resource R) (R, error)
  func (p *ResourcePlan[R]) ToResponses(resources []R) ([]R, error)

  func WithAllowMissing(allow bool) UpdateOption
  func WithExpectedEtag(etag string) UpdateOption
  ```
  - `PrepareUpdate` 在未传 `WithExpectedEtag` 时自动读取 `resource` 上顶层 `etag` 字符串字段（若有），省去各 Service 手传 `Etag` 的样板。
  - `PreparedUpdate[R]` 提供：
    - `Resource() R`、`WriteMask() *fieldmaskpb.FieldMask`（直接返回预处理阶段已克隆的内部实例，不再每次调用 getter 重复 `proto.Clone`）
    - `Has(field FieldPath) bool`（基于 `map[string]struct{}` O(1) 判断叶子路径是否在写掩码内）
    - `Etag() string`、`AllowMissing() bool`
    - `ValidateImmutable(current R) error`、`ImmutableComparisons() []ImmutableComparison`
  - 全仓统一按值传递 `PreparedCreate[R]` 与 `PreparedUpdate[R]`。

#### (2) `crud/list.go`（整合原 `list.go` 查询结果与 `list_result.go`）
- 保留 `ListInput`、`ListQuery`、`ListResult[T]`、`NewListResult[T]`。
- 移除 `ListResult` 构造与 `Items()` 上的双重反射 `proto.Clone`（响应隔离统一由 Service 出口的 `ToResponses` 完成）。
- 新增泛型映射函数：
  ```go
  func MapListResult[S, D any](source ListResult[S], items []D) ListResult[D]
  ```
  直接继承 `source` 已校验通过的 `nextPageToken`、`totalSize` 与 `hasTotalSize`，省去 Repo 层末尾重新传入 `query` 拆包重装与错误处理。

#### (3) `crud/filter.go`（整合原 `filter.go` 与 `order.go`）
- 将 `filterParenthesisDepth` 与 `normalizeLargeIntegerLiterals` 合并为单次 `filtering.Lexer` 扫描：一次遍历同时校验/统计最大括号嵌套深度并改写超出 `int64` 范围的整数字面量（`__plateau_int64` / `__plateau_uint64`）。
- 删除 `checkFilterExpression`、`requiresManualFilterCheck` 以及对 `google.golang.org/protobuf/types/dynamicpb` 和 `filtering.Checker` 的依赖；全部字段可查询性、操作符矩阵与字面量范围校验集中在 `convertFilterNode` 单一路径完成。
- 合入 `OrderDirection`、`OrderExpression`、`OrderTerm` 与 `parseOrderBy`（仅约 100 行，与 `FilterExpression` 同属客户端查询表达式 AST）。

#### (4) `crud/page_token.go`（整合原 `page_token.go` 与 `page_token_validation.go`，下沉原 `stable_order.go`）
- 保留 `CurrentPageTokenVersion`、`PageTokenCodec`、`UnsignedPageTokenCodec`、`LogicalType`、`CursorValue`。
- 精简上下文指纹计算输入，不再耦合 `OrderAssembler`：
  ```go
  type FingerprintOrderTerm struct {
      Key         string
      FieldPath   string
      ProfileID   string
      LogicalType LogicalType
      Direction   OrderDirection
      Nullable    bool
  }

  type ContextFingerprintInput struct {
      ResourceType     string
      Collection       string
      Filter           string
      Order            []FingerprintOrderTerm
      ScopeFingerprint []byte
  }
  ```
- `ValidatePageTokenPayload(payload, expectedFingerprint, specs []CursorSpec) ([]CursorValue, error)` 仅依赖轻量的 `CursorSpec{Key string; LogicalType LogicalType; Nullable bool}`。
- 常量域更新为 `"plateau.crud.query-context.v1"` 与 `"plateau.crud.filter.v1"`。

---

### 2.2 `cmd/protoc-gen-plateau-crud`（Go 代码生成增强）

1. **`<Resource>Name.MustFormat() string`**：
   ```go
   // MustFormat formats a validated resource name or panics when invalid.
   func (name UserName) MustFormat() string {
       formatted, err := name.Format()
       if err != nil {
           panic(err)
       }
       return formatted
   }
   ```
   - 外部请求入参仍使用 `Parse<Resource>Name(raw)` 或 `New<Resource>Name(id).Validate()` 返回 `400 INVALID_RESOURCE_NAME`。
   - 已通过 `Parse<Resource>Name` 校验的结构体、数据库主键转资源名（`WithResourceName`）及审计日志标记直接使用 `name.MustFormat()`，彻底消灭手拼 `"users/" + id` 与无意义的 `formatted, err := name.Format()` 样板。
2. **Go 侧 `<Resource>UpdateFields`**：
   - 复用 `resource.writable`（已排除 `IDENTIFIER`、`OUTPUT_ONLY`、`IMMUTABLE`、`etag` 及其子字段），生成与 `<Resource>Fields` 同构的强类型可写字段集合 `var <Resource>UpdateFields = struct { ... }{ ... }`。

---

### 2.3 `crud/mapper` 与 `infra/entgo/crud` 深化设计

#### (1) `crud/mapper.WithEnum`
```go
func WithEnum[S any, E ~int32](fromStorage func(S) (E, error)) Option
```
- 内部同时向 `copier` 注册 `S -> E` 与 `S -> *E` 两个 `TypeConverter`（遇到 `S` 类型断言不匹配返回明确错误），调用方无论目标 Proto 字段是普通枚举还是 `optional` 枚举指针，均只需声明一次 `crudmapper.WithEnum(biz.PostStatusFromStorage)`。

#### (2) `infra/entgo/crud` 排序内聚与 `WithEnum`（含 Keyset 第 2 页 Bug 修复）
- 将原 `crud/stable_order.go` 的默认排序 + `CursorKey` 去重补齐逻辑内聚为 `infra/entgo/crud` 内部实现，减少跨包样板结构体。
- 新增双向泛型枚举绑定：
  ```go
  func WithEnum[E ~int32, S comparable](
      binding Binding,
      toStorage func(E) (S, error),
      fromStorage func(S) (E, error),
  ) Binding
  ```
- **修复字符串落库枚举 `.Order()` 翻页 Bug**：
  - 为 `fieldBinding` 增加 `cursorSQLConverter func(corecrud.CursorValue) (any, error)` 与 `storageBinaryString bool`（当 `S` 为 `string` 时自动置为 `true` 并采用 `proto/enum-storage-string:utf8-binary:v1` 默认比较 profile）：
    1. **Filter**：从 `FilterValue.EnumNumber()` 取出 `E`，经 `toStorage(E)` 转为存储值 `S`；
    2. **ORDER BY**：当底层存储类型 `S` 为 `string` 时，与普通字符串列一致使用二进制排序规则（PostgreSQL `COLLATE "C"` / SQLite `COLLATE BINARY` / MySQL `BINARY`），确保跨数据库方言排序确定性；
    3. **第 1 页编码游标**：数据库读出存储值 `S`，经 `fromStorage(S)` 转为枚举号写入 `PageTokenPayload`（不向令牌暴露底层存储字符串）；
    4. **第 2 页解码游标拼 Keyset SQL**：从 `CursorValue.Int64Value()` 恢复 `E`，调用 `toStorage(E)` 还原为存储值 `S` 后再生成同二进制排序规则的比较谓词（如 `status COLLATE "C" > 'active'`），彻底修复此前拿 `VARCHAR` 列直接与 `int64` 比较导致的 PostgreSQL 报错与 SQLite 丢页问题。
- SQL 隐藏游标列别名前缀统一改为 `"__plateau_cursor_"`，探测表名改为 `"_plateau_list_fields_probe"`。

#### (3) `infra/entgo/crud.ClearHelper` 去泛型噪音
- 所有生成的 Ent Mutation 均实现 `ent.Mutation`（含 `ClearField(string) error` 与 `SetField(string, ent.Value) error`）。
- 将 `ClearHelper` 简化为非泛型结构体：
  ```go
  type ClearHelper struct {
      overrides map[string]func(ent.Mutation) error
  }

  func NewClearHelper(bindings ...ClearBinding) (*ClearHelper, error)
  func (h *ClearHelper) Apply(resource proto.Message, mask *fieldmaskpb.FieldMask, mutation ent.Mutation) error

  func RenameClear(path FieldPath, column string) ClearBinding
  func ClearValue(path FieldPath, value ent.Value) ClearBinding
  func RenameClearValue(path FieldPath, column string, value ent.Value) ClearBinding
  func ClearCustom[M ent.Mutation](path FieldPath, fn func(M) error) ClearBinding
  ```
  - `ClearValue(path, val)` 默认使用叶子字段 Proto 名作为列名调用 `mutation.SetField(leafName, val)`；列名不同时使用 `RenameClearValue(path, column, val)`。

---

## 3. 下游消费侧迁移方案

1. **后端枚举转换函数规范化**：
   - `iam/biz` 已有返回 `(string, error)` 的枚举双向函数；为 `iam/biz/user.go` 与 `blog/biz`（`PostStatus`、`PageStatus`、`AttachmentKind`、`AttachmentStatus`、`CommentTargetType`）统一提供 `(string, error)` / `(Enum, error)` 双向函数，彻底删除各 `data/*.go` 私有转换闭包以及整个 `app/iam/service/internal/data/mapper.go`。
2. **后端漏接点与手拼资源名清理**：
   - `app/admin/service/internal/{service,biz}`：全部 `"users/" + ...`、`"oauthClients/" + ...`、`"identityProviders/" + ...` 与冗长 `name.Format()` 替换为 `name.MustFormat()`；`admin/biz/user.go` 的 `allowedProfileMaskPaths` 改为引用生成的 `userpb.UserUpdateFields`。
   - `app/iam/service/internal/service/account.go`：审计资源名统一使用 `userpb.NewUserName(userID).MustFormat()`；`mergeProfile` 使用 `userpb.UserUpdateFields` 路径常量消除裸字符串。
   - `app/blog/service/internal/{service,data}/comment.go`：`CommentService` 注入 `ResourcePlan[*blogcommentv1.Comment]`，对单条评论、嵌套回复及 `StudioComment.Comment` 执行 `ToResponse(s)`；`commentRepo` 使用 `crud/mapper` 投影公共基础字段并用 `MustFormat()` 生成资源名；`PostService.ListPublicPosts` 与 `LinkService.ListPublicLinks` 补调 `ToResponses`。
   - `app/audit/service/internal/{service,data}/event.go`：`EventService` 注入 `ResourcePlan[*auditeventpb.Event]` 执行 `ToResponse(s)`；`eventRepo` 使用 `crud/mapper`（配合 `WithEnum` 转换 `AuditCategory`、`OccurredAt -> OccurredTime` 字段映射及 `NewEventName(row.EventID).MustFormat()`）替代 35 行手写 `toProto`。
3. **前端对齐**：
   - `app/admin/web`：删除 `cursor-pagination.ts` 中 4 个 1:1 转发包装，直接在各视图引用 `@servora/plateau-utils/crud`；将 `users`、`oauth-clients`、`identity-providers` 中的枚举 `rawFilterValue` 升级为 `enumFilterValue<...>()`，将编辑表单手动 diff 切换为 `buildUpdatePatch`（或保留嵌套 `profile` 构造但复用 `buildUpdatePatch` 计算变更集与 `updateMask`）。
   - `app/iam/web`：`app/account/page.tsx` 引入 `@servora/plateau-utils/crud` 的 `buildUpdatePatch` 生成标准 snake_case `updateMask` 与精简 `profile` 请求体。

---

## 4. 兼容性、取舍与回滚策略

- **兼容性**：
  - 对外 HTTP / gRPC / OpenAPI / Proto Wire 协议 **100% 兼容**（无任何公开 `.proto` 破坏性变更）。
  - Go 内部包 `crud` 与 `infra/entgo/crud` 处于 `0.x` 演进期，直接删除无用导出符号并在同一提交批次内同步更新仓库内全部调用方。
  - 上下文指纹域从 `servora.crud.*` 切换为 `plateau.crud.*` 后，升级前浏览器内存中尚未翻完的旧 `page_token` 将按设计返回 `400 INVALID_PAGE_TOKEN`，刷新首屏即可恢复。
- **回滚策略**：
  - 所有变更均在源码与生成物层面，无数据库 Schema 迁移或持久化格式变更；若出现回归可按阶段回退对应 Git 提交并通过 `just gen` 恢复。
