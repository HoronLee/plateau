# 彻底精简与深化 CRUD 生态并对齐全仓消费

## Goal

消除 `crud/` 包的文件碎片化、零调用配置层、重复词法/类型检查、过度防御判空与多重深拷贝；补齐 `protoc-gen-plateau-crud`、`crud/mapper` 与 `infra/entgo/crud` 的强类型高复用接口；并将全仓后端（`iam`、`blog`、`audit`、`admin`）与前端（`admin-web`、`iam-web`）中漏接或退回手写的 CRUD 样板统一迁移至生成代码与共享工具。

## Confirmed Facts

1. **`crud/` 文件切分过碎且存在大量 0 业务调用导出面**：
   - `crud/` 当前含 13 个生产文件（约 3,564 行）与 15 个测试文件（共 28 个文件）：同一 `ResourcePlan[R]` 被拆入 `crud/plan.go`、`crud/lifecycle.go`、`crud/mask.go`、`crud/response.go`（50 行）及 6 个测试文件；`crud/errors.go`（50 行）全为私有包装，致使 `infra/entgo/crud/list_execution.go:573` 与 `infra/entgo/crud/query_binding.go:501` 重复定义错误构造函数；`FieldPath` 接口在 `crud/mapper/mapper.go:18` 与 `infra/entgo/crud/list_fields.go:17` 重复声明。
   - 全仓 `iam` 与 `blog` 共 9 个 Service 全部无参调用 `crud.NewListPreparer()`，`crud/list.go:24-368` 中的 `FilterLimits`、`OrderLimits`、`ListSettings`、`WithApplicationDefaults`、`WithResourceOverrides`、`WithoutMax*`、`Unlimited*` 等 20+ 个导出符号在业务代码中 0 调用。
   - `crud/name.go` 导出的动态 `NewResourceNameMatcher`、`ResourceName`、`ResourceNameMatcher.Format` 及 `ResourcePlan.ParseName` 在业务代码中 0 调用（各服务均使用编译期生成的 `<Resource>Name`）。
   - `crud/lifecycle.go:14-30` 的 `ListOptions`、`DeleteOptions` 与 `crud/stable_order.go:37` 的 `NewOrderBinding` 全仓 0 调用；`crud/mask.go:14-43` 的 `crud.WriteMask` 与 `PreparedUpdate.WriteMask() *fieldmaskpb.FieldMask` 同名异义且无外部业务调用。
2. **`crud` 与 `infra/entgo/crud` 内部存在冗余扫描、多重深拷贝与过度防御代码**：
   - `crud/filter.go` 对单条非空 `filter` 执行三次词法扫描（`filterParenthesisDepth` `filter.go:866`、`normalizeLargeIntegerLiterals` `filter.go:222`、`filtering.Parser` `filter.go:305`）；`checkFilterExpression`（`filter.go:327-368`）每次请求动态创建 `dynamicpb.NewMessage` 与 `filtering.NewDeclarations`，遇到 `null`/`true`/`false`/`:`/大整数又跳过，且与后续 `convertFilterNode` 的 `protoreflect` 类型检查完全重复。
   - 单次 `List` 链路对每条 Proto 消息执行三次 `proto.Clone`（`crud/list_result.go:32`、`crud/list_result.go:46`、`crud/response.go:20`）；`PrepareUpdate` 与其 getter 亦重复深拷贝（`crud/lifecycle.go:67,70,148,153`）。
   - 存在 `if ctx == nil`（`infra/entgo/crud/list_execution.go:50`）、多处接收者 `nil` 判空（`crud/name.go:68,100`、`infra/entgo/crud/clear.go:79`、`infra/entgo/crud/list_fields.go:401`、`infra/entgo/crud/query_binding.go:35`）、6 套反射判空函数与手写 `append([]T(nil), ...)`。
3. **代码生成与 ORM/映射辅助层缺少关键便捷能力，导致各服务手写样板泛滥**：
   - `cmd/protoc-gen-plateau-crud/generate_go.go` 生成的 `<Resource>Name` 仅有返回 `(string, error)` 的 `Format()`，且未像 `generate_ts.go` 那样利用 `resource.writable`（`cmd/protoc-gen-plateau-crud/resource.go:24`）生成 Go 侧 `<Resource>UpdateFields`。
   - 下游因此出现近 20 处手拼资源名与硬编码字段字符串：`app/admin/service/internal/biz/user.go:16-24,84-187`、`app/admin/service/internal/service/oauth_client.go:162`、`app/admin/service/internal/service/idp.go:132`、`app/iam/service/internal/service/account.go:87-281`、`app/blog/service/internal/data/comment.go:200`、`app/audit/service/internal/data/event.go:224-227`。
   - 字符串落库枚举在 `iam`（`user.go`、`oauth_client.go`、`idp.go`、`data/mapper.go`）与 `blog`（`post.go`、`page.go`、`attachment.go`）均需重复编写 `QueryConverter`、`CursorConverter` 与 `mapper.TypeConverter`（其中 `app/iam/service/internal/data/mapper.go:67` 的 `boolPtrConverter` 与 `crud/mapper/converter.go:60` 内置能力重复）；且现有 `infra/entgo/crud/list_execution.go:233,476` 在字符串落库枚举列按 `.Order()` 翻到第 2 页时未将枚举游标转换回存储值，直接生成 `VARCHAR` 列与 `int64` 比较的错误 Keyset SQL。
   - `infra/entgo/crud/clear.go` 迫使 `blog/data/{page.go,post.go,site.go,category.go}` 与 `iam/data/{user.go,oauth_client.go,idp.go}` 逐行重复 `[*entmodel.XxxMutation]` 泛型实参与 `SetXxx` 闭包；各 Service 调 `PrepareUpdate` 每次手传 `Etag`；各 Repo `List` 末尾重复拆装 `NewListResult`。
