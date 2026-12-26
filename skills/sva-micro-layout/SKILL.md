---
name: sva-micro-layout
description: >-
  Servora 单根 go.mod 多微服务单仓（sva-layout-micro）布局、模块化 Just 编排与服务生命周期规范。
  在以下场景立即触发：（1）从零初始化 Servora 多微服务仓库或配置根 go.mod tool、buf 多模块、pnpm-workspace、复用型 Dockerfile、prek 钩子；
  （2）在已有仓库增量新增微服务或前端应用（app/<name>/{service,web,manifests}）；
  （3）规划顶层目录（proto、api、app、cmd、deploy、just、manifests）或判断跨服务共享代码归属（拒绝 pkg/common 大杂烩，区分公开 proto 与服务私有 internal/conf）；
  （4）分配 20000–20999 本地 10 端口段；
  （5）编写或排查三层模块化 justfile（just/{settings,service,services,webs}.just、_gen/_build 去重、gen-check 门禁、set export 变量污染）。
  若任务聚焦单个 Go 服务内部四层代码与文件顺序，配合或改用 sva-svc-layout。
---

# Servora 多微服务工程布局（`sva-micro-layout`）

本技能指导如何以单根 `go.mod` 多服务单仓形态，搭建与扩展基于 Servora 的微服务项目。所有约定都围绕同一个目标：**降低多服务协作与代码生成的同步成本，同时保证每个业务服务独立编译、独立配置与独立部署。**

## 核心架构：单根 `go.mod` 多服务单仓

项目采用**仓库根唯一 `go.mod`** 管理全部 Go 后端服务、生成产物与顶层共享包，不在 `app/<name>/service/` 或生成目录里另建子 `go.mod`。

这样设计的原因：
- **零本地 `replace` 负担**：所有服务直接引用根模块内的 `api/gen/go/...` 与顶层共享包，跨服务同步 Proto 契约和升级 Servora 依赖一次到位，避免多模块版本漂移。
- **部署单元依然完全独立**：虽然共享依赖图，但每个 `app/<name>/service` 拥有独立入口 `cmd/server/`、独立 `configs/`、独立构建目标（默认 `CGO_ENABLED=0`）与独立容器运行实例。
- **跨仓源码联调隔离**：当需要与未发布的上游仓库（如本地 `../servora`）联调时，在共同父目录临时创建不入库的 `go.work`（及父级 `pnpm-workspace.yaml`）；但所有正式构建、Lint、生成校验与 CI 门禁必须在 `GOWORK=off` 下独立通过，联调通过并不等于仓库独立门禁通过。

---

## 顶层核心目录职责

一个标准的 Servora 多微服务仓库顶层由 7 个固定功能目录与根配置文件构成：

```text
<project>/
├── proto/                  # 单一具名 BSR 公开源 Proto 定义（proto/<project>/<domain>/v1/）
├── api/                    # 公开 Proto 生成产物（纯生成，严禁手改）
│   ├── gen/go/             # Go 协议、gRPC/HTTP、错误与注解规则代码
│   ├── gen/ts/             # TypeScript HTTP client、*.errors.ts、*.crud.ts
│   └── gen/package.json    # 共享 TS 契约包（如 @<project>/api）
├── app/                    # 业务应用集合，按应用名划分目录
│   └── <name>/
│       ├── service/        # Go 微服务独立部署单元（按需存在）
│       ├── web/            # 前端应用单元（按需存在）
│       └── manifests/      # 强绑定该单一服务的补充静态资源（罕见按需）
├── cmd/                    # 仓库级 CLI 或自定义代码生成插件（如 protoc-gen-*）
├── deploy/                 # 容器构建模板与编排清单
│   ├── docker/             # 按技术栈复用的框架级多阶段 Dockerfile
│   └── k8s/ (或 compose/)  # 分层部署清单与环境 overlay
├── just/                   # 模块化 Just 共享配置、服务/前端注册表与通用实现
├── manifests/              # 平台级外部模型（如 openfga/）与通用管理脚本（scripts/）
├── go.mod / go.sum         # 唯一根 Go 模块（含 tool 块统一固定 protoc 插件、wire、ent）
├── buf.yaml                # Buf v2 多模块配置（具名公开 proto + 显式无名私有 conf 模块）
├── buf.{go,conf,typescript,openapi}.gen.yaml
├── pnpm-workspace.yaml     # 前端 workspace（纳管 api/gen、app/*/web 等）
├── mise.toml               # 固定 CLI 工具版本单一来源
├── prek.toml               # 本地 Git 钩子（pre-commit / pre-push / commit-msg）
└── justfile                # 仓库级 Just 命令总入口
```

