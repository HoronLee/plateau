# AGENTS.md - app/

<!-- Parent: ../AGENTS.md -->
<!-- Generated: 2026-03-15 | Updated: 2026-12-12 -->

## 目录概览

`app/` 存放可运行服务，所有 Go 后端都属于仓库根 module；服务目录仍分别承载独立二进制与部署单元。当前包含：

- `app/identity/service/` + `app/identity/web/`：身份认证与账号中心（品牌 **Plateau Account Center**，覆盖账号/会话/OIDC/外部 IdP/AuthZ）
- `app/admin/service/` + `app/admin/web/`：平台管理应用（纯无状态 JWT 控制面，由 Envoy Gateway 托管 OIDC 登录卸载与 `/oauth2/logout`，`AccessService.GetAccess` 执行实时权限校验，独立暴露 `/mcp` 端点，搭配 Vben 管理前端）
- `app/audit/service/`：平台控制面审计服务（NATS JetStream CloudEvents 入站消费、ClickHouse `audit.events` 去重存储与受 Service JWT + OpenFGA 保护的只读 gRPC 查询）
- `app/blog/service/` + `app/blog/web/`：平台博客示例应用（Go service + Nuxt Web；当前暂停功能维护，`just dev` 默认跳过，Kustomize 部署仍默认包含以供展示，本地开发可通过 `just dev -- --blog` 按需启动）
- `app/resourcemanager/service/`：顶层多租户资源目录服务（维护 `Organization -> Project` 层级、项目级 `ServiceAccount`/`ServiceAccountKey` 与多角色 `Actor` 成员关系，HTTP 挂载于单一控制面网关 `api.plateau.localhost` 及云控制台同源路由并校验 `TenantClaims` JWT、gRPC 校验 `ServiceClaims` JWT，通过 Identity `OAuthClientService` 编排底层机器凭据并通过最小权限 `UserService` 富化成员展示资料与同步 OpenFGA 关系元组）
- `app/cloudrun/service/`：Serverless 容器托管与实时排障控制面（维护 PostgreSQL `services` 薄目录索引与多地域 Knative Serving `Service`/`Revision` 实时编排、受管 K8s Secret 零明文托管、K8s 事件聚合与 `user-container` 多实例实时日志流 SSE/gRPC，HTTP `:20050` 校验 `TenantClaims` JWT、gRPC `:20051` 校验 `ServiceClaims` JWT 并通过 OpenFGA `project` 级权限统一授权）
- `app/devops/service/`：云原生 DevOps 控制面（纯无状态、零自建 PostgreSQL / Ent，直接以管理集群 `pdo-*` 命名空间及按需初始化的 `pdoi-*` 构建命名空间内的 `devops.plateau.dev/v1alpha1` `RepoConn`、`Env`、`Application` CRD 与受管 Git 凭据 Secret 为唯一存储真值；HTTP `:20060` 校验 `TenantClaims` JWT 并挂载 Zot OCI Distribution `GET /v2/token` 动态换票端点，gRPC `:20061` 校验 `ServiceClaims` JWT，统一消费 OpenFGA `can_view_devops` / `can_manage_devops` 项目授权）
- `app/console/web/`：租户统一云平台控制台（品牌 **Plateau Cloud Console**，纯 CSR Vite + React 19 + TanStack Router/Query + shadcn/ui，无独立后端 BFF，由 Envoy Gateway `console-oidc-policy` 托管 OIDC 登录卸载并同源转发 `/v1/<service>` 与 `/userinfo`）

各服务目录可包含：

- `service/`：后端（有服务私有运行时配置时在 `internal/conf/` 维护 Proto 并在 `internal/conf/gen/` 生成代码，无私有配置的服务如 `resourcemanager`、`cloudrun` 自动跳过 `gen-conf`；对外暴露 HTTP API 的服务按需在 `internal/assets/openapi.yaml` 维护由仓库根级 `buf.openapi.gen.yaml` 生成的 OpenAPI 产物）
- `web/`：前端（如有）
- `manifests/`：服务专属补充资源（如有）

## 服务结构

共通规范见 [service/backend](../.trellis/spec/service/backend/index.md)：[layout](../.trellis/spec/service/backend/layout.md)、[layers](../.trellis/spec/service/backend/layers.md)、[各层编码](../.trellis/spec/service/backend/coding.md) 与 [Servora CRUD 使用](../.trellis/spec/service/backend/crud.md)。业务特有约定从 [规范总索引](../.trellis/spec/index.md) 进入对应 `<应用>-service`／`<应用>-web`。

后端布局为 `app/{ServiceName}/service/`，标准结构与职责如下：

