# Servora CLI（`sva`）v1 与官方双布局模板：技术设计

[产品需求与验收](prd.md) · [实施计划](implement.md) · [脚手架与技术栈调研](research/cli-and-tui.md)

状态：已收敛待审。覆盖 **`../servora/cmd/sva` 纯叶子独立子模块** 与两套独立官方全栈模板仓库（`../sva-layout-monolith`、`../sva-layout-micro`），直接基于当前已发布的 `servora` 核心根模块、`servora/wire` 与 `@servora/proto-utils` 构建，与后置拓展任务 `12-15-protoc-gen-servora-cli` 完全解耦。

## 1. 主仓 `cmd/sva` 纯叶子子模块 + 双官方全栈布局仓架构（R1、R2）

| 仓库 / 模块位置 | Go Module / 远端地址 | 职责与纯度约束 |
| --- | --- | --- |
| `../servora/cmd/sva/` | `github.com/Servora-Kit/servora/cmd/sva`（`servora` 主仓子模块） | 开发者核心 CLI（二进制名 `sva`，`go install github.com/Servora-Kit/servora/cmd/sva@latest`）；**零仓内依赖、零 `replace`/`exclude` 纯叶子子模块**，不污染 `servora` 根 `go.mod`；CLI 层使用 `spf13/cobra` + Charmbracelet v2，内部核心引擎与交互层解耦（v1 不对外暴露 `pkg/*`） |
| `../sva-layout-monolith/` | `git@github.com:Servora-Kit/sva-layout-monolith.git` | 官方默认全栈单体平铺模板仓（根平铺 `cmd/server/`、`configs/`、`internal/`、`proto/`、`api/gen/` + 根级独立 `web/` + 根级 ~25 行可选薄 `justfile`）；仅依赖 `servora` 根模块、`servora/wire` 与 `@servora/proto-utils`，零重型绑定、零 `.gitkeep`、无自定义项目 yaml |
| `../sva-layout-micro/` | `git@github.com:Servora-Kit/sva-layout-micro.git` | 官方默认全栈微服务多应用模板仓（根级共享 `proto/`、`api/gen/` + 根级 ~25 行可选薄 `justfile` + `app/todo/{service,web}/`，彻底剃掉 `just/*.just` 子模块与服务子 `justfile`）；同上，四份 `buf.*.gen.yaml` 与单体 100% 同构，自带独立 CI |

### 为何 `cmd/sva/go.mod` 必须是“零仓内依赖、零 `replace`”纯叶子子模块
1. **保护 `servora` 根模块纯度**：Go 工具链在根模块运行 `./...` 时自动排除含独立 `go.mod` 的子目录，确保 `spf13/cobra`、`charm.land/*/v2`、`fsnotify` 等终端/脚手架依赖绝不进入下游微服务的运行时依赖树。
2. **原生满足 `go install pkg@version`**：Go 官方 `go install github.com/Servora-Kit/servora/cmd/sva@latest` 会将目标 `go.mod` 视为 main module，一旦该 `go.mod` 存在任何 `replace` 或 `exclude` 指令即直接报错拒绝安装。零仓内依赖的纯叶子子模块（与现有 `infra/gorm/go.mod` 同构）完全不需要 `replace` 指令，因而开箱支持 `go install`。
3. **零改动接入 `servora` 多模块流水线**：`../servora/scripts/gomod.{sh,ps1}`、`.github/workflows/ci.yml`（`cmd/**` + `**/go.mod` 过滤器）与 `.github/workflows/release.yml` 均已自动发现并拓扑执行所有子 `go.mod`（且允许纯叶子模块通过 `verify-versions`），发版推送 `vX.Y.Z` 时自动同步打标 `cmd/sva/vX.Y.Z`。

## 2. 官方双布局目录结构、同构配置与工程健壮性（R1；AC1）

### 2.1 精简全栈目录树（零 `.gitkeep`、无 `cmd/cli`、无项目 yaml）

