# Servora 母框架规范

以下仅适用于独立上游仓库 `../servora`，包括其可选驱动、工具和发布流程，不是 Plateau Framework 的部署、构建或发布要求。只有修改上游时才需检出该仓库，其相对源码链接以同级检出为准。上游与消费方分别独立验证。

开发前先按改动位置读取对应层的 `index.md` 和正文；不要从 Plateau 的业务服务规范反推框架内部实现。

| 分组 | 适用内容 |
| --- | --- |
| [framework](framework/index.md) | DI 中立根模块（`config`、`bootstrap`、`codegen`、`obs`、`transport`、`crud`、`infra/cache`、`security/{tls,loopback,authz}`）与 28 个按职责拆分的 `wire`、`cmd/sva`、`infra/*`、`config/*`、`registry/*`、`security/*`、`transport/server/{kafka,nats}` 独立子模块 |
| [proto](proto/index.md) | 源协议目录 `proto/servora/**`、公共注解、生成流程与 `api/go` 产物归属 |
| [cmd](cmd/index.md) | `protoc` 代码生成插件与纯叶子开发者 CLI `cmd/sva` 契约与验证 |
| [web](web/index.md) | `@servora/proto-utils` 的共享 TypeScript 契约 |

## 工具链与多模块工程门禁

- **版本单一来源与同版本锁定（Lockstep）**：Go 最低版本与安全补丁工具链由根模块及 28 个子模块 `go.mod` 的 `go` + `toolchain` 指令统一声明；全部 8 款通用 `protoc` 插件在根 `go.mod` 的 `tool (...)` 块固定并通过 `go tool` 调用；仓内 29 个 Go 模块（根模块 `.` + `wire` + `cmd/sva` + `infra/{k8s,etcd,consul,nacos,entgo,gorm,redis,cache/redis,kafka,nats,openfga,clickhouse,meilisearch,s3}` + `config/{etcd,consul,nacos}` + `registry/{k8s,etcd,consul,nacos}` + `security/{jwt,session,session/postgres}` + `transport/server/{kafka,nats}`）通过 `scripts/gomod.sh`（Unix）与 `scripts/gomod.ps1`（Windows PowerShell）按拓扑顺序维护同版本 `vX.Y.Z` 锁定与本地相对路径 `replace`。
- **本地钩子（`prek.toml`）**：首次准备执行 `just init`（串联 `mise install`、`prek install`、`just web-install`）。`pre-commit` 执行文件卫生、全模块 `gofmt`、`buf format`、`just --fmt --check --unstable` 与 `biome check`；`pre-push` 在 `GOWORK=off` 下执行 `just verify-versions`、`just build`、`just lint-go`、`just lint-proto`、`just gen-check`；`commit-msg` 校验 Conventional Commits。
- **CI 门禁与发布流水线**：仓库门禁统一在 `GOWORK=off` 下运行，`ci.yml` 按变更路径分流 `prek`、`go`（全模块 `verify-versions` + `CGO_ENABLED=0 build` + `golangci-lint` + `-race` 单测）、`proto`、`gen`（监控 `proto/**`、`api/go/**`、`web/packages/proto-utils/src/gen/**`）、`web` 并汇总至必过检查 `ci-ok`；`release.yml` 在收到根 `vX.Y.Z` Tag 时先校验 `verify-versions vX.Y.Z`，再幂等补打并推送全部 28 个 `<subpath>/vX.Y.Z` 子模块 Tag，最后创建 GitHub Release。

框架日常命令入口见 [`../servora/AGENTS.md`](../../../../servora/AGENTS.md)。
