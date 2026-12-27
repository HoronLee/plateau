# AGENTS.md - app/

<!-- Parent: ../AGENTS.md -->

## 目录概览

`app/` 存放可运行服务，所有 Go 后端都属于仓库根 module；服务目录仍分别承载独立二进制与部署单元。当前包含：

- `app/identity/service/` + `app/identity/web/`：身份认证与账号中心（品牌 **Plateau Account Center**，覆盖账号/会话/OIDC/外部 IdP/AuthZ）
- `app/admin/service/` + `app/admin/web/`：[Go Admin](../.trellis/spec/admin/backend.md) 是 OIDC 客户端，持有独立 PostgreSQL 会话，向静态 Vben 提供同源 API。`GetAccess` 实时检查账号和 OpenFGA 权限；`/mcp` 仅接受独立受众的 Bearer 令牌。
- `app/audit/service/`：[审计服务](../.trellis/spec/audit/backend.md) 从 NATS JetStream 消费 CloudEvents，去重写入 ClickHouse，通过服务 JWT 和 OpenFGA 保护只读 gRPC 查询，不提供公网业务路由。

各服务目录可包含：

- `service/`：后端（私有配置 Proto 按需放 `internal/conf/`，生成到 `internal/conf/gen/`；提供 HTTP 文档时通过根 `buf.openapi.gen.yaml` 生成 `internal/assets/openapi.yaml`）
- `web/`：前端（如有）
- `manifests/`：服务专属补充资源（如有）

## 服务结构

共通规范见 [service/backend](../.trellis/spec/service/backend/index.md)：[layout](../.trellis/spec/service/backend/layout.md)、[layers](../.trellis/spec/service/backend/layers.md)、[各层编码](../.trellis/spec/service/backend/coding.md) 与 [Servora CRUD 使用](../.trellis/spec/service/backend/crud.md)。应用约定见 [Identity](../.trellis/spec/identity/index.md)、[Admin](../.trellis/spec/admin/index.md)、[Audit](../.trellis/spec/audit/index.md)。

后端布局为 `app/{ServiceName}/service/`，标准结构与职责如下：

```text
{ServiceName}/service/         后端（根 Go module 内的独立服务）
├── cmd/                       启动入口，一般包含 server/（identity 额外包含 keygen/）
├── configs/                   单一运行时配置目录（宿主机默认值，容器通过环境变量覆盖）
├── internal/                  有独立协议或生命周期时再加职责子包，如 identity 的 oidc/、idp/、mail/
│   ├── assets/                包含根级 buf.openapi.gen.yaml 按 OPENAPI_PROTO_PATHS 生成的 openapi.yaml（纯内部服务跳过）
│   ├── conf/                  服务私有运行时配置 Proto（<service>.proto），生成代码位于 conf/gen/（buf.conf.gen.yaml）
│   ├── server/                http/grpc 等服务层
│   │   └── http.go|grpc.go    构造 transport、装配中间件并挂载路由；原生 HTTP Handler 在 service 层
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
│       ├── xxx_repo.go        实现 biz 定义的 XxxRepo 接口；外部客户端按职责另命名
│       ├── schema/ + ent/     如用了 Ent ORM：schema 定义表结构，ent 为生成代码
│       └── generate.go        如用了 Ent ORM 框架，生成代码的入口
└── justfile                   服务级 Just 命令入口
```

## 关键约定

- 依赖方向：`server -> service -> biz <- data`。每层按职责平铺，跨服务只依赖公开 API，不引用其他服务的 `internal` 或表。
- 服务 leaf 的 `just gen` 会执行 `api + gen-conf + openapi + wire + gen-ent`
- 服务 leaf 的 `just build` 会先执行 `just gen`，再默认以 `CGO_ENABLED=0`（可通过环境变量覆盖）编译当前服务
- 服务 leaf 的 `just api` 会回到仓库根目录生成统一公开 Go API；TypeScript API 统一由仓库根 `just api-ts`（`buf.typescript.gen.yaml`）生成至 `api/gen/ts`
- 服务 leaf 的 `just gen-conf` 使用根级 `buf.conf.gen.yaml`（`clean: true`）为本服务 `internal/conf/*.proto` 生成配置代码至 `internal/conf/gen/`（根命令 `just conf` 遍历所有服务）
- 服务 leaf 的 `just openapi` 调用仓库根级唯一 `buf.openapi.gen.yaml`，按各服务 `justfile` 显式声明的 `OPENAPI_PROTO_PATHS`（支持零、一或多个路径）过滤生成至本服务 `internal/assets/openapi.yaml`；未声明时跳过（如纯内部服务 `audit`）
- root `just build` 使用隐藏 build helper，避免生成完成后重复生成
- Wire 与 Ent CLI 由根 `go.mod` 的 `tool` 声明固定版本，服务生成入口通过 `go tool wire`／`go tool ent` 调用

## 常用命令

```bash
export GOWORK=off
just dev                           # 完整开发环境；以下单项命令仅在该端口空闲时使用
just service::identity::run
just service::audit::run
just service::admin::run
just web::identity::dev
just web::admin::dev
just conf                           # 生成各服务私有 internal/conf 配置代码
just gen                            # 生成平台 API/Conf/OpenAPI/Wire/Ent
just lint                           # 全项目只读质量检查
```

## 配置约定

- 单一 `configs/` 目录。宿主机使用回环地址，容器使用 Compose DNS。`IDENTITY_GRPC_ENDPOINT`、`AUDIT_GRPC_ENDPOINT` 配置直连目标。OIDC 后端通信使用 `IDENTITY_INTERNAL_ORIGIN`、`IDENTITY_JWKS_URI`；issuer、callback 和 MCP 受众使用浏览器入口的协议和主机，本机回环可用 HTTP，生产必须用 HTTPS。
- Identity 和 Admin 使用各自的 `IDENTITY_DATABASE_SOURCE`、`ADMIN_DATABASE_SOURCE`。需要 Ent 的服务在启动期 `Schema.Create`，会话与业务表归服务所有。开发与交付走同一初始化逻辑。
- 私有配置包使用 `plateau.internal.<service>.conf`。中间件与底层安全配置消费 `buf.build/servora/servora`，项目安全组件配置在 `proto/plateau/security/`。