4. **部分后端模块与前端页面漏接现有 CRUD 能力，且残留历史 `servora.crud` 命名**：
   - `app/blog/service/internal/service/comment.go` 与 `app/blog/service/internal/data/comment.go:194-243` 未接入 `ResourcePlan.ToResponse(s)` 与 `crud/mapper`；`app/blog/service/internal/service/post.go:193-199`（`ListPublicPosts`）与 `app/blog/service/internal/service/link.go:229-235`（`ListPublicLinks`）漏调 `ToResponses`；`app/audit/service/internal/service/event.go` 与 `app/audit/service/internal/data/event.go:223-259` 未接入 `ResourcePlan.ToResponse(s)` 与 `crud/mapper`。
   - `app/admin/web/apps/web-antd/src/utils/cursor-pagination.ts:12-39` 含 1:1 空转发包装，`app/admin/web/apps/web-antd/src/views/{users,oauth-clients,identity-providers}/schemas.ts` 仍用裸 `rawFilterValue` 与手写 diff，`app/iam/web/app/account/page.tsx:140-150` 手拼 `changed.join(",")`。
   - `crud/page_token_validation.go:17-18`、`crud/filter.go:21-22`、`infra/entgo/crud/list_execution.go:20`、`infra/entgo/crud/list_fields.go:315` 及 `docs/crud.md` 仍残留 `servora.crud.*` / `__servora_*` 命名。

## Requirements

- **R1 — 归并 `crud/` 文件结构并直接移除 0 业务价值公开面（`0.x` 不保留过渡壳）**：
  - 将 `crud/` 生产代码按核心职责归并为 4 个文件（`plan.go`、`list.go`、`filter.go`、`page_token.go`）及对应测试文件，导出统一的 `crud.FieldPath` 与供内部适配包复用的协议错误构造函数。
  - 删除 `ListPreparer` 及 `FilterLimits`、`OrderLimits`、`ListSettings`、`WithApplicationDefaults`、`WithResourceOverrides`、`WithoutMax*`、`Unlimited*` 等冗余配置符号；将 `PrepareList` 合入 `ResourcePlan[R]`，安全限制内置为默认常量，仅通过 `PlanOption` 支持按需配置分页大小和 `PageTokenCodec`。
  - 删除对外导出的动态 `ResourceNameMatcher`、`ResourceName`、`ResourcePlan.ParseName`（仅在 `crud` 内部保留模式校验与 `ToResponse` 规范名检查），以及 `ListOptions`、`DeleteOptions`、`NewOrderBinding` 和重复暴露的 `crud.WriteMask` / `NormalizeWriteMask`。
- **R2 — 精简 `filter.go` 执行路径、消除冗余 `proto.Clone` 与过度防御代码**：
  - 合并 `filter` 括号深度统计与大整数字面量预处理至单次词法扫描，移除 `checkFilterExpression`（及 `dynamicpb` / `filtering.Checker` 逐请求动态分配），统一由 AST 转换器基于 `protoreflect.FieldDescriptor` 完成校验并保持现有全部过滤测试契约与共享测试向量通过。
  - 消除 `ListResult` 与 `PreparedCreate` / `PreparedUpdate` getter 的重复 `proto.Clone`，仅在请求预处理入口（`PrepareCreate` / `PrepareUpdate`）与响应出口（`ToResponse` / `ToResponses`）执行隔离克隆；提供 `MapListResult` 简化 Repo 列表映射。
  - 清理 `crud/`、`crud/mapper/`、`infra/entgo/crud/` 中的 `ctx == nil`、接收者判空、重复反射判空辅助函数与手写 `append([]T(nil), ...)`。
- **R3 — 增强 `protoc-gen-plateau-crud`（Go 端）**：
  - 为生成的 `<Resource>Name` 增加 `MustFormat() string`，供已校验实例及受控持久化主键格式化直接调用。
  - 在 Go 端同步生成 `<Resource>UpdateFields`（与 TS 端可写字段规则严格一致），消除业务侧硬编码可写字段路径字符串，并通过 `just gen` 更新全仓 `*_crud.pb.go`。
