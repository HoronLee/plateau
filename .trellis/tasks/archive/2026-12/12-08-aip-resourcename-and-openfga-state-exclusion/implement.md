# 实施计划：基于 einride/aip 的代码生成资源名统一与 OpenFGA 租户状态排除

## 1. 有序实施清单

### Step 1：重构 `protoc-gen-plateau-crud` 与 `crud` 资源名解析（基于 `einride/aip`）
1. 修改 `cmd/protoc-gen-plateau-crud/resource.go` 与 `validate.go`：
   - 引入 `go.einride.tech/aip/resourcename` 与 `go.einride.tech/aip/reflect/aipreflect`。
   - 同时扫描文件级 `google.api.resource_definition`（`annotations.E_ResourceDefinition`，标记 `nameOnly: true`）与 Message 级 `google.api.resource`（`annotations.E_Resource`），拒绝同包/同文件生成的 `<Type>Name` 符号冲突。
   - 用相对路径前置检查 + `resourcename.ValidatePattern` + `resourcename.Scanner` 替换手写 `parseNamePattern` / `validProtoIdentifier`，支持集合模板（末两段 `literal/{var}`）与 AIP-156 单例模板（末段 `literal`），并在 `validate.go` 中拒绝为单例资源声明标准 `Create<Type>` / `Delete<Type>` 方法。
   - 对同包单模板资源用 `resourcename.RangeParents` 解析匹配的父资源列表，供 Go 代码生成父资源强类型访问器。
2. 修改 `cmd/protoc-gen-plateau-crud/generate_go.go` 与 `generate_ts.go`：
   - Go 侧对 `nameOnly` 资源仅输出 `<Type>ResourceType` 与 `<Type>Name`；`Parse<Type>Name` 与 `String()` 分别切换至 `resourcename.Sscan` / `resourcename.Match` 与 `resourcename.Sprint`（前置拒绝前导/尾随 `/`）；补齐 `String()`、`ContainsWildcard()`、`Type()`、`Pattern()`、`MarshalText()`、`UnmarshalText()` 与同包父资源提取方法 `<Parent>Name()`。
   - TS 侧支持 `nameOnly` 资源与单例模板，在 `parse` 中前置拦截前导/尾随 `/`，并在 `<Type>Name` 对象补齐 `containsWildcard(parts)`。
3. 修改 `crud/plan.go`：
   - 用 `resourcename.ValidatePattern`、`resourcename.Scanner` 与 `resourcename.Match`（含相对路径前导/尾随 `/` 检查）替换 `compileSingleNamePattern`、`validPatternVariable` 与手写 `matches`。
4. 更新测试夹具与单测：
   - 重新生成 `crud/testdata/examplepb/example_crud.pb.go`、`crud/mapper/testdata/nestedpb/nested_crud.pb.go` 与 `web/packages/plateau-utils/test/fixtures/example.crud.ts`。
   - 更新 `cmd/protoc-gen-plateau-crud/main_test.go`（替换旧 `{fooBar}` 驼峰变量容忍用例为严格 `ValidatePattern` 断言，新增文件级 `resource_definition`、AIP-156 单例模板、`String`/`ContainsWildcard`/`MarshalText`/父资源访问器测试）及 `web/packages/plateau-utils/test/crud.test.ts`。

### Step 2：扩展 `AuthzRule`、`protoc-gen-plateau-authz` 与 `security/authz/openfga`
1. 修改 `proto/plateau/security/authz/v1/annotations.proto`：
   - 新增 `message ResourceNameTarget { string field = 1; string pattern = 2; string variable = 3; }` 并在 `AuthzRule.target` `oneof` 中加入 `ResourceNameTarget resource_name = 6;`。
   - 运行 `just api-go` 先刷新 `api/gen/go/plateau/security/authz/v1` 供生成器与中间件编译。
2. 修改 `cmd/protoc-gen-plateau-authz/main.go` 与 `main_test.go`：
   - 抽取可复用的请求字段路径校验辅助函数，支持 `resource_id`、`resource_id_field`、`resource_name` 三选一校验。
   - 对 `resource_name` 强制终点字段为 `protoreflect.StringKind`，使用相对路径检查 + `resourcename.ValidatePattern` + `resourcename.Scanner` 校验 `pattern`，实现单变量省略 `variable` 自动推导固化与多变量缺失/未知变量编译期报错，并在 `generateFile` 中输出 `&AuthzRule_ResourceName{ResourceName: &ResourceNameTarget{...}}`。
3. 修改 `security/authz/openfga/middleware.go`、`filter.go` 及对应 `*_test.go`：
   - 在 `middleware.go` 中实现 `resource_name` 分支：提取单值字符串字段，基于 `resourcename.Scanner` 单次扫描校验模板匹配与相对路径，拦截目标变量值为 `"-"` 的通配符请求返回 `400 INVALID_ARGUMENT`（非目标段允许 `"-"`），提取目标裸 ID 调用 `authorizer.Check`。
   - 在 `filter.go`（`NewOperationFilter`）中对 `AuthzRule_ResourceName` 动态目标返回 `true`。

### Step 3：落地 OpenFGA 状态排除模型与 `app/resourcemanager` 状态元组同步
1. 修改 `manifests/openfga/resourcemanager.fga` 与 `manifests/openfga/resourcemanager.fga.yaml`：
   - 增加 `organization#frozen`、`project#deleted`、`project#write_blocked` 及各 `can_*` 关系的 `but not` 排除定义。
   - 在 `resourcemanager.fga.yaml` 中补充组织冻结与项目软删除下 `user`、`service_account`、`platform_ops` 的正反向权限与隔离断言，执行 `just openfga-model-test`。
