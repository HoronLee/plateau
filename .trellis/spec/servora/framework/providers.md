# 职责化独立子模块（28 个子 `go.mod`）

`../servora` 在根模块之外按职责提供 **28 个独立 `go.mod` 子模块**（共 29 个 Go 模块，统一由 `./scripts/gomod.{sh,ps1}` 锁定同一 `vX.Y.Z` 版本），消费方按需 `go get` 引入，不污染无关服务的依赖树：

| 类别 / 层级 | 模块路径 | 职责与核心约束 |
| --- | --- | --- |
| DI 桥接（Layer 1） | `wire` | 仅含 `wire.FieldsOf(new(*bootstrap.Runtime), ...)` 投影，隔离 `github.com/google/wire` |
| 服务治理基础设施（Layer 1） | `infra/k8s` | `*k8sv1.Kubernetes` -> `kubernetes.Interface`（支持 `WithQPS`、`WithUserAgent`、`WithRESTConfig`、`RESTConfigFromKubeconfig`、`NewOptional`）、`controller-runtime` `NewScheme`/`NewRuntimeClient`、`ProtoTimestamp` 与 `infra/k8s/crud`（泛型 CRD CRUD、错误分类与 `ResourceMapper` 选项） |
| 服务治理基础设施（Layer 1） | `infra/etcd` | `*etcdv1.Etcd` -> `*clientv3.Client`（含 `security/tls` 与超时装配） |
| 服务治理基础设施（Layer 1） | `infra/consul` | `*consulv1.Consul` -> `*api.Client`（含强类型 `Scheme` 枚举、TLS/Token/Datacenter，拒绝显式 `SCHEME_HTTP` + `tls.enable`） |
| 服务治理基础设施（Layer 1） | `infra/nacos` | `*nacosv1.Nacos` -> `IConfigClient` / `INamingClient`（**仅限 `nacos-sdk-go/v2`**） |
| 治理驱动（Layer 2） | `config/{etcd,consul,nacos}` | 暴露 `Name`、`Driver() config.SourceDriver`、`NewSource(cfg)` 与借用外部 client 的 `New(...)` |
| 治理驱动（Layer 2） | `registry/{k8s,etcd,consul,nacos}` | 暴露 `Name`、`Driver() bootstrap.RegistryDriver`、`NewRegistrar`、`NewDiscovery` |
| 数据与中间件（Layer 1） | `infra/entgo` | 基于 `servora.infra.db.v1.Database` 单一 `dsn` 的 `OpenDB`（共享 `*sql.DB` 建连与 Ping 探活）与 `NewDriver`（`WithDB` 借用连接池、`WithTracing(*slog.Logger)` 零 `zap`）、泛型事务 `InTx`、`entgo/crud` 适配与 `entgo/mixin/{soft_delete,http_session}` |
| 数据与中间件（Layer 1） | `infra/gorm` | `*slog.Logger` GORM 日志适配（`NewSlogLogger`）与 `infra/gorm/crud`（AIP-160 过滤、排序、keyset 游标分页与 `ClearHelper.ClearMap`） |
| 数据与中间件（Layer 1/2） | `infra/redis`、`infra/cache/redis` | 直接基于 `*redispb.Redis` 构造官方客户端（`New` / `NewOptional`，不保留中间手写 Config 结构体）、TLS、分布式锁，以及实现 `infra/cache` 契约的 Redis Cache-aside 适配 |
| 数据与中间件（Layer 1） | `infra/kafka` | `*kafkapb.Kafka` `franz-go` 客户端构造（`BuildOptions` / 必填 `New` / 可选 `NewOptional`，强类型 `RequiredAcks` / `Compression` / `SASL.Mechanism`） |
| 数据与中间件（Layer 1） | `infra/nats` | `*natspb.NATS` 官方 `nats.go` + `jetstream.JetStream` 客户端构造（`BuildOptions` / 必填 `New` / 可选 `NewOptional`，[nats](nats.md)） |
| 数据与中间件（Layer 1） | `infra/openfga`、`infra/clickhouse`、`infra/meilisearch`、`infra/s3` | 分别将 `servora.infra.{openfga,clickhouse,meilisearch,s3}.v1` 配置映射为官方 SDK 客户端，统一暴露必填 `New` 与可选 `NewOptional`（`OpenFGA` 支持 `store_id` 零网络构造或 `store_name` 自动发现；`ClickHouse` 返回 `(driver.Conn, func(), error)`、支持强类型 `Compression` 枚举并提供 `infra/clickhouse/crud` 原生 SQL 列表查询适配；`S3` 支持 `endpoint` + `public_endpoint` 双地址预签名） |
| 安全令牌与会话（Layer 1/2） | `security/jwt`、`security/session`、`security/session/postgres` | RSA/JWKS 签名验签、SCS 会话管理（强类型 `SameSite` 枚举）与同源/JSON 过滤器、PostgreSQL SCS Store 绑定（详见 [security](security.md)） |
| 异步消费传输（Layer 2） | `transport/server/{kafka,nats}` | Kratos `transport.Server` 实现：非泛型 Kafka / NATS JetStream 批消费服务端（[kafka](kafka.md)、[nats](nats.md)） |
| 开发者 CLI（纯叶子） | `cmd/sva` | Servora 开发者 CLI（`new` / `add` / `gen` / `build` / `run` / `upgrade` / `doctor`），零仓内依赖、零 `replace`/`exclude`，原生支持 `go install github.com/Servora-Kit/servora/cmd/sva@latest`，不进入微服务运行时依赖树（[cmd](../cmd/index.md)） |

