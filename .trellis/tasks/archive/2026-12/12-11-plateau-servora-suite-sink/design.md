# 技术设计：阶段二 Plateau 通用应用套件回沉 Servora 与消费侧瘦身

## 1. 架构分层与双仓模块拓扑

### 1.1 `../servora` 扩展后目标目录与 30 模块（1 根 + 29 子）结构

延续阶段一确立的“无 `contrib/`、无 `core/`、职责平铺、统一锁版本 `vX.Y.Z`”架构，将 `plateau` 中 **100% 零 `Actor`、零业务耦合且已定型** 的套件迁入 `../servora`。全仓由 **1 个纯净根 `go.mod` + 29 个独立子 `go.mod`**（阶段一既有 12 个 + 阶段二新增 17 个）组成：

```text
servora/
├── go.mod                                      # Layer 0 根模块: github.com/Servora-Kit/servora
├── buf.yaml                                    # path: proto -> buf.build/servora/servora
├── buf.go.gen.yaml                             # 调用 8 个 go tool 插件输出至 api/go
├── buf.typescript.gen.yaml                     # 输出至 web/packages/proto-utils/src/gen
├── scripts/gomod.{sh,ps1}                      # 拓扑遍历与锁版本脚本（支持零仓内依赖叶子模块）
├── proto/servora/                              # 全部公开源 Proto（新增 15 个，配置类统一中文注释）
│   ├── crud/v1/{errors,page_token}.proto
│   ├── infra/
│   │   ├── {db,k8s,etcd,consul,nacos}/v1/config.proto              # 既有
│   │   └── {redis,kafka,openfga,clickhouse,meilisearch,s3,mail}/v1/config.proto  # 新增 7 个
│   └── security/
│       ├── tls/v1/config.proto                                     # 既有
│       ├── errors/v1/errors.proto                                  # 新增
│       ├── {authn,authz,audit}/v1/annotations.proto                # 新增 3 个纯路由规则注解
│       └── {jwt,session}/v1/config.proto                           # 新增 2 个凭据/会话配置
├── api/go/servora/...                          # 纯 Proto 生成结构体（属根 go.mod）
├── cmd/                                        # 属根 go.mod（统一注册于根 go.mod tool 块）
│   ├── internal/{protoreach,optionmerge,ruleplan,plugintest}/
│   ├── protoc-gen-{go-errors,redact,servora-conf,typescript-http}/ # 既有 4 款
│   └── protoc-gen-servora-{crud,authn,authz,audit}/                # 新增 4 款
├── crud/                                       # 属根 go.mod：ResourcePlan、Filter、List、PageToken、UUIDv7/ETag
│   ├── mapper/                                 # 属根 go.mod：ORM 无关单向读投影
│   └── testdata/                               # 自包含测试夹具与跨语言 JSON 测试向量
├── security/                                   # 顶层仅作领域分组，根目录零 .go 文件
│   ├── tls/                                    # 属根 go.mod（既有）
│   ├── loopback/                               # 属根 go.mod：RFC 6761 回环/集群内网识别与回环直连 HTTP Client
│   ├── authz/                                  # 属根 go.mod：零 Actor 的 AuthzRule 目标裸 ID 提取与静态操作预分类纯函数
│   ├── password/go.mod                         # 新增子模块 (Layer 1): alexedwards/argon2id
│   ├── safehttp/go.mod                         # 新增子模块 (Layer 1): doyensec/safeurl
│   ├── jwt/go.mod                              # 新增子模块 (Layer 1): golang-jwt/jwt/v5 + keyfunc/v3
│   └── session/
│       ├── go.mod                              # 新增子模块 (Layer 1): alexedwards/scs/v2
│       └── postgres/go.mod                     # 新增子模块 (Layer 2): alexedwards/scs/postgresstore
├── infra/
│   ├── cache/                                  # 属根 go.mod：内存缓存 + singleflight + keyspace（零外部 SDK）
│   │   └── redis/go.mod                        # 新增子模块 (Layer 2): go-redis/v9 缓存后端
│   ├── {k8s,etcd,consul,nacos}/go.mod          # 既有 4 个子模块（k8s 吸收 QPS/Kubeconfig 选项增强）
│   ├── entgo/go.mod                            # 新增子模块 (Layer 1): driver + *slog.Logger tracing + tx + crud/ + mixin/
│   ├── gorm/go.mod                             # 新增子模块 (Layer 1): NewSlogLogger + crud/ 扩展位
│   ├── redis/go.mod                            # 新增子模块 (Layer 1): go-redis/v9 连接 + 分布式锁
│   ├── asynq/go.mod                            # 新增子模块 (Layer 1): hibiken/asynq 强类型队列与双模编解码
│   ├── kafka/go.mod                            # 新增子模块 (Layer 1): franz-go + kotel 客户端
│   ├── openfga/go.mod                          # 新增子模块 (Layer 1): openfga/go-sdk 客户端连接
│   ├── clickhouse/go.mod                       # 新增子模块 (Layer 1): clickhouse-go/v2 客户端
│   ├── meilisearch/go.mod                      # 新增子模块 (Layer 1): meilisearch-go 客户端
│   └── s3/go.mod                               # 新增子模块 (Layer 1): aws-sdk-go-v2 双端点预签名与公开桶
├── transport/                                  # 根层属根 go.mod
│   ├── client/{grpc,http}/                     # 属根 go.mod（grpc 新增泛型 DialClient[T]）
│   ├── server/{grpc,http}/                     # 属根 go.mod
│   ├── rules/                                  # 属根 go.mod：通用 RPC operation 生成规则表合并器（Option/WithFuncs/New）
│   ├── clientmeta/                             # 属根 go.mod：HTTP/Kratos/gRPC 客户端请求元数据提取（Info/FromContext/FromHTTPRequest）
│   ├── errors/                                 # 属根 go.mod：下游错误映射、400 透传与 503 故障隔离
│   └── server/
│       ├── asynq/go.mod                        # 新增子模块 (Layer 2): 任务消费与周期调度 transport.Server
│       └── kafka/go.mod                        # 新增子模块 (Layer 2): 非泛型批消费 transport.Server
├── wire/go.mod                                 # 既有子模块 (Layer 1)
├── config/{etcd,consul,nacos}/go.mod           # 既有 3 个子模块 (Layer 2)
├── registry/{k8s,etcd,consul,nacos}/go.mod     # 既有 4 个子模块 (Layer 2)
└── web/packages/proto-utils/                   # @servora/proto-utils 单包（整合 client + crud + error-reasons）
```

