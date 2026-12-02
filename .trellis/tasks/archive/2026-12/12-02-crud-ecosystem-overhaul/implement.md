# CRUD 生态重构执行计划（Implement）

## 1. 有序实施清单

### 阶段一：增强 `protoc-gen-plateau-crud` 并重新生成全仓契约代码
- [ ] 修改 `cmd/protoc-gen-plateau-crud/generate_go.go`：
  - 为 `<Resource>Name` 生成 `MustFormat() string`。
  - 基于 `resource.writable` 生成 Go 侧 `<Resource>UpdateFields`（跳过仅作为空容器且无可写叶子的不可写子消息，与 TS `<Resource>UpdateFields` 对齐）。
- [ ] 更新 `cmd/protoc-gen-plateau-crud/main_test.go` 与 `resource_name_conformance_test.go`，覆盖 `MustFormat()` 与 `<Resource>UpdateFields`。
- [ ] 运行 `just gen`，更新 `api/gen/go/**/_crud.pb.go` 以及 `crud/testdata/examplepb`、`crud/mapper/testdata/nestedpb` 测试桩。

### 阶段二：重构 `crud/`、`crud/mapper/` 与 `infra/entgo/crud/` 核心模块
- [ ] 使用 GitNexus `impact` 分析待修改核心符号影响面。
- [ ] 重构并归并 `crud/` 为 4 个生产文件 + 4 个测试文件：
  - `crud/plan.go`（+ `plan_test.go`）：`FieldPath`、协议错误函数、`ResourcePlan[R]`、`PlanOption`（`WithPageSize`、`WithPageTokenCodec`）、内部名称模式编译与校验、`PrepareCreate`、`PrepareUpdate`（自动提取 `etag`、`Has(FieldPath)`、`Etag()`、`AllowMissing()`）、`PrepareList`、`ToResponse(s)`；删除 `errors.go`、`lifecycle.go`、`mask.go`、`response.go`、`name.go` 及拆散的测试文件。
  - `crud/list.go`（+ `list_test.go`）：`ListInput`、`ListQuery`、`ListResult[T]`、`NewListResult`、`MapListResult`；移除 `ListPreparer`、Limits 金字塔及多余 `proto.Clone`；删除 `list_result.go`。
  - `crud/filter.go`（+ `filter_test.go`）：合并单次词法括号深度与大整数预处理（`__plateau_int64` / `__plateau_uint64`），删除 `checkFilterExpression` / `dynamicpb` 依赖，合入 `order.go`；删除 `order.go`、`filter_internal_test.go`、`string_match_test.go`（测试合并入 `filter_test.go`）。
  - `crud/page_token.go`（+ `page_token_test.go`）：整合 `PageTokenCodec`、`FingerprintOrderTerm`、`ComputeContextFingerprint`（`plateau.crud.*` 域）、`CursorSpec`、`ValidatePageTokenPayload`；删除 `page_token_validation.go`、`stable_order.go` 及其独立测试文件。
- [ ] 增强 `crud/mapper/`：
  - 复用 `crud.FieldPath`，新增 `WithEnum[S any, E ~int32]`（同时覆盖 `E` 与 `*E`），清理重复判空辅助函数并补充单测。
- [ ] 重构 `infra/entgo/crud/`：
  - 内聚排序组装逻辑（原 `OrderAssembler`），更新 SQL 游标别名前缀为 `__plateau_cursor_`。
  - 新增 `WithEnum` 并修复字符串落库枚举 `.Order()` 第 2 页 Keyset 游标未转回存储值及二进制排序规则不一致的 Bug，补充跨页排序单测与 SQLite 契约测试。
  - 将 `ClearHelper` 改为基于 `ent.Mutation` 的非泛型实现，提供 `RenameClear`、`ClearValue`、`RenameClearValue`、`ClearCustom`，清理 `ctx == nil`、接收者判空与重复反射判空辅助函数。
- [ ] 运行 `go test -race -count=1 ./cmd/protoc-gen-plateau-crud/... ./crud/... ./infra/entgo/crud/...`。

