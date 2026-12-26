# 从 1 到 N：在已有微服务项目中新增一个应用

本文档适用于已经按 `sva-micro-layout` 搭建好骨架、且仓内已有至少一个微服务的项目，指导如何零遗漏地新增一个业务应用 `app/<name>/`。文中 `<project>`、`<name>`、`<domain>` 为通用占位符。

## 目录

1. [前置决策：根据应用形态确定要建哪些目录](#1-前置决策根据应用形态确定要建哪些目录)
2. [七步标准落地工序](#2-七步标准落地工序)
3. [常见遗漏自检清单](#3-常见遗漏自检清单)

---

## 1. 前置决策：根据应用形态确定要建哪些目录

动手前先确认新应用属于以下 4 种形态中的哪一种，避免建出多余的空壳目录或无效配置：

| 应用形态 | `proto/` 公开契约 | `internal/conf/` 与 `buf.yaml` | `internal/assets/` 与 `OPENAPI_PROTO_PATHS` | `app/<name>/service/` | `app/<name>/web/` |
| --- | --- | --- | --- | --- | --- |
| **对外 HTTP + gRPC 后端** | 需要 | 仅当有服务私有配置时创建 | 需要（嵌入 `openapi.yaml`） | 需要 | 不建 |
| **纯内部 gRPC / 异步消费后端** | 需要（纯内部 RPC） | 仅当有服务私有配置时创建 | **不建**，跳过 OpenAPI | 需要 | 不建 |
| **前后端成对应用** | 需要 | 按需 | 对外 HTTP 时需要 | 需要 | 需要 |
| **纯前端应用（如统一控制台）** | 不建（消费已有服务 API） | 不建 | 不建 | 不建 | 需要 |

---

## 2. 七步标准落地工序

### Step 1：分配并登记 10 端口段

1. 查阅仓库根 `AGENTS.md` 中的本地端口分配表，确定新应用归类：
   - **核心/平台服务**：从当前最大正排段 `+10` 取号（例如已有 `20000`、`20010`、`20020`，下一段为 `20030–20039`）。
   - **外围/独立站点应用**：从当前最小倒排段 `-10` 取号（例如 `20990` 已被占用，下一段为 `20980–20989`）。
2. 按固定偏移分配：`+0` HTTP、`+1` gRPC、`+2` Web（不使用的端口标注“预留”，依然占满整段 10 端口，不拆借给其他应用）。
3. 立即将新端口段登记到根 `AGENTS.md`，防止后续新增服务撞号。

### Step 2：定义公开领域 Proto 契约（如含后端）

- 在 `proto/<project>/<domain>/v1/` 下创建资源契约文件（遵循 AIP-191 单包多 `service` 与简洁资源文件名，不带 `_service` 后缀，如 `notification.proto`）。
- 同一领域 `service` 同时承载 gRPC 定义与 `google.api.http` 注解；通用 CRUD 与安全注解直接 import `buf.build/servora/servora`。
- 严禁在 `app/<name>/service/` 内创建公开 `api/` 目录。
- **带连字符应用名映射约定**：若应用名含连字符（如 `webhook-worker`），应用目录名（`app/webhook-worker/`）、部署资源名与 Just 模块名保留连字符 `webhook-worker`；Proto 目录与 `package` 名改为下划线 `webhook_worker`（如 `proto/<project>/webhook_worker/v1/`）；显式 Go 包名去掉连字符 `webhookworker`。

### Step 3：按需创建服务私有配置 Proto（关键分支）

先判断新服务是否仅使用 Servora 标准配置（如 `server`、`database`、`client`、`obs`、`registry`、`nats`、`redis` 等）：

- **情况 A：无服务私有配置**
  - **不要**创建 `app/<name>/service/internal/conf/` 目录；
  - **不要**修改根 `buf.yaml`；
  - 共享 `just/service.just` 会自动检测到不存在 `.proto` 文件并安全跳过 `gen-conf`。

- **情况 B：需要服务专有运行时配置**（例如定制第三方回调地址、重试策略、发件人默认值等）
  1. 创建 `app/<name>/service/internal/conf/<name_snake>.proto`（若应用名带连字符，此处 `.proto` 文件名与 `package` 段均使用下划线 `<name_snake>`），规范与标准头部示例如下：
     - 包名固定为 `package <project>.internal.<name_snake>.conf;`；
     - `option go_package = "github.com/<org>/<project>/app/<name>/service/internal/conf/gen;conf";`；
     - 显式导入 `buf/validate/validate.proto` 与 `servora/conf/v1/annotations.proto`，顶层配置消息标记 `option (servora.conf.v1.section) = true;`，默认值使用 `(servora.conf.v1.field) = {default: "..."}`；
     - 所有配置消息和字段使用清晰的中文注释，方便后续运维与阅读。

     ```protobuf
     syntax = "proto3";

     package <project>.internal.<name_snake>.conf;

     import "buf/validate/validate.proto";
     import "servora/conf/v1/annotations.proto";

     option go_package = "github.com/<org>/<project>/app/<name>/service/internal/conf/gen;conf";

     // <Name> 配置 <name> 服务专有运行时参数。
     message <Name> {
       option (servora.conf.v1.section) = true;

       // 示例配置项（所有配置字段均使用中文注释）。
       optional string default_sender = 1 [
         (servora.conf.v1.field) = {default: "noreply@example.local"},
         (buf.validate.field).string.min_len = 1
       ];
     }
     ```
  2. **必须在根 `buf.yaml` 的 `modules:` 列表下显式追加无名模块路径**（Buf v2 不支持 `app/*/service/internal/conf` 通配符，漏加会导致 `buf lint` 遗漏及模块识别失败）：
     ```yaml
     modules:
       - path: proto
         name: buf.build/<org>/<project>
         ...
       - path: app/<existing>/service/internal/conf
       - path: app/<name>/service/internal/conf
     ```

### Step 4：搭建 `app/<name>/service/` 最小骨架（如含后端）

1. **单一运行时配置目录 `configs/`**：
   - 创建 `configs/bootstrap.yaml`，监听分配段的 `+0`（HTTP）与 `+1`（gRPC）端口；按需启用服务发现（如 `registry.k8s.enable: true`），下游 gRPC 默认使用 `discovery:///<target>.service`；按需配置 `api_docs.base_path: /docs/<name>`（对外 HTTP 服务）与 `obs` 可观测性配置。
   - 如有私有配置或独立组件配置，拆分为同级 `configs/<name>.yaml`、`configs/<component>.yaml`。
   - 所有环境差异使用 `${ENV_VAR:default}` 整串占位符，切勿把路径后缀留在 `${...}` 外部，且不在字符串数组中使用可解析为 `bool`/`int` 的默认值占位符。

2. **按需创建 `internal/assets/assets.go`**：
   - **对外暴露 HTTP 文档的服务**：创建 `internal/assets/assets.go`：
     ```go
     package assets

     import _ "embed"

     // OpenAPI embeds the generated OpenAPI specification for <name>.service.
     //
     //go:embed openapi.yaml
     var OpenAPI []byte
     ```
     并在 `internal/server/http.go` 中通过 `svrhttp.WithAPIDocsData(assets.OpenAPI)` 挂载。
   - **纯内部服务**：不建 `internal/assets/` 目录。

3. **搭建标准分层与启动入口**：
   - `internal/server/`：`server.go`（仅 `ProviderSet`）、按需 `http.go` / `grpc.go`（仅装配 transport、探针、中间件与路由注册）；
   - `internal/service/`：`service.go`（仅 `ProviderSet`）+ 领域适配文件；
   - `internal/biz/`：`biz.go`（仅 `ProviderSet`）+ 领域用例与 Repo 接口；
   - `internal/data/`：`data.go`（`ProviderSet`、`Data` 与共享驱动/连接初始化）+ 仓储实现 `<resource>_repo.go`（若使用 Ent，再建 `schema/` 与 `generate.go`；无数据库的服务不建 `schema/`、`ent/` 和 `generate.go`，`just/service.just` 会自动跳过 `gen-ent`）；
   - `cmd/server/`：`main.go`、`wire.go`、`config_test.go`。
   *(各层文件详细写法与代码顺序参见 `sva-svc-layout`。)*

4. **创建服务级 `app/<name>/service/justfile`**：
   - 纯内部服务（无需 OpenAPI、无额外 CLI）仅需一行：
     ```just
     import "../../../just/service.just"
     ```
   - 对外 HTTP 服务额外覆写 `OPENAPI_PROTO_PATHS`（支持空格分隔多个路径）：
     ```just
     import "../../../just/service.just"

     OPENAPI_PROTO_PATHS := "proto/<project>/<domain>/v1"
     ```
   （若服务包含 `cmd/keygen` 等配套离线 CLI，按 [`references/just-workflow.md`](just-workflow.md) 追加子命令 recipe。）

### Step 5：搭建 `app/<name>/web/`（如含前端）

1. 在 `app/<name>/web/` 初始化前端工程，`package.json` 命名遵循 `@<project>/<name>-web`：
   - 开发服务器与预览端口固定为分配段的 `+2`；
   - 依赖 `"@<project>/api": "workspace:*"` 与 `"@servora/proto-utils"`；
   - 提供标准 scripts：`dev`、`build`、`lint`（及 `typecheck`）、`test`。
2. 确认 workspace 归属：
   - 原生前端自动匹配根 `pnpm-workspace.yaml` 中的 `app/*/web`，在仓库根运行 `pnpm install` 更新根 `pnpm-lock.yaml`；
   - 若为自带独立 lockfile 的第三方重型后台模板，在根 `pnpm-workspace.yaml` 添加 `!app/<name>/web`，并在前端目录独立维护 lockfile。
3. 创建 `app/<name>/web/justfile`（按 [`references/just-workflow.md`](just-workflow.md) 选用“原生 Workspace 前端”或“独立 Lockfile 前端”模板，提供 `dev`/`build`/`lint`/`test`，独立前端额外提供 `install`）。

### Step 6：注册到 Just 聚合表与部署编排

1. **后端注册（`just/services.just`）**：
   - 添加模块声明：`mod <name> '../app/<name>/service/justfile'`；
   - 将 `<name>` 追加到**所有 8 条聚合 recipe**：`_gen`、`_build`、`lint`、`clean`、`gen-conf`、`openapi`、`wire`、`gen-ent`（对应 `<name>::_gen`、`<name>::_build`、`<name>::lint-go` 等）。
2. **前端注册（`just/webs.just`，如有前端）**：
   - 添加模块声明：`mod <name> '../app/<name>/web/justfile'`；
   - 将 `<name>::build`、`<name>::lint`、`<name>::test` 追加到对应聚合行；若为独立 lockfile 前端，额外追加 `<name>::install` 到 `install` 行。
3. **部署与网关编排（`deploy/`）**：
   - Go 后端**无需新建 Dockerfile**，直接复用 `deploy/docker/go-service.Dockerfile` 并传 `--build-arg SERVICE=<name>`；
   - 在 `deploy/k8s/apps/`（或项目对应的编排目录）新增 Deployment/Service/ConfigMap 清单，按需补充边缘网关路由（确保不向公网暴露 `/healthz`、`/readyz`、`/metrics`）以及本地开发编排（如 `Tiltfile`）与外部 `*_PUBLIC_ORIGIN`。

### Step 7：代码生成与 `GOWORK=off` 独立门禁验收

按以下顺序跑完闭环校验（注意不要只依赖本机父级 `go.work` 联调结果）：

```bash
# 1. 生成公开 Go/TS API、服务私有 conf、OpenAPI、Wire 与 Ent
just gen

# 2. 校验修改过的 justfile 格式
just --fmt --check --unstable --justfile just/services.just
just --fmt --check --unstable --justfile app/<name>/service/justfile

# 3. 独立模块 + 无 CGO 生产构建门禁
GOWORK=off CGO_ENABLED=0 go build ./...

# 4. 新服务竞态测试（含 cmd/server 配置扫描测试）
GOWORK=off go test -race -count=1 ./app/<name>/service/...

# 5. 全仓生成产物零漂移与 Lint 门禁
just gen-check
just lint
```

如果包含前端，额外执行 `just web::<name>::lint`、`just web::<name>::test` 与 `just web::<name>::build`。

---

## 3. 常见遗漏自检清单

- [ ] 新端口段已在根 `AGENTS.md` 登记，未与任何已有服务冲突，且 `configs/bootstrap.yaml` 与前端 dev 端口完全对齐。
- [ ] 有 `internal/conf/*.proto` 时，根 `buf.yaml` 的 `modules:` 已显式新增 `- path: app/<name>/service/internal/conf`，且配置字段均有中文注释。
- [ ] 无私有配置的服务未建空 `internal/conf/` 目录，也未在 `buf.yaml` 留下无效路径。
- [ ] 对外 HTTP 服务已在 `app/<name>/service/justfile` 声明 `OPENAPI_PROTO_PATHS`，且存在 `internal/assets/assets.go`；纯内部服务两者皆省略。
- [ ] `just/services.just` 中的 `mod` 与 8 条聚合 recipe 全部完成登记（不只加了 `_build` 而漏掉 `wire` / `gen-conf` / `openapi`）。
- [ ] 未在 `app/<name>/service/` 内新建子 `go.mod`、公开 `api/` 目录或重复的 `Dockerfile`。
- [ ] `GOWORK=off CGO_ENABLED=0 go build ./...`、`just gen-check` 与 `just lint` 全部实跑通过。
