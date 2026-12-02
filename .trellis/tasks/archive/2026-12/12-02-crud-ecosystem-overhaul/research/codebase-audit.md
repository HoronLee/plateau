# CRUD 生态全仓代码审计报告

## 1. 模块文件与体量现状

### 1.1 `crud/`（13 个生产文件 / 约 3,564 行 + 15 个测试文件 = 28 个文件）
- `crud/errors.go`（50 行）：7 个私有错误构造函数，`infra/entgo/crud` 无法复用，导致在 `infra/entgo/crud/list_execution.go:573` 与 `infra/entgo/crud/query_binding.go:501` 重复手写错误包装。
- `crud/plan.go`（261 行）+ `crud/lifecycle.go`（501 行）+ `crud/mask.go`（170 行）+ `crud/response.go`（50 行）：同一个 `ResourcePlan[R]` 的生命周期方法被拆成 4 个实现文件与 6 个测试文件。
- `crud/name.go`（232 行）：运行时动态 `ResourceNameMatcher` 与 `ResourceName`。
- `crud/list.go`（654 行）+ `crud/list_result.go`（79 行）：其中 `list.go` 前 368 行全部为 `FilterLimits`、`OrderLimits`、`ListSettings`、`ListPreparer` 的多层 Option 构造器。
- `crud/filter.go`（1,005 行）+ 3 个测试文件：AIP-160 过滤解析。
- `crud/order.go`（119 行）+ `crud/stable_order.go`（262 行）：客户端 `order_by` 解析与后端排序组装。
- `crud/page_token.go`（65 行）+ `crud/page_token_validation.go`（316 行）：游标令牌编解码、指纹计算与游标类型校验。

## 2. 区分“真正无用的框架过度设计”与“下游漏用生成代码/框架能力”

1. **真正无用的框架过度设计（`app/` 生产代码 0 调用）**：
   - `ListPreparer` 与 `FilterLimits`/`OrderLimits`/`ListSettings` 等 20+ 个配置符号；
   - `crud/name.go` 对外导出的 `ResourceNameMatcher`、`ResourceName`、`ResourcePlan.ParseName`；
   - `ListOptions`、`DeleteOptions`、`NewOrderBinding`、`crud.WriteMask`。
2. **内部冗余与缺陷**：
   - `crud/filter.go` 三次词法扫描与冗余的 `checkFilterExpression`（`dynamicpb` + `filtering.Checker`）；
   - 单次 `List` 链路三次 `proto.Clone`；
   - 接收者判空、`ctx == nil` 判空与 6 套反射判空函数；
   - `infra/entgo/crud/list_execution.go:233,476` 字符串落库枚举 `.Order()` 第 2 页 Keyset 游标未转回存储值的 Bug。
3. **下游手拼与漏接清单**：
   - `app/admin`、`app/iam`、`app/blog`、`app/audit` 近 20 处手拼资源名与硬编码字段白名单；
   - `app/blog`（`Comment`、公开列表）与 `app/audit`（`Event`）漏接 `ResourcePlan.ToResponse(s)` 与 `crud/mapper`；
   - `app/admin/web` 与 `app/iam/web` 未对齐 `enumFilterValue`、`buildUpdatePatch` 并保留了 `cursor-pagination.ts` 1:1 空包装。
