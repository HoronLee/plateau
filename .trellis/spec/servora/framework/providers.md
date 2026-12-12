# 职责化独立子模块（25 个子 `go.mod`）

`../servora` 在根模块之外按职责提供 **25 个独立 `go.mod` 子模块**（共 26 个 Go 模块，统一由 `./scripts/gomod.{sh,ps1}` 锁定同一 `vX.Y.Z` 版本），消费方按需 `go get` 引入，不污染无关服务的依赖树：

| 类别 / 层级 | 模块路径 | 职责与核心约束 |
| --- | --- | --- |
| DI 桥接（Layer 1） | `wire` | 仅含 `wire.FieldsOf(new(*bootstrap.Runtime), ...)` 投影，隔离 `github.com/google/wire` |
| 服务治理基础设施（Layer 1） | `infra/k8s` | `*k8sv1.Kubernetes` -> `kubernetes.Interface`（支持 `WithQPS`、`WithUserAgent`、`WithRESTConfig`、`RESTConfigFromKubeconfig`、`NewOptional`） |
| 服务治理基础设施（Layer 1） | `infra/etcd` | `*etcdv1.Etcd` -> `*clientv3.Client`（含 `security/tls` 与超时装配） |
| 服务治理基础设施（Layer 1） | `infra/consul` | `*consulv1.Consul` -> `*api.Client`（含 Scheme/TLS/Token/Datacenter） |
| 服务治理基础设施（Layer 1） | `infra/nacos` | `*nacosv1.Nacos` -> `IConfigClient` / `INamingClient`（**仅限 `nacos-sdk-go/v2`**） |
| 治理驱动（Layer 2） | `config/{etcd,consul,nacos}` | 暴露 `Name`、`Driver() config.SourceDriver`、`NewSource(cfg)` 与借用外部 client 的 `New(...)` |
| 治理驱动（Layer 2） | `registry/{k8s,etcd,consul,nacos}` | 暴露 `Name`、`Driver() bootstrap.RegistryDriver`、`NewRegistrar`、`NewDiscovery` |
| 数据与中间件（Layer 1） | `infra/entgo` | 基于 `servora.infra.db.v1.Database` 的 `NewDriver`（`WithDB` 借用连接池、`WithTracing(*slog.Logger)` 零 `zap`）、泛型事务 `InTx`、`entgo/crud` 适配与 `entgo/mixin/{soft_delete,http_session}` |
| 数据与中间件（纯叶子） | `infra/gorm` | `*slog.Logger` GORM 日志适配（`NewSlogLogger`）与 `gorm/crud` 扩展位（零仓内依赖） |
| 数据与中间件（Layer 1/2） | `infra/redis`、`infra/cache/redis` | `*redisv1.Redis` 官方客户端构造（`New` / `NewOptional`）、TLS、分布式锁，以及实现 `infra/cache` 契约的 Redis Cache-aside 适配 |
| 数据与中间件（Layer 1） | `infra/kafka` | `*kafkapb.Kafka` `franz-go` 客户端构造（`New` / `NewClientOptional`） |
| 数据与中间件（Layer 1） | `infra/openfga`、`infra/clickhouse`、`infra/meilisearch`、`infra/s3` | 分别将 `servora.infra.{openfga,clickhouse,meilisearch,s3}.v1` 配置映射为官方 SDK 客户端（`OpenFGA` 支持 `store_id` 零网络构造或 `store_name` 自动发现；`ClickHouse`/`Meilisearch`/`S3` 区分未配置 `(nil, nil)` 与配置失败 `(nil, err)`；`S3` 支持 `endpoint` + `public_endpoint` 双地址预签名） |
| 安全令牌与会话（Layer 1/2） | `security/jwt`、`security/session`、`security/session/postgres` | RSA/JWKS 签名验签、SCS 会话管理与同源/JSON 过滤器、PostgreSQL SCS Store 绑定（详见 [security](security.md)） |
| 异步消费传输（Layer 2） | `transport/server/kafka` | Kratos `transport.Server` 实现：非泛型 Kafka 批消费服务端（[kafka](kafka.md)） |

## 关键实现契约

1. **三态可选构造语义**：所有 `New*Optional` 函数严格区分 `cfg == nil`（或核心地址列表为空）返回 `(nil, nil)`（由调用方禁用可选特性）、配置非法或连接/Ping 失败返回 `(nil, err)`、成功返回实例并由创建方负责 `Close()`，绝不原地修改输入 Proto 配置消息。
2. **连接所有权**：自建底层客户端的实例在 `Close()` / cleanup 时负责释放底层连接；通过 `WithDB` 或 `New(externalClient, ...)` 借用外部连接的实例仅停止自身协程，绝不关闭外部共享连接池。
3. **纯叶子模块与版本锁校验**：`scripts/gomod.{sh,ps1}` 的 `verify-versions` 校验每个子模块的 `module github.com/Servora-Kit/servora/<rel>` 路径以及所有仓内 `require`/`replace` 版本锁一致性，同时允许零仓内依赖的纯叶子模块（如 `infra/gorm`）。新增或修改子模块依赖后必须运行 `GOWORK=off ./scripts/gomod.sh tidy` 与 `GOWORK=off ./scripts/gomod.sh verify-versions`。
