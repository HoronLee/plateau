# Proto 生成与产物归属

根 [`buf.yaml`](../../../../../servora/buf.yaml) 以 `proto` 为唯一源模块目录（单一 BSR 模块 `buf.build/servora/servora`），目录内不新增独立 `buf.yaml`/`buf.lock`。所有外部与仓内 `protoc` 插件统一声明在根 [`go.mod`](../../../../../servora/go.mod) 的 `tool` 块中，[`buf.go.gen.yaml`](../../../../../servora/buf.go.gen.yaml) 与 [`buf.typescript.gen.yaml`](../../../../../servora/buf.typescript.gen.yaml) 均通过 `local: ["go", "tool", "protoc-gen-*"]` 调用。

`api/go` 是根 Go module 内的纯生成目录（`paths=source_relative` 输出至 `api/go/servora/**`），禁止手改，与源目录 `proto/` 物理分离。之所以全部生成至根模块 `api/go` 而非各子模块，是因为生成包仅依赖轻量 `protobuf`/`protovalidate`/`kratos/errors`（不污染根 `go.mod`），且能让统一由根模块执行的 `protoc-gen-*` 与多子模块共享契约而无跨模块生成复杂度。

`just gen` 串联 `just gen-go` 与 `just gen-ts`；删除/重命名 Proto 或移除插件时使用 `just gen-fresh`（先清空 `api/go` 与 `web/packages/proto-utils/src/gen`，引导生成基础 `*.pb.go`，再执行完整 `gen`）。

## 生成漂移门禁

`just gen-check`（本地 `pre-push` 钩子与 CI `gen` 任务共用）固定在 `GOWORK=off` 下运行 `just gen`，并对 `api/go` 与 `web/packages/proto-utils/src/gen` 同时校验 `git diff --exit-code` 与未跟踪文件。生成 shape 变化时，同步检查插件测试、生成 diff 以及 `just web-check` / `just web-typecheck` / `just web-test`。
