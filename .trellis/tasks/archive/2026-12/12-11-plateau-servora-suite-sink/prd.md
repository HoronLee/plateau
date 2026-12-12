# 阶段二：Plateau 通用应用套件回沉 Servora 与消费侧瘦身

## Goal

遵循“**成熟一批、渐进式贡献一批**”、“**零业务身份模型污染**”与“**零主干 `go.mod` 重依赖污染**”三项核心准则，在阶段一（`../servora` `v0.15.0` 无 `contrib/`、`core/` 的多 `go.mod` 架构）之上，将 `plateau` 中已稳定定型且 100% 业务无关的通用工具链与积木回沉至 `../servora`，并完成 `plateau` 全仓切换瘦身：

1. **新独立单体项目与轻量可执行程序仅依赖 `servora` 单一框架上游**：未来开发同构工具链的独立大单体（如 Docker 部署、自建或接入 Casbin 鉴权）与轻量程序（如 `adk-go` Agent）时，仅通过 `github.com/Servora-Kit/servora`、`buf.build/servora/servora` 与 `@servora/proto-utils` 即可获得全套 `protoc` 代码生成插件、AIP CRUD Go/TS 运行时、Transport 扩展以及按需 `go get` 的独立 `go.mod` 基础设施与凭据工具模块，无需引用 `plateau`。
2. **`plateau` 保持纯粹单一根 `go.mod` 的云平台业务与实验孵化仓**：`plateau` 仅保留 6 个云平台业务应用、云平台多区域与多租户 K8s 调度能力（`location`、多集群 `infra/k8s`）、围绕云平台 IAM 与前置网关构建的安全生态（`actor.go`、`identity.go`、`client_meta.go`、`password`、`safehttp`、`authn/*`、`authz/openfga`、`oidc`、`audit`、`cap`），以及尚处实验迭代期的 `Asynq`（`infra/asynq` + `transport/server/asynq`）、`LRO` 与 `MCP`（连同瘦身后的 `@horonlee/plateau-utils` 公开包持续承载云平台层专属前端共享能力）。

## Background & Confirmed Facts

1. **阶段一已落地前置形态**：
   - `../servora`（提交 `512412c9`，`v0.15.0`）已建成 **1 个 DI 中立根模块（`Layer 0`）+ 12 个独立子 `go.mod`**（`wire`、`infra/{k8s,etcd,consul,nacos}`、`config/{etcd,consul,nacos}`、`registry/{k8s,etcd,consul,nacos}`），源 Proto 位于 `proto/servora/**`，Go 生成产物位于根模块 `api/go/servora/**`，多模块锁版本与自动打 Tag 由 `../servora/scripts/gomod.{sh,ps1}` 及 `.github/workflows/release.yml` 驱动；
   - `../servora/scripts/gomod.sh:240-243`（及 `gomod.ps1` 对偶逻辑）当前在 `verify-versions` 中要求所有子模块至少包含 1 条对 `github.com/Servora-Kit/servora*` 的仓内 `require`；
   - `plateau`（提交 `c4a0fdd3`、`4f0b4836`）已完成 `servora v0.15.0` 适配。
