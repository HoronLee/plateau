# AGENTS.md - api/

<!-- Parent: ../AGENTS.md -->

## 目录职责

完整开发约定见 [api/proto](../.trellis/spec/api/proto/index.md)：[契约](../.trellis/spec/api/proto/contracts.md)、[注解](../.trellis/spec/api/proto/annotations.md) 与 [生成物归属](../.trellis/spec/api/proto/generation.md)。

- `proto/plateau/{identity,admin,audit}/v1` 采用 AIP-191 单包多 service `plateau.<domain>.v1`，资源文件不带 `_service` 后缀。共享源在 `proto/plateau/{lro,security}/`；通用 CRUD、安全注解、错误及中间件配置来自 `buf.build/servora/servora`。私有运行配置位于 `app/<service>/service/internal/conf/`，通过 `just conf` 生成，不进入共享 API。
- `api/gen/go/`：仓库级公开 Go 生成产物（import path 保持 `github.com/HoronLee/plateau/api/gen/go/...`）
- `api/gen/ts/`：共享 TypeScript HTTP client、error reason 与 CRUD helper
  - `api/gen/package.json` 以 wildcard ESM exports 直接暴露 `ts/` 中的 service index 与 sidecar；当前 `api/gen/tsconfig.json` 使用 `noEmit: true`，不构建 `dist/`。依赖安装与锁文件由仓库根 pnpm workspace 统一管理

## Proto 约定

- gRPC 与 HTTP 共用同一个领域 Proto `service`：HTTP annotation 与 RPC 写在同一领域 Proto 内。
- `GOWORK=off just api` 从公开源生成 Go 和 TypeScript；`GOWORK=off just gen` 还生成私有配置、OpenAPI、Wire、Ent。OpenAPI 以服务 `justfile` 的 `OPENAPI_PROTO_PATHS` 过滤，输出 `internal/assets/openapi.yaml`；纯内部服务 Audit 跳过。服务目录不保留公开 `api/` 子目录。
- 只改源或插件，生成后运行 `just lint-proto`、`just fmt-proto-check`、`just api-ts-check` 与受影响消费者检查。分支使用本地契约，不向主线 BSR 发布。
