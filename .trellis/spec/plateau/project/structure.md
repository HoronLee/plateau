# Plateau 项目结构

适用于新增目录、共享包、应用或生成入口。正文以根 AGENTS 的“目录结构”为基础，并按当前 checkout 核对；目录存在不等同于相应服务已经验收。

## 目录与文件归属

- `proto/`：单一具名 BSR 模块（`buf.build/plateau/plateau`）公开源定义，统一位于 `proto/plateau/{infra,location,lro,security,identity,admin,audit,blog,resourcemanager,cloudrun}/**`（六个对外业务域 `identity`、`admin`、`audit`、`blog`、`resourcemanager`、`cloudrun` 统一按 AIP-191 采用单包多 service `plateau.<domain>.v1` 与简洁资源文件名，不含 `_service` 后缀），承载云平台多集群/地域/LRO/安全运行时契约与对外业务契约；通用 `crud`、安全注解/错误及通用中间件配置契约由 `buf.build/servora/servora` 提供。各服务私有运行时配置 `.proto` 归属各自 `app/<应用>/service/internal/conf/`（无名私有 Buf 模块，不进入公开 BSR、`api/gen/` 与 OpenAPI）。
- `api/`：平台领域共享生成产物。
  - `gen/go/`：公开 `proto/` 全量 Go Proto 输出（属于仓库唯一根 Go module）。
  - `gen/ts/`：共享 TypeScript HTTP client、error reason 与 CRUD helper 输出（`@plateau/api`）。
  - `gen/package.json`：`@plateau/api` 的依赖及 exports。
- `app/<应用>/service|web`：平台业务端；服务目录与职责见 [layout](../../service/backend/layout.md) 和 [layers](../../service/backend/layers.md)。
- `controller/`：平台自研 Kubernetes 控制器（共用仓库唯一根 `go.mod`，保留 Kubebuilder `PROJECT`、`api/devops/v1alpha1`、`internal/controller` 与 `cmd/main.go`，CRD 与 RBAC 输出至 `deploy/k8s/controller/`）。
- `cmd/protoc-gen-plateau-mcp/`：实验期 MCP 代码生成插件（直接复用 `github.com/Servora-Kit/servora/codegen`）；与 `github.com/Servora-Kit/servora/cmd/protoc-gen-servora-{authn,authz,audit,crud}` 等其余插件统一在根 `go.mod` `tool` 声明并由 Buf 调用。
- `security/`：围绕云平台 `Actor` 构建的安全运行时生态（`actor.go`、`identity.go`、`client_meta.go`、`password/`、`safehttp/`、`authn/`、`authz/openfga/`、`audit/`、`oidc/`、`cap/`）；零业务身份耦合的令牌、会话、回环识别、目标解析与安全错误契约消费 `github.com/Servora-Kit/servora/security/*`。
- `internal/ns/`：按产品声明项目与环境命名空间，供后端和控制器共用。
- `infra/`：云平台与孵化期基础设施（`k8s/` 多集群池与命名空间生命周期、`location/` 地域只读处理器、`logging/` 只读日志查询、`asynq/` 实验期任务入队客户端、`lro/` 含 `lro/ent/` 强类型 LRO 状态机）；通用数据库、缓存、NATS、对象存储、搜索引擎、OpenFGA 与 ClickHouse 子模块按需引入 `github.com/Servora-Kit/servora/infra/*`。
- `transport/client/grpc/`、`transport/server/asynq/`、`transport/server/mcp/`：分别为服务间 OIDC `client_credentials` 出站 gRPC 拨号器辅助（委托 `servora/transport/client/grpc.DialClient`）、实验期 Asynq 消费/周期调度服务端与实验期无状态 Streamable HTTP MCP 服务端适配；跨服务下游错误映射、泛型路由规则合并及 `server/nats` 消费 `github.com/Servora-Kit/servora/transport/*`。
- `web/packages/plateau-utils/`：公开前端工具包 `@horonlee/plateau-utils`（`.` / `./lro`、`./error-reasons/*`，专注云平台专属与孵化期能力；通用 HTTP/SSE/WS 客户端与 AIP CRUD 消费 `@servora/proto-utils`），规则见 [plateau-utils](../../web/plateau-utils/index.md)。
- `just/`：共享 Just settings、应用注册、service/web、`k8s` 与 `controller` 模块命令实现；根 `justfile` 是项目入口。
- `manifests/`：OpenFGA 授权模型与 `tuples/platform-services.yaml` 平台服务元组（`openfga/`），以及 OpenFGA 管理脚本与 CI 辅助脚本（`scripts/{openfga,ci}/`）；K8s 中间件初始化脚本与 OTel Collector 配置归口于 `deploy/k8s/infra/configs/`。
- `docs/adr/`：架构决策；任务研究与设计记录留在 `.trellis/tasks/`。
- `pnpm-workspace.yaml`、`pnpm-lock.yaml`：根依赖 workspace 和共享锁文件；`app/admin/web` 保留 Vben 独立 workspace 和锁文件。
- `buf.yaml`：Buf v2 多模块 Workspace（具名公开模块 `proto` -> `buf.build/plateau/plateau` 与各服务无名私有配置模块 `app/*/service/internal/conf`）；`buf.go.gen.yaml`、`buf.conf.gen.yaml`、`buf.typescript.gen.yaml`、`buf.openapi.gen.yaml` 为仓库根级生成模板。
- `go.mod`、`go.sum`：唯一根模块，统一管理平台共享代码、`controller/` 与全部 6 个微服务后端；父级 `go.work` 仅用于本机跨仓联调，仓库不跟踪它。
- `deploy/` 与 `Tiltfile`：容器化构建、原生 Kustomize 清单（`vendor/`、`operators/`、`infra/`、`otel/`、`apps/`、`controller/`、`devops/`、`gateway/`、`overlays/`）与 Kubernetes 全栈开发编排入口。
- `.trellis/`：规范、任务和工作记录，规则见 [规范索引](../../index.md)。

## 新增目录时检查

先判断属于母框架通用工具（无 `Actor` 耦合、稳定定型后应归入 `../servora`）、云平台专属/实验孵化共享层（`plateau`）还是应用专有职责。新增应用同步模块注册和端口登记。

来源：[根 AGENTS](../../../../AGENTS.md)、[API 约定](../../../../api/AGENTS.md)、[go.mod](../../../../go.mod)、[pnpm workspace](../../../../pnpm-workspace.yaml)、[API exports](../../../../api/gen/package.json)。
