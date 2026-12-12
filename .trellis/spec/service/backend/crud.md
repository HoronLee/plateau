# 公共 CRUD 消费机制

适用于消费生成 CRUD 伴随代码（`*_crud.pb.go` / `*.crud.ts`）的服务。底层运行时契约以 [Servora CRUD 规范](../../servora/framework/crud.md)（`github.com/Servora-Kit/servora/crud`、`crud/mapper`、`infra/entgo/crud`）为准；这里定义服务内 `service -> biz -> data` 与前端的标准消费方式。

## 一次构造，逐请求使用

- `service` 在构造期通过 `corecrud.MustBuildResourcePlan[*pb.Xxx](pb.XxxCRUDDescriptor())` 创建并持有不可变 `*corecrud.ResourcePlan`（多资源聚合服务可按资源分别持有 plan）；禁止在单次请求内重复构建 plan、mapper 或 `ListFields`。
- 入站资源名统一调用生成的 `pb.ParseXxxName(req.GetName())` 解析校验；已知合法 ID（如数据库主键、鉴权主体 ID 或刚通过 `Validate()` 的名称）格式化统一调用 `pb.NewXxxName(id).MustFormat()`，仅在需要把非法输入映射为特定业务错误时调用 `Format()`，禁止手写 `"users/" + id` 字符串拼接。
- 列表请求直接调用 `s.plan.PrepareList(corecrud.ListInput{...})` 生成后端中立的 `corecrud.ListQuery`；创建与更新分别调用 `s.plan.PrepareCreate(req.GetXxx())` 与 `s.plan.PrepareUpdate(req.GetXxx(), req.GetUpdateMask())`，并将返回的 `PreparedCreate` / `PreparedUpdate` **按值**传入 `biz` 与 `data`。
- 所有返回资源实体（含嵌套在包装响应或评论树中的资源消息）在出站前必须经过 `s.plan.ToResponse` / `s.plan.ToResponses` 校验 canonical `name` 并剥离 `INPUT_ONLY` 字段；列表响应分页总数统一使用 `result.TotalSizePtr()`。

## 领域校验、查询与持久化映射

- `biz` 生成资源唯一标识与乐观锁令牌时统一调用 `corecrud.NewUUIDv7()` 与 `corecrud.NewETag()`，不在服务内重复编写 UUIDv7 或弱 ETag 生成器；通过 `prepared.Has(pb.XxxUpdateFields.SomeField)` 判断可写叶子字段是否进入本次更新掩码（注意 `ResourcePlan.PrepareUpdate` 会将非 `repeated`/`map`/WKT 的嵌套消息展开为叶子字段路径写入 `writeSet`；若某个 `OPTIONAL` 嵌套子消息支持通过 `update_mask` 置空清除，其内部子字段须在 Proto 声明为 `OPTIONAL` 并由 `biz` 在非空设置时校验必填组合），通过 `prepared.Etag()` 读取乐观锁条件，禁止手写裸字段名字符串或直接传递原始 `req.GetUpdateMask()`。
- 当持久化存储将 Proto 枚举存为字符串列时，`biz` 统一定义成对的 `<Enum>ToStorage(E) (string, error)` 与 `<Enum>FromStorage(string) (E, error)`，同时供 `entcrud.WithEnum`（过滤 + keyset 游标 + SQL 比较）与 `crudmapper.WithEnum`（PO -> DTO 读投影）复用，避免在 `biz` 与 `data` 多处重复编写 `switch`。
- `data` 在构造期初始化 `*entcrud.ListFields`、`*crudmapper.ResourceMapper` 与非泛型 `*entcrud.ClearHelper`：
  - 列表查询先将业务作用域（如租户、作者过滤、软删除可见性）写入 Ent Query Builder，再调用 `entcrud.List(ctx, q, query, r.listFields, scopeFingerprint)`；投影为 DTO 切片后统一调用 `corecrud.MapListResult(result, items)` 返回 `corecrud.ListResult[*pb.Xxx]`。
  - 更新事务内先校验 `prepared.Etag()`，再对 `upd.Mutation()` 执行 `r.clear.Apply(prepared.Resource(), prepared.WriteMask(), upd.Mutation())`（字段改名用 `entcrud.RenameClear`，非空默认列用精确类型的 `entcrud.ClearValue`，复杂联动用 `entcrud.ClearCustom`），最后按 `prepared.WriteMask()` 显式调用 Ent setter。

## 前端消费对齐

- Web 前端统一从 `@plateau/api/.../*.crud` 导入 `*Name`、`*Fields`、`*UpdateFields`，从 `@servora/proto-utils/crud` 直接导入 `buildFilter`、`enumFilterValue`、`filterContains`、`buildOrderBy`、`buildUpdatePatch`、`createCursorPagination`、`applyCursorPage`、`currentCursorToken`、`nextCursorPage`、`prevCursorPage`，禁止在应用内手写透传包装层或用逗号拼接 `updateMask`。

## 契约变更检查

字段或枚举增删改时，同步核对 Proto 注解、生成伴随产物、`ResourcePlan` 读写掩码、`ListFields` 绑定、`ResourceMapper`、`ClearHelper` 与前端 `buildUpdatePatch`；验证要求见 [测试](testing.md)。