```text
# 1. github.com/Servora-Kit/sva-layout-monolith（默认全栈单体平铺模式）
sva-layout-monolith/
├── .github/workflows/ci.yml                  # 无 Docker 独立 CI：proto/gen-check/build/test/web
├── .gitignore
├── README.md
├── mise.toml                                 # 锁定 buf, just, golangci-lint, prek, node, pnpm
├── prek.toml                                 # pre-commit / pre-push (CGO_ENABLED=0, GOWORK=off, gen-check)
├── justfile                                  # ~25 行极简可选薄入口（包装 sva gen/build/run 与 go test/pnpm，删除后仍完整闭环）
├── go.mod                                    # 含 tool (...) 锁定 protoc-gen-*, wire
├── go.sum
├── pnpm-workspace.yaml                       # packages: ["api/gen", "web"]
├── pnpm-lock.yaml
├── buf.yaml                                  # 双模块：具名公开模块 proto + 无名私有模块 internal/conf
├── buf.lock
├── buf.{go,conf,typescript,openapi}.gen.yaml
├── proto/todo/v1/{todo.proto,errors.proto}   # AIP + servora.errors.v1 最小示例
├── api/gen/{go/,ts/,package.json,tsconfig.json}
├── cmd/
│   └── server/{main.go,wire.go,wire_gen.go}  # bootstrap.NewRuntime + bootstrap.Scan（默认 HTTP :8000, gRPC :9000）
├── configs/bootstrap.yaml                    # 单一配置目录（${ENV:default} 整串占位符，含本地前端 CORS）
├── internal/
│   ├── assets/{assets.go,openapi.yaml}       # //go:embed openapi.yaml
│   ├── conf/{conf.proto,gen/}                # 中文注释最小私有配置示例
│   ├── server/{server.go,http.go,grpc.go}
│   ├── service/{service.go,todo.go}
│   ├── biz/{biz.go,todo.go}                  # 复用 todov1.Todo，定义 TodoRepo 接口
│   └── data/{data.go,todo.go}                # sync.RWMutex + map 纯内存 TodoRepo（零数据库依赖）
└── web/                                      # 根级独立单目录前端（默认 :5173）：极简 React + @servora/proto-utils Todo 页
    ├── package.json
    ├── tsconfig.json
    ├── vite.config.ts
    └── src/
```

```text
# 2. github.com/Servora-Kit/sva-layout-micro（默认全栈微服务多应用模式）
sva-layout-micro/
├── .github/workflows/ci.yml                  # 无 Docker 独立 CI
├── .gitignore
├── README.md
├── mise.toml
├── prek.toml
├── justfile                                  # ~25 行极简可选薄入口（包装 sva gen/build/run 与 go test/pnpm，零 just 子模块）
├── go.mod                                    # 唯一根 Go Module + tool (...)
├── go.sum
├── pnpm-workspace.yaml                       # packages: ["api/gen", "app/*/web"]
├── pnpm-lock.yaml
├── buf.yaml                                  # 具名公开模块 proto + 无名私有模块 app/todo/service/internal/conf
├── buf.lock
├── buf.{go,conf,typescript,openapi}.gen.yaml # 与 monolith 100% 同构
├── proto/app/todo/v1/{todo.proto,errors.proto}
├── api/gen/{go/,ts/,package.json,tsconfig.json}
└── app/
    └── todo/
        ├── service/                          # 同构四层纯内存 Todo 微服务（默认 HTTP :8000, gRPC :9000，无子 justfile）
        │   ├── cmd/server/{main.go,wire.go,wire_gen.go}
        │   ├── configs/bootstrap.yaml
        │   └── internal/{assets,conf,server,service,biz,data}/
        └── web/                              # 极简 React + @servora/proto-utils Todo 页（默认 :5173）
```

### 2.2 四份 `buf.*.gen.yaml` 同构设计与工程健壮性约定