### 1.2 三层模块依赖有向无环图（新增部分）

```mermaid
flowchart TD
    Root["Layer 0: 根模块 github.com/Servora-Kit/servora<br/>(api/go, config, bootstrap, obs, transport/errors, crud, infra/cache, security/authz, cmd)"]
    LeafPwd["Layer 0/1 纯叶子: security/password, infra/gorm<br/>(零仓内 require)"]

    SecSafe["Layer 1: security/safehttp"] --> Root
    SecJWT["Layer 1: security/jwt"] --> Root
    SecSess["Layer 1: security/session"] --> Root
    SecSessPG["Layer 2: security/session/postgres"] --> SecSess
    SecSessPG --> Root

    InfraEnt["Layer 1: infra/entgo (driver, crud, mixin)"] --> Root
    InfraRedis["Layer 1: infra/redis"] --> Root
    InfraCacheRedis["Layer 2: infra/cache/redis"] --> Root
    InfraAsynq["Layer 1: infra/asynq"] --> Root
    SrvAsynq["Layer 2: transport/server/asynq"] --> InfraAsynq

    InfraKafka["Layer 1: infra/kafka"] --> Root
    SrvKafka["Layer 2: transport/server/kafka"] --> InfraKafka
    SrvKafka --> Root

    InfraDrivers["Layer 1: infra/{openfga,clickhouse,meilisearch,s3}"] --> Root
```

### 1.3 `plateau` 瘦身后的留守结构（保持唯一根 `go.mod`）

- `proto/plateau/`：6 个业务域（`identity`, `admin`, `audit`, `blog`, `resourcemanager`, `cloudrun`）+ 云平台/实验期契约（`location/v1`, `lro/v1`, `infra/k8s/v1`, `security/mcp/v1`, `security/{authn/jwt,oidc,audit,cap}/v1/config.proto`）；
- `cmd/protoc-gen-plateau-mcp` 与 `internal/codegen/{optionmerge,ruleplan,plugintest}`（仅删除不再使用的 `internal/codegen/protoreach` 及 4 款已迁出的插件）；
- `infra/`：仅剩 `infra/k8s`（多集群 `Pool`、`plateau.dev/*` Cluster Secret、`pcp-*` 租户 Namespace）、`infra/location`、`infra/lro`（含 `lro/ent`）；
- `security/`：仅剩 `actor.go`（`Actor` / `ActorType` / `ClientID`）及依赖 `Actor` 的运行时包 `authn/{jwt,session}`、`authz/openfga`（内部目标提取委托给 `servora/security/authz`）、`oidc`、`audit`（含 `audit/kafka`）、`cap`；
- `transport/`：仅剩 `transport/client/grpc`（`NewServiceDialer`，`DialClient[T]` 委托或切换至 `servora/transport/client/grpc`）与实验期 `transport/server/mcp`；
- `web/packages/plateau-utils/`：保留 `@horonlee/plateau-utils` 公开包及发包工作流，瘦身为仅导出 `./lro` 与 `./error-reasons/plateau/lro/v1/errors`。

