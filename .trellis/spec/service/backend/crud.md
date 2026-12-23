# 公共 CRUD 消费机制

适用于消费生成 CRUD 伴随代码（`*_crud.pb.go` / `*.crud.ts`）的服务。底层运行时契约以 [Servora CRUD 规范](../../servora/framework/crud.md)（`github.com/Servora-Kit/servora/crud`、`crud/slice`、`crud/mapper`、`infra/{entgo,k8s,clickhouse,gorm}/crud`）为准；这里定义服务内 `service -> biz -> data` 与前端的标准消费方式。

## 一次构造，逐请求使用

- `service` 在构造期通过 `corecrud.MustBuildResourcePlan[*pb.Xxx](pb.XxxCRUDDescriptor())` 创建并持有不可变 `*corecrud.ResourcePlan`（多资源聚合服务可按资源分别持有 plan）；禁止在单次请求内重复构建 plan、mapper、`SpecMapper` 或 `ListFields`。
- 入站资源名统一调用生成的 `pb.ParseXxxName(req.GetName())` 解析校验；已知合法 ID（如数据库主键、鉴权主体 ID 或刚通过 `Validate()` 的名称）格式化统一调用 `pb.NewXxxName(id).MustFormat()`，仅在需要把非法输入映射为特定业务错误时调用 `Format()`，禁止手写 `"users/" + id` 字符串拼接。
- 列表请求直接调用 `s.plan.PrepareList(corecrud.ListInput{...})` 生成后端中立的 `corecrud.ListQuery`；创建与更新分别调用 `s.plan.PrepareCreate(req.GetXxx())` 与 `s.plan.PrepareUpdate(req.GetXxx(), req.GetUpdateMask())`，并将返回的 `PreparedCreate` / `PreparedUpdate` **按值**传入 `biz` 与 `data`。
- 所有返回资源实体（含嵌套在包装响应或评论树中的资源消息）在出站前必须经过 `s.plan.ToResponse` / `s.plan.ToResponses` 校验 canonical `name` 并剥离 `INPUT_ONLY` 字段；列表响应分页总数统一使用 `result.TotalSizePtr()`。

## 领域校验、查询与持久化映射

- `biz` 生成资源唯一标识与乐观锁令牌时统一调用 `corecrud.NewUUIDv7()` 与 `corecrud.NewETag()`，不在服务内重复编写 UUIDv7 或弱 ETag 生成器；通过 `prepared.Has(pb.XxxUpdateFields.SomeField)` 判断可写字段或其后代是否进入更新掩码，通过 `prepared.IsCleared(...)` 判断可选子消息或字段是否显式清空，通过 `prepared.ApplyTo(current)` 合并当前状态与更新补丁（替代手写字段逐项合并逻辑），通过 `prepared.Etag()` 读取乐观锁条件，禁止手写裸字段名字符串或直接传递原始 `req.GetUpdateMask()`。
- 当持久化存储将 Proto 枚举存为字符串列时，`biz` 统一定义成对的 `<Enum>ToStorage(E) (string, error)` 与 `<Enum>FromStorage(string) (E, error)`，同时供 `entcrud.WithEnum` / `chcrud.WithEnum` / `gormcrud.WithEnum` / `slicecrud.BindEnum` 与 `crudmapper.WithEnum` 复用，避免在 `biz` 与 `data` 多处重复编写 `switch`。
- `data` 在构造期按后端选择对应适配器初始化 `*ListFields`、`*crudmapper.ResourceMapper`、`*crudmapper.SpecMapper` 或 `*ClearHelper`：
  - **Ent（PostgreSQL）**：将业务作用域写入 Ent Query Builder，调用 `entcrud.List(ctx, q, query, r.listFields, scopeFingerprint)` 并通过 `corecrud.MapListResult` 转换 DTO；更新事务内结合 `r.clear.Apply(...)` 与显式 setter 写入。
  - **Kubernetes CRD**：使用 `k8scrud.{Get,Create,ListNamespace,Update,Delete}` 执行持久化与 `ResourceVersion` 并发检查，用 `crudmapper.ResourceMapper`（配合 `k8scrud.WithObjectMeta`、`WithConditionStatus`、`WithStructPrefix("Spec", "Status")`）完成读投影、用 `crudmapper.SpecMapper` 完成写向 `Spec` 投影，并用 `slicecrud.List` 对命名空间内拉回的资源切片执行 AIP-160 过滤、排序与游标分页。
  - **ClickHouse**：通过 `chcrud.NewListFields[Row]` 与 `chcrud.List(ctx, conn, tableSpec, query, r.listFields, scopeFingerprint)` 执行参数化 SQL 分页查询，结合 `corecrud.MapListResult` 投影为 DTO。
  - **GORM**：通过 `gormcrud.NewListFields[PO]`、`gormcrud.List` 与 `gormcrud.ClearHelper.ClearMap` 完成查询分页与零值/`NULL` 更新。

## 前端消费对齐

- Web 前端统一从 `@plateau/api/.../*.crud` 导入 `*Name`、`*Fields`、`*UpdateFields`，从 `@servora/proto-utils/crud` 直接导入 `buildFilter`、`enumFilterValue`、`filterContains`、`buildOrderBy`、`buildUpdatePatch`、`createCursorPagination`、`applyCursorPage`、`currentCursorToken`、`nextCursorPage`、`prevCursorPage`，禁止在应用内手写透传包装层或用逗号拼接 `updateMask`。

## 契约变更检查

字段或枚举增删改时，同步核对 Proto 注解、生成伴随产物、`ResourcePlan` 读写掩码、`ListFields` 绑定、`ResourceMapper`/`SpecMapper`、`ClearHelper` 与前端 `buildUpdatePatch`；验证要求见 [测试](testing.md)。