2. **安全生态与实验期组件的业务属性核查事实**：
   - `security/actor.go:12-35` 硬编码了云平台四类主体（`human`、`service_account`、`service`、`anonymous`），`security/authn/jwt/claims.go:14-126`（`AccessClaims` / `ServiceClaims` / `HumanClaims` / `TenantClaims`）、`security/authz/openfga/authz.go:47-61`（`DefaultSubject`）、`security/authn/session/user.go:7-83` 及 `security/oidc/rp.go:19,215,338-380`（绑定 `*identityv1.User`）均依赖该云平台 IAM 身份模型；
   - 4 款规则/CRUD 代码生成插件（`cmd/protoc-gen-plateau-{crud,authn,authz,audit}`）及其对应注解/错误 Proto（`crud/v1`、`security/{authn,authz,audit,errors}/v1`）、泛型规则合并器 `security/rules.go:1-43`、以及 `security/authz/openfga/{middleware.go:74-245,filter.go:48-93}` 中的 `AuthzRule` 目标裸 ID 提取与静态操作预分类逻辑，**均 100% 不引用 `Actor` 或任何业务 Proto**；
   - `security/jwt`（`golang-jwt/v5` + `keyfunc/v3`）与 `security/session`（`scs/v2` 及 `postgres.go:1-25` 的 `scs/postgresstore`）底层令牌与会话包 **零 `Actor` 引用**；`security/password`、`security/safehttp` 与 `security/client_meta.go` 带有云平台 IAM 密码策略、CIMD SSRF 策略与前置 Envoy Gateway 请求头信任假设，留在 `plateau`；
   - `infra/asynq`、`transport/server/asynq`、`infra/lro`（`manager.go`、`store.go`、`list.go`）与 `transport/server/mcp`（`options.go:14`、`server.go:246`、`cmd/protoc-gen-plateau-mcp/generate.go:65-69`）尚处于 `plateau` 实验演进期（`app/*` 尚无服务直接挂载 `asynq`/`lro`），暂不回沉；
   - `proto/plateau/location/v1/location.proto` 与 `infra/location/handler.go` 专用于云平台多区域产品（`projects/{project}/locations/{location}` + `product` 过滤），`infra/k8s/{pool,secret,namespace,client_cache}.go` 专用于 `plateau.dev/*` 多集群池与 `pcp-*` 租户工作负载 Namespace，均属云平台专属控制面能力。
3. **待回沉包的历史遗留与耦合细节**：
   - `infra/entgo/driver.go:49` 与 `tracing.go:11-28` 的 `WithTracing` 仍接收旧版 `*zap.Logger`（`app/*` 零调用），导致引入冗余依赖 `go.uber.org/zap`；
   - `infra/gorm/slog.go` 与 `infra/gorm/crud/doc.go` 当前无业务服务引用，保留并作为独立子模块迁入 `../servora/infra/gorm` 预留 GORM CRUD 扩展位；
   - `transport/client/grpc/dialer.go:55-70` 的泛型 `DialClient[T]` 零 OIDC 依赖，而 `NewServiceDialer`（`dialer.go:21-53`）依赖留守 `plateau` 的 `security/oidc`；
   - 迁入 `../servora` 范围内的测试文件中，共 4 个文件借用了业务 Proto：`crud/plan_test.go:8`（`blogv1`）、`crud/mapper/mapper_test.go:10-11`（`identityv1`、`resourcemanagerv1`）、`infra/entgo/crud/list_fields_test.go:7`（`identityv1`）、`infra/entgo/crud/live_contract_integration_test.go:16`（`identityv1`）；
   - `proto/plateau/infra/openfga/v1/config.proto:10`（`message OpenFGA`）与 `proto/plateau/infra/clickhouse/v1/config.proto:11`（`message ClickHouse`）因历史未标注 `section_key`，在 `plateau` 的 6 个 `openfga.yaml`、1 个 `clickhouse.yaml` 与 5 个测试文件中仍使用 `open_fga:` 与 `click_house:`；
   - 前端 `@horonlee/plateau-utils`（`web/packages/plateau-utils/package.json`）当前导出 `.` / `./client`、`./crud`、`./lro`、`./error-reasons/*`，并通过 `.github/workflows/publish-plateau-utils.yml`（`plateau-utils/v*`）启用 NPM OIDC Trusted Publishing；`cmd/protoc-gen-plateau-crud/generate_ts.go:16` 生成物当前固定导入 `"@horonlee/plateau-utils/crud"`。

## Requirements

### R1. `../servora` 根模块（`Layer 0`）无重依赖能力扩展

1. **15 个通用源 Proto 迁入 `../servora/proto/servora/**`（统一生成至根模块 `api/go/servora/**`）**：
   - `proto/servora/crud/v1/{errors,page_token}.proto`；
   - `proto/servora/security/{authn,authz,audit}/v1/annotations.proto`、`proto/servora/security/errors/v1/errors.proto`、`proto/servora/security/{jwt,session}/v1/config.proto`；
   - `proto/servora/infra/{redis,kafka,openfga,clickhouse,meilisearch,s3,mail}/v1/config.proto`；
   - 所有配置类型 `.proto` 统一采用清晰的中文注释；为 `OpenFGA` 与 `ClickHouse` 显式声明 `option (servora.conf.v1.section_key) = "openfga"` 与 `"clickhouse"`。
