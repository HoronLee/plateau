# Implementation Plan: Servora CLI（`sva`）v1 与官方双布局模板

[产品需求与验收](prd.md) · [技术设计](design.md) · [脚手架与技术栈调研](research/cli-and-tui.md)

> 本任务跨三个独立仓库分阶段交付（`../servora/cmd/sva`、`../sva-layout-monolith`、`../sva-layout-micro`），并同步更新本仓 `.trellis/spec/servora/` 规范文档；`plateau` 现有 `just` 编排体系保持不动，且与后置拓展任务 `12-15-protoc-gen-servora-cli` 完全解耦。按“先建 `sva` 本地引擎 → 再验收双布局模板 → 再补全脚手架与热重载”的顺序推进，避免模板与 CLI 的循环启动依赖。

## 1. Ordered Execution Checklist

### Stage 1: `../servora/cmd/sva` 纯叶子子模块底座、架构守卫与渐进式 TUI 交互层（对应 R2、R5；AC2、AC5）
- [ ] 新建 `../servora/cmd/sva/go.mod`（`module github.com/Servora-Kit/servora/cmd/sva`，Go 版本与根模块一致，**零仓内 `servora` 依赖、零 `replace`/`exclude`**，引入 `spf13/{cobra,pflag}`、`charm.land/{fang,huh,bubbletea,bubbles,lipgloss,log}/v2`、`fsnotify/fsnotify`、`bufbuild/protocompile`、`golang.org/x/{mod,term,sys}`）。
- [ ] 率先编写 `../servora/cmd/sva/arch_test.go`：用 `modfile.Parse` 强制校验 `cmd/sva/go.mod` 零 `replace`/`exclude` 与零 `servora` 依赖；用 `go/parser` 遍历 `internal/{scaffold,gen,proto,runner,upgrade,doctor}` 非测试 `.go` 文件，断言零导入 `github.com/spf13/*` / `charm.land/*`、零引用 `os.Stdout` / `os.Stdin` 且不调用 `just`。
- [ ] 实现 `internal/agent`（三层非交互与 AI 编程助手宿主环境变量检测）、`internal/output`（`stdout` 仅输出纯净 Human 卡片/表格/JSON/YAML，过程日志与含 `missing_flags` 的结构化错误信封固定写 `stderr`，全局统一 `0..7` 语义化退出码）、`internal/workspacewrite`（目录互斥锁、内容哈希校验、`Plan -> Apply` 原子写盘与冲突无残留回滚）、`internal/tui`（Charm v2 通用渐进式 `huh/v2` 向导封装——仅补问未显式传入的 `pflag` 参数、向 `stderr` 暗色回显等价单行 CLI 命令以及内联状态视图）以及 `main.go` + `internal/cli`（无 `init()` Cobra 七组命令工厂树 + `fang/v2`）。

### Stage 2: `sva gen`、`sva build`、`sva doctor` 与 `sva upgrade` 本地工程核心引擎（对应 R4、R5；AC4、AC5）
- [ ] 实现零 `just` 耦合的代码目录特征布局识别（`micro` vs `monolith`）与共享服务目标发现/Go 编译核心（自动推导空 Git 仓安全回退 `VERSION=dev`、注入 `-X main.Version` / `-X main.Name` `ldflags`、默认 `CGO_ENABLED=0` 与 `GOWORK=off`），落地 `sva build [service/path...] [--all] [-o <dir>]` 并预留给 Stage 5 `sva run` 复用。
- [ ] 实现 `internal/gen` 与 `sva gen [--proto] [--conf] [--openapi] [--wire] [--fresh] [--check]`：纯 Go 跨平台驱动公开 `proto` Go/TS 生成（`proto/` 为空时安全跳过）、各服务私有 `internal/conf` 生成、按 `proto/`（`monolith`）或 `proto/app/<svc>`（`micro`）含 `service` 定义自动生成 `internal/assets/openapi.yaml`、扫描源码（排除 `api/gen`、`vendor`、`node_modules`、`**/gen`）中含 `//go:generate` 指令的 Go 包执行标准 `go generate`（全仓无指令则零开销跳过，零 ORM 绑定）以及 `go tool wire ./cmd/server`；支持 `--fresh` 清空并引导基础 `*.pb.go` 重生成与 `--check`（`GOWORK=off` 校验 `git diff` 与未跟踪残留）。
- [ ] 实现 `internal/doctor` 三级体检（① 核心必选 `go`/`git`/`buf`；② 生成插件 `wire` 与 `go.mod tool` `protoc-gen-*` 严禁传 `--version` 防挂死；③ 按需可选 `just`/`mise`/`prek`/`node`/`pnpm` 仅在存在对应配置文件时提示，缺失不判失败）与 `internal/upgrade`（`modfile` 对齐升级根 `go.mod` 中 `servora`、全部已引入 `servora/*` 子模块、`tool` 块 `servora/cmd/*` 插件及可选 `--web` `@servora/proto-utils`，支持可用版本探测与 TTY 向导），补齐各子包单测。