关键目录约束：
1. **`proto/` 与 `api/` 严格分离源定义与生成物**：
   - 全部公开业务契约集中在根 `proto/<project>/<domain>/v1/`，按 AIP-191 采用单包多 `service` 与简洁资源文件名（不带 `_service` 后缀）；gRPC 与 HTTP annotation 写在同一个领域 `service` 内，通用 CRUD、安全注解/错误和通用中间件配置直接依赖 `buf.build/servora/servora`。
   - **严禁**在 `app/<name>/service/` 下保留公开 `api/` 目录。
   - `api/gen/` 仅存放可随时重新生成的产物，不允许手写业务逻辑或 runtime 包装；前端包 `@<project>/api` 使用 wildcard ESM exports 暴露 `ts/`，`tsconfig.json` 配置 `noEmit: true`，消费 `@servora/proto-utils`。
2. **`cmd/` 与 `go.mod` `tool` 块**：
   - 所有 `protoc` 插件（含 Servora 通用插件与仓库自研插件）以及 `wire`、`ent` 全部在根 `go.mod` 的 `tool (...)` 块声明，通过 `go tool <name>` 执行，不再维护手动安装插件的脚本。
3. **`deploy/docker/` 框架级复用**：
   - 不要为每个微服务复制粘贴一份 `Dockerfile`。在 `deploy/docker/` 下按技术栈维护通用多阶段构建文件（例如唯一一份 `go-service.Dockerfile`，通过 `--build-arg SERVICE=<name>` 编译 `./app/${SERVICE}/service/cmd/...` 并拷贝对应 `configs/`），前端按框架复用 `vite-web.Dockerfile` 等模板。
4. **`manifests/` 与 `deploy/` 分工**：
   - `manifests/` 放平台级外部策略模型（如授权模型）与跨环境通用运维脚本；强绑定容器编排的中间件初始化脚本与配置归属 `deploy/`（如 `deploy/k8s/infra/configs/`）。

---

## 顶层共享包准则：按职责命名，拒绝 `pkg/` 大杂烩

**严禁创建 `pkg/`、`common/`、`util/`、`shared/` 这类泛化工具目录。** 泛化目录没有明确的职责准入标准，很快会退化成跨领域依赖的垃圾桶，引发循环依赖并破坏模块可维护性。

遵循三级归属决策：
1. **优先复用上游框架**：通用数据库（`entgo`/`gorm`）、缓存、Redis、NATS/Kafka、OpenFGA、ClickHouse、S3、JWT/Session 等基础设施能力，优先直接按需引入 `github.com/Servora-Kit/servora/{infra,config,registry,security,transport}/*`，不重复造轮子。
2. **单服务专有逻辑留守 `internal/`**：仅被单个微服务使用的代码一律放在 `app/<name>/service/internal/`，绝不为了“以后可能复用”提前上提到顶层。
3. **跨服务共享按明确职责建顶层包**：只有当两个及以上服务确实需要共享项目自研的非业务基础能力时，直接在仓库根目录按**具体技术或平台职责**建立顶层包。例如在典型云平台项目中，按业务演进需求会分别建立：
   - `security/`：项目级身份主体与认证鉴权运行时；
   - `infra/`：项目专属基础设施封装（如多集群客户端、异步任务客户端等）；
   - `transport/`：项目级服务间拨号或协议适配扩展；
   - `web/packages/*`：项目级共享前端工具包；
   - `controller/`：共用根 `go.mod` 的自研 Kubernetes 控制器。

这些目录并非建仓时必须预建的空壳，而是**随真实跨服务需求按职责生长**。

---

## `app/<name>/` 目录构成：`service/` 与 `web/` 该放什么

`app/` 下每个子目录代表一个独立业务应用，可按形态仅包含 `service/`（后端服务）、仅包含 `web/`（纯前端应用，如控制台），或同时包含 `service/` 与 `web/`。

### `app/<name>/service/`（Go 后端单元）