- **R4 — 深化 `ResourcePlan`、`crud/mapper` 与 `infra/entgo/crud` 易用性**：
  - `PrepareUpdate` 默认自动提取资源上的 `etag`，为 `PreparedUpdate` 提供 `FieldPath` 维度的掩码命中查询与便捷访问方法。
  - 在 `infra/entgo/crud` 提供泛型枚举字段绑定辅助方法，在 `crud/mapper` 提供同时覆盖值与指针的泛型枚举转换选项，消除各服务重复编写的枚举 Query/Cursor/Mapper 转换器。
  - 简化 `infra/entgo/crud.ClearHelper` 配置接口，消除常规 `RenameClear` 与默认值重置场景下的逐行泛型类型实参与闭包样板。
- **R5 — 全仓后端与前端消费对齐**：
  - 更新 `iam` 与 `blog` 全部标准 CRUD Service/Biz/Data 调用点以使用新接口（移除 `listPreparer`、手传 `Etag`、重复枚举转换器、`iam/service/internal/data/mapper.go`、`ClearHelper` 闭包样板与近 20 处手拼资源名/硬编码字段路径）。
  - 在保持现有 RPC 请求/响应协议不变的前提下，为 `blog`（`CommentService`/`commentRepo`、`ListPublicPosts`、`ListPublicLinks`）与 `audit`（`EventService`/`eventRepo`）补接 `ResourcePlan.ToResponse(s)` 与 `crud/mapper`。
  - 将 `app/admin/web` 与 `app/iam/web` 的枚举过滤、表单更新掩码构造及游标分页辅助函数对齐到 `@servora/plateau-utils/crud` 标准工具，移除 `cursor-pagination.ts` 中的 1:1 空转发包装。
- **R6 — 清理 `servora.crud` 历史命名残留并同步文档规范**：
  - 将 `crud` 与 `infra/entgo/crud` 内部的指纹域、过滤 profile、SQL 游标列别名前缀、内部大整数函数名，以及 `docs/crud.md`、`.trellis/spec/plateau/crud/index.md`、`.trellis/spec/service/backend/crud.md` 同步更新为 `plateau.crud.*` / `__plateau_*` 与最新接口契约。

## Out of Scope

- 不修改任何对外公开 Proto RPC 方法签名、HTTP 路由或业务错误枚举值（如不将 `audit.ListEvents` 或 `blog.Comment` 改造为 AIP-160 字符串 `filter` 协议）。
- 不实现 `infra/gorm/crud` 或 `infra/clickhouse` 通用查询解析适配器。
- 不改动跨语言共享一致性向量（`crud/testdata/resource_names.json`、`crud/testdata/string_matches.json`）的语义规则。

## Acceptance Criteria

- [ ] **AC1（对应 R1）**：`crud/` 目录下非测试 `.go` 文件归并为 `plan.go`、`list.go`、`filter.go`、`page_token.go` 共 4 个文件；`ListPreparer`、Limits Option 金字塔、导出动态 `ResourceNameMatcher`/`ResourceName`/`ParseName`、`ListOptions`、`DeleteOptions`、`NewOrderBinding`、`crud.WriteMask` 已全部移除。
- [ ] **AC2（对应 R2）**：`crud/filter.go` 移除 `dynamicpb` 与 `filtering.Checker` 依赖并合并词法预处理；`crud/`、`crud/mapper/`、`infra/entgo/crud/` 中无接收者判空、`ctx == nil` 判空与重复反射判空函数；`ListResult` 与 `Prepared*` getter 不再重复执行 `proto.Clone`。
- [ ] **AC3（对应 R3）**：`protoc-gen-plateau-crud` 为所有 Go 资源生成 `<Resource>Name.MustFormat() string` 与 `<Resource>UpdateFields`，`just gen-check` 通过且无生成漂移。
- [ ] **AC4（对应 R4、R5 后端）**：`app/admin`、`app/iam`、`app/blog`、`app/audit` 中不再存在手拼 `"users/" + ...` / `"oauthClients/" + ...` / `"identityProviders/" + ...` / `"events/" + ...` 资源名、不再存在 `app/iam/service/internal/data/mapper.go` 及各 Repo 手写枚举 Query/Cursor 转换函数；`blog`（含 `Comment` 及公开列表）与 `audit` 的资源输出均经 `ResourcePlan.ToResponse(s)` 且持久化读投影复用 `crud/mapper`。
- [ ] **AC5（对应 R5 前端）**：`app/admin/web` 移除 `cursor-pagination.ts` 的 1:1 转发包装并在 `users`、`oauth-clients`、`identity-providers` 中统一使用 `enumFilterValue` / `buildUpdatePatch`；`app/iam/web` 个人资料编辑使用 `@servora/plateau-utils/crud` 构造 `updateMask`。
- [ ] **AC6（对应 R6 与全仓门禁）**：代码中无残留 `servora.crud.` 或 `__servora_` 内部标识，`docs/crud.md` 与 `.trellis/spec/` 规范已同步；`just lint`、`just test`、`just api-ts-check`、`just web::lint`、`just web::test`（及 `app/admin/web` 类型检查与单测）全部通过。