---

## 2. 核心契约与关键技术设计

### 2.1 迁入 Proto 命名空间与配置 `section_key` 矩阵

所有 15 个迁入 `.proto` 文件的 `package` 前缀由 `plateau.` 改为 `servora.`，`option go_package` 指向 `github.com/Servora-Kit/servora/api/go/servora/<path>;<alias>`，配置类文件全部采用中文注释：

| 目标源 Proto 路径 | Proto 包名 | 顶层 Section / 扩展说明 |
| --- | --- | --- |
| `proto/servora/crud/v1/errors.proto` | `servora.crud.v1` | `CrudErrorReason` 错误枚举 |
| `proto/servora/crud/v1/page_token.proto` | `servora.crud.v1` | `PageTokenPayload`、`CursorValue` |
| `proto/servora/security/errors/v1/errors.proto` | `servora.security.errors.v1` | `SecurityErrorReason`（400/401/403/500/503） |
| `proto/servora/security/authn/v1/annotations.proto` | `servora.security.authn.v1` | `MethodOptions 50300` / `ServiceOptions 50301` |
| `proto/servora/security/authz/v1/annotations.proto` | `servora.security.authz.v1` | `MethodOptions 50200` / `ServiceOptions 50201` |
| `proto/servora/security/audit/v1/annotations.proto` | `servora.security.audit.v1` | `MethodOptions 50100` / `ServiceOptions 50101` |
| `proto/servora/security/jwt/v1/config.proto` | `servora.security.jwt.v1` | `JWKS`、`VerificationKey` 子配置消息 |
| `proto/servora/security/session/v1/config.proto` | `servora.security.session.v1` | `section = true` -> YAML `session:` |
| `proto/servora/infra/redis/v1/config.proto` | `servora.infra.redis.v1` | `section = true` -> YAML `redis:` |
| `proto/servora/infra/kafka/v1/config.proto` | `servora.infra.kafka.v1` | `section = true` -> YAML `kafka:` |
| `proto/servora/infra/openfga/v1/config.proto` | `servora.infra.openfga.v1` | `section = true` + **`section_key = "openfga"`** -> YAML `openfga:` |
| `proto/servora/infra/clickhouse/v1/config.proto` | `servora.infra.clickhouse.v1` | `section = true` + **`section_key = "clickhouse"`** -> YAML `clickhouse:` |
| `proto/servora/infra/meilisearch/v1/config.proto` | `servora.infra.meilisearch.v1` | `section = true` -> YAML `meilisearch:` |
| `proto/servora/infra/s3/v1/config.proto` | `servora.infra.s3.v1` | `section = true` -> YAML `s3:` |
| `proto/servora/infra/mail/v1/config.proto` | `servora.infra.mail.v1` | `section = true` -> YAML `mail:` |

> **留守 `plateau` 的同域配置无冲突性**：`plateau/proto/plateau/security/audit/v1/config.proto`（`AuditEmitter`）保持 `package plateau.security.audit.v1`，与迁入的 `servora.security.audit.v1`（`AuditRule` 注解）分属不同 Proto 包和不同 Go 生成目录，零命名空间冲突；`plateau/proto/plateau/security/authn/jwt/v1/config.proto` 的 `import` 更新为 `"servora/security/jwt/v1/config.proto"`。

### 2.2 零 `Actor` 授权规则解析纯函数包（`github.com/Servora-Kit/servora/security/authz`）

从 `plateau/security/authz/openfga/{middleware,filter}.go` 提炼与授权引擎和 `Actor` 完全无关的目标解析与预分类能力，供 `plateau` 的 `openfga` 以及外部单体项目的 Casbin / 自定义鉴权直接复用（不定义任何 `Authorizer` 接口，零 Shim）：

