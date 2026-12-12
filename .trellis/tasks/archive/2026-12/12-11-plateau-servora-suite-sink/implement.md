# 实施执行计划：阶段二 Plateau 通用应用套件回沉 Servora 与消费侧瘦身

## 1. 启动前必检项（`task.py start` 与编码前置门禁）

- [x] 用户已审阅并明确批准最新最终规划摘要，已执行 `python3 ./.trellis/scripts/task.py start .trellis/tasks/12-11-plateau-servora-suite-sink` 将任务切换至 `in_progress`。
- [x] 执行 `trellis-before-dev`，完整读取 `implement.jsonl` 中登记的双仓架构、Proto、代码生成、CRUD、Infra、Security 与前端规范文档。
- [x] 若在实施或审查过程中派生子 Agent，必须在提示词中显式要求其先执行 `trellis-before-dev`（或 `trellis-check`）并完整读取相关 `.trellis/spec/<package>/<layer>/index.md` 与 `implement.jsonl` / `check.jsonl` 条目。
- [x] 修改既有公开函数/结构体（如 `entgo.WithTracing`、`k8s.NewRESTConfig`、`openfga.Server`、`NewServiceDialer`、`classifyApiError`）前，先按约定运行 GitNexus `impact` 上游影响分析。

---

## 2. 有序实施清单（单任务分两批次连贯推进）

### Batch 1：`../servora` 能力回沉落地与独立门禁闭环

#### Step 1.1：多模块脚本与 CI 路径过滤升级
- [x] 修改 `../servora/scripts/gomod.sh` 与 `../servora/scripts/gomod.ps1` 的 `verify_versions`：保留 `module ${root_mod}/${rel}` 命名校验及同仓 `require`/`replace` 锁版本校验，移除 `req_count == 0` 失败分支以支持纯叶子子模块（如 `infra/gorm`）。
- [x] 更新 `../servora/.github/workflows/ci.yml` 的 `changes` `go` 过滤列表加入 `- 'codegen/**'` 与 `- 'crud/**'`。

#### Step 1.2：15 个源 Proto 与 4 款 `protoc-gen-servora-*` 插件迁入
- [x] 将 15 个通用 `.proto` 迁入 `../servora/proto/servora/`（`crud/v1`、`security/{errors,authn,authz,audit,jwt,session}/v1`、`infra/{redis,kafka,openfga,clickhouse,meilisearch,s3,mail}/v1`）：
  - [x] 更新 `package servora.*` 与 `option go_package = "github.com/Servora-Kit/servora/api/go/servora/..."`；
  - [x] 所有配置类 Proto 统一补充清晰中文注释；
  - [x] 为 `OpenFGA` 与 `ClickHouse` 添加 `option (servora.conf.v1.section_key) = "openfga"` 与 `"clickhouse"`。
- [x] 将 `optionmerge`、`plugintest`、`ruleplan`、`protoreach` 公开至 `../servora/codegen/`（移除 `../servora/cmd/internal/`，升级 `plugintest` 动态解析宿主仓库模块与 `replace`）。
- [x] 将 4 款插件迁入 `../servora/cmd/protoc-gen-servora-{crud,authn,authz,audit}`：
  - [x] 更新生成文件头注释、内部导入包路径以及生成代码中引用的目标包路径（`crudv1`、`authnpb`、`authzpb`、`auditpb`）；
  - [x] 将 `protoc-gen-servora-crud/generate_ts.go` 生成的 TS 导入语句更新为 `import { ResourceNameError } from "@servora/proto-utils/crud";`；
  - [x] 在 `../servora/go.mod` 的 `tool` 块注册 4 款插件，更新 `../servora/buf.go.gen.yaml` 与 `../servora/buf.typescript.gen.yaml`（生成 `servora/crud/v1/errors.errors.ts` 与 `servora/security/errors/v1/errors.errors.ts`）。
- [x] 运行 `GOWORK=off just gen-fresh` 与 `GOWORK=off go test -race ./cmd/...`。

