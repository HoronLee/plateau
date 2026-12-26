# Servora AIP CRUD 跨层消费与分层测试规范

本文档覆盖服务内消费 Servora 生成的 CRUD 伴随代码（`*_crud.pb.go`）的标准写法，以及贴合四层架构的测试策略与红线。

## 目录

1. [AIP CRUD 跨层标准消费模式](#1-aip-crud-跨层标准消费模式)
2. [存储适配器与事务、软删除注意项](#2-存储适配器与事务软删除注意项)
3. [分层测试策略与单测红线](#3-分层测试策略与单测红线)

---

## 1. AIP CRUD 跨层标准消费模式

### 1.1 一次构造，逐请求复用

- **`service` 层**：在 `NewXxxService` 构造期通过 `corecrud.MustBuildResourcePlan[*pb.Xxx](pb.XxxCRUDDescriptor())` 创建并持有不可变的 `*corecrud.ResourcePlan`（聚合服务可按资源分别持有）；**严禁在单次请求处理中重复构建 `ResourcePlan`**。
- **`data` 层**：在 `NewXxxRepo` 构造期一次构建 `*ListFields`、`*crudmapper.ResourceMapper`、`*crudmapper.SpecMapper`、`*ClearHelper` 并缓存在 `xxxRepo` 结构体字段中；**严禁逐请求重建映射器**。

### 1.2 资源名解析与格式化（禁止手拼路径）

- 入站解析统一调用生成的 `pb.ParseXxxName(req.GetName())`（父资源用 `pb.ParseParentName(req.GetParent())`）。
- 已知合法 ID（数据库主键、鉴权主体 ID 或刚通过 `Validate()` 的名称）格式化统一调用 `pb.NewXxxName(id).MustFormat()`；仅在需将非法输入映射为业务错误时调用 `Format()`。
- **严禁手写 `"projects/" + id` 或 `fmt.Sprintf("users/%s", id)` 字符串拼接**。

### 1.3 `service -> biz -> data` 数据流转规范

1. **列表查询**：`service` 调用 `s.plan.PrepareList(corecrud.ListInput{...})` 生成后端中立的 `corecrud.ListQuery` 传给 `biz` 和 `data`；响应分页总数统一使用 `result.TotalSizePtr()`。
2. **创建与更新**：`service` 调用 `s.plan.PrepareCreate(req.GetXxx())` 与 `s.plan.PrepareUpdate(req.GetXxx(), req.GetUpdateMask())`，将返回的 `corecrud.PreparedCreate` / `corecrud.PreparedUpdate` **按值**传入 `biz` 与 `data`（禁止把原始 RPC Request 或裸 `req.GetUpdateMask()` 传进 `biz`/`data`，也不新建无职责的 `Params` 中转结构）。
3. **领域校验与合并**：
   - 生成资源 ID 与乐观锁令牌统一调用 `corecrud.NewUUIDv7()` 与 `corecrud.NewETag()`，不在服务内自造 UUIDv7 或弱 ETag 生成器；
   - `biz` 通过 `prepared.Has(pb.XxxUpdateFields.SomeField)` 判断字段或其后代是否进入更新掩码，通过 `prepared.IsCleared(...)` 判断可选子消息或字段是否显式清空，通过 `prepared.ApplyTo(current)` 合并当前状态与补丁（替代手写逐字段拷贝），通过 `prepared.Etag()` 读取并发锁条件，**禁止手写裸字段名字符串**；
   - 若存储将 Proto 枚举存为字符串列，在 `biz` 成对定义 `<Enum>ToStorage(E) (string, error)` 与 `<Enum>FromStorage(string) (E, error)`，供 `data` 层的 `ListFields` 与 `ResourceMapper` 共同复用，避免多处重复写 `switch`。
4. **统一出站投影**：所有返回资源实体（包括嵌套在包装响应或列表中的资源）在出站前**必须经过 `s.plan.ToResponse` / `s.plan.ToResponses`**，确保校验 canonical `name` 并剥离 `INPUT_ONLY` 字段。

---

## 2. 存储适配器与事务、软删除注意项

根据实际持久化后端选用 Servora 对应适配器：

- **Ent（PostgreSQL）**：
  - 将租户/业务作用域条件写入 Ent Query Builder，调用 `entcrud.List(ctx, q, query, r.listFields, scopeFingerprint)`，再通过 `corecrud.MapListResult` 配合 `r.mapper` 投影为 DTO；
  - 更新写路径使用显式 Ent setter 并结合 `r.clear.Apply(...)` 处理字段清空；
  - 启用 `SoftDeleteMixin` 时注意：Mixin 仅提供 tombstone 字段、默认查询过滤和 `Delete`/`DeleteOne` 改写，**不会自动拦截 `Update`/`UpdateOneID`**。常规写路径必须在查询锁或更新条件中显式限定 `DeleteTimeIsNil()` 防止误改已软删记录；`SkipSoftDelete` 仅限局部查询或硬删除语句使用，不跨调用链透传；`show_deleted` 的可见性必须写入固定 `scopeFingerprint` 防止翻页游标串页。
- **Kubernetes CRD**：
  - 使用 `k8scrud.{Get,Create,ListNamespace,Update,Delete}` 执行持久化与 `ResourceVersion` 并发控制；
  - 读投影用 `crudmapper.ResourceMapper`（配 `k8scrud.WithObjectMeta`、`WithStructPrefix("Spec", "Status")`），写投影用 `crudmapper.SpecMapper`，列表查询用 `slicecrud.List` 执行 AIP-160 过滤、排序与游标分页。
- **ClickHouse / GORM**：分别使用 `chcrud.NewListFields` + `chcrud.List` 或 `gormcrud.NewListFields` + `gormcrud.List` + `gormcrud.ClearHelper.ClearMap`。
- **事务与并发控制原则**：
  - 跨实体不变量维护或并发锁定由 `data` Repo 开启事务保护（失败或 panic 回滚、成功提交），**不为简单单实体读写自动套事务**；
  - 条件更新（如按 ETag / 状态更新）影响行数为 0 时，返回可区分的领域并发冲突哨兵错误（如 `biz.ErrEtagMismatch`），不静默视为成功。

---

## 3. 分层测试策略与单测红线

### 3.1 测试贴近规则所属层

| 层级 | 测试重点 | 推荐测试方式 |
| --- | --- | --- |
| `cmd/server/config_test.go` | 默认配置文件加载、必填项校验、环境变量占位符展开 | 清空环境变量后直接调用 `servora/config.Load` + `config.Scan`，不构造伪 `Runtime` |
| `internal/biz` | 业务规则、状态机流转、权限/租户作用域、ETag 冲突与错误分支 | 使用内存 fake Repo（实现 `biz.XxxRepo` 接口）进行高速纯内存单测 |
| `internal/data` | 真实存储语义、唯一索引冲突、软删除、事务回滚、AIP 过滤排序分页与错误翻译 | 在真实 SQL dialect（单测可用 `mattn/go-sqlite3` 内存库，须严格限于 `*_test.go` 以保证生产代码 `CGO_ENABLED=0` 可编译）或 `envtest` 下验证 |
| `internal/service` | 入站格式校验、资源名解析、`ResourcePlan` 掩码与 `INPUT_ONLY` 剥离、对外错误码映射 | 注入最小 Usecase 或测试替身验证接口契约 |
| `internal/server` | 中间件链顺序、健康探针、OpenAPI 挂载与 HTTP/gRPC/NATS 路由注册 | 集成测试验证真实 transport 行为 |

### 3.2 单测红线

1. **永远不能因为单元测试需要而定义没必要的私有方法和变量**：
   - 禁止在生产代码里写 `var timeNow = time.Now`、`var uuidGen = ...` 之类的包级可变全局钩子，也禁止为了直接测内部碎片把私有逻辑拆成一堆无复用价值的函数。
   - 若领域逻辑本身确实需要可控时钟或外部随机源（例如令牌过期计算），应将其作为显式依赖字段在构造结构体时正常设计，而不是靠包级变量暗度陈仓。
2. **契约变更联动检查**：
   - 修改 Proto 字段或枚举后，同步核对生成伴随代码、`ResourcePlan` 读写掩码、`ListFields` 绑定、`ResourceMapper` / `SpecMapper` 与 `ClearHelper`，并至少运行受影响包的 `GOWORK=off go test -race -count=1 ./app/<name>/service/...` 以及 `GOWORK=off CGO_ENABLED=0 go build ./...`。