2. **4 款通用 `protoc` 插件与公开插件开发库合入根模块**：
   - `cmd/protoc-gen-plateau-{crud,authn,authz,audit}` 迁入并重命名为 `../servora/cmd/protoc-gen-servora-{crud,authn,authz,audit}`，注册进 `../servora/go.mod` 的 `tool` 块并接入 `../servora/buf.go.gen.yaml` / `buf.typescript.gen.yaml`；
   - `optionmerge`、`plugintest`、`ruleplan`、`protoreach` 公开为 `../servora/codegen/{optionmerge,plugintest,ruleplan,protoreach}`（`plugintest` 动态识别被测插件所在仓库主模块与本地 `go.work`/`replace`），彻底删除 `../servora/cmd/internal/` 与 `plateau/internal/` 重复副本；
   - `protoc-gen-servora-crud` 的 Go 生成导入路径切换为 `github.com/Servora-Kit/servora/api/go/servora/crud/v1`，TS 生成导入路径切换为 `@servora/proto-utils/crud`。
3. **CRUD、内存缓存、传输辅助与零 `Actor` 规则工具合入根模块**：
   - `crud`、`crud/mapper`（及 `crud/testdata/{resource_names,string_matches}.json` 跨语言测试向量）迁入 `../servora/crud`；
   - `infra/cache`（纯内存缓存、`singleflight` 与 keyspace 隔离，零外部驱动）迁入 `../servora/infra/cache`；
   - `transport/errors` 迁入 `../servora/transport/errors`；`transport/client/grpc.DialClient[T]` 合入 `../servora/transport/client/grpc`；`rules.go` 迁入 `../servora/transport/rules`（`Option[R]` / `WithFuncs` / `New`）；
   - `loopback.go` 与回环 HTTP 客户端迁入 `../servora/security/loopback`（`identity.go`、`client_meta.go`、`password`、`safehttp` 留在 `plateau/security`）；从 `plateau/security/authz/openfga/{middleware,filter}.go` 提炼零 `Actor` 的 `AuthzRule` 目标裸 ID 解析与静态操作预分类纯函数至 `../servora/security/authz`（`../servora/security/` 根目录保持零 `.go` 文件）；
   - 根 `../servora/go.mod` 除 `go.einride.tech/aip` 与 `github.com/jinzhu/copier` 外，严禁引入任何数据库、ORM、缓存、消息队列或密码学/会话第三方客户端 SDK。

### R2. `../servora` 新增 13 个独立 `go.mod` 职责化子模块与脚本升级

1. **3 个零 `Actor` 令牌与会话子模块**：
   - `security/jwt/go.mod`（`golang-jwt/jwt/v5` + `MicahParks/keyfunc/v3`）；
   - `security/session/go.mod`（`alexedwards/scs/v2`）；
   - `security/session/postgres/go.mod`（`alexedwards/scs/postgresstore`）。
2. **9 个新增通用基础设施子模块与 `infra/k8s` 通用选项增强**：
   - `infra/entgo/go.mod`（含 `driver`/`tracing`/`tx`、`entgo/crud`、`entgo/mixin/{soft_delete,http_session}`；将 `WithTracing` 升级为接收标准库 `*slog.Logger`，彻底移除 `go.uber.org/zap` 依赖）；
   - `infra/gorm/go.mod`（含 `NewSlogLogger` 与 `gorm/crud` 扩展位，纯叶子模块）；
   - `infra/redis/go.mod`（客户端连接与分布式锁）、`infra/cache/redis/go.mod`、`infra/kafka/go.mod`、`infra/openfga/go.mod`、`infra/clickhouse/go.mod`、`infra/meilisearch/go.mod`、`infra/s3/go.mod`；
   - 既有 `../servora/infra/k8s` 补充 `WithQPS`、`WithUserAgent`、`WithRESTConfig`、`RESTConfigFromKubeconfig` 与 `NewOptional`。
3. **1 个异步消费 `transport.Server` 子模块**：
   - `transport/server/kafka/go.mod`。
