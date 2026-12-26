# 从 0 到 1 初始化 Servora 多微服务仓库

本文档指导如何从空目录搭建符合 `sva-micro-layout` 规范的单根 `go.mod` 多微服务工程骨架。文中 `<org>`、`<project>`、`<first-svc>` 为通用占位符，落盘时替换为真实组织名、项目名与首个核心服务名。

## 目录

1. [初始化工具链与唯一根 `go.mod`](#1-初始化工具链与唯一根-gomod)
2. [配置 Buf v2 多模块与四套根级生成模板](#2-配置-buf-v2-多模块与四套根级生成模板)
3. [初始化前端 Workspace 与 `@<project>/api` 共享契约包](#3-初始化前端-workspace-与-projectapi-共享契约包)
4. [搭建通用容器构建、忽略规则与本地 Git 钩子](#4-搭建通用容器构建忽略规则与本地-git-钩子)
5. [落地首个微服务并完成初始化闭环校验](#5-落地首个微服务并完成初始化闭环校验)

---

## 1. 初始化工具链与唯一根 `go.mod`

### 1.1 用 `mise.toml` 固定 CLI 工具版本

在仓库根目录创建 `mise.toml`，确保本地开发与 CI 使用完全一致的 CLI 版本（Go 版本本身仍由 `go.mod` 唯一声明，不重复写在 `mise.toml`）：

```toml
[tools]
buf = "<version>"
"go:golang.org/x/tools/gopls" = "<version>"
golangci-lint = "<version>"
just = "<version>"
node = "<version>"
pnpm = "<version>"
prek = "<version>"
# 如需 Kubernetes / OpenFGA 等基础设施，按需追加 kubectl、helm、tilt、fga 等
```

### 1.2 初始化根 `go.mod` 并用 `tool` 块统一声明代码生成工具

根 `go.mod` 是仓库内所有微服务、生成 Go API 与顶层共享包的唯一模块。遵循两条版本管理原则：
- `go` 指令声明最低支持版本，不为小补丁频繁抬高；需要标准库安全补丁时用 `toolchain` 固定。
- 所有 `protoc` 插件、`wire`、`ent` 均在 `tool (...)` 块声明，通过 `go tool <name>` 执行，不编写手动下载二进制的脚本。

```go
module github.com/<org>/<project>

go 1.25.0

toolchain go1.25.x

tool (
	entgo.io/ent/cmd/ent
	github.com/Servora-Kit/servora/cmd/protoc-gen-go-errors
	github.com/Servora-Kit/servora/cmd/protoc-gen-redact
	github.com/Servora-Kit/servora/cmd/protoc-gen-servora-audit
	github.com/Servora-Kit/servora/cmd/protoc-gen-servora-authn
	github.com/Servora-Kit/servora/cmd/protoc-gen-servora-authz
	github.com/Servora-Kit/servora/cmd/protoc-gen-servora-conf
	github.com/Servora-Kit/servora/cmd/protoc-gen-servora-crud
	github.com/Servora-Kit/servora/cmd/protoc-gen-typescript-http
	github.com/envoyproxy/protoc-gen-validate
	github.com/go-kratos/kratos/cmd/protoc-gen-go-http/v3
	github.com/google/gnostic/cmd/protoc-gen-openapi
	github.com/google/wire/cmd/wire
	google.golang.org/grpc/cmd/protoc-gen-go-grpc
	google.golang.org/protobuf/cmd/protoc-gen-go
)
```

后续按实际用到的存储与注册中心，引入对应的 `github.com/Servora-Kit/servora` 根模块及独立职责子模块（如 `wire`、`infra/entgo`、`infra/redis`、`registry/k8s` 等）。

---

## 2. 配置 Buf v2 多模块与四套根级生成模板

### 2.1 `buf.yaml`（具名公开模块 + 无名私有配置模块）

公开协议集中在 `proto/`，拥有唯一 BSR 模块名；有私有运行时配置的微服务在 `modules` 中**显式逐条列出**无名模块路径（Buf v2 `modules` 不支持通配符）：

```yaml
version: v2

modules:
  - path: proto
    name: buf.build/<org>/<project>
    lint:
      use:
        - STANDARD
      except:
        # AIP 标准 CRUD 方法直接返回资源本身，而非 XxxResponse
        - RPC_RESPONSE_STANDARD_NAME
        # AIP 标准方法按设计复用资源与请求消息类型
        - RPC_REQUEST_RESPONSE_UNIQUE
  # 仅当服务存在私有运行时配置 proto 时按需追加无名模块：
  # - path: app/<first-svc>/service/internal/conf

deps:
  - buf.build/servora/servora
  - buf.build/googleapis/googleapis
  - buf.build/bufbuild/protovalidate

breaking:
  use:
    - FILE
  ignore_unstable_packages: true

# 默认 lint 规则仅作用于未自定义 lint 块的无名私有配置模块
lint:
  use:
    - STANDARD
  except:
    # 私有配置包名为 <project>.internal.<service>.conf，不与目录路径同名
    - PACKAGE_DIRECTORY_MATCH
    # 内部运行时配置不带版本后缀
    - PACKAGE_VERSION_SUFFIX
```

### 2.2 四套根级生成模板

全部生成模板集中在仓库根目录，统一通过 `go tool` 调用 `go.mod` 中锁定的插件版本：

1. **`buf.go.gen.yaml`**（针对公开 `proto` 模块，`clean: true`，输出至 `api/gen/go`）：
   - 启用 `protoc-gen-go`、`protoc-gen-go-grpc`、`protoc-gen-go-http`、`protoc-gen-go-errors`、`protoc-gen-validate`、`protoc-gen-redact`；
   - 按需启用 Servora 插件：`protoc-gen-servora-authn`、`protoc-gen-servora-authz`、`protoc-gen-servora-audit`、`protoc-gen-servora-crud`、`protoc-gen-servora-conf`；
   - 全部输出 `out: api/gen/go`，统一 `opt: paths=source_relative`（`validate` 与 `redact` 额外附 `lang=go`）。

2. **`buf.conf.gen.yaml`**（针对服务私有 `app/<svc>/service/internal/conf`，`clean: true`，输出相对路径 `gen`）：
   ```yaml
   version: v2

   clean: true

   plugins:
     - local: ["go", "tool", "protoc-gen-go"]
       out: gen
       opt: paths=source_relative
     - local: ["go", "tool", "protoc-gen-validate"]
       out: gen
       opt:
         - paths=source_relative
         - lang=go
     - local: ["go", "tool", "protoc-gen-redact"]
       out: gen
       opt:
         - paths=source_relative
         - lang=go
     - local: ["go", "tool", "protoc-gen-servora-conf"]
       out: gen
       opt: paths=source_relative
   ```
   调用方式：`buf generate app/<svc>/service/internal/conf --template buf.conf.gen.yaml -o app/<svc>/service/internal/conf`。

3. **`buf.typescript.gen.yaml`**（针对公开 `proto` 模块，`clean: true`，输出至 `api/gen/ts`）：
   ```yaml
   version: v2

   clean: true

   plugins:
     - local: ["go", "tool", "protoc-gen-typescript-http"]
       out: api/gen/ts
     - local: ["go", "tool", "protoc-gen-go-errors"]
       out: api/gen/ts
       opt:
         - target=ts
         - paths=source_relative
     - local: ["go", "tool", "protoc-gen-servora-crud"]
       out: api/gen/ts
       opt:
         - target=ts
         - paths=source_relative
   ```

4. **`buf.openapi.gen.yaml`**（仓库唯一 OpenAPI 模板，`clean: false`，按各服务声明的 `OPENAPI_PROTO_PATHS` 过滤生成至服务 `internal/assets/openapi.yaml`）：
   ```yaml
   version: v2
   clean: false
   managed:
     enabled: true
     disable:
       - module: buf.build/googleapis/googleapis
       - module: buf.build/bufbuild/protovalidate
       - module: buf.build/servora/servora
   plugins:
     - local: ["go", "tool", "protoc-gen-openapi"]
       strategy: all
       out: internal/assets
       opt:
         - naming=json
         - depth=2
         - default_response=false
         - enum_type=string
         - output_mode=merged
         - fq_schema_naming=false
   ```

---

## 3. 初始化前端 Workspace 与 `@<project>/api` 共享契约包

### 3.1 `pnpm-workspace.yaml`

在仓库根目录纳管 `api/gen` 与 `app/*/web`（如有项目级前端共享包再纳入 `web/packages/*`；若有采用独立 lockfile 的重型后台模板，用 `!app/<name>/web` 显式排除）：

```yaml
linkWorkspacePackages: true

packages:
  - "api/gen"
  - "app/*/web"
  # 按需启用项目级前端共享包：
  # - "web/packages/*"
  # 按需排除独立 workspace 前端：
  # - "!app/admin/web"
```

### 3.2 `api/gen/package.json` 与 `tsconfig.json`

`api/gen/` 直接通过 wildcard ESM exports 暴露生成产物，不额外构建 `dist/`：

```json
{
  "name": "@<project>/api",
  "private": true,
  "type": "module",
  "sideEffects": false,
  "exports": {
    "./*.errors": {
      "types": "./ts/*.errors.ts",
      "import": "./ts/*.errors.ts"
    },
    "./*.crud": {
      "types": "./ts/*.crud.ts",
      "import": "./ts/*.crud.ts"
    },
    "./*": {
      "types": "./ts/*/index.ts",
      "import": "./ts/*/index.ts"
    }
  },
  "scripts": {
    "typecheck": "tsc --noEmit"
  },
  "dependencies": {
    "@servora/proto-utils": "^0.4.0"
  },
  "devDependencies": {
    "typescript": "^5.8.0"
  }
}
```

`api/gen/tsconfig.json` 设置 `"noEmit": true`、`moduleResolution: "bundler"` 与严格模式，作为 `just api-ts-check` 的校验入口。

---

## 4. 搭建通用容器构建、忽略规则与本地 Git 钩子

### 4.1 通用多阶段 Go 服务 Dockerfile（`deploy/docker/go-service.Dockerfile`）

所有 Go 微服务共用同一份多阶段构建文件，避免重复维护：
- **构建阶段**：基于 `FROM --platform=$BUILDPLATFORM golang:...` 原生架构交叉编译（零 QEMU 开销），要求传入 `ARG SERVICE`，强制 `CGO_ENABLED=0 GOOS="${TARGETOS}" GOARCH="${TARGETARCH}"`，注入 `-ldflags="-s -w -X main.Version=${VERSION} -X main.Name=${SERVICE}.service"`，编译 `./app/${SERVICE}/service/cmd/...` 至 `/out/bin/`。
- **运行阶段**：最小化非 root 运行时镜像（如 Alpine + 固定 UID `10001`），仅拷贝 `/out/bin/` 与 `app/${SERVICE}/service/configs/`，`STOPSIGNAL SIGTERM`，默认入口 `CMD ["/app/bin/server", "-conf", "/app/configs"]`。

前端镜像同理按技术栈在 `deploy/docker/` 下维护复用模板（如 `vite-web.Dockerfile`）。

### 4.2 `.gitignore` 必备条目

必须忽略以下本地状态与构建产物：
- 跨仓临时工作区：`/go.work`、`/go.work.sum`
- 本地配置与密钥：`/.env`、`.env.local`、`*.key`、`*.pem`、`*.crt`、`/app/*/service/configs/secrets/`
- 服务构建与运行产物：`/app/*/service/bin/`、`/app/*/service/tmp/`、`/app/*/service/logs/`、`coverage.out`
- 前端缓存：`node_modules/`、`*.tsbuildinfo`

### 4.3 `prek.toml` 本地钩子门禁

在仓库根创建 `prek.toml`，确保本地提交与推送前自动拦截格式和生成漂移问题：
- **`exclude`**：排除全部自动生成目录（`api/gen/**`、`**/wire_gen.go`、`app/*/service/internal/conf/gen/**`、`app/*/service/internal/data/ent/**`、`**/openapi.yaml`、`**/pnpm-lock.yaml`、`**/node_modules/**`）。
- **`pre-commit`**：通用文件卫生（行尾空白、末尾换行、YAML/JSON/TOML 语法、冲突标记、私钥检测）+ `gofmt -l -w` + `buf format -w` + `just --fmt --check --unstable --justfile`。
- **`pre-push`**：全部在 `GOWORK=off` 下运行：
  1. `CGO_ENABLED=0 go build ./...`（保证生产代码无 CGO 依赖，`mattn/go-sqlite3` 仅限 `*_test.go`）
  2. `just lint-go`
  3. `just lint-proto`
  4. `just gen-check`（重新执行 `just gen` 并校验生成目录零 `git diff` 且无未跟踪文件）
- **`commit-msg`**：校验 Conventional Commits 格式。

### 4.4 搭建模块化 `just/` 与根 `justfile`

按 [`references/just-workflow.md`](just-workflow.md) 中的完整模板创建：
- `just/settings.just`（全局选项与跨平台 shell）
- `just/service.just`（所有 Go 服务共享生命周期）
- `just/services.just`（后端服务注册聚合表）
- `just/webs.just`（前端应用注册聚合表）
- 根 `justfile`（挂载 `mod service`、`mod web`，提供 `init`、`api`、`gen`、`gen-check`、`build`、`lint`、`test` 等顶层命令）

---

## 5. 落地首个微服务并完成初始化闭环校验

1. **创建基础目录与根文档**：建立 `proto/`、`api/gen/`、`app/`、`cmd/`、`deploy/docker/`、`just/`、`manifests/`，在仓库根 `AGENTS.md` 中记录端口分配表（为首个核心服务分配 `20000–20009`：`20000` HTTP、`20001` gRPC、`20002` Web）。
2. **创建首个微服务**：参照 `references/add-service.md` 落地 `app/<first-svc>/service/`（及可选 `web/`），注册到 `just/services.just`（与 `just/webs.just`）。
3. **执行初始化与全量独立门禁验收**：
   ```bash
   just init
   just gen
   just --fmt --check --unstable --justfile justfile
   GOWORK=off CGO_ENABLED=0 go build ./...
   GOWORK=off go test -race -count=1 ./...
   just gen-check
   just lint
   ```
   全部命令返回退出码 `0` 后，仓库初始化骨架即告完成。
