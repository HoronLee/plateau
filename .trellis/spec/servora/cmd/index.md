# Servora 命令行工具与代码生成插件

适用于 `../servora/cmd` 下的 `protoc-gen-*` 代码生成插件与开发者 CLI `cmd/sva`（废弃脚手架 `cmd/svr` 已移除）。

## 1. 代码生成插件（`protoc-gen-*`）

- [plugins](plugins.md)：`protoc-gen-*` 的输入、输出契约与生成检查。

所有插件均在 `../servora/go.mod` 的 `tool` 块注册，由 `buf.go.gen.yaml` 与 `buf.typescript.gen.yaml` 通过 `local: ["go", "tool", "protoc-gen-*"]` 直接调用，不再使用 `just plugin` 或全局 `go install`。

质量检查从受影响插件的 `GOWORK=off go test -race ./cmd/<name>/...` 开始；变更插件后运行 `just gen`（同步刷新 Go 与 TypeScript 生成物）及 `GOWORK=off just gen-check`，涉及 TypeScript 输出时继续运行 `just web-check`、`just web-typecheck`、`just web-test`。不要手改由插件生成的文件。

## 2. 开发者 CLI（`cmd/sva` 纯叶子独立子模块）

- **模块与安装契约**：`../servora/cmd/sva/go.mod` 声明独立模块 `github.com/Servora-Kit/servora/cmd/sva`，严格保持零仓内 `servora` 依赖与零 `replace`/`exclude` 指令（由 `cmd/sva/arch_test.go` 与 `scripts/gomod.{sh,ps1} verify-versions` 双重守护），原生支持 `go install github.com/Servora-Kit/servora/cmd/sva@latest`，且绝不将 `cobra`、`charm.land/*/v2`、`fsnotify` 等工具依赖带入微服务运行时依赖树。
- **零 `just` 耦合与架构分层**：核心引擎包 `internal/{project,scaffold,gen,proto,runner,upgrade,doctor}` 禁止导入 `github.com/spf13/*` 与 `charm.land/*`，禁止直接读写 `os.Stdout`/`os.Stdin` 或调用 `just`（由 `arch_test.go` 强制校验）；布局识别仅依赖 Go 目录特征（`app/` vs 根 `cmd/server` + `internal`），不引入自定义拓扑 YAML。
- **七组核心命令**：`new`（支持 `--layout monolith|micro`、`--repo`、`--clean`）、`add {service,proto,server}`（专注后端服务骨架、AIP-191 源 Proto 与 AST 增量追加 RPC 方法）、`gen`（纯 Go 跨平台驱动公开 Proto Go/TS、私有 `conf`、约定式 OpenAPI、`//go:generate` 扫描、`wire`、`--fresh` 与 `--check`）、`build`（默认 `CGO_ENABLED=0` 与 `GOWORK=off`）、`run`（进程组直跑、`--all` 多服务并发、`--watch` 精准影响面热替换与内联彩色前缀日志）、`upgrade`（对齐升级 `servora` 根与子模块、插件及可选前端包）与 `doctor`（三级体检，严禁对 stdin 型 `protoc-gen-*` 传 `--version`，可选辅助工具缺失不判核心失败）。
- **交互与非交互双模契约**：TTY 下通过 `charm.land/huh/v2` 仅补问未传入参数并在确认前向 `stderr` 暗色回显等价单行命令；命中 `--non-interactive`、`CI`、`TERM=dumb`、AI Agent 宿主环境变量或非 TTY 管道时自动禁用交互与动画，缺参即以退出码 `2` 向 `stderr` 输出含 `missing_flags` 与 `example` 的 JSON 错误信封，`stdout` 保持纯净。
- **质量检查**：变更 `cmd/sva` 后运行 `(cd ../servora/cmd/sva && GOWORK=off go test -race -count=1 ./... && GOWORK=off golangci-lint run ./...)` 以及独立临时 `GOBIN` 下的 `GOWORK=off GOBIN="$tmpbin" go install .`。
