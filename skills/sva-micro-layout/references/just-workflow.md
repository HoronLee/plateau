# 模块化 Just 与前后端统一开发编排

本文档提供 Servora 多微服务单仓的三层模块化 `just` 完整模板、前后端统一开发命令以及环境变量与跨平台避坑指南。文中 `<project>`、`<domain>`、`<name>` 为通用占位符。

## 目录

1. [三层模块化 Just 架构与 `_gen` / `_build` 去重机制](#1-三层模块化-just-架构与-_gen--_build-去重机制)
2. [全局设置与 Go 微服务编排模板（`settings.just`、`service.just`、`services.just`）](#2-全局设置与-go-微服务编排模板settingsjustservicejustservicesjust)
3. [两类前端 `web/justfile` 与 `webs.just` 聚合模板](#3-两类前端-webjustfile-与-websjust-聚合模板)
4. [根 `justfile` 总入口与 `gen-fresh` / `gen-check` 门禁](#4-根-justfile-总入口与-gen-fresh--gen-check-门禁)
5. [日常统一开发命令速查与四大避坑准则](#5-日常统一开发命令速查与四大避坑准则)

---

## 1. 三层模块化 Just 架构与 `_gen` / `_build` 去重机制

在单根 `go.mod` 多服务单仓中，如果每个服务各自复制整套生成/编译/Lint 脚本，新增一项统一门禁（如强制 `CGO_ENABLED=0` 或接入 `buf.conf.gen.yaml`）就需要同步改 N 个文件。因此将 Just 拆为三层：

```text
<project>/
├── justfile                        # 顶层总入口（挂载 mod service、mod web 及可选基础设施模块）
├── just/
│   ├── settings.just               # 全局选项（dotenv、export、Windows PowerShell 等）
│   ├── service.just                # 全部 Go 微服务共用的生成、编译、运行、清理、Lint 实现
│   ├── services.just               # Go 微服务注册聚合表（mod <svc>）
│   └── webs.just                   # 前端应用注册聚合表（mod <web>）
└── app/
    └── <name>/
        ├── service/justfile        # 服务级薄入口（import ../../../just/service.just + 按需覆盖变量）
        └── web/justfile            # 前端级入口（原生 workspace 过滤模式 vs 独立 lockfile 模式）
```

### `_gen` / `_build` 去重原理

单仓多服务最常见的效率坑是“全仓执行时重复生成公开 Proto”：
- **单服务独立执行**：开发者运行 `just service::<name>::gen` 或进入服务目录运行 `just build` 时，需要先把仓库根公开 `proto/` 生成为 Go 代码（`api-go`），因此单服务的公开目标必须定义为 `gen: api _gen`、`build: gen _build`。
- **全仓聚合执行**：如果根 `just gen` 或 `just build` 直接循环调用每个服务的公开 `gen` / `build`，`buf generate proto` 会被反复跑 N 遍。
- **拆分内部子目标去重**：把仅涉及单服务内部产物的步骤拆进私有目标 `_gen`（`gen-conf openapi wire gen-ent`）与 `_build`（`go build`）。根 `justfile` 编排为：
  - `gen: api service::_gen`（先跑 1 次全仓 `api`，再并发/顺序跑各服务内部 `_gen`）
  - `build: gen service::_build web::build`（先跑 1 次全仓 `gen`，再只编译各服务二进制与前端）

这样既保证单服务命令独立可用，又让全仓 `just gen` / `just build` 只生成一次公开契约。

---

## 2. 全局设置与 Go 微服务编排模板（`settings.just`、`service.just`、`services.just`）

### 2.1 `just/settings.just`

所有 `justfile` 与子模块统一导入该文件，保证选项和跨平台 Shell 行为一致：

```just
set minimum-version := "1.57.0"
set dotenv-load
set dotenv-override
set export
set unstable
set lists
set allow-duplicate-variables

[windows]
set shell := ["powershell.exe", "-NoLogo", "-NoProfile", "-Command"]
```

其中 `set allow-duplicate-variables` 是关键：它允许各服务在 `import "../../../just/service.just"` 之后覆写 `OPENAPI_PROTO_PATHS` 等默认变量，而不触发重复定义报错。

### 2.2 `just/service.just`（自动探测能力的服务共享生命周期）

该模板直接放到仓库 `just/service.just`，**无需修改即可供所有 Go 微服务复用**：

```just
import "settings.just"

COMPONENT_DIR := module_directory()
ROOT_DIR := clean(join(COMPONENT_DIR, "../../.."))
SERVICE_NAME := env("SERVICE_NAME", file_name(parent_directory(COMPONENT_DIR)))
SERVICE_MODULE := "app/" + file_name(parent_directory(COMPONENT_DIR)) + "/service"

VERSION_ENV := env("VERSION", "")
VERSION := if VERSION_ENV != "" { VERSION_ENV } else { `git describe --tags --always --dirty` }
GOVERSION := `go version`
CONF := env("CONF", "./configs/")
BUILD_CGO_ENABLED := env("CGO_ENABLED", "0")
GOFLAGS := env("GOFLAGS", "")
LDFLAGS := env("LDFLAGS", "-X main.Version=" + VERSION + " -X main.Name=" + SERVICE_NAME + ".service")
JUST := just_executable()
ENT_GENERATOR := join(COMPONENT_DIR, "internal/data/generate.go")
CONF_PROTO_DIR := join(COMPONENT_DIR, "internal/conf")
OPENAPI_PROTO_PATHS := ""
CMD_DIR := join(COMPONENT_DIR, "cmd")
SERVER_DIR := join(CMD_DIR, "server")

[unix]
help:
    @"{{ JUST }}" --justfile "{{ join(COMPONENT_DIR, "justfile") }}" --list

[windows]
help:
    @& "{{ JUST }}" --justfile "{{ join(COMPONENT_DIR, "justfile") }}" --list

env:
    @echo "COMPONENT_DIR: {{ COMPONENT_DIR }}"
    @echo "ROOT_DIR: {{ ROOT_DIR }}"
    @echo "SERVICE_MODULE: {{ SERVICE_MODULE }}"
    @echo "SERVICE_NAME: {{ SERVICE_NAME }}"
    @echo "VERSION: {{ VERSION }}"
    @echo "GOVERSION: {{ GOVERSION }}"
    @echo "CONF: {{ CONF }}"

[unix]
_root-api-go:
    @"{{ JUST }}" --justfile "{{ join(ROOT_DIR, "justfile") }}" api-go

[windows]
_root-api-go:
    @& "{{ JUST }}" --justfile "{{ join(ROOT_DIR, "justfile") }}" api-go

api: _root-api-go

[unix]
[working-directory(ROOT_DIR)]
gen-conf:
    @if [ -d "{{ CONF_PROTO_DIR }}" ] && find "{{ CONF_PROTO_DIR }}" -maxdepth 1 -name '*.proto' | grep -q .; then buf generate "{{ SERVICE_MODULE }}/internal/conf" --template buf.conf.gen.yaml -o "{{ SERVICE_MODULE }}/internal/conf"; else echo "No internal/conf protos found for {{ SERVICE_NAME }}, skipping gen-conf"; fi

[windows]
[working-directory(ROOT_DIR)]
gen-conf:
    @if ((Test-Path -LiteralPath "{{ CONF_PROTO_DIR }}" -PathType Container) -and (Get-ChildItem -LiteralPath "{{ CONF_PROTO_DIR }}" -Filter *.proto -File)) { buf generate "{{ SERVICE_MODULE }}/internal/conf" --template buf.conf.gen.yaml -o "{{ SERVICE_MODULE }}/internal/conf" } else { Write-Output "No internal/conf protos found for {{ SERVICE_NAME }}, skipping gen-conf" }

[unix]
[working-directory(ROOT_DIR)]
openapi:
    @if [ -n "{{ OPENAPI_PROTO_PATHS }}" ]; then set --; for p in {{ OPENAPI_PROTO_PATHS }}; do set -- "$@" --path "$p"; done; buf generate --template buf.openapi.gen.yaml "$@" -o "{{ SERVICE_MODULE }}"; else echo "No OPENAPI_PROTO_PATHS declared for {{ SERVICE_NAME }}, skipping openapi"; fi

[windows]
[working-directory(ROOT_DIR)]
openapi:
    @if (-not [string]::IsNullOrWhiteSpace("{{ OPENAPI_PROTO_PATHS }}")) { $args = @(); foreach ($p in ("{{ OPENAPI_PROTO_PATHS }}" -split '\s+')) { if ($p) { $args += @("--path", $p) } }; buf generate --template buf.openapi.gen.yaml @args -o "{{ SERVICE_MODULE }}" } else { Write-Output "No OPENAPI_PROTO_PATHS declared for {{ SERVICE_NAME }}, skipping openapi" }

[working-directory(COMPONENT_DIR)]
wire:
    @{{ if path_exists(SERVER_DIR) { "go tool wire ./cmd/server" } else { "echo No cmd/server directory found for " + SERVICE_NAME + ", skipping wire" } }}

[working-directory(COMPONENT_DIR)]
gen-ent:
    @{{ if path_exists(ENT_GENERATOR) { "go generate ./internal/data" } else { "echo No Ent generator found for " + SERVICE_NAME + ", skipping" } }}

_gen: gen-conf openapi wire gen-ent

gen: api _gen

[unix]
[working-directory(COMPONENT_DIR)]
_build:
    @if [ -d "{{ CMD_DIR }}" ]; then mkdir -p ./bin && CGO_ENABLED="{{ BUILD_CGO_ENABLED }}" go build {{ GOFLAGS }} -ldflags "{{ LDFLAGS }}" -o ./bin/ ./...; else echo "No cmd directory found for {{ SERVICE_NAME }}, skipping build"; fi

[windows]
[working-directory(COMPONENT_DIR)]
_build:
    @if (Test-Path -LiteralPath "{{ CMD_DIR }}" -PathType Container) { New-Item -ItemType Directory -Force -Path ./bin | Out-Null; $env:CGO_ENABLED = "{{ BUILD_CGO_ENABLED }}"; go build {{ GOFLAGS }} -ldflags "{{ LDFLAGS }}" -o ./bin/ ./... } else { Write-Output "No cmd directory found for {{ SERVICE_NAME }}, skipping build" }

build: gen _build

[unix]
[working-directory(COMPONENT_DIR)]
run:
    @mkdir -p ./tmp && go build {{ GOFLAGS }} -ldflags "{{ LDFLAGS }}" -o ./tmp/server ./cmd/server && exec ./tmp/server -conf "{{ CONF }}"

[windows]
[working-directory(COMPONENT_DIR)]
run:
    @New-Item -ItemType Directory -Force -Path ./tmp | Out-Null; go build {{ GOFLAGS }} -ldflags "{{ LDFLAGS }}" -o ./tmp/server.exe ./cmd/server; if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }; & ./tmp/server.exe -conf "{{ CONF }}"

app: build

[unix]
[working-directory(COMPONENT_DIR)]
_clean-files:
    go clean
    rm -f coverage.out openapi.yaml internal/assets/openapi.yaml
    rm -rf bin tmp

[windows]
[working-directory(COMPONENT_DIR)]
_clean-files:
    go clean
    Remove-Item -Force -ErrorAction SilentlyContinue @("coverage.out", "openapi.yaml", "internal/assets/openapi.yaml")
    Remove-Item -Recurse -Force -ErrorAction SilentlyContinue @("bin", "tmp")

clean: _clean-files

[unix]
[working-directory(COMPONENT_DIR)]
lint-go:
    @golangci-lint run ./...

[windows]
[working-directory(COMPONENT_DIR)]
lint-go:
    golangci-lint run ./...
```

自动按需跳过能力说明：
- **`gen-conf`**：检测 `internal/conf/*.proto` 是否存在，无私有配置 proto 时安全跳过；
- **`openapi`**：仅在服务 `justfile` 显式覆写非空 `OPENAPI_PROTO_PATHS` 时生成 `internal/assets/openapi.yaml`；
- **`wire` / `gen-ent`**：分别依据 `cmd/server` 与 `internal/data/generate.go` 存在与否决定执行或跳过；
- **`_build`**：默认 `CGO_ENABLED=0` 将 `cmd/...` 编译至 `./bin/`，自动注入 `main.Version` 与 `main.Name=<svc>.service`。

### 2.3 三种典型 `app/<name>/service/justfile` 写法

因为通用逻辑已沉淀在 `just/service.just`，各服务目录的 `justfile` 保持极简：

**形态 1：纯内部 gRPC / 异步消费服务（无 OpenAPI、无额外 CLI，仅 1 行）**

```just
import "../../../just/service.just"
```

**形态 2：对外 HTTP 服务（声明 `OPENAPI_PROTO_PATHS`，支持空格分隔多个 proto 目录；含 Ent 时可追加 `ent` 别名）**

```just
import "../../../just/service.just"

OPENAPI_PROTO_PATHS := "proto/<project>/<domain>/v1"

ent: gen-ent
```

**形态 3：带配套离线 CLI 的服务（例如 `cmd/keygen`）**

```just
import "../../../just/service.just"

OPENAPI_PROTO_PATHS := "proto/<project>/identity/v1"

ent: gen-ent

[working-directory(COMPONENT_DIR)]
keygen *args:
    @go run {{ GOFLAGS }} ./cmd/keygen -conf "{{ CONF }}" {{ args }}
```

### 2.4 `just/services.just`（后端聚合注册表）

以同时包含内部服务 `audit` 与对外核心服务 `iam` 的仓库为例：

```just
import "settings.just"

mod audit '../app/audit/service/justfile'
mod iam '../app/iam/service/justfile'

REGISTRY_DIR := module_directory()
ROOT_DIR := clean(join(REGISTRY_DIR, ".."))
JUST := just_executable()

_gen: audit::_gen iam::_gen
_build: audit::_build iam::_build

# 单独运行 `just service::gen` 时仅触发一次根 API 生成
gen: _root-api _gen

[unix]
_root-api:
    @"{{ JUST }}" --justfile "{{ join(ROOT_DIR, "justfile") }}" api

[windows]
_root-api:
    @& "{{ JUST }}" --justfile "{{ join(ROOT_DIR, "justfile") }}" api

build: gen _build

lint: audit::lint-go iam::lint-go

clean: audit::clean iam::clean

gen-conf: audit::gen-conf iam::gen-conf
openapi: audit::openapi iam::openapi
wire: audit::wire iam::wire
gen-ent: audit::gen-ent iam::gen-ent
```

新增微服务时，必须把新模块同步注册到 `mod` 以及 `_gen`、`_build`、`lint`、`clean`、`gen-conf`、`openapi`、`wire`、`gen-ent` **全部 8 条聚合目标**，避免 `just wire` 或 `just gen-conf` 遗漏新服务。

---

## 3. 两类前端 `web/justfile` 与 `webs.just` 聚合模板

根据前端是否纳入根 `pnpm-workspace.yaml`，`app/<name>/web/justfile` 采用两种清晰模式。

### 3.1 模式 A：原生 Workspace 前端（纳入根 `pnpm-workspace.yaml` `app/*/web`）

原生前端共享根 `pnpm-lock.yaml`，依赖由根 `just init` 中的 `pnpm install --frozen-lockfile` 统一安装，**不需要在叶节点定义 `install` 目标**。所有命令在 `[working-directory(ROOT_DIR)]` 下通过 `--filter` 精准定位包名：

```just
import "../../../just/settings.just"

COMPONENT_DIR := module_directory()
ROOT_DIR := clean(join(COMPONENT_DIR, "../../.."))
PNPM := env("PNPM", "pnpm")
WEB_PACKAGE := "@<project>/<name>-web"

[unix]
[working-directory(ROOT_DIR)]
dev *args:
    @"{{ PNPM }}" --filter "{{ WEB_PACKAGE }}" run dev {{ args }}

[windows]
[working-directory(ROOT_DIR)]
dev *args:
    @& "{{ PNPM }}" --filter "{{ WEB_PACKAGE }}" run dev {{ args }}

[unix]
[working-directory(ROOT_DIR)]
build:
    @"{{ PNPM }}" --filter "{{ WEB_PACKAGE }}" run build

[windows]
[working-directory(ROOT_DIR)]
build:
    @& "{{ PNPM }}" --filter "{{ WEB_PACKAGE }}" run build

[unix]
[working-directory(ROOT_DIR)]
lint:
    @"{{ PNPM }}" --filter "{{ WEB_PACKAGE }}" run lint
    @"{{ PNPM }}" --filter "{{ WEB_PACKAGE }}" run typecheck

[windows]
[working-directory(ROOT_DIR)]
lint:
    @& "{{ PNPM }}" --filter "{{ WEB_PACKAGE }}" run lint
    @& "{{ PNPM }}" --filter "{{ WEB_PACKAGE }}" run typecheck

[unix]
[working-directory(ROOT_DIR)]
test:
    @"{{ PNPM }}" --filter "{{ WEB_PACKAGE }}" run test

[windows]
[working-directory(ROOT_DIR)]
test:
    @& "{{ PNPM }}" --filter "{{ WEB_PACKAGE }}" run test
```

### 3.2 模式 B：独立 Lockfile 前端（根 `pnpm-workspace.yaml` 中 `!app/<name>/web` 排除）

当仓库引入自带独立构建链与 lockfile 的重型后台模板（如 Vben Admin）时，命令改为在 `[working-directory(COMPONENT_DIR)]` 下直接调用 `pnpm`，并**必须显式提供 `install` 目标**供 `just/webs.just` 与根 `just init` 联动安装依赖：

```just
import "../../../just/settings.just"

COMPONENT_DIR := module_directory()
PNPM := env("PNPM", "pnpm")

[unix]
[working-directory(COMPONENT_DIR)]
install:
    @"{{ PNPM }}" install --frozen-lockfile

[windows]
[working-directory(COMPONENT_DIR)]
install:
    @& "{{ PNPM }}" install --frozen-lockfile

[unix]
[working-directory(COMPONENT_DIR)]
dev *args:
    @"{{ PNPM }}" run dev {{ args }}

[windows]
[working-directory(COMPONENT_DIR)]
dev *args:
    @& "{{ PNPM }}" run dev {{ args }}

[unix]
[working-directory(COMPONENT_DIR)]
build:
    @"{{ PNPM }}" run build

[windows]
[working-directory(COMPONENT_DIR)]
build:
    @& "{{ PNPM }}" run build

lint: _lint check

[unix]
[working-directory(COMPONENT_DIR)]
_lint:
    @"{{ PNPM }}" run lint

[windows]
[working-directory(COMPONENT_DIR)]
_lint:
    @& "{{ PNPM }}" run lint

[unix]
[working-directory(COMPONENT_DIR)]
check:
    @"{{ PNPM }}" run check

[windows]
[working-directory(COMPONENT_DIR)]
check:
    @& "{{ PNPM }}" run check

[unix]
[working-directory(COMPONENT_DIR)]
test:
    @"{{ PNPM }}" run test:unit

[windows]
[working-directory(COMPONENT_DIR)]
test:
    @& "{{ PNPM }}" run test:unit
```

### 3.3 `just/webs.just`（前端聚合注册表）

以同时包含独立前端 `admin` 与原生前端 `console` 的仓库为例：

```just
import "settings.just"

mod admin '../app/admin/web/justfile'
mod console '../app/console/web/justfile'

# 仅聚合独立 lockfile 前端的 install；若全仓暂无独立前端，保留空目标 `install:` 供根 `just init` 安全调用
install: admin::install

build: admin::build console::build

lint: admin::lint console::lint

test: admin::test console::test
```

---

## 4. 根 `justfile` 总入口与 `gen-fresh` / `gen-check` 门禁

仓库根 `justfile` 统一挂载 `mod service`、`mod web`（及按需扩展的 `mod k8s` 等基础设施模块），收拢初始化、全仓生成、生成漂移门禁、构建与测试入口：

```just
import "just/settings.just"

mod service 'just/services.just'
mod web 'just/webs.just'
# 按项目需要扩展基础设施模块，例如：
# mod k8s 'just/k8s.just'

ROOT_DIR := justfile_directory()
JUST := just_executable()
BUF_GO_GEN_TEMPLATE := env("BUF_GO_GEN_TEMPLATE", "buf.go.gen.yaml")
BUF_TS_GEN_TEMPLATE := env("BUF_TS_GEN_TEMPLATE", "buf.typescript.gen.yaml")
BUF_BREAKING_AGAINST := env("BUF_BREAKING_AGAINST", ".git#ref=origin/main")
API_TS_PACKAGE := env("API_TS_PACKAGE", "@<project>/api")
PNPM := env("PNPM", "pnpm")
ENV_FILE := env("ENV_FILE", join(ROOT_DIR, ".env"))
VERSION_ENV := env("VERSION", "")
VERSION := if VERSION_ENV != "" { VERSION_ENV } else { `git describe --tags --always --dirty` }
GOVERSION := `go version`

help:
    @just --list --list-submodules

env:
    @echo "ROOT_DIR: {{ ROOT_DIR }}"
    @echo "VERSION: {{ VERSION }}"
    @echo "GOVERSION: {{ GOVERSION }}"
    @echo "ENV_FILE: {{ ENV_FILE }}"

[unix]
init:
    @mise install
    @prek install
    @"{{ PNPM }}" install --frozen-lockfile
    @"{{ JUST }}" --justfile "{{ join(ROOT_DIR, "justfile") }}" web::install

[windows]
init:
    @mise install
    @prek install
    @& "{{ PNPM }}" install --frozen-lockfile
    @& "{{ JUST }}" --justfile "{{ join(ROOT_DIR, "justfile") }}" web::install

api: api-go api-ts

[working-directory(ROOT_DIR)]
api-go:
    @buf generate proto --template "{{ BUF_GO_GEN_TEMPLATE }}"

[unix]
[working-directory(ROOT_DIR)]
api-ts:
    @buf generate proto --template "{{ BUF_TS_GEN_TEMPLATE }}"

[windows]
[working-directory(ROOT_DIR)]
api-ts:
    @buf generate proto --template "{{ BUF_TS_GEN_TEMPLATE }}"

[unix]
[working-directory(ROOT_DIR)]
api-ts-check:
    @"{{ PNPM }}" --filter {{ API_TS_PACKAGE }} typecheck

[windows]
[working-directory(ROOT_DIR)]
api-ts-check:
    @& "{{ PNPM }}" --filter {{ API_TS_PACKAGE }} typecheck

conf: service::gen-conf
ent: service::gen-ent
openapi: service::openapi
wire: service::wire

gen: api service::_gen

[unix]
[working-directory(ROOT_DIR)]
_gen-go-pb:
    @buf generate proto --template '{"version":"v2","plugins":[{"local":["go","tool","protoc-gen-go"],"out":"api/gen/go","opt":"paths=source_relative"}]}'

[windows]
[working-directory(ROOT_DIR)]
_gen-go-pb:
    @buf generate proto --template '{\"version\":\"v2\",\"plugins\":[{\"local\":[\"go\",\"tool\",\"protoc-gen-go\"],\"out\":\"api/gen/go\",\"opt\":\"paths=source_relative\"}]}'

gen-fresh: gen-clean _gen-go-pb gen

[unix]
[working-directory(ROOT_DIR)]
gen-check:
    #!/usr/bin/env bash
    set -euo pipefail
    GOWORK=off "{{ JUST }}" --justfile "{{ join(ROOT_DIR, "justfile") }}" gen
    paths=(
        'api/gen/go'
        'api/gen/ts'
        ':(glob)**/wire_gen.go'
        ':(glob)app/*/service/internal/conf/gen'
        ':(glob)app/*/service/internal/data/ent'
        ':(glob)app/*/service/**/openapi.yaml'
    )
    status=0
    if ! git diff --exit-code --stat -- "${paths[@]}"; then
        echo "Generated files are out of date (tracked diffs above)." >&2
        status=1
    fi
    untracked=$(git ls-files --others --exclude-standard -- "${paths[@]}")
    if [ -n "$untracked" ]; then
        echo "Untracked generated files detected:" >&2
        printf '%s\n' "$untracked" >&2
        status=1
    fi
    exit "$status"

[script("powershell.exe", "-NoLogo", "-NoProfile", "-Command")]
[windows]
[working-directory(ROOT_DIR)]
gen-check:
    $ErrorActionPreference = "Stop"
    $env:GOWORK = "off"
    & "{{ JUST }}" --justfile "{{ join(ROOT_DIR, "justfile") }}" gen
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
    $paths = @(
        "api/gen/go",
        "api/gen/ts",
        ":(glob)**/wire_gen.go",
        ":(glob)app/*/service/internal/conf/gen",
        ":(glob)app/*/service/internal/data/ent",
        ":(glob)app/*/service/**/openapi.yaml"
    )
    $failed = $false
    git diff --exit-code --stat -- @paths
    if ($LASTEXITCODE -ne 0) {
        Write-Error "Generated files are out of date (tracked diffs above)."
        $failed = $true
    }
    $untracked = git ls-files --others --exclude-standard -- @paths
    if ($untracked) {
        Write-Error ("Untracked generated files detected:`n" + ($untracked -join "`n"))
        $failed = $true
    }
    if ($failed) { exit 1 }

[unix]
_gen-clean-files:
    rm -rf -- "{{ join(ROOT_DIR, "api/gen/go") }}" "{{ join(ROOT_DIR, "api/gen/ts") }}"

[windows]
_gen-clean-files:
    Remove-Item -Recurse -Force -ErrorAction SilentlyContinue @("{{ join(ROOT_DIR, "api/gen/go") }}", "{{ join(ROOT_DIR, "api/gen/ts") }}")

gen-clean: _gen-clean-files

build: gen service::_build web::build

lint: api-ts-check lint-proto lint-go

[working-directory(ROOT_DIR)]
test *args:
    @go test -race -count=1 {{ args }} ./...

[working-directory(ROOT_DIR)]
lint-go *args:
    @golangci-lint run {{ args }} ./...

[working-directory(ROOT_DIR)]
lint-proto *args:
    @buf lint {{ args }}

[working-directory(ROOT_DIR)]
fmt-proto-check *args:
    @buf format -d --exit-code {{ args }}

[working-directory(ROOT_DIR)]
breaking *args:
    @buf breaking proto --exclude-imports --against "{{ BUF_BREAKING_AGAINST }}" {{ args }}

clean: service::clean
```

两项关键门禁设计说明：
1. **为什么 `gen-fresh` 要先跑 `_gen-go-pb`**：当 `gen-clean` 清空整个 `api/gen/go/` 后，若仓内有自研插件或包依赖基础 `.pb.go` 类型，直接运行完整 `buf.go.gen.yaml` 与 `wire`/`ent` 可能因基础类型尚未落盘而编译报错。先用内联最小模板跑一遍 `protoc-gen-go`，再执行 `gen`，即可稳定完成冷启动全量重建。
2. **`gen-check` 的双重隔离检查**：第一重在执行 `just gen` 时显式加 `GOWORK=off`，防止宿主机父目录的临时跨仓 `go.work` 掩盖依赖或生成差异；第二重同时运行 `git diff --exit-code` 与 `git ls-files --others --exclude-standard`，同时拦截“旧生成文件未更新”和“新增生成文件忘记加入版本控制”。若项目额外建有自定义生成目录（例如 `web/packages/<pkg>/src/gen`），同步追加到 `paths` 与 `_gen-clean-files`。

---

## 5. 日常统一开发命令速查与四大避坑准则

### 5.1 前后端统一开发命令速查

| 场景 | 命令 | 说明 |
| --- | --- | --- |
| 首次初始化环境 | `just init` | 安装 `mise` 工具、`prek` 钩子、根 workspace 与独立前端依赖 |
| 查看全部命令与子模块 | `just help` | 列出根命令与 `service::*` / `web::*` 子命令 |
| 全仓代码生成 | `just gen` | 生成 1 次公开 Go/TS API + 全部服务 `conf` / `openapi` / `wire` / `ent` |
| 冷启动清空重建 | `just gen-fresh` | 清空生成目录 -> 先出基础 `.pb.go` -> 全量重生成 |
| 生成产物零漂移门禁 | `just gen-check` | `GOWORK=off` 下重生成并校验零 diff、零未跟踪生成文件 |
| 本地启动单个 Go 服务 | `just service::<name>::run` | 编译 `./cmd/server` 到 `./tmp/server` 并携带 `-conf ./configs/` 启动 |
| 仅刷新单个服务 Wire / Ent | `just service::<name>::wire` / `gen-ent` | 只重生成目标服务，避免全仓等待 |
| 本地启动单个前端开发服务器 | `just web::<name>::dev` | 启动 Vite 等开发服务器（监听该应用端口段 `+2`） |
| 单前端校验与测试 | `just web::<name>::lint` / `test` | 运行对应前端的 Lint、类型检查与单测 |
| 全仓编译与质量门禁 | `just build` / `just lint` / `just test` | 统一校验 Go（默认 `CGO_ENABLED=0` 构建、`-race` 测试）、Proto 与 TS 类型 |

### 5.2 四大实战避坑准则

1. **`set export` 顶层变量名禁止与运行时/工具环境变量撞名**
   - `settings.just` 开启了 `set export`，所有顶层 Just 变量都会自动导出为子进程环境变量（包含 `just test`、`just service::<name>::run`）。
   - 如果直接写 `FGA_API_URL := env("FGA_API_URL", "")`，即使宿主环境没配 `FGA_API_URL`，Just 也会向子进程导出一个**空字符串** `FGA_API_URL=""`，导致服务 YAML 中的 `${FGA_API_URL:http://localhost:8080}` 或测试默认值被空串覆盖；同理，若顶层直接写 `CGO_ENABLED := "0"`，会破坏 `just test` 所需的 `-race` 与测试专用 SQLite CGO 环境。
   - **正确写法**：顶层变量采用带语义前缀或后缀的名称读取（如 `OPENFGA_API_URL := env("FGA_API_URL", "")`、`VERSION_ENV := env("VERSION", "")`、`BUILD_CGO_ENABLED := env("CGO_ENABLED", "0")`），只在真正需要禁用 CGO 的 `_build` 命令内局部传入 `CGO_ENABLED="{{ BUILD_CGO_ENABLED }}"`。

2. **自定义 `ENV_FILE` 嵌套调用子 `just` 必须显式透传 `--dotenv-path`，且 `.env` 不放工具链控制变量**
   - 由于 `settings.just` 同时启用了 `set dotenv-load` 与 `set dotenv-override`，本地 `.env` 仅用于存放业务运行态参数，切勿写入 `GOWORK`、`CGO_ENABLED`、`GOOS`、`GOARCH`、`NODE_ENV`、`CI` 等工具链控制变量，以免静默覆盖命令行临时参数与门禁隔离设置。
   - 嵌套启动子 `"{{ JUST }}"` 进程时，子进程会重新加载仓库默认 `.env` 并覆盖父进程已导出的变量；凡支持通过 `ENV_FILE` 切换环境文件的复合 recipe，在调用子 `just` 时务必显式传入：
     ```just
     [unix]
     apply-env:
         @"{{ JUST }}" --justfile "{{ join(ROOT_DIR, "justfile") }}" --dotenv-path "{{ ENV_FILE }}" target-recipe
     ```

3. **跨平台 recipe 成对声明 `[unix]` 与 `[windows]`**
   - Windows 下通过 `[windows] set shell := ["powershell.exe", ...]` 切换为 PowerShell，执行带引号可执行路径必须加调用符 `&`（如 `@& "{{ PNPM }}" ...`），且环境变量赋值、条件判断与文件删除语法与 bash 不同。
   - 凡包含上述 shell 语法的 recipe 均成对提供 `[unix]` 与 `[windows]` 实现；跨平台路径拼接与文件探测优先复用 Just 内置函数 `join()`、`clean()`、`path_exists()`。

4. **修改任何 `justfile` / `*.just` 后必跑 `just --fmt` 格式校验**
   - 每次改动后运行 `just --fmt --check --unstable --justfile <path>` 校验格式（去掉 `--check` 可自动格式化），确保与 `prek.toml` 中的 `just-fmt` 提交门禁保持一致。
