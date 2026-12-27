# 后端布局

服务位于 `app/*/service/`，共享根 Go module，但各自是独立二进制与部署单元。目录职责见 [app 服务结构](../../../../app/AGENTS.md)：

- 公开业务源 Proto 统一集中在根 `proto/plateau/`，服务目录不保留公开 `app/*/service/api/` 目录；服务私有运行时配置 `.proto` 归属各自 `app/<service>/service/internal/conf/`（无名 Buf 模块，经 `buf.conf.gen.yaml` / `just conf` 生成至 `internal/conf/gen/`，利用 Go `internal/` 隔离跨服务访问）；对外提供 HTTP 文档的服务在各自 `justfile` 显式声明 `OPENAPI_PROTO_PATHS`，由 `just/service.just` 经根级唯一 `buf.openapi.gen.yaml` 生成 `internal/assets/openapi.yaml`（默认留空，纯内部服务如 `audit` 只需 `import "../../../just/service.just"` 即可自动跳过）。
- `cmd/server/` 是启动入口；`configs/` 单一目录提供宿主机默认值，交付由 Compose 传入环境变量和只读密钥。开发密钥如 `configs/secrets/` 不入库。Kratos `config.expand` 类型转换可能丢弃 `${KEY:DEFAULT}` 之外的后缀，带路径或尾斜杠时使用完整整串占位符。
- `internal/assets/` 按需放 OpenAPI 等内嵌产物；`internal/conf/` 放私有配置 Proto，生成代码统一输出在 `internal/conf/gen/`；`internal/server`、`service`、`biz`、`data` 承担通用四层。
- Ent schema 属于手写持久化模型；Ent/Wire 产物通过根 module 固定版本的 `go tool ent`、`go tool wire` 生成，不手改。

服务保留自己的 `justfile` 与配置，依赖统一由根 `go.mod` 管理。生成入口与产物所有权遵循 [API 生成规范](../../api/proto/generation.md)，服务细节以自身 `justfile` 为准。

## 应用专有模块

独立的应用模块可与四层同级放在 `internal/`，保持明确职责与依赖边界。领域规则留在应用规范，不提升为平台共享能力。

## `internal/server` 的生产文件

以 `server.go`、`grpc.go`、`http.go` 为基本划分，仅按新增 transport 职责扩展文件；测试文件可同包存在。

## 四层内文件命名

`service/`、`biz/`、`data/` 各自保持单层单包，不在三层内部再拆业务子目录（避免跨用例复用引发循环依赖或破坏同包事务辅助函数封装）：

- 按领域前缀平铺：主文件命名为 `<domain>.go`（如 `authn.go`、`account.go`、`user.go`），同领域的规则、子流程拆分为 `<domain>_<topic>.go`（如 `authn_flow.go`、`user_initializer.go`），单测对应 `<domain>_test.go` 或 `<domain>_<topic>_test.go`。
- `internal/data/` 中实现 `biz.XxxRepo` 的持久化仓储统一用 `<resource>_repo.go`（单测 `<resource>_repo_test.go`），与不带 `_repo` 后缀的外部客户端或共享辅助文件（如 `data.go`、`identity_client.go`）区分。既有存量按需演进。
- `data/schema/` 按 Ent 实体单数名一对一命名（如 `auth_flow.go`、`login_session.go`），不叠加领域前缀。