### Stage 3: `../sva-layout-monolith` 与 `../sva-layout-micro` 官方双布局模板仓库（对应 R1；AC1）
- [ ] 克隆或初始化 `../sva-layout-monolith`（远端 `git@github.com:Servora-Kit/sva-layout-monolith.git`）与 `../sva-layout-micro`（远端 `git@github.com:Servora-Kit/sva-layout-micro.git`）。
- [ ] 彻底不引入 `just/*.just` 子模块目录与服务子 `justfile`，在两个仓库根目录各自仅编写唯一 1 个约 25 行的极简可选薄 `justfile`（通过 `SVA := env("SVA", "sva")` 单行包装 `sva gen`、`sva gen --check`、`sva build`、`sva run --watch` 以及 `go test`、`golangci-lint`、`pnpm`），配套 `mise.toml`、`prek.toml`、与单体 100% 同构的四份 `buf.{go,conf,typescript,openapi}.gen.yaml`、`buf.yaml` 及无 Docker `.github/workflows/ci.yml`。
- [ ] 交付两套全栈纯内存 `TodoList` 示例：后端仅依赖 `github.com/Servora-Kit/servora v0.17.0` 与 `github.com/Servora-Kit/servora/wire v0.17.0`（`tool` 块锁定生成插件与 `wire`）、中文注释 `internal/conf/conf.proto`、`configs/bootstrap.yaml`（默认 HTTP `:8000`、gRPC `:9000`、独立顶层 `cors` 段放行 `:5173`、整串 `${ENV:default}` 占位符）、洁净四层与并发安全内存 `TodoRepo` 及单测；前端采用极简 Vite + React + TypeScript + `@servora/proto-utils ^0.3.0` Todo 页（默认 `:5173`，零第三方 UI 组件库、零 `.gitkeep`、不含 `cmd/cli`、无自定义项目 YAML）。
- [ ] 使用 Stage 2 编译出的本地 `sva` 对两个仓库分别验证“移除根 `justfile` 后纯 `sva gen --check && sva build && go test` + 前端构建闭环”以及“保留薄 `justfile` 快捷命令闭环”。

### Stage 4: `sva new [--clean]` 与 `sva add {service,proto,server}`（对应 R3、R4、R5；AC3、AC4、AC5）
- [ ] 实现 `internal/scaffold` 模板源拉取（`--layout monolith|micro`、`--repo <git-url|local-dir>` 本地直拷与远端克隆缓存、`--ref`）、全栈包名与模块路径重写（根 `go.mod`、`.go` import、`.proto` `option go_package`、`@<project>/api` 与前端 `package.json`/TS 引用）、`--dry-run` 变更计划与 `--clean` 确定性剥离（移除 `proto/**/todo/`、`api/gen/{go,ts}/**`、`todo.go`/`todo_test.go`、`internal/assets/` 及 `server`/`wire`/前端示例引用，保留最小可编译空 HTTP/gRPC `server` 不含 `WithAPIDocsData` + 空白 React 入口）。
- [ ] 实现裸敲 `sva add` 子类型选择向导与 `sva add service <name> [--http-port] [--grpc-port]`：在 `internal/scaffold` 实现 `app/*/service/configs/` 已占用端口扫描并顺延推荐不冲突默认端口，基于内嵌干净单服务骨架生成 `app/<name>/service/`（不创建 `web/`，不含 `internal/assets/` 与子 `justfile`，离线且兼容 `--clean` 空工程），仅幂等登记根 `buf.yaml`；在 `monolith` 布局返回退出码 `4`。
- [ ] 实现 `internal/proto` 与 `sva add {proto,server}`：按 AIP-191 生成源 `.proto` 并推导 `package` / `option go_package`；提供 `proto/` 含 `service` 文件扫描纯函数供 `add server` 交互过滤单选，解析 `.proto` Service/RPC 并通过 `go/parser` + `go/ast` 向目标 `internal/service` 增量追加缺失方法骨架而不覆盖已有手写实现（`micro` 下无法唯一确定目标服务时交互单选、非交互返回退出码 `2` 与 `missing_flags: ["--service"]`）。
- [ ] 接入 `sva new` 与 `sva add` 的渐进式 `huh/v2` 向导及 `stderr` 等价单行命令回显，编写在临时目录基于本地双模板执行 `sva new`（默认与 `--clean`）+ `sva add` + `sva gen --check` + `sva build` + `go test` 与前端构建的端到端集成测试。