#### Step 1.3：根模块（`Layer 0`）运行时包迁入
- [x] **CRUD 核心**：迁入 `../servora/crud` 与 `../servora/crud/mapper`（含 `testdata/` 跨语言测试向量）；将 `crud/plan_test.go`（原引 `blogv1`）与 `crud/mapper/mapper_test.go`（原引 `identityv1`、`resourcemanagerv1`）替换为自包含 `testdata` Proto 夹具；将页令牌过滤器标识更新为 `"servora.crud.filter.v1"`。
- [x] **内存缓存与传输辅助**：迁入 `../servora/infra/cache`（纯内存 + `singleflight` + keyspace）与 `../servora/transport/errors`；在 `../servora/transport/client/grpc` 中合入泛型 `DialClient[T]` 及单测。
- [x] **零 `Actor` 安全与传输层子包归位（`../servora/security/` 根目录零 `.go` 文件）**：
  - [x] `identity.go`、`client_meta.go`、`password`、`safehttp` 保留在 `plateau/security/`；回环识别与 HTTP 拨号迁入 `../servora/security/loopback`；通用 RPC 路由规则合并迁入 `../servora/transport/rules`；
  - [x] 新建 `../servora/security/authz` 纯函数包，提炼 `ResolveTargetResourceID`、`ResolveResourceNameRuleTarget`、`ClassifyStaticOperations` 及 `ErrInvalidTarget`，迁移并补齐完整表驱动单元测试。

#### Step 1.4：新增 13 个独立 `go.mod` 子模块与 `infra/k8s` 增强
- [x] 为既有 `../servora/infra/k8s` 补充 `WithQPS`、`WithUserAgent`、`WithRESTConfig`、`RESTConfigFromKubeconfig` 与 `NewOptional` 及对应单测。
- [x] 创建 3 个安全令牌与会话子模块（配置同仓锁版本 `require` 与相对路径 `replace`）：
  - [x] `security/jwt`
  - [x] `security/session`
  - [x] `security/session/postgres`
- [x] 创建 9 个通用基础设施子模块（实验期 `infra/asynq` 与 `transport/server/asynq` 成套保留在 `plateau`）：
  - [x] `infra/entgo`（含 `driver`/`tracing`/`tx`、`crud/`、`mixin/{soft_delete,http_session}`）：将 `WithTracing` 升级为 `*slog.Logger` 并移除 `go.uber.org/zap`；将 `crud/list_fields_test.go` 与 `crud/live_contract_integration_test.go` 中的 `identityv1` 枚举/资源依赖替换为自包含 `testdata` 夹具；
  - [x] `infra/gorm`（纯叶子模块：`slog.go` + `crud/doc.go`）；
  - [x] `infra/redis` 与 `infra/cache/redis`；
  - [x] `infra/kafka`；
  - [x] `infra/openfga`、`infra/clickhouse`、`infra/meilisearch`、`infra/s3`。
- [x] 创建 1 个传输服务子模块：
  - [x] `transport/server/kafka`
- [x] 运行 `GOWORK=off ./scripts/gomod.sh tidy` 与 `GOWORK=off ./scripts/gomod.sh verify-versions`，核验 `../servora/go.mod` 根模块零重型 SDK 污染。

#### Step 1.5：前端 `@servora/proto-utils`（`v0.3.0`）单包整合
- [x] 在 `../servora/web/packages/proto-utils` 中按单职责拆分 `src/errors/{api-error,kratos,classify,index}.ts`、`src/client/{http,stream,sse,websocket,index}.ts`、`src/crud/{resource-name,field-mask,filter,order-by,pagination,index}.ts`，在 `package.json` 增加 `ofetch` 与 `@microsoft/fetch-event-source` 依赖，配置 `.`、`./client`、`./transport`、`./errors`、`./crud`、`./proto/*`、`./error-reasons/*` 导出，并将版本号升至 `0.3.0`。
- [x] 调整 `src/errors/classify.ts` 的 `classifyApiError` 绑定 `../gen/servora/crud/v1/errors.errors.js` 与 `../gen/servora/security/errors/v1/errors.errors.js`。
- [x] 迁入 `http`、`sse`/`websocket`（含 Kratos 流夹具）、`crud`、`errors`、`error-reasons` 全部单元测试，运行 `just web-install`、`just web-check`、`just web-typecheck`、`just web-test` 与 `pnpm --dir web/packages/proto-utils pack --dry-run`。

---

### Batch 2：双仓预演、`../servora` 发版、`plateau` 消费切换瘦身与规范同步

#### Step 2.1：本地联调预演与 `../servora` 正式发版
- [x] 在本地临时通过父级 `go.work`（若有）及本地包链接对 `plateau` 做一次预编译核验，确认无任何接口或生成契约遗漏。
- [x] 在 `../servora` 执行 `./scripts/gomod.sh sync-version v0.16.1`，跑通第 3.1 节 `../servora` 全套 `GOWORK=off` 门禁。
- [x] 提交并推送 `../servora` `main`，推送根标签 `v0.16.1`（等待 CI 自动补齐 25 个子模块 `<subpath>/v0.16.1` 标签及 BSR `buf.build/servora/servora` 同步完成）与 `proto-utils/v0.3.0` 标签（等待 NPM `@servora/proto-utils@0.3.0` OIDC 发布完成）。