2. 修改 `app/resourcemanager/service/internal/{biz,data}`：
   - `biz/consts.go` 新增 `RelationFrozen`、`RelationDeleted`；`biz/authz.go` 的 `AuthzRepo` 新增 `SetOrganizationFrozen` 与 `SetProjectDeleted`；`data/authz.go` 基于幂等写选项实现 `[user:*, service_account:*]` 通配符状态元组的单次写入/删除。
   - `data/organization.go` 的 `SetFrozen` 返回变更前 `prevFreezeReason`；`biz/organization.go` 在 `FreezeOrganization` / `UnfreezeOrganization` 中同步 `SetOrganizationFrozen` 并实现失败时恢复原状态与原 `freeze_reason`。
   - `biz/project.go` 在 `DeleteProject` / `UndeleteProject` 中同步 `SetProjectDeleted` 并接入包含 DB + OpenFGA + Identity 客户端启停的三方逆序补偿回滚。
   - 将 `biz/{organization,project,membership,service_account}.go` 中自管写操作、软删可见性与 `Undelete` 的内部 `authorizeActor` / `listAllowedIDs` 切换至底层 `RelationAdmin` / `RelationOwner`。
3. 更新测试：
   - 在 `biz/fixture_test.go`、`organization_test.go`、`project_test.go` 中补齐冻结/解冻与项目软删/恢复在 OpenFGA 同步失败及 Identity 部分失败时的逆序补偿回滚断言。
   - 在 `internal/server/integration_test.go` 中同步升级 `fakeOpenFGAServer`（支持 `user:*` / `service_account:*` 通配符、`frozen`、`deleted`、`write_blocked` 与 `but not` 求值），新增端到端断言验证状态元组写入/清除对 `can_view` / `can_edit` / `can_admin` 的即时阻断与恢复效果，并确认全部既有 `409` 领域错误码与 `UndeleteProject` 用例通过。

### Step 4：全仓重新生成、门禁验证与路线图进度同步
1. 执行 `just gen` 刷新全仓生成产物（`api/gen/go`、`api/gen/ts`、OpenAPI 等）。
2. 执行下方全部验证命令，检查跨文件可复用辅助函数与冗余防御代码清理。
3. 在路线图文档 `.trellis/tasks/12-04-cloud-platform-roadmap/prd.md` 中勾选任务 2.3 交付项（实施完成后阶段三同步检查 `.trellis/spec/` 文档更新）。

## 2. 验证命令

```bash
# 1. Proto 格式、Lint 与全量代码生成零漂移校验
GOWORK=off just fmt-proto-check
GOWORK=off just lint-proto
GOWORK=off just gen-check
just api-ts-check

# 2. 代码生成器、CRUD 运行时、前端工具包与安全中间件测试
GOWORK=off go test -race -count=1 ./cmd/protoc-gen-plateau-crud/... ./cmd/protoc-gen-plateau-authz/... ./cmd/protoc-gen-plateau-authn/... ./cmd/protoc-gen-plateau-audit/... ./cmd/protoc-gen-plateau-mcp/...
GOWORK=off go test -race -count=1 ./crud/... ./infra/entgo/crud/... ./security/...
pnpm --filter @horonlee/plateau-utils test
pnpm --filter @horonlee/plateau-utils typecheck

# 3. OpenFGA 模型校验与测试
just openfga-model-test

# 4. ResourceManager 及全仓 Go 测试、静态检查与无 CGO 构建校验
GOWORK=off go test -race -count=1 ./app/resourcemanager/service/...
GOWORK=off just test
GOWORK=off just lint-go
GOWORK=off CGO_ENABLED=0 go build ./app/...
```

## 3. 重点风险文件与回滚检查点

- **`cmd/protoc-gen-plateau-crud/{resource.go,generate_go.go,generate_ts.go}` 与受控夹具**：
  - 注意 `crud/testdata/examplepb/example_crud.pb.go`、`crud/mapper/testdata/nestedpb/nested_crud.pb.go` 与 `web/packages/plateau-utils/test/fixtures/example.crud.ts` 不在 `just gen` 的 `proto/` 扫描目录内，修改 `protoc-gen-plateau-crud` 后必须同步重新生成这三份测试夹具，避免测试夹具与正式生成模板脱节。
- **`app/resourcemanager/service/internal/biz/{organization,project,membership,service_account}.go`**：
  - 切换内部鉴权关系至 `RelationAdmin` / `RelationOwner` 时，逐一核对只读接口继续保留 `RelationCanInspect`（使平台运营 `platform_viewer` 仍可只读巡检），仅自管变更、软删可见性与恢复接口使用 `RelationAdmin` / `RelationOwner`。
- **`app/resourcemanager/service/internal/server/integration_test.go`**：
  - `fakeOpenFGAServer` 必须与 `manifests/openfga/resourcemanager.fga` 的求值规则严格同构（含 `listObjectsLocked` 对通配符排除的正确过滤），避免测试替身与真实 OpenFGA 引擎语义不一致。

## 4. 启动实施前检查（Pre-Start Gate）

- [x] `prd.md` 已完成收敛且无阻塞问题
- [x] `design.md` 与 `implement.md` 已就绪
- [x] `implement.jsonl` 与 `check.jsonl` 已注入相关 `.trellis/spec/` 规范条目
- [ ] 用户审阅并明确批准最终规划摘要后，执行 `python3 ./.trellis/scripts/task.py start 12-08-aip-resourcename-and-openfga-state-exclusion`