4. **测试自包含化与多模块脚本/CI 更新**：
   - 将 `crud/plan_test.go`、`crud/mapper/mapper_test.go`、`infra/entgo/crud/list_fields_test.go`、`infra/entgo/crud/live_contract_integration_test.go` 对 `plateau` 业务 Proto 的依赖全部替换为仓内自包含 `testdata` 夹具；
   - 更新 `../servora/scripts/gomod.{sh,ps1}` 的 `verify-versions`，允许零仓内 `require` 的纯叶子子模块（如 `infra/gorm`）通过校验；
   - 更新 `../servora/.github/workflows/ci.yml` 的 `changes.go` 过滤器加入 `'codegen/**'` 与 `'crud/**'`。

### R3. 前端 `@servora/proto-utils` 单包整合与 `@horonlee/plateau-utils` 瘦身保留

1. **`../servora` 单包 `@servora/proto-utils`（`v0.3.0`，单职责文件组织）**：
   - 保持 `"sideEffects": false`，源码按单职责拆分：`src/transport.ts`、`src/errors/{api-error,kratos,classify,index}.ts`、`src/client/{http,stream,sse,websocket,index}.ts`、`src/crud/{resource-name,field-mask,filter,order-by,pagination,index}.ts`（引入轻量依赖 `ofetch` 与 `@microsoft/fetch-event-source`），以及由 `buf.typescript.gen.yaml` 生成的 `servora/crud/v1/errors` 与 `servora/security/errors/v1/errors` 类型守卫；
   - 公开子路径导出：`.`（导出 `client` 主入口）、`./client`、`./transport`、`./errors`、`./crud`、`./proto/*`、`./error-reasons/*`；
   - `classifyApiError` 聚合通用 `CrudErrorReason` 与 `SecurityErrorReason` 识别（不包含留守 `plateau` 的 `LroErrorReason`）。
2. **`plateau` 保留公开包 `@horonlee/plateau-utils` 及原有发包链路**：
   - 保留 `web/packages/plateau-utils`、`.github/workflows/publish-plateau-utils.yml`（`plateau-utils/v*`）及 `app/admin/web` 的 `link:` 引用结构不变；
   - 移除已回沉至 `@servora/proto-utils` 的 `src/client/**`、`src/crud/**` 及 `ofetch`、`@microsoft/fetch-event-source` 直接依赖，更新 `package.json` 导出 `./lro` 与 `./error-reasons/*`（仅生成 `plateau.lro.v1` 相关类型与错误枚举），使 `@horonlee/plateau-utils` 专注于承载云平台层与孵化期前端共享能力。

### R4. 单任务分步实施、跨仓发版与 `plateau` 消费侧瘦身

在单一任务内按“**先 `../servora` 落地发版 -> 后 `plateau` 切换瘦身与规范同步**”顺序连贯执行：
1. 完成 `../servora` 代码落地、双仓本地联调验证后，在 `../servora` 发布新锁版本（`v0.16.1` 及全部 25 个子模块 `<subpath>/v0.16.1` 标签、BSR 同步、以及 `@servora/proto-utils` `v0.3.0` NPM 发布）。
2. 在 `plateau` 升级 `go.mod`、`buf.lock`、根 `pnpm-lock.yaml` 与 `app/admin/web/pnpm-lock.yaml`：
   - 删除 `plateau` 中已整体回沉的源码目录、15 个源 `.proto`、4 款 `cmd/protoc-gen-plateau-{crud,authn,authz,audit}` 及整个 `plateau/internal/`（`cmd/protoc-gen-plateau-mcp` 直接复用公开的 `github.com/Servora-Kit/servora/codegen`）；
   - `plateau/security/authz/openfga` 改为直接调用 `servora/security/authz` 的目标提取与操作预分类函数，删除重复私有实现；
   - `plateau/transport/client/grpc` 保留 `NewServiceDialer`，复用或转发 `servora/transport/client/grpc.DialClient[T]`；
   - 6 个后端服务与 4 个前端应用（`identity`、`admin`、`console`、`blog`）及 `@plateau/api` 全面切换至 `servora` 新包路径，并将 6 个 `openfga.yaml`、1 个 `clickhouse.yaml` 与 5 个测试文件中的 `open_fga:` / `click_house:` 更新为 `openfga:` / `clickhouse:`；
   - 同步更新 `../servora/AGENTS.md`、`plateau/AGENTS.md`、`plateau/security/AGENTS.md` 及 `.trellis/spec/{servora,plateau,api,web,service}/**`。

