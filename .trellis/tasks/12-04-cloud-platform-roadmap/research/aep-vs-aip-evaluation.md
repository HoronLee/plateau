# AEP（aep.dev）与 Google AIP 生态深度评估及现代异步 API 架构演进调研

核对日期为 2026-12-08。本文面向 PCP（Plateau Cloud Platform）控制面长期契约演进（对应路线图阶段三至阶段六的云产品 API 设计、异步任务模型以及 `TODO.md` 规划的 `protoc-gen-plateau-cli`），基于本项目源码与 AEP / Google AIP 官方一手规范、GitHub 仓库源码及发行标签逐项核实，不采信二手摘要。［[路线图](../prd.md) · [跨阶段架构设计](../design.md) · [仓库待办](../../../../TODO.md#L16) · [AEP 官网](https://aep.dev/) · [Google AIP 官网](https://google.aip.dev/)］

---

## 1. Plateau 现有 Google AIP 生态耦合深度盘点

当前仓库并非仅在文档层面参考 Google AIP，而是从 `.proto` 源定义、Buf 构建模板、5 款自研代码生成器、母框架传输插件、Go 运行时到前端 TypeScript 工具包形成了**端到端强类型闭环**。

### 1.1 全栈六层 AIP 绑定清单

| 层级 | 组件或文件 | 绑定的 AIP 规范与依赖项 | 具体耦合机制与代码证据 |
| --- | --- | --- | --- |
| **Proto 源契约与 Buf 工作区** | `buf.yaml`、`proto/plateau/**/v1/*.proto` | `buf.build/googleapis/googleapis`；AIP-121/122/127/131–136/156/158/160/164/191/203 | `buf.yaml` 引入 `googleapis`，并为 AIP 标准 CRUD 直接返回资源对象的契约豁免 `RPC_RESPONSE_STANDARD_NAME` 与 `RPC_REQUEST_RESPONSE_UNIQUE`。全部五个对外业务域采用 AIP-191 单包多 service（`plateau.<domain>.v1`）。资源消息统一声明 `google.api.resource`（`type`/`pattern`/`singular`/`plural`，多词集合名遵循 AIP-122 `lowerCamelCase` 如 `projects/{project}/serviceAccounts/{service_account}`），主键固定为 `string name = 1 [(google.api.field_behavior) = IDENTIFIER]`；字段携带 `google.api.field_behavior`（`REQUIRED`/`OPTIONAL`/`OUTPUT_ONLY`/`INPUT_ONLY`/`IMMUTABLE`）与 `google.api.resource_reference`；RPC 声明 `google.api.http` 与 `google.api.method_signature`（自定义动作使用 `:undelete`、`:disable`、`:enable`）。［[buf.yaml](../../../../buf.yaml#L9-L23) · [project.proto](../../../../proto/plateau/resourcemanager/v1/project.proto#L28-L121) · [service_account.proto](../../../../proto/plateau/resourcemanager/v1/service_account.proto#L30-L187)］ |
| **Go CRUD 与过滤运行时** | `crud/`、`infra/entgo/crud/`、`go.mod` | `go.einride.tech/aip v0.87.0`（`resourcename`、`filtering`、`reflect/aipreflect`）；`google.golang.org/genproto/googleapis/api/annotations` | `crud.MustBuildResourcePlan` 强制校验消息包含非空 `google.api.resource` 且顶层恰有一个单值 `string` `IDENTIFIER` 字段；`PrepareCreate`、`PrepareUpdate`、`ToResponse` 按 `google.api.field_behavior` 枚举执行必填检查、`FieldMask` 归一、`IMMUTABLE` 比对及 `INPUT_ONLY`/`OUTPUT_ONLY` 剥离。`crud/filter.go` 基于 `go.einride.tech/aip/filtering`（底层产出 `google.api.expr.v1alpha1` AST）解析 AIP-160 确定性过滤子集（单等号 `=`、`!=`、`<`、`<=`、`>`、`>=`、`:`），再由 `infra/entgo/crud` 绑定至 SQL 查询与复合游标分页。［[go.mod](../../../../go.mod#L62-L74) · [crud/plan.go](../../../../crud/plan.go#L15-L20) · [crud/filter.go](../../../../crud/filter.go#L13-L47)］ |
| **地域 Mixin 与鉴权运行时** | `infra/location/`、`security/authz/openfga/` | `google.cloud.location.Locations`；`go.einride.tech/aip/resourcename` | `infra/location/handler.go` 直接实现 `google.golang.org/genproto/googleapis/cloud/location` 的 `ListLocations` 与 `GetLocation`，使用 `resourcename.Sscan`/`Sprint` 处理 `projects/{project}/locations/{location}`。OpenFGA 路由鉴权中间件同样复用 `resourcename` 从多段 AIP 资源路径提取目标裸 ID。［[infra/location/handler.go](../../../../infra/location/handler.go#L17-L20) · [架构设计 §2](../design.md#2-三主体正交身份openfga-状态排除与-aip-多段资源名鉴权)］ |
| **五款自研 Protoc 插件** | `cmd/protoc-gen-plateau-{crud,mcp,authz,authn,audit}` | `google.api.{resource,resource_definition,resource_reference,field_behavior,http}`；`einride/aip` | ① `protoc-gen-plateau-crud`：扫描 `google.api.resource` 与文件级 `google.api.resource_definition`，用 `aipreflect` 与 `resourcename` 校验相对集合及 AIP-156 单例模板，生成 Go `*_crud.pb.go` 与 TS `*.crud.ts`；其 `validate.go` 在编译期硬校验 `Get`/`List`/`Create`/`Update`/`Delete` 的 AIP 签名（`name`、`parent`、`page_size`、`page_token`、`filter`、`order_by`、`<singular>_id`、`FieldMask` 及复数字段响应，并对 `google.longrunning.Operation` 返回值预留豁免分支）。② `protoc-gen-plateau-mcp`：读取 `google.api.http`（`get` 自动推导 `TOOL_SAFETY_READ_ONLY`），并读取 `google.api.field_behavior`、`resource`、`resource_reference` 在编译期生成 Draft 2020-12 `InputSchema`（剔除 `OUTPUT_ONLY`、创建态隐藏 `IDENTIFIER`、识别 `FieldMask` 更新请求将 `IDENTIFIER` 设为必填并保留 `etag`）。③ `protoc-gen-plateau-authz`：调用 `resourcename.ValidatePattern` 编译期校验 `ResourceNameTarget.pattern` 并自动推导单变量模板。④ `authn` 与 `audit` 仅消费 `plateau.security.*` 自有注解，与 `google.api.*` 解耦。［[crud/resource.go](../../../../cmd/protoc-gen-plateau-crud/resource.go#L10-L15) · [crud/validate.go](../../../../cmd/protoc-gen-plateau-crud/validate.go#L80-L140) · [mcp/schema.go](../../../../cmd/protoc-gen-plateau-mcp/schema.go#L68-L149) · [mcp/schema.go 字段行为解析](../../../../cmd/protoc-gen-plateau-mcp/schema.go#L270-L398) · [authz/main.go](../../../../cmd/protoc-gen-plateau-authz/main.go#L13)］ |
| **母框架与第三方插件** | `buf.go.gen.yaml`、`buf.typescript.gen.yaml`、`buf.openapi.gen.yaml` | `protoc-gen-go-http/v3`（Kratos）、`protoc-gen-typescript-http`（Servora）、`gnostic/protoc-gen-openapi v0.7.1` | Kratos HTTP 插件与 Servora TS HTTP 插件均以 `google.api.http` 为唯一路由元数据源；Google `gnostic/cmd/protoc-gen-openapi` 仅识别 `google.api.http` 与 `google.api.field_behavior` 生成各服务 `internal/assets/openapi.yaml`；错误体系由 Servora `protoc-gen-go-errors` 基于 `servora.errors.v1` 生成 Go/TS 强类型枚举。［[buf.go.gen.yaml](../../../../buf.go.gen.yaml#L16-L25) · [buf.typescript.gen.yaml](../../../../buf.typescript.gen.yaml#L5-L18) · [buf.openapi.gen.yaml](../../../../buf.openapi.gen.yaml#L9-L19)］ |
| **前端运行时与跨语言测试向量** | `web/packages/plateau-utils/src/crud/`、`crud/testdata/` | AIP-132 `order_by`、AIP-158 游标分页、AIP-160 `filter`、AIP-161 `FieldMask` | `@horonlee/plateau-utils/crud` 实现了与后端 `crud/` 严格配对的 `makeUpdateMask`、`buildUpdatePatch`（支持 `clearableFields` 显式置空）、AIP-160 `buildFilter`（生成 `field = "val"` 与通配符转义）、AIP-132 `buildOrderBy` 及双向游标分页状态机（消费 `pageSize`/`pageToken`/`nextPageToken`/`totalSize`），并通过 `crud/testdata/{resource_names,string_matches}.json` 双端共享测试向量锁定语义。［[plateau-utils/src/crud/index.ts](../../../../web/packages/plateau-utils/src/crud/index.ts#L48-L82) · [过滤与分页实现](../../../../web/packages/plateau-utils/src/crud/index.ts#L268-L493)］ |

**小结**：`google.api.*` 注解与 Google AIP 字段约定在 Plateau 中承担着**跨编译期与运行期、跨 Go 与 TypeScript、跨 HTTP/gRPC/OpenAPI/MCP 四种协议入口**的枢纽角色。

---

## 2. AEP 规范体系与三大工具一手深度评估

### 2.1 AEP 规范演进与 Proto 扩展体系（`aep.api.*` vs `google.api.*`）

AEP（API Enhancement Proposals，`aep.dev`）于 2023 年自 Google `aip.dev` 分叉，旨在去除 Google 内部历史包袱并提供厂商中立的 REST/Protobuf 双一等公民规范与配套零配置客户端生态。2025 年 12 月 8 日，AEP 发布了首个稳定版规范 **`aep-2026` Edition**（依据 AEP-300 建立两年一版的 Edition 演进机制）；2026 年 8 月至 11 月期间，AEP 团队将原先分散的 `api-linter`、`aepcli`、`aepc`、`aep-lib-go`、`aep-lib-ts` 等仓库统一合并迁入基于 Bazel 构建的 **`aep-dev/aep-monorepo`**，原独立仓库均已标记 `DEPRECATED`。［[AEP 历史与理念](https://aep.dev/blog/history-of-aeps/) · [aep-2026 发布公告](https://aep.dev/blog/aep-2026-release/) · [AEP FAQ](https://aep.dev/faq/) · [aep-monorepo](https://github.com/aep-dev/aep-monorepo)］

#### （1）Proto 扩展注解：既引入了不兼容的 `aep.api.*`，又未能脱离 `google.api.*`

核对 `aep-dev/aep-components`（对应 BSR 模块 `buf.build/aep/api`）源码可知，AEP 向 Protobuf 全局扩展注册表申请了扩展号 `1264–1274`，定义了自有 `package aep.api` 扩展：［[aep-components README](https://github.com/aep-dev/aep-components/blob/main/README.md) · [resource.proto](https://github.com/aep-dev/aep-components/blob/main/proto/aep-api/aep/api/resource.proto) · [field_info.proto](https://github.com/aep-dev/aep-components/blob/main/proto/aep-api/aep/api/field_info.proto) · [field_behavior.proto](https://github.com/aep-dev/aep-components/blob/main/proto/aep-api/aep/api/field_behavior.proto) · [operation.proto](https://github.com/aep-dev/aep-components/blob/main/proto/aep-api/aep/api/operation.proto)］

- **`(aep.api.resource)`（扩展号 `1266`）**：替代 `(google.api.resource)`，新增 `repeated string parent = 5` 字段，且要求 `type` 中的资源种类名采用小写 `kebab-case`（如 `bookstore.example.com/book`、`logging.example.com/log-entry`，不同于 Google AIP 的 `UpperCamelCase` `Project`/`ServiceAccount`）。
- **`(aep.api.field_info)`（扩展号 `1265`）**：将 Google 的 `(google.api.field_behavior)` 与 `(google.api.resource_reference)` 合并塞入同一个 Message Option（含 `repeated FieldBehavior field_behavior`、`repeated string resource_reference`、`repeated string resource_reference_child_type`）。尤其关键的是，**`aep.api.FieldBehavior` 枚举（`0..7`）直接删除了 Google AIP-203 中的 `IDENTIFIER` 枚举值**。
- **`(aep.api.operation_info)`（扩展号 `1264`）**：替代 `(google.longrunning.operation_info)`。

然而，由于主流开源 gRPC/HTTP 生态只识别 `google.api.*`，AEP 的 Proto 体系在源码层面呈现出明显的**半脱离与双写撕裂**：
1. **HTTP 路由与方法签名仍强制依赖 `google.api.*`**：AEP-127、AEP-132、AEP-133、AEP-134 明确规定 RPC 必须继续使用 `option (google.api.http)` 与 `option (google.api.method_signature)`，并不存在 `aep.api.http`。［[AEP-127](https://aep.dev/127/) · [AEP-133](https://aep.dev/133/)］
2. **缺失文件级资源定义注解**：AEP 尚未定义文件级 `resource_definition`，其官方 `api-linter` 源码注释坦承只能继续读取 `google.api.resource_definition`。［[extension.go#L189-L198](https://github.com/aep-dev/aep-monorepo/blob/main/api-linter/rules/internal/utils/extension.go#L189-L198)］
3. **官方示例被迫双写两套字段行为注解，自身组件亦混用 `google.api.resource`**：在 AEP-122/132/133/134 官网的 Protobuf 示例中，同一个字段同时写着 `(aep.api.field_info) = { field_behavior: [FIELD_BEHAVIOR_REQUIRED] }` 与 `(google.api.field_behavior) = REQUIRED`；甚至 `aep/api/operation.proto` 内的 `aep.api.Operation` 消息自身仍在 `import "google/api/resource.proto"` 并声明 `option (google.api.resource)`。［[AEP-122 示例](https://aep.dev/122/) · [operation.proto#L20-L82](https://github.com/aep-dev/aep-components/blob/main/proto/aep-api/aep/api/operation.proto#L20-L82)］

#### （2）AEP 相比 Google AIP 的实质契约差异与迁移破坏评估

除注解包名外，AEP 对标准字段名、URL 风格、过滤语言与错误载荷做了多项与 Google AIP **直接互斥**的修改：

| 契约维度 | Google AIP（Plateau 现行实现） | AEP（`aep-2026` 规范要求） | Plateau 若迁移的断裂后果 |
| --- | --- | --- | --- |
| **资源主键字段名** | `string name` + `field_behavior = IDENTIFIER`（AIP-122/203） | 强制命名为 **`string path`**；无 `IDENTIFIER` 枚举（AEP-122/203） | 全仓所有公开 `.proto`、`crud.MustBuildResourcePlan`、`*_crud.pb.go`、`protoc-gen-plateau-mcp` 与前端字段全面破坏；且与内嵌的 `google.cloud.location.Location.name` 产生同平台命名分裂。［[AEP-122](https://aep.dev/122/) · [AEP-203](https://aep.dev/203/)］ |
| **URI 集合段命名** | 多词集合使用 `lowerCamelCase`（如 `/serviceAccounts`、`/oauthClients`） | 强制使用 **`kebab-case`**（如 `/service-accounts`，含大写字母即报错） | 破坏现有 `resourcemanager` / `identity` / `admin` 多词 REST 路由兼容性。［[kebab_case_uris.go](https://github.com/aep-dev/aep-monorepo/blob/main/api-linter/rules/aep0122/kebab_case_uris.go#L28-L45)］ |
| **Get / Delete / Update 目标路径** | Get/Delete 用 `string name`；Update 绑定嵌套字段 `{project.name=projects/*}` | Get/Delete/Update 请求均必须在顶层单独声明 **`string path`**（Update 同时带顶层 `path` 与 `book` 消息） | 现有全部请求消息结构、`protoc-gen-plateau-crud` 标准方法校验与 `protoc-gen-plateau-mcp` 更新识别逻辑全部失效。［[AEP-134](https://aep.dev/134/) · [request_path_field.go](https://github.com/aep-dev/aep-monorepo/blob/main/api-linter/rules/aep0131/request_path_field.go)］ |
| **Create 客户端指定 ID** | `string <singular>_id`（如 `project_id`、`service_account_id`，AIP-133） | 统一固定为 **`string id`**（HTTP Query `?id=...`，AEP-133） | 破坏现有 Create 请求契约及生成器校验。［[AEP-133](https://aep.dev/133/)］ |
| **List 分页与响应数组字段** | 请求用 `int32 page_size`；响应用领域复数名 `repeated Project projects`（AIP-132/158） | 请求改名为 **`int32 max_page_size`**；响应强制改名为 **`repeated Book results`**（注：AEP-132 正文紧接着又残留了“按英文复数命名”的未清理 AIP 旧句，规范文本自相矛盾） | 破坏全站前后端列表响应字段、`@horonlee/plateau-utils/crud` 与 `crud.ListInput`。［[AEP-132](https://aep.dev/132/) · [AEP-158](https://aep.dev/158/)］ |
| **Filtering 过滤表达式** | AIP-160 过滤语法（相等用 `=`，支持 `:` 包含匹配，由 `einride/aip/filtering` 解析） | AEP-160 改为 **CEL（Common Expression Language）布尔表达式**（相等用 `==`，如 `legs == 4`） | `go.einride.tech/aip/filtering`、`infra/entgo/crud` SQL 下推与前端 `buildFilter` 全部不兼容，需更换为 `cel-go` 并重写 SQL 转译器。［[AEP-160](https://aep.dev/160/)］ |
| **HTTP 错误负载** | `google.rpc.Status` + Kratos/Servora 强类型 `ErrorReason` 枚举 | AEP-193 要求 HTTP 采用 **RFC 9457 Problem Details**（`type` URI、`status`、`title`、`detail`、`instance`），gRPC 将 `aep.api.ProblemDetails` 塞入 `Status.details` | 与 Servora `protoc-gen-go-errors`、Envoy Gateway 本地错误模板及前端 `ApiError` 错误枚举判断体系直接冲突。［[AEP-193](https://aep.dev/193/) · [problem_details.proto](https://github.com/aep-dev/aep-components/blob/main/proto/aep-api/aep/api/problem_details.proto)］ |
| **OpenAPI 生成兼容性** | `gnostic/protoc-gen-openapi` 原生解析 `google.api.http` 与 `google.api.field_behavior` | `gnostic` 完全不识别 `aep.api.field_info` 与 `aep.api.resource` | 若单写 `aep.api.*`，生成的 `openapi.yaml` 将丢失全部 `readOnly` 与 `required` 字段约束；若双写则每个字段需重复维护两套冗余注解。 |

---

### 2.2 `aep-dev/api-linter` 与 `googleapis/api-linter` 源码级对比

| 对比维度 | `aep-dev/api-linter`（现位于 `aep-monorepo/api-linter`） | `googleapis/api-linter` |
| --- | --- | --- |
| **仓库状态与版本发布** | 原独立仓（8 stars）已标记 `DEPRECATED` 迁入 `aep-monorepo/api-linter`。独立仓与 monorepo **均无任何正式 GitHub Release 二进制发布**；仅在 2026-08-17 模块合并时打过源码标签 `api-linter/v0.1.0`，其 `CHANGELOG.md` 仍停留在 2024-03-04 分叉前的 `1.64.0`。［[原仓声明](https://github.com/aep-dev/api-linter) · [monorepo Tags](https://github.com/aep-dev/aep-monorepo/tags) · [CHANGELOG.md](https://github.com/aep-dev/aep-monorepo/blob/main/api-linter/CHANGELOG.md)］ | Google 官方活跃维护，最新正式版为 **`v2.4.1`（2026-10-29 发布）**，已适配 Protobuf Editions 2024 与 `--skip-compilation` descriptor 检查，每次发布提供 8 平台 GPG 签名预编译二进制。［[googleapis/api-linter Releases](https://github.com/googleapis/api-linter/releases/tag/v2.4.1)］ |
| **识别的注解与内部一致性** | **处于半迁移割裂状态**：核查 `rules/internal/utils/extension.go` 源码可见，`GetResource` 只认 `aep.api.resource`，`GetResourceReference` 只认 `aep.api.field_info`，`GetFieldBehavior` 双认 `google.api` 与 `aep.api`，`GetResourceDefinitions` 仍认 `google.api.resource_definition`；而 `GetOperationInfo` 与 `isLongRunningOperation` **竟仍硬编码检查 `google.longrunning.Operation` 与 `google.longrunning.operation_info`**，与 AEP-151 文档规定的 `aep.api.Operation` 自相矛盾。［[extension.go#L32-L209](https://github.com/aep-dev/aep-monorepo/blob/main/api-linter/rules/internal/utils/extension.go#L32-L209) · [aep0151/operation_info.go](https://github.com/aep-dev/aep-monorepo/blob/main/api-linter/rules/aep0151/operation_info.go)］ | 完整、自洽地检查 `google.api.{http,resource,resource_definition,resource_reference,field_behavior,method_signature}` 与 `google.longrunning.*`，与 Plateau 现有依赖完全同源。 |
| **对 Plateau 的适用性** | **完全不可用**。会对 Plateau 全仓的 `google.api.resource`、`string name`、`page_size`、`serviceAccounts` 驼峰路由报出全面错误。 | **同源可用，但需配置文件裁剪**。 |

**对比 Plateau 现有「`buf lint` + 自研五插件编译期校验」的真实收益与摩擦**：
- **现有门禁已覆盖的核心契约**：`buf lint`（`STANDARD`）已保障包目录、版本后缀、枚举前缀与字段命名格式；`protoc-gen-plateau-crud` 已在编译期强制校验资源 `IDENTIFIER`、AIP-156 单例方法禁令以及 `Get`/`List`/`Create`/`Update`/`Delete` 标准字段签名；`protoc-gen-plateau-authz` 与 `protoc-gen-plateau-mcp` 已校验字段路径、AIP 资源名模板与工具安全性。
- **引入 `googleapis/api-linter` 的增量收益**：主要在于补齐**细粒度风格一致性**检查，例如 AIP-140 字段词汇禁忌（禁止介词、强制 `enable`/`disabled` 词态统一）、AIP-142 时间字段强制 `*_time` 后缀（拦截 `created_at` / `expires_at` 漂移）、AIP-127 `GET`/`DELETE` 禁带 `body`、AIP-192 公开注释与 `deprecated` 注释规范、AIP-203 请求字段行为漏标提醒。
- **直接引入的摩擦与误报点**：
  1. **统一网关子路径前缀摩擦**：Plateau 单一控制面网关 `api.plateau.*` 采用 `/v1/<service>/...`（如 `/v1/resourcemanager/{name=projects/*}`）按服务分发，而 `googleapis/api-linter` 默认假设每个服务独占子域名（期望 `/v1/{name=projects/*}`），会触发 `core::0131..0136::http-uri-*` 误报。
  2. **平台蓄意扩展字段**：如 `ListProjectsRequest` 的 `include_total` 统计开关、软删除 `DeleteProject` 直接返回 `Project` 状态、以及同包内的 `servora.errors.v1` 错误原因枚举定义。
  3. **多语言客户端选项噪音**：`googleapis/api-linter` 默认检查 `java_package`、`csharp_namespace`、`php_namespace`、`ruby_package` 等 Google 多语言 SDK 选项，必须通过 `.api-linter.yaml` 批量禁用。

---

### 2.3 `aep-dev/aepcli` 动态 CLI 机制剖析与对比 `protoc-gen-plateau-cli`

- **版本与成熟度**：原独立仓（12 stars，共 51 次提交）最后一次二进制 Release 为 `v0.3.0`（2026-03-31），现已废弃并迁入 `aep-monorepo/aepcli`（标签 `aepcli/v0.1.0`，2026-08-17），核心执行逻辑仅由 `config.go`、`service.go`、`resource_definition.go` 等数个文件组成（总计不足千行 Go 代码），处于早期原型阶段。［[aepcli 原仓与 Releases](https://github.com/aep-dev/aepcli/releases) · [aepcli 用户指南](https://github.com/aep-dev/aep-monorepo/blob/main/aepcli/docs/userguide.md)］
- **真实工作机制与源码级局限核查**：
  核对 `aep-monorepo/aepcli/internal/{config,service}` 源码，其运行时加载本地或远程 OpenAPI 3.1（尽力兼容 2.0）文档，按路径模式启发式提取资源并在内存构建 `spf13/cobra` 命令树，拼接 JSON 发起 `net/http` 请求。将其对照 Plateau 云平台需求，存在**六项硬性缺陷**：
  1. **无任何认证协议与凭据生命周期管理**：`config.go` 的 `API` 配置结构仅支持静态字符串切片 `Headers []string`（在 `~/.config/aepcli/config.toml` 明文填写固定 Header）。既不支持人类开发者的 OAuth 2.1 / OIDC PKCE 或 Device Flow 登录与 Token 自动刷新，也不支持租户 `ServiceAccount` 凭据（`client_credentials`）换取短期 JWT。［[config.go#L14-L25](https://github.com/aep-dev/aep-monorepo/blob/main/aepcli/internal/config/config.go#L14-L25)］
  2. **完全不支持 SSE 与任何流式输出**：`service.go` 在 `doRequest` 中直接执行 `respBody, err := io.ReadAll(resp.Body)`，随后强制调用 `json.Indent(&prettyJSON, respBody, "", "  ")`。面对 Cloud Run `TailRevisionLogs` 等容器实时日志 SSE 流，既无法逐行实时渲染，更会阻塞直至断流并在 `json.Indent` 解析多帧事件流时报错失败。［[service.go#L132-L152](https://github.com/aep-dev/aep-monorepo/blob/main/aepcli/internal/service/service.go#L132-L152)］
  3. **`list` 子命令未实现任何分页、过滤或排序参数**：`resource_definition.go` 第 151–161 行中，`listCmd` 仅向集合路径发送不带任何 Query 参数的裸 `GET` 请求，未注册 `--filter`、`--order-by`、`--page-size` 或 `--page-token` 选项。［[resource_definition.go#L151-L161](https://github.com/aep-dev/aep-monorepo/blob/main/aepcli/internal/service/resource_definition.go#L151-L161)］
  4. **`create` 与 `update` 协议硬编码 AEP 规则，与 AIP / Kratos 不兼容**：创建资源传入位置参数 `[id]` 时，源码第 77 行硬编码拼接 `?id=<id>`（而 Plateau 遵循 AIP-133 使用 `?project_id=` / `?service_account_id=`）；更新资源时，`service.go` 第 108–110 行硬编码发送 `Content-Type: application/merge-patch+json`，不构造 Protobuf `update_mask`，无法表达 `crud.ResourcePlan.PrepareUpdate` 的显式字段置空（Clear）与乐观并发 `etag` 交互。［[resource_definition.go#L72-L82](https://github.com/aep-dev/aep-monorepo/blob/main/aepcli/internal/service/resource_definition.go#L72-L82) · [service.go#L107-L111](https://github.com/aep-dev/aep-monorepo/blob/main/aepcli/internal/service/service.go#L107-L111)］
  5. **自定义动作受限且交互反直觉**：`v0.2.0` 起仅识别绑定在单资源 `{id}:action` 上的自定义方法，生成的子命令强制携带前导冒号（如 `aepcli ... project :undelete my-proj`），不支持集合级自定义动作；且要求 OpenAPI Schema 名称必须严格对应资源 `singular`（对 `gnostic` 从 Proto 生成的 OpenAPI 需额外执行有损的 `aepcli core openapi convert`）。［[resource_definition.go#L163-L192](https://github.com/aep-dev/aep-monorepo/blob/main/aepcli/internal/service/resource_definition.go#L163-L192) · [userguide.md](https://github.com/aep-dev/aep-monorepo/blob/main/aepcli/docs/userguide.md)］
  6. **无云平台上下文与异步等待能力**：没有类似 `gcloud config set project/region` 的默认租户上下文记忆（每次调用多层嵌套资源都必须手敲 `--project xxx --location yyy`），无 `--wait` 异步状态等待，也无 `-o table/yaml/wide` 终端可读性排版。

- **对比 `TODO.md` 规划的编译期 `protoc-gen-plateau-cli`**：
  `aepcli` 无法替代 `protoc-gen-plateau-cli`，且没有引入价值。Plateau 已有成熟的 `protogen` + `internal/codegen/ruleplan` + `protoc-gen-plateau-crud` + `protoc-gen-plateau-mcp` 代码生成架构：在编译期直接从公开 `.proto` 生成静态强类型 Go CLI 命令桩，配合手写的轻量级 CLI 宿主底座（统一承载 OIDC 登录/Keychain 存储、ServiceAccount 换票、当前 `org/project/location` 上下文自动补全、基于 `*UpdateFields` 的 `FieldMask` 组装、SSE 实时日志流消费以及统一的 `--wait` 调谐等待），无论是开发者体验、启动性能、离线单二进制分发还是类型安全性都远超基于 OpenAPI 动态反射的 `aepcli`。

---

### 2.4 `aep-dev/aepc` 资源编译器定位与现有技术栈冲突分析

- **版本与开发阶段**：原独立仓（14 stars，72 次提交）**从未发布过任何 GitHub Release**，现已标记 `DEPRECATED` 并迁入 `aep-monorepo/aepc`（标签 `aepc/v0.1.0`）。其 README 架构图中的绝大多数目标产物（Kubernetes CRD、原生 HTTP 服务、GraphQL、CLI、文档、各语言 SDK、Web UI）均标注为 `(planned)`，且 `DESIGN.md` 仍停留在包名与目录映射的基础草案讨论阶段，属于**早期实验性（Early Alpha）原型**。［[aepc 原仓 README](https://github.com/aep-dev/aepc) · [aepc DESIGN.md](https://github.com/aep-dev/aep-monorepo/blob/main/aepc/DESIGN.md)］
- **真实生成能力（核对 `aepc/cmd/root.go` 与 `aep-monorepo` 配套模块）**：
  - `aepc` 本体**并不是从 `.proto` 生成 Go 微服务代码的 protoc 插件**。核查 `aepc/cmd/root.go` 可知，其 CLI 仅接收 `-i <resource.yaml/.json> -o <prefix>`，读取自定义 YAML/JSON 资源模型文件，然后反向输出三个契约文件：`<prefix>.proto`、`<prefix>_openapi.json`、`<prefix>_openapi.yaml`。［[aepc/cmd/root.go#L49-L95](https://github.com/aep-dev/aep-monorepo/blob/main/aepc/cmd/root.go#L49-L95)］
  - 其仓库 `example/` 中的 Go 服务端演示基于 `grpc-gateway/v2` + `mattn/go-sqlite3` 构建（同 monorepo 内另有基于 SQLite 运行时动态暴露 CRUD 的实验服务器 `aepbase` 及早期代码生成目录 `aepgen`）；Terraform 集成则依赖运行时动态读取 OpenAPI 的实验性 `terraform-provider-aep`（3 stars）或第三方 `terraform-provider-openapi`。［[aepc/go.mod](https://github.com/aep-dev/aep-monorepo/blob/main/aepc/go.mod) · [aepc/example/README.md](https://github.com/aep-dev/aep-monorepo/blob/main/aepc/example/README.md) · [terraform-provider-aep](https://github.com/aep-dev/terraform-provider-aep)］
- **与 Plateau 现有体系的冲突判定**：**高度重叠且架构方向正面冲突，对本项目无实用价值**。
  1. **颠倒唯一真相源（SSOT）**：Plateau 以手写源 `.proto` 为唯一契约源头，在其上精密编排 `plateau.security.{authn,authz,audit,mcp}.v1`、`servora.errors.v1`、`servora.redact.v3`、`buf.validate` 等领域与安全声明；若改用 `aepc` 的简化 YAML 生成 `.proto`，现有的多维安全策略、审计分类、日志脱敏、MCP 工具安全分级、复杂自定义 RPC 与流式 RPC 全部无法表达。
  2. **运行时栈完全异构**：Plateau 已拥有经过严格测试验证的 `Servora + Kratos v3 + Wire + Ent (PostgreSQL/SQLite 双栈) + OpenFGA + 12 Go / 3 TS Buf 插件` 生产级体系，`aepc` 的 `grpc-gateway + SQLite` 示例栈在工程完备度上远低于本项目现状。

---

## 3. 架构权衡拍板：去留 AEP 与现代云平台异步契约演进

### 3.1 API 规范路线选型矩阵与明确建议

| 评估维度 | 方案 A：全面迁移至 AEP（`aep.api.*` + AEP 工具链） | 方案 B：保持 Google AIP 注解生态 + 裁剪引入 Linter + 升级异步模型（**推荐**） | 方案 C：脱离 AIP/AEP 完全自创契约规范 |
| --- | --- | --- | --- |
| **与现有代码库及插件兼容性** | **极差**：需破坏性重写全仓 `.proto`（`name`→`path`、`page_size`→`max_page_size`、驼峰路由→连字符、过滤→CEL）、5 款自研插件、`crud/` 与前端 `plateau-utils`。 | **极佳（零破坏）**：100% 兼容现有 `buf.yaml`、Kratos、Servora、`gnostic`、`go.einride.tech/aip`、5 款自研插件与 `@horonlee/plateau-utils`。 | **差**：放弃 `google.api.*` 与 `einride/aip` 将导致路由、OpenAPI 与过滤解析器失去标准支撑。 |
| **与 GCP 对标产品域的一致性** | **分裂**：本项目明确对标 GCP 云产品模型并已内嵌 `google.cloud.location.Locations`（使用 `name` 与 `page_size`），混入 AEP 会导致同一微服务内两套字段规范并存。 | **高度统一**：`Locations` Mixin、`resourcemanager` 与后续 `cloudrun`/`cloudsql`/`compute`/`edge`/`pke` 共享完全一致的命名和资源路径哲学。 | **低**：丧失公有云用户与外部生态熟悉的资源模型直觉。 |
| **开源生态与工具链成熟度** | **早期且内部割裂**：AEP 三大工具均处于 `v0.1`–`v0.3` 或无 Release 状态，`api-linter` 内部甚至残留 `google.longrunning` 未改完。 | **工业级成熟**：`google.api.*` 已是跨公司 Protobuf 工业界事实标准（ConnectRPC、Kratos、gRPC-Gateway、Buf BSR、`einride/aip`、`googleapis/api-linter v2.4.1` 全面支持），不存在厂商运行时锁定。 | **高维护负担**：所有规范文档、解析器与校验器均需从零自建。 |
| **AI Agent / LLM 友好度** | **一般**：训练语料中 `aep.api.*` 占比极低，且双写注解增加上下文噪音。 | **极高**：主流大模型对 Google AIP 资源路径、AIP-160 过滤及 `google.api.*` 拥有极强的先验知识，配合无 `Any` 的强类型输出对 MCP 最友好。 | **低**：模型缺乏先验约定，需消耗大量 Prompt 解释私有习惯。 |

> **明确拍板建议**：**坚决不迁移到 AEP，也不引入 `aep-dev/api-linter`、`aepcli` 与 `aepc`。** Plateau 应坚定保持以 `google.api.*` 注解与 `go.einride.tech/aip` 为核心的 Google AIP 契约生态，按需在本地/CI 裁剪接入成熟的 `googleapis/api-linter`（`v2.4.1+`）补强字段风格检查，并在异步架构上彻底摒弃陈旧的 `google.longrunning.Operation`，采用更契合 K8s-Native、全栈强类型与 MCP AI 工具的现代异步契约模型。

---

### 3.2 传统 LRO（AIP-151 / AEP-151）的四大结构性缺陷

路线图 `prd.md` 与 `design.md §5` 原计划“阶段三采用声明式状态调谐，阶段四起按需引入标准 AIP-151 `google.longrunning.Operation`”。站在全栈强类型与 AI-Native 架构视角审视，2016 年诞生的 `google.longrunning.Operation` 并非先进设计，**而 AEP-151 `aep.api.Operation` 也完全没有解决其根本痛点**：

1. **`google.protobuf.Any` 造成的全栈类型擦除（AEP-151 原样照搬未解决）**：
   - 无论是 `google.longrunning.Operation` 还是 `aep.api.Operation`（见 `aep-components` `operation.proto` 第 52、73 行及 `operation.json`），其 `metadata` 与 `response` 均采用 `google.protobuf.Any`，在 JSON Schema 中退化为无类型的 `"type": "object", "additionalProperties": true`。［[AEP operation.proto#L43-L75](https://github.com/aep-dev/aep-components/blob/main/proto/aep-api/aep/api/operation.proto#L43-L75) · [AEP operation.json](https://aep.dev/json-schema/type/operation.json)］
   - **连锁破坏**：① `gnostic/protoc-gen-openapi` 生成的 OpenAPI 文档丢失真实响应与进度字段结构；② Servora `protoc-gen-typescript-http` 生成的前端客户端丢失编译期返回类型，前端被迫硬编码 `@type` 字符串做运行时断言解包；③ **严重削弱 MCP AI 工具体验**——MCP 规范（`2025-06-18` 及后续版本）支持工具声明强类型 `outputSchema` 并返回 `structuredContent`，而 `Any` 在 JSON Schema 中只能退化为空对象 `{}`（见本项目 `cmd/protoc-gen-plateau-mcp/schema.go`），导致智能体无法在编译期获知异步返回结构。［[MCP Tools 规范](https://modelcontextprotocol.io/specification/2025-06-18/server/tools) · [mcp/schema.go#L245-L255](../../../../cmd/protoc-gen-plateau-mcp/schema.go#L245-L255)］
2. **双状态机与真相源漂移（Dual State-Machine Drift）**：
   - Plateau 的云产品底层全部由成熟的 Kubernetes Operator（Knative Serving、CloudNativePG、KubeVirt、Cluster API、cert-manager）持续调谐。若在 PostgreSQL 中额外维护一套通用 `operations` 表与 Worker 状态机去追踪资源创建/变更，极易在进程重启、网络抖动或控制器后台自愈时出现“`Operation` 已标记超时失败，但底层 K8s CR 随后自愈就绪”的双状态机失步，违背 `design.md §5` 确立的免双状态机原则。
3. **客户端盲轮询（Blind Polling）的延迟与无效负载**：
   - 经典 LRO 依赖客户端高频轮询 `GetOperation`：间隔设短产生大量无意义的 DB/API 查询开销，间隔设长（如 2s–5s 退避）则导致前端界面与 CLI 感知迟钝（实际 300ms 完成的切流也要多等数秒）。
4. **扁平 `/v1/operations/{operation}` 与多租户路径鉴权错位**：
   - 若采用顶层 `/v1/operations/{id}`，URL 中丢失了 `projects/{project}/locations/{location}` 租户层级，无法直接复用 `protoc-gen-plateau-authz` 基于 `resource_name` 模板在路由中间件层一步提取 `{project}` 完成 OpenFGA 鉴权的零样板链路。

---

### 3.3 面向 Plateau 的「零 `Any` 强类型三层异步架构」演进方案

综合 Kubernetes API 状态约定、Fly.io Machines API 有界状态等待、现代云平台（Vercel / Stripe / Cloud Run Jobs）强类型动作子资源以及 MCP 实时进度通知机制，建议 Plateau **全阶段放弃引入 `google.longrunning.Operation`（及 `aep.api.Operation`）**，确立统一的**零 `Any` 强类型三层异步架构**：［[Kubernetes API Status/Conditions 约定](https://github.com/kubernetes/community/blob/master/contributors/devel/sig-architecture/api-conventions.md#typical-status-properties) · [Fly Machines Wait API](https://docs.fly.io/machines/api/machines-resource) · [MCP Tools & Structured Content](https://modelcontextprotocol.io/specification/2025-06-18/server/tools)］

#### 第一层：声明式期望态调谐（覆盖约 80% 资源创建、配置变更、扩缩容、切流与删除）

- **适用场景**：Cloud Run `Service` 部署与百分比切流、Cloud SQL `Instance` 创建/升降配、Compute `Instance` / `VPC` 配置变更、Cloud Network 域名与证书编排、PKE 集群与节点池调谐。
- **契约设计**：
  - 标准 `Create<Resource>`、`Update<Resource>`（及软删除/销毁中的 `Delete<Resource>`）**直接返回强类型的 `<Resource>` 消息本身**，绝不返回无类型的 `Operation` 包装器。
  - 在平台共享契约（如 `proto/plateau/crud/v1/` 或 `proto/plateau/infra/status/v1/`）定义通用的强类型 **`Condition`** 消息（`string type`、`ConditionStatus status`、`string reason`、`string message`、`int64 observed_generation`、`google.protobuf.Timestamp last_transition_time`），所有异步调谐型主资源统一携带四个标准只读字段：
    - `int64 generation`：每次客户端修改期望配置（Spec）时单调递增；
    - `int64 observed_generation`：底层控制器最近一次完成评估并投影的世代号；
    - `bool reconciling`：当 `observed_generation < generation` 或当前世代主条件处于 `UNKNOWN`（推进中）时为 `true`；
    - `repeated Condition conditions`：细粒度暴露各子阶段状态（如 `ConfigurationsReady`、`RoutesReady`、`DatabaseReady`、`CertificateIssued`）与精确机器可读 `reason`。
- **无竞态完成判定**：客户端提交写入拿到返回对象的 `target_gen = res.generation` 后，只需判断 `current.observed_generation >= target_gen && !current.reconciling`，即可从根源消除“读到上一代残留的 `Ready=True` 误判变更已完成”的经典竞态，且全链路无需 `operations` 表，直接投影底层 K8s Informer 状态。

#### 第二层：强类型领域动作子资源（替代阶段四至六原本拟用 LRO 承载的约 20% 动作型长任务）

对于“非幂等触发、同资源可多次执行且需留存独立历史产出与进度”的长耗时动作，**将其建模为挂载在父资源下的强类型一等公民子资源（Typed Action / Execution Sub-resource）**，彻底消灭 `Any`：

| 云产品与长耗时动作 | 传统 GCP LRO 做法（含 `Any` 擦除） | Plateau 推荐的强类型领域子资源契约 | 架构优势 |
| --- | --- | --- | --- |
| **Cloud Run 批处理运行**（`RunJob`） | 返回 `Operation`（`metadata=Execution`, `response=Execution` 均打入 `Any`） | `POST /v1/cloudrun/{name=projects/*/locations/*/jobs/*}:run` 直接创建并返回强类型 **`JobExecution`**（`.../jobs/{job}/executions/{execution}`） | `JobExecution` 原生携带 `running_count`、`succeeded_count`、`failed_count`、`conditions`、`log_uri`，前端与 MCP 零解包直读。 |
| **Cloud SQL 物理备份**（Backup） | `CreateBackup` 返回 `Operation`（`Any` 包裹 `BackupMetadata`） | `CreateBackup` 直接返回 `state=CREATING` 的强类型 **`Backup`** 子资源（`.../instances/{instance}/backups/{backup}`） | 备份体积、WAL 起止位点、`progress_percent`、失败错误枚举全部强类型化，且天然复用 `ListBackups` 的 AIP-160 过滤分页。 |
| **Cloud SQL PITR 恢复 / 主从切换**（Restore / Failover） | `:restore` / `:failover` 返回 `Operation` | 克隆恢复新实例直接返回 `reconciling=true`（带 `restore_source` 状态块）的目标 **`Instance`**；原地主从切换或运维任务创建并返回强类型 **`InstanceTask`**（或 **`FailoverOperation`**，`.../instances/{instance}/tasks/{task}`） | 运维历史永久可查、可按实例分页审计，权限直接通过路径中的 `{project}` 由 OpenFGA 中间件统一拦截，无需单独造跨服务 `Operations` 表。 |
| **Compute 云盘快照 / 镜像构建 / 重装** | 返回全局或区域级 `Operation` | 快照/镜像直接返回 `state=CREATING` 的强类型 **`Snapshot`** / **`Image`** 资源；重装系统返回更新了 `generation`、`reconciling=true` 的 **`Instance`**（或子资源 `InstanceAction`） | 消除双状态机，快照与镜像在创建伊始即可出现在控制台列表中展示实时进度条。 |

#### 第三层：统一实时收敛与等待通道（SSE Watch + 有界长轮询 Wait + MCP Progress，告别盲轮询）

在第一层与第二层纯强类型资源的基础上，针对三类不同消费端提供统一的零盲轮询等待机制：

```mermaid
flowchart LR
    K8s["K8s Operator CR / 任务事件<br/>(SharedInformer / 内存广播)"] --> Srv["云产品控制面服务<br/>(cloudrun / cloudsql / compute)"]
    Srv -->|"1. Server-Streaming RPC / SSE<br/>WatchService / WatchBackup"| Web["Cloud Console 前端 & plateau CLI --watch<br/>(@horonlee/plateau-utils SSE 实时推送)"]
    Srv -->|"2. Bounded Wait 查询<br/>WaitService(target_generation, timeout<=25s)"| SDK["自动化脚本 / SDK / Terraform<br/>(单次 HTTP 内内存等待，超时返回当前强类型态)"]
    Srv -->|"3. MCP notifications/progress<br/>+ 强类型 structuredContent"| Agent["AI 智能体 (Claude / Cursor)<br/>(transport/server/mcp + protoc-gen-plateau-mcp)"]
```

1. **实时流式订阅（面向 Cloud Console 与 `plateau` CLI `--watch` / `--wait`）**：
   - 为需要实时反馈的资源提供标准 Server-Streaming RPC（如 `WatchService(WatchServiceRequest) returns (stream WatchServiceResponse)`），直接映射为 Kratos HTTP SSE 端点。
   - **完全复用现有底座**：后端直接订阅 `infra/k8s` 已建好的 `SharedInformer` 事件回调（内存推送，零数据库轮询）；网关层直接复用 `design.md §1` 已规划的流式子路由 `BackendTrafficPolicy` 超时豁免；前端直接复用 `@horonlee/plateau-utils` 现成的 `sse.ts` 客户端！
2. **有界同步等待（Bounded Wait，借鉴 Fly.io Machines `/wait` 模式，面向脚本 / CI / SDK）**：
   - 提供轻量级一元 RPC（如 `POST /v1/cloudrun/{name=projects/*/locations/*/services/*}:wait`，入参 `int64 target_generation` 与 `google.protobuf.Duration timeout`，服务端强制截断上限至 `25s` 以安全落在 Envoy Gateway 全局 `30s` `requestTimeout` 之内）。
   - 服务端在内存挂起等待 Informer 达成 `observed_generation >= target_generation && !reconciling`：若 25s 内收敛（绝大多数容器更新、切流、快速操作均在数秒内完成），**一次 HTTP 调用即直接返回最终就绪的强类型资源**；若超出 25s 仍未完成，正常返回 `200 OK` 与当前携带最新 `conditions` 的强类型资源（不抛网关 504），调用方可按需续接下一次 `:wait`。
3. **AI-Native 原生进度与结构化输出（面向 `protoc-gen-plateau-mcp` 与 `transport/server/mcp`）**：
   - 后续演进 `protoc-gen-plateau-mcp` 时，正因为所有 RPC 返回值均无 `google.protobuf.Any`，生成器可直接复用 `schema.go` 的消息遍历能力，编译期同时产出工具的 Draft 2020-12 **`OutputSchema`**，并在运行期填充 MCP `CallToolResult.structuredContent`；对于长耗时工具调用，服务端利用 MCP 标准 `notifications/progress` 实时回传 `conditions` 变化摘要，既防止智能体侧连接超时，又让大模型获得 100% 机器可校验的结构化结果。

---

### 3.4 对路线图与工具链的具体落地建议

1. **修订路线图异步章节（`prd.md` 与 `design.md §5`）**：将原定“阶段四引入标准 AIP-151 `google.longrunning.Operation`”正式调整为**“全阶段统一采用『声明式世代状态（`generation` / `observed_generation` / `reconciling` / `conditions`）+ 强类型动作子资源（`JobExecution` / `Backup` / `Snapshot` / `InstanceTask`）+ SSE Watch / Bounded `:wait`』零 `Any` 架构”**，避免在阶段四引入 `Any` 类型擦除与 `operations` 双状态机技术债。
2. **共享状态契约先行**：在阶段三 `app/cloudrun` 启动时，将标准 `Condition` 消息与世代调谐辅助函数沉淀为平台共享包（如 `proto/plateau/crud/v1` 或独立 `status` 包），供阶段三至阶段六所有云产品统一复用。
3. **按需引入裁剪版 `googleapis/api-linter`**：若希望进一步收紧多人/多子 Agent 编写 `.proto` 的风格一致性，可在 `mise.toml` 引入 `googleapis/api-linter`（`v2.4.1+`），配合根级 `.api-linter.yaml`（关闭多语言 SDK 包选项与单域名根路径假设规则，保留字段命名、时间戳后缀、HTTP 动词与注释规则），与现有 `buf lint` 及自研五插件形成互补。
4. **坚持自研编译期 `protoc-gen-plateau-cli`**：保持 `TODO.md` 既有规划不变，待 `cloudrun` 与 `resourcemanager` 核心契约稳定后，基于 `protogen` + `ruleplan` 构建编译期代码生成的 `plateau` 单二进制 CLI，原生集成 OIDC / ServiceAccount 认证、租户项目/地域上下文、SSE 实时日志流与 `--wait` 世代收敛等待。
