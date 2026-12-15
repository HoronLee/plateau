# Servora CLI（`sva`）v1 与官方双布局模板

[技术设计](design.md) · [实施计划](implement.md) · [脚手架与技术栈调研](research/cli-and-tui.md)

## Goal

在 `../servora` 框架主仓 `cmd/sva` 下提供支持 `go install` 且零 `just` 运行时依赖的 `sva` 核心研发工具（v1，覆盖初始化、增量生成、跨平台代码生成与漂移校验、生产标准构建、多服务热重载、锁版本升级与环境体检），并在 `github.com/Servora-Kit/` 下交付 `sva-layout-monolith` 与 `sva-layout-micro` 两套默认全栈、零重型组件绑定、仅保留根级极简薄 `justfile` 的官方布局模板仓库。

## Confirmed Facts

- `../servora` 根 `go.mod` 是下游业务服务的运行时直接依赖，禁止引入 CLI/TUI 框架；`../servora/scripts/gomod.{sh,ps1}` 与 `.github/workflows/{ci,release}.yml` 已原生支持发现子目录独立 `go.mod`、执行拓扑构建并在推送 `vX.Y.Z` 时自动打上 `<subpath>/vX.Y.Z` 标签，且允许零仓内依赖的纯叶子子模块（如 `infra/gorm`）。由于 Go 官方 `go install pkg@version` 拒绝目标模块 `go.mod` 含 `replace` 或 `exclude` 指令，`../servora/cmd/sva/go.mod` 须保持零仓内依赖与零 `replace`。
- `../servora` 已发布纯净核心根模块、`servora/wire` 子模块及前端 `@servora/proto-utils`，其推荐工程实践包括 `mise.toml` 锁定系统 CLI、根 `go.mod` `tool` 块锁定代码生成插件、`buf.*.yaml` 分流公开与私有配置 Proto 以及 `CGO_ENABLED=0` / `GOWORK=off` 构建门禁，见[框架架构规范](../../spec/servora/framework/architecture.md)与[Proto 生成规范](../../spec/servora/proto/generation.md)。`plateau` 当前仓库继续保留自身 `just` 编排体系不受影响。
- `20000–20999` 端口段仅属 `plateau` 内部约定，不属于 `servora` 框架对通用业务项目的约束；项目骨架本身不引入额外的自定义拓扑清单 YAML。
- GitHub 上 `github.com/Servora-Kit/sva-layout-monolith` 与 `github.com/Servora-Kit/sva-layout-micro` 两个空模板仓库已创建就绪。

## Requirements

### R1. 两套默认全栈、零重型绑定、仅含根级薄 `justfile` 的官方布局模板仓库
- 在 `github.com/Servora-Kit/` 下独立维护 `sva-layout-monolith`（后端目录平铺于项目根 + 根级独立 `web/` 目录）与 `sva-layout-micro`（根级共享契约 + `app/<service>/{service,web}`）两个官方布局仓库。
- 默认全栈且不绑定任何重型基础设施或第三方前端 UI 组件库：后端仅依赖纯净 `servora` 核心根模块与 `servora/wire`，只保留标准服务端入口（不含业务 CLI 插件示例）；前端提供使用 `@servora/proto-utils` 的极简 Vite + React + TypeScript 单页应用。
- 零 `.gitkeep`、不引入自定义项目拓扑配置文件、不强制端口段体系（常规默认 HTTP `:8000`、gRPC `:9000`、Web `:5173`）；**彻底剃掉 `just/*.just` 多文件子模块与服务子 `justfile`**，仅在仓库根目录保留唯一 1 个约 25 行的极简可选薄 `justfile`（单行包装 `sva` 与原生 `go`/`pnpm` 快捷入口，便于团队挂载自定义命令；删掉该 `justfile` 后依靠 `sva` + `go` + `pnpm` 仍可完整闭环）。
- 保留 `mise.toml`、`prek.toml`、`buf.*.yaml`、独立 GitHub CI 工作流与根 `go.mod` 工具链锁版本实践，内置纯内存并发安全 `TodoList` 后端与极简 React 前端连通示例，无 Docker 与无外部数据库即可独立构建、测试与运行。