## 关键实现契约

1. **统一 `New` / `NewOptional` 构造契约与入参不可变性**：`infra/{nats,kafka,clickhouse,redis,meilisearch,s3,openfga}` 统一以 `New` 承担必填构造（`cfg == nil` 或关键地址缺失/空白直接返回错误），以 `NewOptional` 承担可选构造（未配置或地址列表全为空白占位符时返回 `(nil, func() {}, nil)`，含 `cleanup` 的签名必须返回非 `nil` 空清理函数以免 Wire 生成链调用 `cleanup()` 时空指针 panic；配置非法或连接/Ping 失败返回 `(nil, nil, err)`；成功返回实例与幂等清理回调）。所有独立构造函数在执行 `Apply()` 前**必须先 `proto.Clone(cfg)`**，绝不原地修改调用方传入的 Proto 配置指针（保证失败原子性、保留共享配置上的 `nil` 存在性语义，并消除多消费者并发读取同一配置指针时的 `-race` 数据竞争）。
2. **连接所有权**：自建底层客户端的实例在 `Close()` / cleanup 时负责释放底层连接；通过 `WithDB` 或 `New(externalClient, ...)` 借用外部连接的实例仅停止自身协程，绝不关闭外部共享连接池。
3. **纯叶子模块与版本锁校验**：`scripts/gomod.{sh,ps1}` 的 `verify-versions` 校验每个子模块的 `module github.com/Servora-Kit/servora/<rel>` 路径以及所有仓内 `require`/`replace` 版本锁一致性，同时允许零仓内依赖的纯叶子模块（如 `cmd/sva`）。新增或修改子模块依赖后必须运行 `GOWORK=off ./scripts/gomod.sh tidy` 与 `GOWORK=off ./scripts/gomod.sh verify-versions`。

## Scenario: `Database.dsn` 单字段契约与 `entgo.OpenDB` 共享连接池（Code-Spec）

### 1. Scope / Trigger
- 任何使用 `servora.infra.db.v1.Database`、`servora/infra/entgo` 或需要让 Ent 与 SCS Session Store 等组件共享同一 `*sql.DB` 连接池的服务数据层。

### 2. Signatures
- Proto（`servora/infra/db/v1/config.proto`）：
  - `message Database { option (servora.conf.v1.section) = true; string dsn = 1 [(buf.validate.field).string.min_len = 1, (servora.redact.v3.value).string = ""]; }`
- Go（`github.com/Servora-Kit/servora/infra/entgo`）：
  - `func OpenDB(cfg *dbv1.Database, opts ...OpenOption) (*sql.DB, func(), error)`
  - `func WithRequiredDialect(entDialect string) OpenOption`
  - `func WithPingTimeout(timeout time.Duration) OpenOption`
  - `func NewDriver(cfg *dbv1.Database, options ...DriverOption) (dialect.Driver, error)`