| 配置文件 | `sva-layout-monolith` | `sva-layout-micro` |
| --- | --- | --- |
| `buf.go.gen.yaml` | `out: api/gen/go`（全部插件经 `["go", "tool", "..."]` 调用） | 完全一致 |
| `buf.typescript.gen.yaml` | `out: api/gen/ts`（产入 `@<project>/api`） | 完全一致 |
| `buf.conf.gen.yaml` | `out: gen`（执行 `-o internal/conf`） | 完全一致（执行 `-o app/<svc>/service/internal/conf`） |
| `buf.openapi.gen.yaml` | `out: internal/assets`（由 `sva gen` 对含 `service` 定义的 `proto/` 执行 `-o .`） | 完全一致（由 `sva gen` 按约定匹配 `proto/app/<svc>` 或 `proto/<svc>` 含 `service` 的公开 Proto 执行 `-o app/<svc>/service`） |

- **重逻辑内建于 `sva`，根 `justfile` 退化为 ~25 行薄别名**：`GOWORK=off` 隔离、空 Git 仓 `VERSION` 回退（`dev`）、空 `proto/` 安全跳过及生成漂移校验全部由纯 Go 实现在 `sva gen` / `sva build` / `sva run` 内部（彻底告别 Unix Bash + Windows PowerShell 双写脚本）；两个模板仓根目录仅通过 `SVA := env("SVA", "sva")` 保留极简薄 `justfile` 用于快捷封装 `sva` 与串联 `go test`/`golangci-lint`/`pnpm` 及业务自定义命令，删掉 `justfile` 后项目依然 100% 独立闭环。
- **本地全栈 CORS 与 OpenAPI 内嵌约定**：`configs/bootstrap.yaml` 通过独立顶层 `cors` 配置段（`servora.transport.http.cors.v1.CORS`，经 `bootstrap.Scan` 扫描后传入 `svrhttp.WithCORS`）默认放行本地 Vite 前端 `:5173`；默认示例包含 `internal/assets/{assets.go,openapi.yaml}` 并挂载 `svrhttp.WithAPIDocsData(assets.OpenAPI)`，而在 `sva new --clean` 剥离业务 Proto 后及 `sva add service` 新建空白服务（暂无匹配公开 `service` Proto）时，一并移除/省略 `internal/assets/` 与 `WithAPIDocsData` 调用，`sva gen` 自动跳过对应 OpenAPI 生成，确保零 `.gitkeep`、零占位 `openapi.yaml` 且 `sva build` 直接通过。

## 3. `sva` 七组核心命令、全命令渐进式 TUI 与零配置布局识别（R3、R4、R5；AC3、AC4、AC5）

项目不引入任何自定义拓扑 YAML，且 `sva` 零依赖任何 `just` 文件；布局识别纯靠标准 Go 代码目录特征确定性完成：根存在 `app/` 且（存在 `app/*/service` 或根不存在 `cmd/server/`）视为 `micro` 布局；根存在 `cmd/server/` 与 `internal/` 视为 `monolith` 布局。

### 3.1 全命令渐进式 `huh/v2` TUI 向导与 Flag 1:1 等价机制

- **渐进式补全规则**：在交互终端（TTY）下，凡命令行未显式传入的必填项或高频可选项，自动通过 `charm.land/huh/v2` 分步选项框/输入框补齐；命令行已显式传入的 Flag 直接采纳不再重复提问，参数传齐或 `gen`/`build` 无缺省歧义时零弹窗直跑。
- **等价单行命令回显**：向导确认执行前向 `stderr` 暗色回显一行等价 CLI 命令（如 `→ sva add service order --http-port 8010 --grpc-port 9010`），兼顾日常免背参数与脚本/AI 复用。
- **架构纯度隔离**：端口占用扫描、`.proto` 文件扫描、服务发现、代码生成与可用版本探测均作为纯数据/纯执行函数归属 `internal/{scaffold,gen,proto,runner,upgrade,doctor}`；`huh/v2` 表单装配与等价命令回显归属 `internal/tui` + `internal/cli`，完全满足 `arch_test.go` 核心引擎零 TUI 依赖约束。