### R2. 归属 `servora/cmd/sva`、支持 `go install`、零 `just` 依赖与内部解耦架构
- `sva` 作为 `servora` 核心能力落地于 `../servora/cmd/sva/` 独立纯叶子子模块（`module github.com/Servora-Kit/servora/cmd/sva`），直接支持通过 `go install github.com/Servora-Kit/servora/cmd/sva@latest` 安装（下游业务项目亦可在发布后按需于根 `go.mod` `tool` 块锁版本调用），零污染 `../servora` 根 `go.mod` 并随 `../servora` 统一通过多模块门禁与发版打标。
- `cmd/sva/internal/*` 核心引擎涵盖脚手架、全链路代码生成、标准构建与热重载运行、锁版本升级与分级体检，全部由纯 Go 直接驱动原生工具（`go`、`buf`、`git`），**绝不在底层调用 `just` 脚本**；核心执行包不依赖 Cobra/Charm TUI、不直接读写标准输入输出，所有文件写入均先产出可预览变更计划再原子落盘；v1 不提前对外承诺公共 `pkg/*` Go SDK 包。

### R3. 显式驱动的项目初始化与可选去示例（`sva new`）
- `sva new` 同时提供交互式分步向导与完全等价的单行非交互参数（支持 `--layout monolith|micro`、`--repo <git-url|local-dir>`、`--ref <branch|tag>`、`--module <go-module-path>`、`--dry-run` 与 `-o json|yaml` 输出），拉取官方双布局或自定义模板源，并自动重写 Go Module、`.proto` `go_package`、前端 `@<project>/api` 包名及全部引用。
- 默认保留完整可运行的 `TodoList` 全栈示例；提供 `--clean` 选项（及交互向导开关），开启后确定性清理全部 `todo` 示例文件、对应 `internal/assets/` 与注册项，输出不依赖 `just` 即可直接通过 `sva gen --check`、`sva build`、`go test` 与前端构建的干净骨架。

### R4. 聚焦后端的增量生成、跨平台代码生成与构建、热重载、锁版本升级与分级体检
- **后端增量生成（`sva add`）**：专注后端，不生成或管理前端目录；布局识别纯看代码目录特征（零依赖任何 `just` 文件），同时支持裸敲 `sva add` 及各子命令的渐进式 TUI 向导与等价单行参数。支持在微服务项目中新增 `app/<name>/service` 精简后端服务骨架（不含子 `justfile`）并仅幂等登记根 `buf.yaml`（基于内置干净服务模板，离线可用且兼容 `--clean` 后的空骨架工程；自动扫描现有 `app/*/service/configs/` 已占用端口并顺延推荐不冲突默认端口）；支持按 AIP-191 生成源 `.proto` 模板；支持解析指定 `.proto`（交互模式自动扫描 `proto/` 下含 `service` 定义的 `.proto` 供过滤单选）生成或基于 Go AST 增量补齐 `internal/service` 缺失的 RPC 方法骨架（不覆盖已有手写实现）。
- **跨平台代码生成与标准构建（`sva gen` / `sva build`）**：
  - `sva gen [--proto] [--conf] [--openapi] [--wire] [--fresh] [--check]` 由纯 Go 统一编排公开 Proto（Go + TS）、各服务私有 `internal/conf`、按约定路径自动匹配的 OpenAPI、在 `buf generate` 之后与 `wire` 之前扫描源码中含 `//go:generate` 指令的包执行标准 `go generate`（无指令则零开销跳过，零 ORM 绑定），以及 `go tool wire`，支持空 `proto/` 安全跳过、`--fresh` 清空引导重生成与 `--check`（固定在 `GOWORK=off` 下校验生成产物零漂移与零未跟踪残留）。
  - `sva build [service/path...] [--all] [-o <dir>]` 与 `sva run` 复用同一套服务目标发现与 Go 编译核心，默认在 `CGO_ENABLED=0` 与 `GOWORK=off` 下自动推导 `VERSION`（空 Git 仓回退 `dev`）并注入 `-X main.Version` / `-X main.Name`，将单体或微服务 `./cmd/...` 输出至对应 `./bin/`。