#### Step 2.2：`plateau` 后端与 Proto 切换瘦身
- [x] 删除 `plateau` 中已整体迁出的文件与目录：
  - [x] 15 个已迁出的 `proto/plateau/{crud,infra,security}/**` 文件（保留 `location/v1`、`lro/v1`、`infra/k8s/v1`、`security/mcp/v1` 及 `security/{authn/jwt,oidc,audit,cap}/v1/config.proto`）；
  - [x] `cmd/protoc-gen-plateau-{crud,authn,authz,audit}/` 与整个 `plateau/internal/`（`cmd/protoc-gen-plateau-mcp` 直接导入 `servora/codegen`）；
  - [x] `crud/`、`transport/errors/`、`transport/server/kafka/`、`infra/{cache,clickhouse,entgo,gorm,kafka,meilisearch,openfga,redis,s3}/`（实验期 `infra/asynq` 与 `transport/server/asynq` 保留在 `plateau`）；
  - [x] `security/{jwt,session}/`、`security/{rules,loopback}*` 及 `security/internal/`（保留 `security/{actor,identity,client_meta}*` 与 `security/{password,safehttp}/`）。
- [x] 更新 `plateau` 构建与生成配置：
  - [x] `plateau/go.mod` `tool` 块替换为 `github.com/Servora-Kit/servora/cmd/protoc-gen-servora-{crud,authn,authz,audit}`，依赖升级至 `v0.16.1` 各对应子模块；
  - [x] 更新 `buf.go.gen.yaml`、`buf.typescript.gen.yaml`，并在 `servora` BSR 发布完成后运行 `buf dep update` 更新 `buf.lock`。
- [x] 更新 `plateau` 留守包与 6 个微服务代码/配置：
  - [x] `plateau/security/authz/openfga/{middleware,filter}.go` 切换为调用 `servora/security/authz` 的 `ResolveTargetResourceID` 与 `ClassifyStaticOperations`，删除原私有重复代码；
  - [x] `plateau/transport/client/grpc/dialer.go` 保留 `NewServiceDialer`，复用 `servora/transport/client/grpc.DialClient[T]`；
  - [x] 更新 `infra/lro`、留守 `security/*`、`transport/server/mcp` 及 `app/{identity,audit,admin,resourcemanager,cloudrun,blog}` 全部 Go import；
  - [x] 将 6 个 `app/*/service/configs/openfga.yaml`、1 个 `app/audit/service/configs/clickhouse.yaml` 及 5 个测试文件中的 `open_fga:` / `click_house:` 更新为 `openfga:` / `clickhouse:`；
  - [x] 执行 `just gen`、`just conf`、`just wire`。

#### Step 2.3：`plateau` 前端切换与 `@horonlee/plateau-utils` 瘦身
- [x] 瘦身 `web/packages/plateau-utils`：
  - [x] 删除 `src/client/**`、`src/crud/**` 及对应的 `test/{crud,errors,http}.test.ts`、`test/kratos_stream_fixture.go`、`test/fixtures/`；
  - [x] `package.json` 移除 `ofetch` 与 `@microsoft/fetch-event-source`，升级 `"@servora/proto-utils": "^0.3.0"`，将 `exports` 精简为 `.`（导出 `./lro`）、`./lro` 与 `./error-reasons/*`（仅 `plateau/lro/v1/errors`），更新 `test/lro.test.ts` 与 `test/error-reasons.test.ts`。
- [x] 升级 `api/gen/package.json`、根 workspace（`identity`、`console`、`blog`）及 `app/admin/web` 独立 workspace 至 `@servora/proto-utils@^0.3.0`，将前端所有 `@horonlee/plateau-utils/{client,crud}` 及 `crud`/`security` `error-reasons` 导入切换至 `@servora/proto-utils/{client,crud,error-reasons/...}`（待 `@servora/proto-utils@0.3.0` 发布 NPM 后刷新两份 `pnpm-lock.yaml`）。

#### Step 2.4：跨文件复用与防御代码巡检、规范同步与终验
- [x] 主动巡检两仓改动文件：合并可复用私有辅助函数，清理无意义接收者判空、`ctx == nil` 判空与空切片冗余包装，确认无测试专用私有变量/方法。
- [x] 同步更新 `../servora/AGENTS.md`、`plateau/AGENTS.md`、`plateau/security/AGENTS.md` 以及 `.trellis/spec/{servora,plateau,api,web,service}/**`（将已迁入 Servora 的 CRUD、Codegen、Infra、前端 Client/CRUD 规范归口至 `.trellis/spec/servora/`，`.trellis/spec/plateau/` 仅保留云平台留守能力规范）。
- [x] 运行两仓 GitNexus `detect_changes` 分析与第 3 节全部 `GOWORK=off` 终验命令（本地桥接预检全绿；远端 Tag 发布后执行最终无桥接锁文件刷新）。