### 3. Contracts
- **单一 Scheme DSN 输入**：废弃 `driver` + `source` 双字段，统一通过带协议前缀的 `database.dsn` 自动推导 `database/sql` 驱动名、Ent Dialect 与底层驱动 DSN：
  - `postgres://...`、`postgresql://...` -> `sqlDriver="pgx"`、`entDialect="postgres"`，原样透传；
  - `pgx://...` -> `sqlDriver="pgx"`、`entDialect="postgres"`，前缀归一化为 `postgres://...`；
  - `mysql://user:pass@host:port/db?...` -> `sqlDriver="mysql"`、`entDialect="mysql"`，自动转换为 `go-sql-driver/mysql` 原生 `user:pass@tcp(host:port)/db?...`（若 `mysql://` 后已是 `user:pass@tcp(...)/db` 或 `user:pass@unix(/path/mysql.sock)/db` 原生语法则直接剥离 `mysql://` 保留）；
  - `sqlite://...`、`sqlite3://...` -> `sqlDriver="sqlite3"`、`entDialect="sqlite3"`，剥离协议头后透传（如 `sqlite://file:test?mode=memory&cache=shared` -> `file:test?mode=memory&cache=shared`）。
- **环境变量命名**：各服务统一采用 `<SERVICE>_DATABASE_DSN`（如 `IDENTITY_DATABASE_DSN`、`RESOURCEMANAGER_DATABASE_DSN`、`CLOUDRUN_DATABASE_DSN`、`BLOG_DATABASE_DSN`）。
- **连接池复用**：需要同时向 Ent 与 `session/postgres` 提供 `*sql.DB` 的服务，必须在 `data.NewSQLDB` 中直接委托 `entgo.OpenDB(cfg, entgo.WithRequiredDialect(dialect.Postgres))`，随后通过 `entgo.NewDriver(cfg, entgo.WithDB(db))` 借用该连接池，禁止在业务服务内手写重复的 `sql.Open("pgx", ...)` + `PingContext` 样板。调用方仍须在服务内空白导入对应 SQL 驱动（如 `_ "github.com/jackc/pgx/v5/stdlib"`）。

### 4. Validation & Error Matrix
- `cfg == nil` 或 `dsn` 为空 -> 返回配置校验错误（触发 `Apply()` 的 `min_len = 1`）。
- `dsn` 缺少 `scheme://` 或 `://` 后目标为空 -> 返回明确的 scheme 缺失或空目标错误。
- 未受支持的 scheme（如 `oracle://`） -> 返回 `unsupported database dsn scheme`。
- `OpenDB` 指定 `WithRequiredDialect(dialect.Postgres)` 但传入 `sqlite://...` -> 在 `sql.Open` 前返回 dialect 不匹配错误。
- `PingContext` 超时或失败 -> 自动关闭刚创建的 `*sql.DB` 并返回错误，不泄漏连接句柄。

### 5. Good/Base/Bad Cases
- **Good**：`bootstrap.yaml` 配置 `database: { dsn: "${IDENTITY_DATABASE_DSN:postgres://...}" }`，`NewSQLDB` 单行调用 `entdriver.OpenDB(config, entdriver.WithRequiredDialect(dialect.Postgres))`。
- **Base**：仅使用 Ent 的服务直接调用 `entdriver.NewDriver(config)`，由驱动内部打开并托管连接池关闭。
- **Bad**：在业务服务 `internal/data/data.go` 中自行解析字符串并手写 `sql.Open` + `10*time.Second` `PingContext`，或传入不含 `scheme://` 的裸连接串。

### 6. Tests Required
- `infra/entgo` 表驱动单测覆盖三类数据库 URL 归一化（含编码密码与 MySQL Unix Socket）、`cfg.Redact()` 隐藏密码、`OpenDB` 的 `WithRequiredDialect` 拦截、入参 `cfg` 不被原地修改及 `WithDB` 借用池在 `driver.Close()` 后仍可用。

### 7. Wrong vs Correct

#### Wrong
```go
func NewSQLDB(config *dbv1.Database) (*sql.DB, func(), error) {
	db, err := sql.Open("pgx", config.GetDsn())
	// 各服务重复手写超时 Ping 与 Close 清理...
}
```

#### Correct
```go
func NewSQLDB(config *dbv1.Database) (*sql.DB, func(), error) {
	return entdriver.OpenDB(config, entdriver.WithRequiredDialect(dialect.Postgres))
}
```