```go
package authz

import (
    "errors"
    authzpb "github.com/Servora-Kit/servora/api/go/servora/security/authz/v1"
)

// ErrInvalidTarget 表示请求消息中的目标字段缺失、为空、为通配符 '-' 或不匹配 AIP resource_name 模板（对应 400）。
var ErrInvalidTarget = errors.New("authz: invalid request resource target")

// TargetTuple 表示一条静态授权检查三元组（不含调用者身份）。
type TargetTuple struct {
    Action       string
    ResourceType string
    ResourceID   string
}

// ResolveTargetResourceID 根据 AuthzRule 从静态配置、请求标量字段或 AIP-122 resource_name 字段解析裸资源 ID。
// 规则本身配置非法返回普通 error（500）；请求入参不合法返回包装 ErrInvalidTarget 的 error（400）。
func ResolveTargetResourceID(rule *authzpb.AuthzRule, request any) (string, error)

// ResolveResourceNameRuleTarget 校验并规范化 ResourceNameTarget（返回 fieldPath, pattern, variable）。
func ResolveResourceNameRuleTarget(target *authzpb.ResourceNameTarget) (string, string, string, error)

// ClassifyStaticOperations 对一组 Kratos operation 按规则静态预分类：
// - 未配置规则或非法静态规则 -> decided[op] = false
// - AUTHZ_MODE_NONE 或合法动态请求字段目标 -> decided[op] = true（交由调用期中间件对具体请求鉴权）
// - 静态 ResourceId 目标 -> 去重收集至 pending 切片，并记录 pendingIndex[op] -> 索引，供任意引擎批量校验。
func ClassifyStaticOperations(
    rules map[string]*authzpb.AuthzRule,
    operations []string,
) (decided map[string]bool, pending []TargetTuple, pendingIndex map[string]int)
```

### 2.3 `infra/entgo` 升级 `*slog.Logger` 与 `transport/client/grpc.DialClient[T]`

1. **`github.com/Servora-Kit/servora/infra/entgo`**：
   - `WithTracing(log *slog.Logger) DriverOption`：将原 `*zap.Logger` 替换为标准库 `*slog.Logger`；
   - `tracingDriver` / `tracingTx` 在正常执行时调用 `log.DebugContext(ctx, op, attrs...)`，出错时调用 `log.ErrorContext(ctx, op, attrs...)`（附带 `sql`、`elapsed`，并在 `trace.SpanContextFromContext(ctx).IsValid()` 时补充 `trace_id` / `span_id`，与 Servora `obs/logger` 风格对齐），彻底移除 `go.uber.org/zap` 依赖。
2. **`github.com/Servora-Kit/servora/transport/client/grpc`**：
   - 在现有 `Dialer` 所在文件新增泛型客户端构造器：
     ```go
     func DialClient[T any](
         dialer *Dialer,
         serviceName string,
         newClient func(gogrpc.ClientConnInterface) T,
     ) (T, error)
     ```
3. **`crud` 指纹标识平滑处理**：
   - `crud/filter.go` 中的页令牌过滤器版本常量从 `"plateau.crud.filter.v1"` 更新为 `"servora.crud.filter.v1"`（不持久化落库，仅用于短生命周期列表翻页游标校验）。

### 2.4 代码生成插件整合与 `scripts/gomod.{sh,ps1}` 增强

1. **4 款新增插件注册至 `../servora/go.mod` `tool` 块**：
   - `github.com/Servora-Kit/servora/cmd/protoc-gen-servora-authn`
   - `github.com/Servora-Kit/servora/cmd/protoc-gen-servora-authz`
   - `github.com/Servora-Kit/servora/cmd/protoc-gen-servora-audit`
   - `github.com/Servora-Kit/servora/cmd/protoc-gen-servora-crud`
   - `../servora/buf.go.gen.yaml` 加入上述 4 款插件（其中 `crud` 对 `proto/servora/**` 中如有 `google.api.resource` 的消息自动生效，无注解文件零输出）；
   - `../servora/buf.typescript.gen.yaml` 为 `web/packages/proto-utils/src/gen` 生成 `servora/crud/v1/errors.errors.ts` 与 `servora/security/errors/v1/errors.errors.ts`。
2. **`scripts/gomod.{sh,ps1}` 纯叶子子模块支持**：
   - 在 `verify_versions` 中保留对子模块 `module ${root_mod}/${rel}` 命名校验及所有已声明同仓 `require` 的版本号/本地 `replace` 一致性校验，移除 `if [[ "${req_count}" -eq 0 ]]` 报错分支，使 `security/password` 与 `infra/gorm` 等纯叶子子模块无需伪造对根模块的空导入。