| 直接输入的命令 | TTY 下自动弹出的 `huh/v2` 分步交互向导 | 非交互 / AI 宿主行为 |
| --- | --- | --- |
| `sva new` | ① 输入项目名 → ② 单选布局（单体 / 微服务 / 自定义源）→ ③ 输入 Go Module（带默认值）→ ④ 开关：是否保留 Todo 示例 | 缺 `--layout` 或 `[name]` 以退出码 `2` 返回 `missing_flags` |
| `sva add` | ① 单选新增类型：`微服务 (service)`（仅 `micro` 显示）/ `Proto 契约 (proto)` / `RPC 实现骨架 (server)` → 进入对应子向导 | 返回子命令帮助或退出码 `2` |
| `sva add service` | ① 输入服务名（实时校验合法性）→ ② 输入 HTTP / gRPC 端口（扫描现有 `app/*/service/configs/` 已占端口，顺延推荐不冲突默认端口如 `8010` / `9010`） | 缺 `<name>` 返回退出码 `2`；在 `monolith` 返回退出码 `4` |
| `sva add proto` | ①（`micro` 下）单选归属应用或共享域 → ② 输入资源名与版本，实时预览 `proto/.../*.proto` 路径 | 缺 `<path>` 返回退出码 `2` |
| `sva add server` | ① 扫描 `proto/` 下所有含 `service` 定义的 `.proto` 文件，弹出可过滤单选列表 → ②（`micro` 下无法唯一推导时）单选目标微服务 | 缺 `<proto>` 或无法唯一推导服务时返回退出码 `2` 与 `missing_flags` |
| `sva gen` | 默认一键全量生成（零弹窗直跑）；也可显式传 `--proto`/`--conf`/`--openapi`/`--wire`/`--fresh`/`--check` 精准控制 | 与 TTY 行为完全一致，非零漂移或报错快速退出 |
| `sva build` | 默认全量编译所有服务至 `./bin/`（零弹窗直跑）；支持指定服务名/路径、`--all` 或 `-o <dir>` | 与 TTY 行为完全一致，固定 `CGO_ENABLED=0` `GOWORK=off` |
| `sva run` | 单服务工程直接运行；`micro` 多服务工程弹出 `MultiSelect` 勾选目标服务（展示各服务配置端口）+ 开关：是否开启 Watch 热重载 | 单服务直跑；多服务未指定目标或 `--all` 时返回退出码 `2` |
| `sva upgrade` | ① 探测可用版本并单选目标版本（默认置顶最新稳定版）→ ②（检测到 `@servora/proto-utils` 时）开关：是否同步前端包 → ③ 预览变更并确认 | 默认升级至最新稳定版或 `--target` 指定版本，支持 `--dry-run` |

### 3.2 七组核心命令执行契约

1. **`sva new [name]`（显式选择布局 + `--clean` 去示例）**：
   - 支持 `--layout monolith|micro`（默认远端 `https://github.com/Servora-Kit/sva-layout-{monolith,micro}.git`，支持 `--ref <branch|tag>` 默认 `main`）、`--module <go-module-path>`（默认取项目短名）、`--repo <git-url|local-dir>`（本地目录直接拷贝免 clone，远端模板带本地缓存）、`--dry-run` 与 `-o json|yaml`。
   - 重写根 `go.mod` 模块路径、全部 `.go` 导入与 `.proto` `option go_package` 引用、`api/gen/package.json`（`@<project>/api`）及前端 `package.json`/源码导入引用。
   - **`--clean` 确定性剥离**：在内存 `Plan` 中移除 `proto/**/todo/`、`api/gen/{go,ts}/**`、示例 `todo.go`、`todo_test.go`、`internal/assets/` 及对应的 HTTP/gRPC/Wire/OpenAPI/前端示例页引用，保留最小可编译运行的空 HTTP/gRPC `server`（不含 `WithAPIDocsData`）+ `wire` 骨架与极简空白 React 入口，使产物不依赖 `just` 即可直接通过 `sva gen --check`、`sva build`、`go test` 与前端构建。