```text
app/<name>/service/
├── cmd/
│   └── server/                 # 启动入口 main.go、wire.go、wire_gen.go、config_test.go
│                               # （若有配套独立 CLI 如密钥生成，可并列增加 cmd/keygen/）
├── configs/                    # 单一运行时配置目录（不再拆 local/ 与 docker/）
│   ├── bootstrap.yaml          # 端口、服务发现、可观测性等基础配置
│   └── <component>.yaml        # 按组件拆分的声明式配置；本地密钥放 configs/secrets/（入 .gitignore）
├── internal/
│   ├── assets/                 # 【按需】对外提供 HTTP 文档的服务：assets.go (//go:embed openapi.yaml) + openapi.yaml
│   ├── conf/                   # 【按需】服务私有运行时配置 <name>.proto，生成至 internal/conf/gen/
│   ├── server/                 # 传输层装配（server.go 仅 ProviderSet + http.go / grpc.go）
│   ├── service/                # 接口适配层（纯协议适配，无业务逻辑）
│   ├── biz/                    # 领域用例层（定义 Usecase 与 Repo 接口，不 import data/Ent）
│   └── data/                   # 持久化与下游客户端层（实现 biz Repo，按需含 schema/、ent/、generate.go）
└── justfile                    # 服务级命令入口（引入 ../../../just/service.just）
```

关键配置与产物规则：
- **单一 `configs/` 目录**：默认值对齐容器/集群内服务 DNS（如 `postgres:5432`、`discovery:///<service>`），环境差异统一通过 `${ENV_VAR:default}` 环境变量覆盖。注意两个 Kratos 配置解析细节：① `config.expand` 做类型转换时会丢弃 `${KEY:DEFAULT}` 花括号外的后缀字符，凡带路径或尾斜杠的配置项必须使用**完整整串占位符**；② YAML 字符串数组元素不得使用默认值为 `bool` 或 `int` 的占位符，避免 `WithResolveActualTypes(true)` 改写标量类型。
- **`internal/conf/` 按需存在**：只有服务存在**无法用 Servora 通用配置表达的私有运行参数**时才建 `internal/conf/<name>.proto`（package `<project>.internal.<name>.conf`，采用中文注释方便维护，经 `buf.conf.gen.yaml` 生成至 `internal/conf/gen/`），利用 Go `internal/` 天然隔绝跨服务依赖，不进入公开 BSR 与 `api/gen/`。无私有配置的服务直接省略该目录。
- **`internal/assets/` 按需存在**：对外暴露 HTTP API 文档的服务，在 `justfile` 声明 `OPENAPI_PROTO_PATHS`，经根唯一 `buf.openapi.gen.yaml` 生成 `internal/assets/openapi.yaml` 并用 `//go:embed` 内嵌挂载；纯内部 gRPC 或异步消费服务不声明该变量，跳过生成且省略 `internal/assets/`。
- `internal/{server,service,biz,data}` 各层文件职责、内部职责子包准入规则与代码排列顺序，配合姊妹技能 **`sva-svc-layout`** 执行。

### `app/<name>/web/`（前端应用单元）

- 存放该应用的前端源码、`package.json`（命名如 `@<project>/<name>-web`）、框架构建配置与 `justfile`。
- **原生前端**：统一由根 `pnpm-workspace.yaml`（`app/*/web`）纳管并共享根 `pnpm-lock.yaml`，直接消费 workspace 内的 `@<project>/api` 与 `@servora/proto-utils`。
- **独立生态前端**：若引入自带独立 monorepo / 构建链的重型后台模板（如 Vben Admin），在根 `pnpm-workspace.yaml` 中显式排除（`!app/<name>/web`），保留自身 lockfile，并通过 `link:` 引用 `@<project>/api`。

### `app/<name>/manifests/`（罕见按需）

仅放置强绑定该单一应用且不适合放入公共 `deploy/` 或根 `manifests/` 的专有静态资产；无需求时不建空目录。

---

## 模块化 Just 前后端统一开发编排

多微服务单仓采用**三层模块化 Just 结构**统一管理所有 Go 服务与前端应用的初始化、代码生成、构建、运行和门禁，避免把重复命令复制到每个子目录：