- **编译直跑、多服务并发与热重载（`sva run [service/path...] [--all] [--watch]`）**：切至目标服务根目录先编译本地临时二进制再直跑，配置独立进程组托管 `SIGTERM -> SIGKILL` 清理以杜绝孤儿进程；支持单体直跑及微服务按名称、路径、`--all` 或交互多选并发运行。开启 `--watch` 后防抖合并变更（新保存自动取消过期构建），按影响范围精准路由：单服务源码变更仅重启该服务，根级共享 Go 代码变更基于 `go list` 依赖图仅重启受影响服务，前端与文档变更忽略；先编译 `.next` 临时二进制后原子替换，且 `--watch` 下单服务编译、启动或运行失败不连带终止其余健康进程（旧进程持续响应），非 `--watch` 一次性模式任一服务异常退出则优雅关停全部进程组并返回非零退出码；多服务输出按行带锁加彩色前缀内联输出（不接管全屏 Alternate Screen）。
- **锁版本升级与分级体检（`sva upgrade` / `sva doctor`）**：一键将业务项目 `go.mod` 中 `servora` 根模块、全部已引入的 `servora/*` 独立子模块与 `tool` 块插件（及可选前端 `@servora/proto-utils`）同步对齐至目标版本，交互模式下支持探测可用版本供选择、联动确认前端包同步并预览变更；`sva doctor` 分三级体检：核心必选系统工具（`go`、`git`、`buf`）、代码生成插件（`wire` 与 `go.mod tool` 声明的 `protoc-gen-*`，不对 stdin 型插件传 `--version` 防挂死）以及按需可选工程辅助工具（`just`、`mise`、`prek`、`node`、`pnpm`，仅当存在对应配置文件时提示，未安装不判体检失败）。

### R5. 面向人类终端与 AI Agent 的统一交互与输出契约
- **全命令渐进式 TUI 向导与非交互快退**：在交互终端（TTY）下，`sva new`、`sva add`、`sva gen`、`sva build`、`sva run`、`sva upgrade` 均支持渐进式交互体验（`new`/`add`/`run`/`upgrade` 缺参时通过分步选项框仅追问未显式传入项，全部传齐或 `gen`/`build` 无缺省歧义时零弹窗直跑），向导确认后向 `stderr` 回显等价单行 CLI 命令以便脚本或 AI 复用；自动识别管道/CI、显式 `--non-interactive`、`TERM=dumb` 及主流 AI 编程助手运行环境，非交互环境下严禁阻塞等待键盘输入或输出动画控制符噪音，缺少必填参数时立即返回包含缺失参数列表与修复示例的结构化错误。
- **输出流分离与语义化退出码**：`stdout` 仅输出纯净业务结果（Human 卡片/表格、JSON、YAML），过程日志与向导提示一律写入 `stderr`；全局使用一致的 `0..7` 语义化退出码区分成功、内部错误、参数/校验错误、鉴权拒绝、安全拦截/前置条件不满足、目标不存在、冲突与外部工具/网络不可达。

## Acceptance Criteria