### 2.5 前端 `@servora/proto-utils`（`v0.3.0`）与 `@horonlee/plateau-utils`（`v0.2.0`）契约

1. **`@servora/proto-utils`（`../servora/web/packages/proto-utils/package.json`）**：
   - `dependencies` 新增 `"@microsoft/fetch-event-source": "^2.0.1"` 与 `"ofetch": "^1.5.1"`；
   - `exports` 完整矩阵：
     - `.` 与 `./client`：导出 `createHttpClient`、`createTransport`、`createServerStream`、`createDuplexStream`、`classifyApiError` 及类型（`ClassifiedApiError` 覆盖 `CrudErrorReason` 与 `SecurityErrorReason`）；
     - `./transport`：导出 `ClientTransport`、`ServerStream`、`DuplexStream`、`TransportMeta`、`encodePathSegment`、`encodeMultiSegmentPath`；
     - `./errors`：导出 `ApiError`、`parseKratosError`、`parseKratosErrorBody`、`isKratosReason`；
     - `./crud`：导出 `ResourceNameError`、`makeUpdateMask`、`buildUpdatePatch`、`buildFilter`、`buildOrderBy`、`enumFilterValue`、`filterPrefix`/`Suffix`/`Contains`、`Pager`、`CursorPaginationState` 系列函数；
     - `./proto/*`：`./dist/gen/*/index.js`；
     - `./error-reasons/*`：`./dist/gen/*.errors.js`（覆盖 `@servora/proto-utils/error-reasons/servora/crud/v1/errors` 与 `@servora/proto-utils/error-reasons/servora/security/errors/v1/errors`）。
   - 同步迁入 HTTP、SSE、WebSocket、CRUD、Errors 单元测试与 Kratos 流测试夹具（测试文件统一对齐 `../servora/web` 的 Biome 与 `pnpm run test` 规范）。
2. **`@horonlee/plateau-utils`（`plateau/web/packages/plateau-utils/package.json`）**：
   - 移除 `src/client/**`、`src/crud/**`、`src/index.ts` 中的 `client` 导出，以及 `ofetch`、`@microsoft/fetch-event-source` 直接依赖（仅保留 `"@servora/proto-utils": "^0.3.0"`）；
   - `plateau/buf.typescript.gen.yaml` 中针对 `web/packages/plateau-utils/src/gen` 的 `types` 过滤列表精简为仅 `plateau.lro.v1.*`（移除已迁至 `servora` 的 `CrudErrorReason` 与 `SecurityErrorReason`）；
   - `exports` 精简为 `.`（重导出 `./lro`）、`./lro` 与 `./error-reasons/*`（导出 `plateau/lro/v1/errors`）；`test/lro.test.ts` 改为结合 `@servora/proto-utils/client` 的 `classifyApiError` 与 `isLroErrorReason(classified.reason)` 验证，保持原有 `publish-plateau-utils.yml`（`plateau-utils/v*`）发布工作流不变。

---

## 3. 兼容性、迁移与回滚策略

1. **双仓本地预验证 -> 发版 -> 正式切换（零盲发风险）**：
   - 在向远端推送 `../servora` 新版本标签前，先在本地通过父级 `../go.work`（临时 `use` 新增子模块）与本地前端链接完成 `../servora` + `plateau` 双仓编译测试预演，确保所有接口签名、Proto 扩展号、`section_key` 与 TS 类型 100% 严丝合缝；
   - 预演全绿后，严格在 `GOWORK=off` 下跑通 `../servora` 全门禁，执行 `./scripts/gomod.sh sync-version v0.16.0`、推送 `main` 与 `v0.16.0` 根标签（由 CI 自动补打全部 29 个子模块 `<subpath>/v0.16.0` 标签并同步 BSR `buf.build/servora/servora`）及 `proto-utils/v0.3.0` 标签（触发 NPM OIDC 发布）；
   - 待 BSR、Go Proxy/Git 标签与 NPM 就绪后，在 `plateau` 执行 `buf dep update`、`GOWORK=off go mod tidy`、`pnpm up` 并运行全套 `GOWORK=off` 门禁终验。
2. **回滚策略**：
   - 在 `../servora` 推送远端标签前，两仓改动均位于本地工作区/分支，可随时无损回退；
   - 若发版后在 `plateau` 终验发现遗漏，`plateau` 在合入 `main` 前仍锁定 `servora v0.15.0` 与 `@servora/proto-utils 0.2.0` 不受影响，可在 `../servora` 修复后递增 `v0.16.1` / `proto-utils/v0.3.1`。