2. **`sva add {service,proto,server}`（专注后端，不管 `web`）**：
   - `sva add service <name> [--http-port <port>] [--grpc-port <port>]`：仅适用 `micro` 布局（在 `monolith` 布局返回退出码 `4` 前置条件不满足）。采用内置于 `internal/scaffold` 的干净服务骨架模板，在 `app/<name>/service/` 生成精简后端目录（`cmd/server/`、`configs/bootstrap.yaml`、`internal/{conf,server,service,biz,data}/`，不含子 `justfile`，省略 `internal/assets/` 直到存在对应公开 `service` Proto），离线可用且不依赖工程内仍保留 `todo` 示例；未显式传端口时，自动扫描现有 `app/*/service/configs/` 避让已占用端口并顺延分配默认值；仅向根 `buf.yaml`（私有配置模块列表）幂等登记。
   - `sva add proto <path>`：在 `proto/` 下按 AIP-191 规范生成干净源 `.proto` 模板，自动按相对路径推导 `package` 并按根 `go.mod` 模块路径推导 `option go_package`。
   - `sva add server <proto> [--service <name>] [--target <dir>]`：解析指定 `.proto` 中的 Service 与 RPC 定义；在 `monolith` 默认写入 `internal/service/`，在 `micro` 优先取 `--target`/`--service`，缺省时按 `proto/app/<svc>/...` 匹配已有 `app/<svc>/service/internal/service/`（无法唯一确定时交互模式弹出单选、非交互返回退出码 `2` 并提示 `missing_flags: ["--service"]`）。对已存在的目标 Go 文件使用 `go/parser` + `go/ast` 检测已有方法，仅增量追加缺失的 RPC 方法骨架而不覆盖已有手写实现。
3. **`sva gen` 与 `sva build`（纯 Go 跨平台接管原 `just/*.just` 重逻辑）**：
   - `sva gen [--proto] [--conf] [--openapi] [--wire] [--fresh] [--check]`：未传细分开关时依次执行 ① 公开 `proto` Go/TS 生成（`proto/` 下暂无 `.proto` 时安全跳过）；② 单体或各 `app/<svc>/service/internal/conf` 私有配置 Proto 生成；③ OpenAPI 合并生成（`monolith` 在 `proto/` 含 `service` 定义时输出至 `internal/assets/openapi.yaml`，`micro` 按 `proto/app/<svc>` 或 `proto/<svc>` 含 `service` 定义自动输出至 `app/<svc>/service/internal/assets/openapi.yaml`，无匹配则安全跳过）；④ 扫描工程源码（排除 `api/gen`、`vendor`、`node_modules`、`**/gen`）中实际含有 `//go:generate` 指令的 Go 包执行标准 `go generate`（全仓无指令则零开销跳过，零 ORM 绑定）；⑤ 各服务 `go tool wire ./cmd/server`。`--fresh` 先清理生成目录并用内置最小 `protoc-gen-go` 模板引导产出基础 `*.pb.go` 后再全量生成；`--check` 固定在 `GOWORK=off` 下运行完整生成，并对全部生成路径执行 `git diff --exit-code` 与未跟踪文件校验。
   - `sva build [service/path...] [--all] [-o <dir>]`：与 `sva run` 复用同一套服务目标发现与 Go 编译核心，默认固定 `CGO_ENABLED=0` 与 `GOWORK=off`，自动推导 `VERSION`（`git describe --tags --always --dirty`，空 Git 仓安全回退 `dev`）并注入 `-ldflags "-X main.Version=<ver> -X main.Name=<svc>.service"`，将单体或指定/全部微服务 `./cmd/...` 输出至对应 `./bin/`（或 `-o` 指定目录）。
