# 生成流程与产物归属

所有改动从源 Proto 或生成器进入。生成目录可整体重建，不容纳手写 transport、业务 helper 或应用状态。

## 现有流程

根 `just gen` 先执行 `api`（`api-go`、`api-ts`，仅针对公开 `proto` 模块），再执行注册服务的 `_gen`（`gen-conf`、OpenAPI、Wire、Ent）。`buf.yaml` 为 Buf v2 多模块 Workspace：具名公开模块 `proto`（`buf.build/plateau/plateau`）承载平台共享契约（`crud`/`infra`/`lro`/`security`）与全部五个 AIP-191 单包对外业务契约（`identity`、`admin`、`audit`、`blog`、`resourcemanager`，简洁资源文件名不带 `_service` 后缀），统一生成至 `api/gen/{go,ts}`；有私有运行配置的服务将其 `.proto` 作为无名私有模块置于 `app/<service>/service/internal/conf/`（文件名按服务名区分防多模块冲突，如 `admin.proto`、`audit.proto`、`blog.proto`、`identity.proto`、`identity_oidc.proto`），通过 `buf.conf.gen.yaml`（`clean: true`）与 `just conf` 生成至各自 `internal/conf/gen/`，不进入公开 BSR、`api/gen/` 与 OpenAPI；无私有配置的服务（如 `resourcemanager`）自动跳过 `gen-conf`。

| 源／模板 | 输出与维护方 |
| --- | --- |
| 根 `buf.yaml` 公开模块 `proto` + `buf.go.gen.yaml` | `api/gen/go`：统一公开 Go 生成产物（`buf generate proto`） |
| 公开模块 `proto` + `buf.typescript.gen.yaml` | `api/gen/ts`（`@plateau/api` 全量客户端/sidecar）与 `web/packages/plateau-utils/src/gen`（通过插件级 `types` 过滤生成 `@horonlee/plateau-utils/error-reasons/*` 公共错误枚举与 `plateau.lro.v1` LRO 共享类型） |
| 各服务无名模块 `app/<service>/service/internal/conf` + `buf.conf.gen.yaml` | 输出至各自 `internal/conf/gen/`（`protoc-gen-go`、`protoc-gen-validate`、`protoc-gen-redact`、`protoc-gen-servora-conf`；`clean: true` 自动清理过期产物，不碰 `.proto`） |
| 根级唯一 `buf.openapi.gen.yaml`（`out: internal/assets`，`just/service.just` 按服务 `justfile` 显式声明的 `OPENAPI_PROTO_PATHS` 展开多个 `--path` 调用） | 显式声明了 `OPENAPI_PROTO_PATHS` 的服务（如 `identity`、`admin`、`blog`、`resourcemanager`）各自的 `internal/assets/openapi.yaml`；未声明的纯内部服务（如 `audit`）自动跳过 |
| 服务 Wire／Ent 源 | 相应服务 `cmd/server`、`internal/data` 中的生成输出 |

生成模板只清理自身输出目录；停用的参考模板（如 `buf.es.gen.yaml`）不属于实际生成链。

## 包和工具边界

`api/gen/go` 属于仓库根 Go module，import path 继续以 `github.com/HoronLee/plateau/api/gen/go` 开头。TS `@plateau/api` 直接通过 wildcard exports 暴露 ts 源：service index、`*.errors`、`*.crud`；当前 tsconfig 是 `noEmit: true`，并不构建 dist。依赖和锁文件由根 pnpm workspace 维护。

所有 protoc 插件（含 Plateau AuthN/AuthZ/Audit/CRUD 与 Servora 通用插件）及 Wire/Ent 均由根 `go.mod` 的 `tool` 声明固定，buf 模板通过 `local: ["go", "tool", "protoc-gen-*"]` 调用；Servora 插件版本随 `go.mod` 中的 `github.com/Servora-Kit/servora` 自动同步，不再单独安装插件或维护 `SERVORA_VERSION`。父级 `go.work` 仅用于本机跨仓源码联调，`just gen` 沿用当前 Go 环境；`just gen-check`（pre-push 与 CI）固定在 `GOWORK=off` 下执行，用于验证仓库独立可复现性。

`@plateau/api` 消费 `@servora/proto-utils` 与 `@horonlee/plateau-utils/crud`，手写 transport 与平台公共错误导出属于 [web/plateau-utils](../../web/plateau-utils/index.md)。Go/TS 生成目录不设独立 spec package。

当前 TS 模板用 `protoc-gen-typescript-http` 生成 service client，`protoc-gen-go-errors target=ts,paths=source_relative` 生成错误 sidecar，`protoc-gen-plateau-crud target=ts,paths=source_relative` 生成 CRUD sidecar。三个职责分开维护，HTTP client 不重复生成错误枚举或 CRUD 元数据。sidecar 的 ESM import、ProtoJSON 类型及 runtime 纯度由 [Servora TS 契约](../../servora/web/proto-utils.md) 维护；应用文案留在消费方，生成器不写业务提示文本。

## 验证

Proto 修改后运行生成（`just gen` 或私有配置 `just conf`）、生成一致性校验（`just gen-check`）、Buf lint（`just lint-proto`）、Proto 格式检查（`just fmt-proto-check`）、API TS 检查（`just api-ts-check`）及受影响消费者检查，按需手动执行公开模块破坏性变更检查（`just breaking`；`0.x` 阶段关闭自动拦截，待 `v1.0.0` 恢复）。`just gen-check` 在 `GOWORK=off` 下重新生成并对生成路径（`api/gen/{go,ts}`、`web/packages/plateau-utils/src/gen`、`**/wire_gen.go`、`app/*/service/internal/conf/gen`、`app/*/service/internal/data/ent`、`app/*/service/**/openapi.yaml`）检查 `git diff --exit-code` 与未跟踪文件。共享检查不能替代应用检查。只读调查不执行有写文件副作用的生成命令。

入口：[根 justfile](../../../../justfile)、[服务命令](../../../../just/service.just)、[Go 模板](../../../../buf.go.gen.yaml)、[私有配置模板](../../../../buf.conf.gen.yaml)、[TS 模板](../../../../buf.typescript.gen.yaml)、[OpenAPI 模板](../../../../buf.openapi.gen.yaml)、[go.mod](../../../../go.mod)。
