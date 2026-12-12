# AGENTS.md - api/

<!-- Parent: ../AGENTS.md -->
<!-- Generated: 2026-03-15 | Updated: 2026-12-12 -->

## 目录职责

完整开发约定见 [api/proto](../.trellis/spec/api/proto/index.md)：[契约](../.trellis/spec/api/proto/contracts.md)、[注解](../.trellis/spec/api/proto/annotations.md) 与 [生成物归属](../.trellis/spec/api/proto/generation.md)。

- 公开源 Proto 定义位于仓库根 `proto/plateau/`（单一具名 BSR 模块 `buf.build/plateau/plateau`，涵盖 `proto/plateau/{security,infra,location,lro,identity,admin,audit,blog,resourcemanager,cloudrun}/**/v1`；通用 `crud`、安全注解/错误及通用中间件配置契约由 `buf.build/servora/servora` 提供；全部六个对外业务域 `identity`、`admin`、`audit`、`blog`、`resourcemanager`、`cloudrun` 均按 AIP-191 采用单包多 service `plateau.<domain>.v1` 与简洁资源文件名，不含 `_service` 后缀）；各服务私有运行配置 `.proto` 归属各自 `app/<service>/service/internal/conf/`（无名私有 Buf 模块，通过 `buf.conf.gen.yaml` 与 `just conf` 生成，不进入 `api/gen/` 与公开 BSR）
- `api/gen/go/`：仓库级公开 Go 生成产物（import path 保持 `github.com/HoronLee/plateau/api/gen/go/...`）
- `api/gen/ts/`：共享 TypeScript HTTP client、error reason 与 CRUD helper
  - `api/gen/package.json` 以 wildcard ESM exports 直接暴露 `ts/` 中的 service index 与 sidecar；当前 `api/gen/tsconfig.json` 使用 `noEmit: true`，不构建 `dist/`。依赖安装与锁文件由仓库根 pnpm workspace 统一管理

## Proto 约定

- gRPC 与 HTTP 共用同一个领域 Proto `service`：HTTP annotation 与 RPC 写在同一领域 Proto 内。
- 云平台留守共享契约（`proto/plateau/{infra,location,lro,security}/**`）与对外业务契约统一位于仓库根 `proto/plateau/`；OpenAPI 由仓库根级唯一 `buf.openapi.gen.yaml` 按各服务 `justfile` 显式声明的 `OPENAPI_PROTO_PATHS` 过滤生成至服务自身 `internal/assets/openapi.yaml`（纯内部服务如 `audit` 不声明并跳过），服务目录不保留公开 `api/` 子目录。