4. **`sva run [service/path...] [--all] [--watch]`**：
   - **目标解析与工作目录**：`monolith` 在项目根编译运行 `./cmd/server`；`micro` 按服务短名、相对路径、`--all` 或 TTY 多选定位 `app/<svc>/service/cmd/server`（`app/` 下仅 1 个服务时自动选中），启动子进程时将 `cmd.Dir` 切至 `app/<svc>/service` 并默认传入 `-conf ./configs`。
   - **编译直跑与进程组生命周期**：编译至 `<service_dir>/tmp/sva-<svc>` 并以独立进程组（`SysProcAttr{Setpgid: true}`）启动直跑（杜绝 `go run` 孙进程孤儿）；收到 `SIGINT`/`SIGTERM` 或执行热替换时向 `-pgid` 发送 `SIGTERM`，等待优雅退出窗口（默认 `5s`，触发 Servora `Runtime.Close` LIFO 关闭链），超时再发 `SIGKILL`。
   - **多服务独立监督与故障隔离**：多个服务由 Supervisor 并发编译与独立托管状态机（`Building` / `Running` / `CompileError` / `Exited`）。`--watch` 开发模式下单服务编译失败、端口冲突或运行退出仅标红记录该服务并等待下次变更自动重拉，不连带终止其余健康服务；非 `--watch` 一次性模式下任一服务异常退出则优雅关停其余进程组并返回非零退出码。
   - **`--watch` 防抖、取消与影响面精准路由**：`fsnotify` 监听源码与 `configs/` 变更（忽略 `.git`/`node_modules`/`dist`/`bin`/`tmp`/`.next`/`*_test.go`/`web/**`/`*.md`），带 `250ms` 防抖窗口并在新事件到来时立即取消进行中的过期 `go build` Context；变更位于 `app/<svc>/service/**` 时仅重编重启 `<svc>`，变更位于根级共享 Go 代码（如 `api/gen/go/**`、根共享包、`go.mod`）时通过 `go list` 反向依赖关系算出受影响的运行中服务子集并精准重启；统一先编译 `.next` 旁路二进制，构建成功后停旧进程并 `os.Rename` 原子替换，编译失败保持旧进程继续响应。
   - **内联彩色前缀日志流**：子进程输出按行缓冲经带互斥锁的 `EventSink` 写往 `stderr`，多服务每行附加固定配色对齐前缀 `[<svc>]` 与轻量状态提示，不抢占全屏 Alternate Screen，保留终端原生滚轮回溯与报错堆栈复制。
5. **`sva upgrade` 与 `sva doctor`**：
   - `sva upgrade [--target vX.Y.Z|latest] [--dry-run] [--web]`：使用 `golang.org/x/mod/modfile` 解析并更新项目根 `go.mod`，将 `github.com/Servora-Kit/servora` 根模块、全部已引入的 `servora/*` 独立子模块与 `tool` 块中 `servora/cmd/*` 插件同步至目标版本，可选同步前端 `@servora/proto-utils`；
   - `sva doctor`：分三级体检——① **核心必选系统工具**（`go`、`git`、`buf`）；② **代码生成插件**（`wire` 与 `go.mod tool` 声明的 `protoc-gen-*`，不对 stdin 型插件传 `--version` 防挂死）；③ **按需可选工程辅助工具**（`just`、`mise`、`prek`、`node`、`pnpm`，仅当工程存在对应配置文件时展示状态提示，未安装不判核心体检失败）。

## 4. `servora/cmd/sva` 内部结构、技术栈与 Agent-DX 契约（R2、R5；AC2、AC5）