```text
{ServiceName}/service/         后端（根 Go module 内的独立服务）
├── cmd/                       启动入口，一般包含 server/（identity 额外包含 keygen/）
├── configs/                   单一运行时配置目录（启用 registry.k8s.enable: true 与环境变量占位符）
├── internal/                  业务逻辑（可额外按领域增加子包，如 identity 的 oidc/、authn/、authz/、mail/）
│   ├── assets/                包含根级 buf.openapi.gen.yaml 按 OPENAPI_PROTO_PATHS 生成的 openapi.yaml（纯内部服务跳过）
│   ├── conf/                  服务私有运行时配置 Proto（<service>.proto），生成代码位于 conf/gen/（buf.conf.gen.yaml）
│   ├── server/                http/grpc 等服务层
│   │   ├── server.go          除了 ProviderSet，一般不能有别的方法
│   │   └── http.go|grpc.go    服务具体实现，后续若有 WebSocket、MCP、NATS 的服务端也放这里
│   ├── service/               接口实现层，无任何业务逻辑，不能被 biz 层 import
│   │   ├── service.go         除了 ProviderSet，一般不能有别的方法
│   │   └── xxx.go             某业务的接口适配
│   │                          定义 XxxService 结构体嵌入 xxxv1.UnimplementedXxxServiceServer 实现接口，
│   │                          嵌入 *biz.XxxUsecase 将规范化后的请求交给 biz 层处理
│   ├── biz/                   业务逻辑层，可被 service 层 import，不应 import data 层（不关心存储如何实现）
│   │   ├── biz.go             除了 ProviderSet，一般不能有别的方法
│   │   └── xxx.go             某业务的具体处理逻辑
│   │                          定义 XxxUsecase 结构体表示本领域的具体业务；
│   │                          定义 XxxRepo 接口表示本业务所需要的 data 层方法
│   └── data/                  数据访问层，包含数据库或下游客户端访问逻辑，可以 import biz 层
│       ├── data.go            除了 ProviderSet，有且仅有 NewData 相关初始化逻辑
│       ├── xxx.go             实现 biz 层定义的 XxxRepo 接口，实现具体的数据访问逻辑
│       ├── schema/ + ent/     如用了 Ent ORM：schema 定义表结构，ent 为生成代码
│       └── generate.go        如用了 Ent ORM 框架，生成代码的入口
└── justfile                   服务级 Just 命令入口
```

## 关键约定

- 业务分层：`service -> biz <- data`；service 只适配接口，biz 定义 Use Case/Repo，data 实现存储。
- 服务 leaf 的 `just gen` 会执行 `api + gen-conf + openapi + wire + gen-ent`
- 服务 leaf 的 `just build` 会先执行 `just gen`，再默认以 `CGO_ENABLED=0`（可通过环境变量覆盖）编译当前服务
- 服务 leaf 的 `just api` 会回到仓库根目录生成统一公开 Go API；TypeScript API 统一由仓库根 `just api-ts`（`buf.typescript.gen.yaml`）生成至 `api/gen/ts`
- 服务 leaf 的 `just gen-conf` 使用根级 `buf.conf.gen.yaml`（`clean: true`）为本服务 `internal/conf/*.proto` 生成配置代码至 `internal/conf/gen/`（根命令 `just conf` 遍历所有服务）
- 服务 leaf 的 `just openapi` 调用仓库根级唯一 `buf.openapi.gen.yaml`，按各服务 `justfile` 显式声明的 `OPENAPI_PROTO_PATHS`（支持零、一或多个路径）过滤生成至本服务 `internal/assets/openapi.yaml`；未声明时跳过（如纯内部服务 `audit`）
- root `just build` 使用隐藏 build helper，避免生成完成后重复生成
- Wire 与 Ent CLI 由根 `go.mod` 的 `tool` 声明固定版本，服务生成入口通过 `go tool wire`／`go tool ent` 调用

## 常用命令

```bash
just dev                            # Tilt 全栈集群开发（默认跳过 blog 与 meilisearch，传 -- --blog 按需开启）
just service::identity::run         # 宿主机单独编译运行 Identity 服务
just service::admin::run            # 宿主机单独编译运行 Admin 服务
just service::resourcemanager::run  # 宿主机单独编译运行 ResourceManager 服务
just service::cloudrun::run         # 宿主机单独编译运行 CloudRun 服务
just service::devops::run           # 宿主机单独编译运行 DevOps 服务
just web::identity::dev             # Identity 前端开发服务
just web::admin::dev                # Admin 前端开发服务
just web::console::dev              # Cloud Console 前端开发服务
just conf                           # 生成各服务私有 internal/conf 配置代码
just gen                            # 生成平台 API/Conf/OpenAPI/Wire/Ent
just lint                           # 全项目只读质量检查
```

## 配置约定

每个服务维护单一 `configs/` 目录（不再拆分 `local/` 与 `docker/`）：

- 默认启用 Servora `registry/k8s` 子模块 Kubernetes 服务发现（`registry.k8s.enable: true`），服务间 gRPC 通过 `discovery:///<service>` 调用；
- 默认值对齐集群内服务 DNS（`postgres:5432`、`redis:6379`、`http://openfga:8080`、`nats://nats:4222`、`http://identity-service:20000/keys`）与标准 `:443` 域名 `https://*.plateau.localhost`，各环境差异统一通过环境变量（K8s `ConfigMap` / `Secret`）覆盖。

在 `configs/` 中定义的 `.yaml` 在代码中通过配置结构体映射：服务私有运行配置 Proto 统一定义在各自 `app/{ServiceName}/service/internal/conf/` 下（package `plateau.internal.<service>.conf`），通用中间件与底层安全配置消费 `buf.build/servora/servora`，云平台留守共享基础设施与安全组件配置定义在根 `proto/plateau/{infra,security}/` 下。
