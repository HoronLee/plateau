# 脚手架与 CLI / TUI 技术栈调研记录

[产品需求与验收](../prd.md) · [技术设计](../design.md)

本文归档对本地 `go-wind-toolkit`、GoFrame `gf`、Go-Kratos `kratos-layout`、`mclucy/lucy` 与 Charmbracelet v2 的调研结论，支撑 `sva` CLI v1 与双官方布局模板的设计决策。

## 1. 三大 Go 脚手架生态对比：`go-wind-toolkit` vs GoFrame `gf` vs Go-Kratos

| 参考对象 | 值得吸收的核心优势 | 需要规避的短板 |
| --- | --- | --- |
| **`go-wind-toolkit` (`gow`)**<br>(`/Users/horonlee/projects/go/tx7do/go-wind-toolkit`) | 1. 将核心逻辑抽离至 `gowind/pkg/` 供 CLI 与 Wails 桌面端共用；<br>2. `gow new --template <local-dir\|git-url>` 支持本地目录免 clone 与模块名自动重写；<br>3. `gow run --watch` 采用编译二进制直跑 + `fsnotify` 防抖 + 影响面精准重启 + `.next` 原子替换 + 编译失败保留旧进程；<br>4. `gow doctor` 不对 stdin 型 `protoc-gen-*` 传入 `--version` 防挂死。 | 1. `run`/`build`/`doctor` 滞留 `internal/` 并强绑定 Cobra 全局变量，导致桌面端被迫另起无头 CLI；<br>2. `pkg/` 内直接写 `fmt.Printf` 污染 `stdout`；<br>3. 缺少 `biz` 层且依赖全局 `$GOBIN` 查找插件；<br>4. 仍依赖已归档停更的 `AlecAivazis/survey/v2`。 |
| **GoFrame `gf` CLI** | 1. `gf init` 单仓与多服双拓扑同源初始化；<br>2. `gf up` 一键对齐升级框架依赖版本；<br>3. 其 `hack/config.yaml` 是完全可选的，仅在连库 `gf gen dao` 时缓存 DB 参数，并不作为项目拓扑或端口清单。 | 强绑定 GoFrame 自身 ORM 与服务框架约定，缺乏以 Protobuf / AIP 为单一契约源的跨语言生态。 |
| **Go-Kratos (`kratos-layout`)** | 1. 官方维护独立 Git 模板仓，自身可直接编译与跑 CI；<br>2. 完全无项目级 yaml 配置文件，新建微服务子模块只需剥离根工程外层文件；<br>3. `kratos proto add/server` 快速生成 `.proto` 与 `internal/service` 方法骨架。 | 未提供独立官方微服务大仓布局，缺少根级 `buf.yaml`、`api/gen` 与前端 workspace 编排；依赖全局 `go install` 易导致插件版本漂移。 |

## 2. `mclucy/lucy` 拆解与 CLI / TUI 选型

### 2.1 `github.com/mclucy/lucy` 真实技术栈
`mclucy/lucy`（Apache-2.0）采用 **`spf13/cobra` + Charm 核心渲染层（`bubbletea` + `lipgloss`）+ 轻量自研终端胶水**：
- **`internal/agent`**：检测 AI Coding Agent 宿主环境变量，无需额外 MCP Server 即可让 Agent 通过 Shell 稳定驱动 CLI（必借）。
- **`terminal`（`terminal.Data`）**：用 `lipgloss` 渲染固定列宽品牌徽标与键值摘要卡片，数据与 JSON/YAML 输出解耦（必借）。
- **`internal/workspacewrite`**：互斥锁、内容哈希识别与原子写盘事务（必借）。
- **不照搬之处**：表单与 Help 模板直接采用 Charm 官方 **`charm.land/huh/v2`** 与 **`charm.land/fang/v2`**。

### 2.2 最终技术栈选定
> 排雷：`AlecAivazis/survey` 已于 2024 年 4 月归档停更，严禁选用。

- **CLI 路由**：`spf13/cobra` + `spf13/pflag`（无 `init()` 工厂函数模式）+ `charm.land/fang/v2`（主题化 Help/Error、Manpage、自动补全），100% 支持 `CGO_ENABLED=0`。
- **TUI 交互与排版**：Charmbracelet v2（`charm.land/{huh,bubbletea,bubbles,lipgloss,log}/v2`），显式控制 `io.Reader`/`io.Writer` 彻底解决管道下终端探测锁死问题，兼顾 `huh/v2` 分步联动向导与 `bubbletea/v2` 内联不刷屏状态栏。