```text
servora/cmd/sva/                        # module github.com/Servora-Kit/servora/cmd/sva（纯叶子子模块）
├── go.mod                              # 严禁含 replace / exclude 与仓内 servora 依赖，确保 go install @latest 原生可用
├── go.sum
├── main.go                             # CLI 薄入口：无 init() Cobra 工厂树 + charm.land/fang/v2 + 退出码映射
├── arch_test.go                        # 架构守卫单测：go.mod 纯叶子/零 replace 校验 + internal 引擎零 TUI/stdout 校验
└── internal/
    ├── cli/                            # Cobra 七组命令装配（new, add, gen, build, run, upgrade, doctor）与全局 Flag
    ├── scaffold/                       # Plan -> Apply 原子引擎：拉取/缓存 Layout、改名、--clean、端口扫描与内嵌干净单服务骨架 add service
    ├── gen/                            # 纯 Go 跨平台代码生成引擎：公开 Proto Go/TS、私有 conf、约定式 OpenAPI、wire、--fresh 与 --check 漂移校验
    ├── proto/                          # 生成 AIP-191 源 .proto 模板 + 扫描含 service 文件 + 解析 .proto 经 go/ast 增量补齐 internal/service 方法骨架
    ├── runner/                         # 共享服务目标发现与 Go 编译核心（供 sva build 与 sva run 复用）+ 进程组直跑 + fsnotify 防抖 + 影响面路由 + .next 热替换
    ├── upgrade/                        # 可用版本探测 + 对齐升级 go.mod 中 servora 根模块、全部已引入 servora/* 子模块、tool 插件与可选前端包
    ├── doctor/                         # 三级体检：核心必选（go/git/buf）+ 生成插件（wire/protoc-gen-* 防挂死）+ 按需可选（just/mise/prek/node/pnpm）
    ├── agent/                          # 借鉴 mclucy/lucy 的 AI Agent 宿主环境变量与 TTY 探针
    ├── workspacewrite/                 # 工作区互斥锁、内容哈希校验与原子写盘/冲突回滚事务
    ├── tui/                            # charm.land/{huh,bubbletea,bubbles,lipgloss}/v2 分步向导、内联状态栏与摘要卡片
    └── output/                         # Human 卡片/表格 vs -o json|yaml（仅写 stdout）；charm.land/log/v2 固定写 stderr；0..7 退出码
```

- **自动化架构守卫（`arch_test.go`）**：
  1. `modfile.Parse` 校验 `cmd/sva/go.mod` 满足 `len(Replace) == 0`、`len(Exclude) == 0` 且不 `require` `github.com/Servora-Kit/servora` 或其任何子模块，永久守住 `go install` 与纯叶子约束；
  2. `go/parser` 遍历 `internal/{scaffold,gen,proto,runner,upgrade,doctor}` 所有非测试 `.go` 文件，断言零导入 `github.com/spf13/*` 与 `charm.land/*`，且零引用 `os.Stdout` / `os.Stdin`（并禁止核心引擎调用 `just`）。
- **三层自动非交互降级**：命中 ① `--non-interactive` / `CI=true` / `TERM=dumb`、② AI Agent 环境变量（`ANTIGRAVITY_AGENT`、`CLAUDECODE`、`CODEX_SANDBOX`、`CURSOR_AGENT`、`AIDER`）、③ `!term.IsTerminal(stdin/stdout)` 任一条件时，自动禁用 `huh`/`bubbletea` 交互与 ANSI 动画帧；缺参时 10ms 内以退出码 `2` 向 `stderr` 输出含 `missing_flags` 与修复示例的 JSON 错误信封。
- **全局统一语义化退出码**：`0` 成功（含 `--dry-run`）；`1` 内部错误；`2` 参数缺失或校验失败；`3` 鉴权/访问拒绝；`4` 安全拦截或前置条件不满足；`5` 目标不存在；`6` 已存在冲突；`7` 外部工具或网络不可达/超时。