---

## 3. 验证门禁复选清单与命令

### 3.1 `../servora` 全量门禁（在 `../servora` 根目录执行）

- [x] `GOWORK=off ./scripts/gomod.sh tidy` 与 `verify-versions` 通过
- [x] `GOWORK=off just gen-check`（生成零差异；提交前新文件未暂存，已校验重新生成零额外 diff）与 `just fmt-proto-check` 零差异通过
- [x] `GOWORK=off just build`（26 个模块全部 `CGO_ENABLED=0` 构建通过）
- [x] `GOWORK=off just lint`（Web + Proto + 版本锁步调 + 全模块 `golangci-lint` 通过）
- [x] `GOWORK=off just test-all`（全模块 `-race -count=1` 单元测试通过）
- [x] `GOWORK=off just web-test` 与 `pnpm --dir web/packages/proto-utils pack --dry-run` 通过

```bash
GOWORK=off ./scripts/gomod.sh tidy
GOWORK=off ./scripts/gomod.sh verify-versions
GOWORK=off just gen-check
GOWORK=off just fmt-proto-check
GOWORK=off just build
GOWORK=off just lint
GOWORK=off just test-all
GOWORK=off just web-test
pnpm --dir web/packages/proto-utils pack --dry-run
```

### 3.2 `plateau` 全量门禁（在 `plateau` 根目录执行）

- [x] `GOWORK=off go mod tidy`、`just gen`、`just fmt-proto-check` 零差异通过（待远端 `servora` `v0.16.0` 发布后运行 `buf dep update` 与无桥接 `just gen-check`）
- [x] `GOWORK=off CGO_ENABLED=0 go build ./...`、`just lint`、`just test` 全绿（151 包 461 测试全绿）
- [x] `just openfga-model-validate`、`just openfga-model-test`、`just k8s::validate` 全绿
- [x] `just web::lint`、`just web::test`、`just web::build` 与 `pnpm --filter @horonlee/plateau-utils pack --dry-run` 全绿

```bash
GOWORK=off go mod tidy
GOWORK=off just gen-check
GOWORK=off just fmt-proto-check
GOWORK=off CGO_ENABLED=0 go build ./...
GOWORK=off just lint
GOWORK=off just test
just openfga-model-validate
just openfga-model-test
just k8s::validate
just web::lint
just web::test
just web::build
pnpm --filter @horonlee/plateau-utils pack --dry-run
```

---

## 4. 高风险点与缓解检查点

| 风险位置 | 潜在问题 | 缓解措施 |
| --- | --- | --- |
| `security/internal/loopbackhttp` 跨仓可见性 | Go 编译器禁止 `github.com/HoronLee/plateau/security/{authn/jwt,oidc}` 导入 `github.com/Servora-Kit/servora/security/internal/loopbackhttp` | 将回环安全 HTTP 客户端构造函数在 `servora/security`（如 `security.NewLoopbackHTTPClient(timeout)` 或 `security/loopbackhttp` 非 `internal` 子包）公开导出，双端零重复代码共用 |
| `plateau/cmd/protoc-gen-plateau-mcp` 对 `ruleplan`/`plugintest` 的依赖 | 若插件工具包置于 `cmd/internal/*` 会受 Go `internal` 保护不可跨仓导入且造成副本漂移 | 将插件工具库公开为 `servora/codegen/{optionmerge,ruleplan,protoreach,plugintest}`，`plugintest` 动态识别被测插件宿主模块，彻底删除 `plateau/internal/` |
| `OpenFGA` / `ClickHouse` `section_key` 变更 | 漏改任一 YAML 或 `config_test.go` 会导致服务启动扫描到空配置段报错 | 全量覆盖已定位的 6 个 `openfga.yaml`、1 个 `clickhouse.yaml` 与 5 个测试文件，并通过各服务 `cmd/server/config_test.go` 逐一断言配置非空生效 |
| BSR 与 NPM 发版时序依赖 | `plateau` 在 `GOWORK=off` 下的 `buf dep update` 与 `pnpm install` 依赖远端已发布的 BSR commit 和 `@servora/proto-utils@0.3.0` | 先在本地完成双仓联调确认零接口返工，再依次执行 `servora` Tag/BSR 发布与 NPM 发布，确认远端制品可拉取后再提交 `plateau` 锁文件 |
