# Plateau 项目结构

适用于新增目录、共享包、应用或生成入口。正文以根 AGENTS 的“目录结构”为基础，并按当前 checkout 核对；目录存在不代表相应服务已经验收。

## 目录与文件归属

- `proto/`：单一具名 BSR 模块（`buf.build/plateau/plateau`）公开源定义，统一位于 `proto/plateau/{crud,infra,lro,security,identity,admin,audit,blog,resourcemanager}/**`（全部五个对外业务域 `identity`、`admin`、`audit`、`blog`、`resourcemanager` 统一按 AIP-191 采用单包多 service `plateau.<domain>.v1` 与简洁资源文件名，不含 `_service` 后缀），涵盖平台共享契约、共享基础设施/安全配置及对外业务契约；各服务私有运行时配置 `.proto` 归属各自 `app/<应用>/service/internal/conf/`（无名私有 Buf 模块，不进入公开 BSR、`api/gen/` 与 OpenAPI）。
- `api/`：平台领域共享生成产物。
  - `gen/go/`：公开 `proto/` 全量 Go Proto 输出。
  - `gen/ts/`：共享 TypeScript HTTP client、error reason 与 CRUD helper 输出。
  - `gen/package.json`：`@plateau/api` 的依赖及 exports；`gen/go/` 属于仓库根 Go module。
- `app/<应用>/service|web`：平台业务端；服务目录与职责见 [layout](../../service/backend/layout.md) 和 [layers](../../service/backend/layers.md)。
- `cmd/protoc-gen-plateau-authn/`、`cmd/protoc-gen-plateau-authz/`、`cmd/protoc-gen-plateau-audit/`、`cmd/protoc-gen-plateau-crud/`、`cmd/protoc-gen-plateau-mcp/`：平台安全、CRUD 与 MCP 生成器，在根 `go.mod` `tool` 声明并由 Buf 调用。
- `crud/`：AIP CRUD 运行时、`crud/mapper` 读投影及 `crud/testdata/` 跨 Go/TS 一致性向量与 `examplepb` 测试夹具。
- `internal/codegen/`：`optionmerge`、`ruleplan`、`plugintest`、`protoreach` 共享实现；命令入口和校验见 [codegen](../codegen/index.md)。
- `security/`：`actor.go`、`identity.go`、`loopback.go`、`rules.go`、`safehttp/`、`authn/`、`authz/`、`audit/`、`oidc/`、`cap/`、`password/`、`jwt/`、`session/`。公共安全错误源在 `proto/plateau/security/errors/v1/`，当前没有手写 `security/errors/`。
- `infra/`：共享基础设施（`k8s/`、`location/`、`asynq/`、`lro/` 含 `lro/ent/`、`openfga/`、`clickhouse/`、`kafka/`、`redis/`、`meilisearch/`、`s3/`、`cache/`、`entgo/` 通用 driver/tracing/crud/mixin、`gorm/`）。
- `transport/errors/`、`transport/server/asynq/`、`transport/server/kafka/`、`transport/server/mcp/`：分别为跨服务下游错误映射与 503 故障隔离辅助包、基于 `hibiken/asynq` 的强类型任务队列与周期调度 `transport.Server`、非泛型 Kafka 入站批消费 `transport.Server` 与无状态 Streamable HTTP MCP 服务端适配（仅依赖 `go-sdk`、Kratos、Protobuf 与基础 `security`）。
- `web/packages/plateau-utils/`：单一公开前端工具包 `@horonlee/plateau-utils`（`client`、`crud`、`lro`、`error-reasons/*`），规则见 [plateau-utils](../../web/plateau-utils/index.md)。
- `just/`：共享 Just settings、应用注册、service/web 与 `k8s` 模块命令实现；根 `justfile` 是项目入口。
- `manifests/`：OpenFGA 授权模型与 `tuples/platform-services.yaml` 平台服务元组（`openfga/`），以及 OpenFGA 管理脚本与 CI 辅助脚本（`scripts/{openfga,ci}/`）；K8s 中间件初始化脚本与 OTel Collector 配置归口于 `deploy/k8s/infra/configs/`。
- `docs/adr/`：架构决策；任务研究、迁移差异留在 `.trellis/tasks/`。
- `pnpm-workspace.yaml`、`pnpm-lock.yaml`：根依赖 workspace 和共享锁文件；独立第三方 workspace 保留自己的依赖隔离。
- `buf.yaml`：Buf v2 多模块 Workspace（具名公开模块 `proto` -> `buf.build/plateau/plateau` 与各服务无名私有配置模块 `app/*/service/internal/conf`）、依赖、lint 和 breaking 配置；`buf.go.gen.yaml`、`buf.conf.gen.yaml`、`buf.typescript.gen.yaml`、`buf.openapi.gen.yaml`：仓库根级统一生成模板（公开 Go、服务私有配置、公开 TS 与按 `OPENAPI_PROTO_PATHS` 筛选的各服务 OpenAPI）。`buf.es.gen.yaml` 当前停用，只作参考。
- `go.mod`、`go.sum`：统一管理共享代码与所有服务后端；父级 `go.work` 仅用于本机跨仓联调，仓库不跟踪它。
- `deploy/`：容器化构建与 Kubernetes 部署资源（`docker/` 按框架参数化的多阶段 Dockerfile；`k8s/` 原生 Kustomize 清单，含离线固化的 `vendor/` 控制器清单、单节点开发 `infra/`、`apps/`、Envoy Gateway `gateway/`、本地开发 `knative/` 配置以及通用 `overlays/{local,prod}/`）。
- `Tiltfile`：Kubernetes 全栈开发编排入口（宿主机 `local_resource` 增量交叉编译 + `docker_build_with_restart` 容器内秒级进程热重启，可选读取本地未跟踪的 `tilt_config.json`）；项目级 MCP 客户端配置位于 `.mcp.json`。
- `.trellis/`：规范、任务和工作记录；应用 spec 按 `spec/<应用>/{index,architecture,frontend,backend}.md` 及实际专题组织，文件按需建立，规则见 [规范索引](../../index.md)。一个应用 package 可以同时包含 Go 与前端源码，不要求等同单个 Go/Node 包。

## 新增目录时检查

先判断属于平台、框架、共通使用方式还是应用专有职责。新增应用同步模块注册和端口登记，目录存在不等于能力已实现。

来源：[根 AGENTS](../../../../AGENTS.md)、[API 约定](../../../../api/AGENTS.md)、[go.mod](../../../../go.mod)、[pnpm workspace](../../../../pnpm-workspace.yaml)、[API exports](../../../../api/gen/package.json)。