- **全局选项与共享实现**：`just/settings.just` 统一固定最低版本、`.env` 加载、`set export`、`set allow-duplicate-variables` 与 Windows PowerShell；`just/service.just` 封装所有 Go 服务共用的生成、编译、运行、清理与 Lint 逻辑。
- **按应用类型聚合注册**：`just/services.just`（根挂载为 `mod service`）与 `just/webs.just`（根挂载为 `mod web`）集中注册每个应用的 `justfile`，对外暴露 `just service::<name>::*` 与 `just web::<name>::*`。
- **四项核心约束**（完整模板与排障细节见 [`references/just-workflow.md`](references/just-workflow.md)）：
  1. **`_gen` / `_build` 去重**：单服务 `gen` / `build` 自动前置根 `api`，而根 `just gen`（`api service::_gen`）与 `just build`（`gen service::_build web::build`）调用内部子目标，确保全仓公开 Proto 只生成一次。
  2. **`just/service.just` 按需自动跳过**：自动探测 `internal/conf/*.proto`、`OPENAPI_PROTO_PATHS`、`cmd/server` 与 `internal/data/generate.go`，纯内部服务的 `justfile` 仅需一行 `import "../../../just/service.just"`；对外 HTTP 服务仅覆写 `OPENAPI_PROTO_PATHS`。
  3. **两类 `web/justfile` 模式**：纳入根 `pnpm-workspace.yaml` 的原生前端在 `ROOT_DIR` 下用 `pnpm --filter` 执行且不定义 `install`；排除在外的独立 lockfile 前端在自身目录执行并暴露 `install` 注册进 `just/webs.just`，供根 `just init` 联动安装。
  4. **`set export` 防污染与格式校验**：顶层 Just 变量名避免与业务配置或工具环境变量撞名（例如使用 `BUILD_CGO_ENABLED`、`VERSION_ENV` 读取默认值，不在顶层直接导出 `CGO_ENABLED` 或空串配置项）；自定义 `ENV_FILE` 嵌套调用子 `just` 时显式传 `--dotenv-path "{{ ENV_FILE }}"`；改动任何 `justfile` / `*.just` 后执行 `just --fmt --check --unstable --justfile <path>`。

---

## 本地端口分段约定（`20000–20999`）

本地监听与容器服务端口统一规划在 `20000–20999`（避开常见系统与容器运行时占用端口），每个应用固定分配 **10 个连续端口**：

- `+0`：HTTP 服务端口
- `+1`：gRPC 服务端口
- `+2`：Web 开发与预览共用端口（dev 与 preview 不同时启动）
- `+3～+9`：该应用预留扩展端口

编号方向与防碰撞原则：
- **核心/平台服务正排**：从 `20000` 起由低到高顺排（`20000`、`20010`、`20020`、`20030`...）。
- **外围/独立站点应用倒排**：从 `20990` 起由高到低倒排（`20990`、`20980`...），与核心服务互不挤占。
- **永不重排已有编号**：新增应用只取下一个空闲 10 端口段，并在仓库根 `AGENTS.md` 的端口表中登记；改动公开入口时同步更新对应 `*_PUBLIC_ORIGIN`、Web 端口与网关路由配置。

---

## 按任务场景加载参考文档

根据当前任务阶段，读取对应参考手册以获取完整配置模板、步骤与验证清单：

| 任务场景 | 读取参考文档 | 协同技能 |
| --- | --- | --- |
| **从 0 到 1 初始化**新的 Servora 多微服务仓库（工具链、根 `go.mod`、`buf` 多模块与 4 套生成模板、`pnpm-workspace`、`Dockerfile`、`prek` 钩子与首个服务落地） | [`references/init-workspace.md`](references/init-workspace.md) + [`references/just-workflow.md`](references/just-workflow.md) | 首个服务内部 Go 代码配合 `sva-svc-layout` |
| **模块化 Just 编排与前后端统一开发**（搭建或维护根 `justfile`、`just/{settings,service,services,webs}.just`、两类 `web/justfile`、`gen-check` 零漂移门禁及排查 `set export` 环境变量覆盖） | [`references/just-workflow.md`](references/just-workflow.md) | — |
| **从 1 到 N 新增服务**：在已有至少一个微服务的仓库中增量添加新后端、纯内部服务、前后端应用或纯前端应用 | [`references/add-service.md`](references/add-service.md)（Just 模板参考 [`references/just-workflow.md`](references/just-workflow.md)） | 配合 `sva-svc-layout` 编写四层骨架 |