### Stage 5: `sva run [service/path...] [--all] [--watch]` 多服务并发与热重载（对应 R4、R5；AC4、AC5）
- [ ] 复用 Stage 2 的目标发现与 Go 编译核心，实现 `internal/runner` 与 `sva run [service/path...] [--all] [--watch]`：支持单服务直跑、多服务点名、`--all` 以及 TTY 多服务 `MultiSelect`（附带端口展示）+ Watch 开关向导并回显等价命令。
- [ ] 实现进程组生命周期管理：切换子进程 `cmd.Dir` 至目标服务根目录，编译本地临时二进制 `tmp/sva-<svc>` 并以独立进程组（`SysProcAttr{Setpgid: true}`）直跑，退出或热替换时向 `-pgid` 发送 `SIGTERM`（5s 优雅关闭窗口）超时后再 `SIGKILL`，杜绝孤儿进程。
- [ ] 实现 `--watch` 多服务监督与精准热替换：`fsnotify` 监听源码与 `configs/`（忽略 `.git`/`node_modules`/`dist`/`bin`/`tmp`/`.next`/`*_test.go`/`web/**`/`*.md`）并带 `250ms` 防抖，新事件取消进行中的过期 `go build` Context；按 `app/<svc>/service/**` 单服务直达 vs 根级共享 Go 代码（`api/gen/go/**`、`go.mod`）经 `go list` 反向依赖图计算精准重启受影响服务；先编译 `.next` 旁路二进制再停旧进程并 `os.Rename` 原子替换；`--watch` 下单服务编译/启动/运行失败隔离不连带终止健康服务，非 `--watch` 任一异常则优雅关停全部进程组；多服务输出按行带锁加固定配色 `[<svc>]` 前缀内联写往 `stderr`（不进入 Alternate Screen），补齐单测与集成测试。

### Stage 6: 跨仓全套门禁、代码巡检合并复用与 Trellis 规范同步（对应 AC1–AC5）
- [ ] 主动巡检多文件新增代码，合并跨包可复用私有辅助函数并清理无意义判空防御代码。
- [ ] 在 `../servora`、`../sva-layout-monolith`、`../sva-layout-micro` 全量跑通 `GOWORK=off` 门禁，并在独立临时 `GOBIN` 执行 `go install ./cmd/sva`，使用产出的 `sva` 完成 AC1–AC5 逐项黑盒验收（含无 `just` 环境下的核心闭环验证）。
- [ ] 审阅并同步 `.trellis/spec/servora/` 规范文档（`cmd/index.md` 与 `framework/providers.md` 中对 `cmd/sva` 纯叶子子模块的记录）；确认 `plateau` 现有 `just` 体系零改动，远端模板仓库仅在用户明确要求推送时执行 `git push`。

---

## 2. Validation Commands

### `../servora`（`GOWORK=off` + 独立临时 `GOBIN` `go install` 验证）
```bash
GOWORK=off just verify-versions
GOWORK=off just lint
GOWORK=off just build
GOWORK=off just test
(cd cmd/sva && GOWORK=off go test -race -count=1 ./...)
(cd cmd/sva && tmpbin="$(mktemp -d)" && GOWORK=off GOBIN="$tmpbin" go install . && "$tmpbin/sva" --help)
```

### `../sva-layout-monolith` 与 `../sva-layout-micro`（无 Docker、`GOWORK=off`、无 `just` 独立闭环与薄 `justfile` 双验证）
```bash
# 1) 不依赖 just 的原生 + sva 独立闭环（将临时构建出的 sva 加入 PATH）
buf format -d --exit-code
buf lint
sva gen --check
sva build
GOWORK=off go test -race -count=1 ./...
pnpm install --frozen-lockfile
pnpm -r run typecheck
pnpm -r run build

# 2) 保留根目录薄 justfile 时的快捷包装验证
SVA="$(command -v sva)" just gen-check
SVA="$(command -v sva)" just build
just test
just lint
just web-build
```

---

## 3. Risky Files, Rollback Points & Pre-Start Checks

- **`../servora/cmd/sva/go.mod` 纯叶子与 `go install` 红线**：严禁引入任何 `replace` / `exclude` 指令或仓内 `github.com/Servora-Kit/servora*` 依赖；通过 `arch_test.go` 与 `GOWORK=off ./scripts/gomod.sh verify-versions` 双重守护，确保发布后 `go install github.com/Servora-Kit/servora/cmd/sva@latest` 开箱可用且不污染 `servora` 根模块。
- **零 `just` 运行时耦合与约定式 OpenAPI 匹配**：`sva` 核心引擎严禁调用 `just`；`sva gen` 在 `micro` 布局下按 `proto/app/<svc>`（或 `proto/<svc>`）是否包含 `service` 定义自动决定是否生成 `app/<svc>/service/internal/assets/openapi.yaml`，在 `--clean` 或 `sva add service` 空白工程下自动跳过且不残留空 `openapi.yaml` 或 `.gitkeep`。
- **终端与子进程安全**：`sva doctor` 严禁向读 stdin 的 `protoc-gen-*` 插件执行 `--version` 防挂死，且 `just`/`mise` 仅作可选提示不判核心失败；`sva run --watch` 必须配置独立进程组（`Setpgid`）并在退出/热替换时清理整棵进程树，杜绝孤儿进程。
- **跨三仓本地联调与推送控制**：开发与 AC 验收先在本地通过 `sva new --repo ../sva-layout-{monolith,micro}` 闭环验证，各仓库独立提交并在用户明确要求后再推送远端，`plateau` 现有 `just` 配置保持不动，回滚时可按单仓独立重置。
- **启动前检查**：确认 `python3 ./.trellis/scripts/task.py validate 12-14-sva-cli-v1` 通过，且获得用户对最终规划摘要的明确批准后再执行 `python3 ./.trellis/scripts/task.py start 12-14-sva-cli-v1`。