### 阶段三：迁移全仓后端服务（`iam`、`blog`、`audit`、`admin`）
- [ ] `app/iam`：
  - 移除 `UserService`、`OAuthClientService`、`IdentityProviderService` 的 `listPreparer`，改用 `s.plan.PrepareList` 与免手传 `Etag` 的 `PrepareUpdate`。
  - 在 `biz/user.go` 补齐标准 `UserStatus` 双向转换函数；`data/{user,oauth_client,idp}.go` 改用 `entcrud.WithEnum`、`crudmapper.WithEnum`、`crud.MapListResult`、无泛型实参 `ClearHelper` 与 `MustFormat()`；删除 `app/iam/service/internal/data/mapper.go`。
  - 清理 `service/account.go` 手拼 `"users/" + ...` 与 `mergeProfile` 裸字段字符串。
- [ ] `app/blog`：
  - 迁移 `Post`、`Page`、`Category`、`Tag`、`Link`、`Attachment`、`Site`、`Profile` 的 Service / Biz / Data 至新 `ResourcePlan`、`PreparedUpdate`（统一按值传递并使用 `prepared.Has(...)`）、`entcrud.WithEnum`、`crudmapper.WithEnum`、`ClearHelper`、`MapListResult` 与 `MustFormat()`。
  - 为 `PostService.ListPublicPosts`、`LinkService.ListPublicLinks` 补调 `ToResponses`。
  - 为 `CommentService` 补接 `ResourcePlan[*blogcommentv1.Comment]`（覆盖单条、嵌套回复及 `StudioComment.Comment`），为 `commentRepo` 接入 `crud/mapper` 与 `MustFormat()`。
- [ ] `app/audit`：
  - 为 `EventService` 接入 `ResourcePlan[*auditeventpb.Event]` 执行 `ToResponse(s)`；将 `eventRepo.toProto` 迁移为 `crud/mapper` + `crudmapper.WithEnum` + `NewEventName(...).MustFormat()`。
- [ ] `app/admin`：
  - 将 `service/{oauth_client,idp}.go` 与 `biz/{user,oauth_client,idp}.go` 中所有手拼资源名与冗长 `Format()` 错误分支统一替换为 `MustFormat()`；`biz/user.go` 的 `allowedProfileMaskPaths` 改用 `userpb.UserUpdateFields`。
- [ ] 运行 `go test -race -count=1 ./...` 与 `CGO_ENABLED=0 go build ./...`。

### 阶段四：对齐前端消费并同步规范与文档
- [ ] `app/admin/web`：
  - 移除 `apps/web-antd/src/utils/cursor-pagination.ts` 中 4 个 1:1 转发函数，更新引用处直接使用 `@servora/plateau-utils/crud`。
  - 在 `views/{users,oauth-clients,identity-providers}/schemas.ts` 中改用 `enumFilterValue` 与 `buildUpdatePatch`（补齐对应单测）。
- [ ] `app/iam/web`：
  - 检查 `package.json` 依赖并在 `app/account/page.tsx` 使用 `@servora/plateau-utils/crud` 构造个人资料更新掩码与补丁。
- [ ] 同步文档与规范：
  - 更新 `docs/crud.md`、`.trellis/spec/plateau/crud/index.md`、`.trellis/spec/service/backend/crud.md`（修正接口签名、文件结构与 `plateau.crud.*` 命名）。
- [ ] 执行全量门禁验证与 GitNexus 图谱变更检查。

---

## 2. 验证命令清单

```bash
# 1. 代码生成与无漂移校验
just gen
just gen-check

# 2. Go 全量单测（含 SQLite live contract 与 -race）+ CGO_ENABLED=0 构建校验 + Lint
just test
CGO_ENABLED=0 go build ./...
just lint

# 3. 前端类型检查、Lint 与单测
just api-ts-check
pnpm --filter @servora/plateau-utils test
just web::lint
just web::test
pnpm --dir app/admin/web run check
pnpm --dir app/admin/web test:unit

# 4. 提交前代码图谱回归分析
# MCP: detect_changes({scope: "all", repo: "plateau"})
```

---

## 3. 风险点与检查门禁

- **高影响面文件**：`crud/plan.go`、`crud/filter.go`、`infra/entgo/crud/list_execution.go`、`cmd/protoc-gen-plateau-crud/generate_go.go`。修改前执行 GitNexus `impact` 分析，修改后确保跨语言共享向量 `crud/testdata/resource_names.json` 与 `crud/testdata/string_matches.json` 在 Go 与 TS 两侧测试全部通过。
- **跨包私有函数巡检**：全部阶段实施完毕后，主动巡检 `crud/`、`infra/entgo/crud/` 及 `app/{iam,blog,audit,admin}`，确认无残留重复私有辅助函数、无接收者判空、无 `ctx == nil` 判空。
