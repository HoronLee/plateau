# 生成流程与产物归属

所有改动从源 Proto 或生成器进入。生成目录可整体重建，不容纳手写 transport、业务 helper 或应用状态。

## 现有流程

根 `GOWORK=off just api` 从 `proto/` 生成 Go 和 TS。`GOWORK=off just gen` 先执行 `api`，再对已注册服务执行 `_gen`（按需生成私有配置、OpenAPI、Wire 与 Ent）。`buf.yaml` 按 Buf v2 组织公开 `proto` 和服务私有 `internal/conf` 模块；依赖 `buf.build/servora/servora`，不向主线 BSR 发布。公开包归属见 [契约](contracts.md)。

| 源／模板 | 输出与维护方 |
| --- | --- |
| 根 `buf.yaml` 公开模块 `proto` + `buf.go.gen.yaml` | `api/gen/go`：统一公开 Go 生成产物（`buf generate proto`） |
| 公开模块 `proto` + `buf.typescript.gen.yaml` | `api/gen/ts`（`@plateau/api` 全量客户端/sidecar）与 `web/packages/plateau-utils/src/gen`（通过插件级 `types` 过滤仅生成 `plateau.lro.v1` LRO 共享类型与错误枚举） |
| 各服务无名模块 `app/<service>/service/internal/conf` + `buf.conf.gen.yaml` | 输出至各自 `internal/conf/gen/`（`protoc-gen-go`、`protoc-gen-validate`、`protoc-gen-redact`、`protoc-gen-servora-conf`；`clean: true` 自动清理过期产物，不碰 `.proto`） |
| 根级唯一 `buf.openapi.gen.yaml` | 显式声明了 `OPENAPI_PROTO_PATHS` 的服务各自的 `internal/assets/openapi.yaml`；未声明的纯内部服务（如 `audit`）自动跳过 |
| 服务 Wire／Ent 源 | 相应服务 `cmd/server`、`internal/data` 中的生成输出 |

生成模板只清理自身输出目录；停用的参考模板（如 `buf.es.gen.yaml`）不属于实际生成链。

## 包与工具分工

`api/gen/go` 属于仓库唯一根 Go module，import path 以 `github.com/HoronLee/plateau/api/gen/go` 开头。TS `@plateau/api` 直接通过 wildcard exports 暴露 ts 源：service `index`、`*.errors`、`*.crud`；`tsconfig` 设置 `noEmit: true`，不构建 `dist`。依赖和锁文件由根 pnpm workspace 维护。

所有 protoc 插件（包括项目插件 `protoc-gen-plateau-mcp`）及 Wire/Ent 均由根 `go.mod` 的 `tool` 声明固定，Buf 模板通过 `local: ["go", "tool", "protoc-gen-*"]` 调用。生成、构建与 `just gen-check` 都使用 `GOWORK=off`，不借用父级工作区。

`@plateau/api` 仅依赖 `@servora/proto-utils`（`transport`、`crud`、`proto/*`）；LRO 前端辅助工具与错误枚举属于 [web/plateau-utils](../../web/plateau-utils/index.md)。

当前 TS 模板用 `protoc-gen-typescript-http` 生成 service client，`protoc-gen-go-errors target=ts,paths=source_relative` 生成错误 sidecar，`protoc-gen-servora-crud target=ts,paths=source_relative` 生成 CRUD sidecar（导入 `@servora/proto-utils/crud`）。sidecar 的 ESM import、ProtoJSON 类型及 runtime 纯度由 [Servora TS 契约](../../servora/web/proto-utils.md) 维护。

## 验证

Proto 修改后运行 `just gen`（单独私有配置可用 `just conf`）、`just lint-proto`、`just fmt-proto-check`、`just api-ts-check` 及受影响消费者检查。在干净候选版本执行 `just gen-check`；如需比较公开契约，显式指定基线运行 `just breaking`。

入口：[根 justfile](../../../../justfile)、[服务命令](../../../../just/service.just)、[Go 模板](../../../../buf.go.gen.yaml)、[私有配置模板](../../../../buf.conf.gen.yaml)、[TS 模板](../../../../buf.typescript.gen.yaml)、[OpenAPI 模板](../../../../buf.openapi.gen.yaml)、[go.mod](../../../../go.mod)。