## Acceptance Criteria

- [x] **AC1（`../servora` 根模块纯度与零业务身份污染）**：`../servora/go.mod` 不包含 `entgo.io/*`、`gorm.io/*`、`redis/go-redis`、`hibiken/asynq`、`twmb/franz-go`、`openfga/go-sdk`、`ClickHouse/clickhouse-go`、`aws-sdk-go-v2`、`meilisearch-go`、`alexedwards/{argon2id,scs}`、`doyensec/safeurl`、`golang-jwt`、`MicahParks/keyfunc`、`zitadel/oidc`、`cloudevents`、`modelcontextprotocol/go-sdk` 或 `go.uber.org/zap`；`../servora` 全仓零 `Actor` / `plateau.*` 业务导入，`infra/entgo` 零 `go.uber.org/zap` 依赖。
- [x] **AC2（`../servora` 26 模块拓扑与 `GOWORK=off` 全门禁通过）**：`../servora` 根模块 + 25 个子模块在 `GOWORK=off` 下全部通过 `./scripts/gomod.sh verify-versions`、`just gen-check`、`just fmt-proto-check`、`just build`（`CGO_ENABLED=0`）、`just lint`、`just test`（`-race`）与 `just web-test`。
- [x] **AC3（配置 `section_key` 与生成插件契约正确）**：`servora.infra.openfga.v1.OpenFGA` 与 `servora.infra.clickhouse.v1.ClickHouse` 通过 `config.Scan` 精确扫描 `openfga:` 与 `clickhouse:` 顶层段；`protoc-gen-servora-{crud,authn,authz,audit}` 生成物零差异通过单测与 `gen-check`，TS `*.crud.ts` 导入 `@servora/proto-utils/crud`。
- [x] **AC4（前端双包分层验证通过）**：`@servora/proto-utils` 通过 Biome、`typecheck`、构建、`pack --dry-run` 及 HTTP/SSE/WS/CRUD/Errors 全部单测；`@horonlee/plateau-utils` 移除 `client`/`crud` 后保留 `./lro` 与 `./error-reasons/plateau/lro/v1/errors`，通过 `typecheck`、`test` 与 `pack --dry-run`。
- [x] **AC5（`plateau` 单一根 `go.mod` 瘦身与全栈门禁通过）**：`plateau` 仍维持唯一根 `go.mod`，已回沉的 Go 包、Proto 与 4 款 `protoc` 插件已从 `plateau` 移除（仅保留云平台业务、`Actor` 安全运行时、`LRO`、`MCP`、`location` 与多集群 `infra/k8s`）；在 `GOWORK=off` 下通过 `just gen`、`just fmt-proto-check`、`CGO_ENABLED=0 go build ./...`、`just lint`、`just test` 以及 `just web::lint`、`just web::test`、`just web::build`。
- [x] **AC6（代码整洁与文档同步）**：主动清理跨包重复私有函数（如 `openfga` 目标解析已切至 `servora/security/authz`）与无意义判空等过度防御代码；两仓 `AGENTS.md` 与 `.trellis/spec/` 路径和架构描述与最终代码完全一致。

## Out of Scope

- `plateau` 六个业务域（`identity`、`admin`、`audit`、`blog`、`resourcemanager`、`cloudrun`）的业务逻辑变更。
- 基于 `Actor` 及云平台 IAM/网关假设的安全生态组件（`security/actor.go`、`identity.go`、`client_meta.go`、`password`、`safehttp`、`authn/{jwt,session}`、`authz/openfga`、`oidc`、`audit`、`cap`）跨仓迁移。
- 实验期 `Asynq`（`infra/asynq`、`transport/server/asynq`）、实验期 `LRO`（`proto/plateau/lro/v1`、`infra/lro`、前端 `./lro`）与实验期 `MCP`（`proto/plateau/security/mcp/v1`、`protoc-gen-plateau-mcp`、`transport/server/mcp`）跨仓迁移。
- 云平台专属多区域 `location` 与多集群 K8s 连接池 / `pcp-*` 租户 Namespace 跨仓迁移。