- **AC1（R1 双官方全栈布局无 `just` 闭环）**：在无 Docker 与无外部数据库的本机分别检验 `sva-layout-monolith` 与 `sva-layout-micro`，均满足零 `.gitkeep`、零自定义项目拓扑 yaml、零重型外部依赖、无 `just/*.just` 子模块与子 `justfile` 且仅保留根级 ~25 行薄 `justfile`；临时移除根 `justfile` 后，直接执行 `buf format -d --exit-code`、`sva gen --check`、`sva build`、`GOWORK=off go test -race -count=1 ./...` 与前端 `typecheck && build` 一次通过，保留 `justfile` 时薄包装命令同样通过；启动前后端后可实时增删查改内存 Todo 列表。
- **AC2（R2 `servora/cmd/sva` 纯叶子模块、`go install` 兼容与内部引擎纯度）**：`../servora/cmd/sva/go.mod` 不含仓内 `servora` 运行时依赖且无 `replace`/`exclude` 指令；在 `../servora` 执行 `GOWORK=off just verify-versions && just lint && just build && just test` 全部通过，且在独立临时 `GOBIN` 执行 `go install` 产出可运行的 `sva` 二进制；自动化守卫单测确认核心引擎包（含 `internal/gen`）零引入 Cobra/Charm TUI、零直写 `os.Stdout` 且不调用 `just`，模拟写入冲突时目标目录保持原状无半成品残留。
- **AC3（R3 初始化与 `--clean` 去示例）**：分别以默认模式与 `--clean` 模式执行 `sva new` 创建单体与微服务项目，Go Module、`.proto` 与前端 `@<project>/api` 包名均完整改写；`--clean` 产物不含任何 `todo` 示例文件与注册残留，不依赖 `just` 即可直接通过 `sva gen --check`、`sva build`、`go test` 与前端构建。
- **AC4（R4 后端增量生成、代码生成构建、多服务热重载与升级体检）**：在微服务项目（含 `--clean` 后的工程与无 `justfile` 工程）执行 `sva add service order` 仅生成 `app/order/service` 后端骨架并登记根 `buf.yaml`（无前端文件、无子 `justfile`），端口探测能避让已有服务端口推荐新端口，随后执行 `sva gen && sva build` 编译通过；执行 `sva add proto`、`sva gen` 与 `sva add server` 可生成源 `.proto`、代码产物并增量补齐缺失服务方法而不覆盖手写代码；`sva run` 并发运行多服务时按行输出不串流的彩色前缀日志，在 `--watch` 下修改单服务源码仅重启该服务、修改共享 `api/gen/go` 仅重启依赖服务、引入语法错误或单服务启动失败时旧进程与其余健康服务持续响应，非 `--watch` 模式下任一服务异常退出时整组进程优雅回收无孤儿残留；`sva upgrade` 对齐全部 `servora/*` 模块版本；无 `just` 环境下 `sva doctor` 核心体检通过（退出码 `0`）且准确报告缺失必选工具而不挂死。
- **AC5（R5 人类与 AI 双友好契约）**：交互模式下 `new` / `add` / `run` / `upgrade` 仅补问命令行未传入参数并在确认后向 `stderr` 回显等价单行 CLI 命令；在非 TTY 或 AI 编程助手宿主环境下调用命令且缺少必填参数时，工具零阻塞快速退出并向 `stderr` 输出含 `missing_flags` 与修复示例的结构化错误，退出码为 `2`；正常传参并指定 `-o json` 时，`stdout` 仅含可被标准 JSON 解析器解析的单段数据，无动画控制符或日志混入。

## Out of Scope

- 将 `sva` 拆分为独立 Git 仓库、在 v1 提前对外暴露公共 `cmd/sva/pkg/*` Go SDK 包，或配置 GoReleaser 跨平台预编译二进制发布工作流。
- 自定义项目拓扑清单（`servora.yaml` / `sva.yaml`）、强制端口段编号规则、`sva add web` 前端脚手架生成、`sva mcp` 子命令、在 `sva` 内重复包装 `sva test` / `sva lint` 等通用任务运行器能力、`sva run` 全屏分窗 Alternate Screen Dashboard 模式，以及改造 `plateau` 当前仓库现有的 `just` 体系。
- 业务 gRPC 服务转远程终端命令的代码生成插件与客户端示例（归属后置拓展任务 `12-15-protoc-gen-servora-cli`，官方 Layout 模板不包含该插件示例）。
- 归入 `sva` v2+ 后续演进的能力：Wails / MyGo 桌面 GUI 与 WebUI、数据库/Proto 驱动的四层 `crud` 生成、数据库 `migrate`、配置中心 `config export` 以及单体拆微服务重构辅助（`promote` / `extract`）。
