# Technical Design: Servora 与 Plateau 基础设施配置契约强类型化与适配层优化

## 1. 架构准则与模块职责

### 1.1 配置字段 `enum` vs `string` 判定准则
- **封闭协议 / 标准规格选项集合 -> `enum` + `defined_only = true`**：当选项集合由底层网络协议、RFC 标准或特定 SDK 固定能力决定（如 ClickHouse Native 块压缩编码、Kafka 生产确认级别/压缩算法/已适配 SASL 机制、HTTP/HTTPS 协议方案、RFC 6265bis Cookie SameSite、OIDC 客户端类型与认证方式），统一在包顶层定义 Protobuf `enum`（仅从属子消息 `Kafka.SASL` 的 `Mechanism` 嵌套在 `SASL` 内），零值 `*_UNSPECIFIED = 0` 表示沿用组件默认行为，并通过 `[(buf.validate.field).enum.defined_only = true]` 在 `Apply()` 期拦截未知枚举值。
- **开放式插件 / 驱动注册扩展点 -> 保持 `string`**：当组件通过 `WithBackend(name, fn)`、`WithConfigSource`、`WithRegistry` 等接口开放给调用方动态注册自定义实现时（如 `plateau.security.audit.v1.AuditEmitter.backend`），或需透传操作系统/标准库开放标识符时（如 `Redis.network` 对应 `net.Dial` 的 `tcp`/`tcp4`/`tcp6`/`unix`），保持 `string` 不枚举化，避免上游 Proto 限制下游扩展。

### 1.2 跨仓职责划分
1. **契约层（`../servora/proto/servora/**` 与 `plateau/app/identity/service/internal/conf/identity_oidc.proto`）**：全部配置类 Proto 保持中文注释，升级封闭枚举字段，精简 `Database` 为单 `dsn` 字段，补齐凭据字段 `servora.redact.v3` 脱敏标记。
2. **框架适配层（`../servora/infra/*` 与 `../servora/security/session`）**：删除手写字符串/整数解析函数与无外部消费的中间结构体 `redis.Config`；在 `infra/entgo` 集中实现 URL scheme 解析、MySQL/SQLite DSN 归一化与 `OpenDB`；所有构造入口严格先 `proto.Clone` 再 `Apply()`。
3. **平台消费层（`plateau`）**：同步 `bootstrap.yaml`、`kafka.yaml`、`deploy/k8s` Secret 环境变量（`*_DATABASE_DSN`）、`identity` 与 `blog` 的 `NewSQLDB`、`identity` OIDC 静态客户端初始化器及相关测试。

---

## 2. Proto 契约与数据流变更明细

### 2.1 `servora.infra.clickhouse.v1` (`proto/servora/infra/clickhouse/v1/config.proto`)

```proto
// Compression 定义 ClickHouse 原生协议支持的块传输压缩算法。
enum Compression {
  // 未指定（默认不启用压缩）。
  COMPRESSION_UNSPECIFIED = 0;
  // 显式关闭压缩。
  COMPRESSION_NONE = 1;
  // LZ4 快速压缩。
  COMPRESSION_LZ4 = 2;
  // LZ4HC 高压缩比压缩。
  COMPRESSION_LZ4HC = 3;
  // ZSTD 压缩。
  COMPRESSION_ZSTD = 4;
}
```
- `ClickHouse.password`（field 4）：新增 `[(servora.redact.v3.value).string = ""]`。
- `ClickHouse.compression`（field 11）：改为 `Compression compression = 11 [(buf.validate.field).enum.defined_only = true];`。
- `clickhouse.go`：删除 `applyCompression`，在 `NewConnOptional` 中仅对 `LZ4`、`LZ4HC`、`ZSTD` 设置 `opts.Compression = &clickhouse.Compression{Method: ...}`，`UNSPECIFIED` 与 `NONE` 保持 `nil`。

### 2.2 `servora.infra.kafka.v1` (`proto/servora/infra/kafka/v1/config.proto`)

包顶层定义：
```proto
// RequiredAcks 定义 Kafka 生产写入确认级别。
enum RequiredAcks {
  // 未指定（沿用客户端默认 ISR 全部确认）。
  REQUIRED_ACKS_UNSPECIFIED = 0;
  // 不等待 Broker 确认（acks=0）。
  REQUIRED_ACKS_NONE = 1;
  // 仅等待 Leader 写入确认（acks=1）。
  REQUIRED_ACKS_LEADER = 2;
  // 等待全部同步副本确认（acks=-1）。
  REQUIRED_ACKS_ALL = 3;
}

// Compression 定义 Kafka 生产批次压缩算法。
enum Compression {
  // 未指定（默认不启用压缩）。
  COMPRESSION_UNSPECIFIED = 0;
  // 显式关闭压缩。
  COMPRESSION_NONE = 1;
  // Gzip 压缩。
  COMPRESSION_GZIP = 2;
  // Snappy 压缩。
  COMPRESSION_SNAPPY = 3;
  // LZ4 压缩。
  COMPRESSION_LZ4 = 4;
  // Zstandard 压缩。
  COMPRESSION_ZSTD = 5;
}
```
`Kafka.SASL` 内嵌套定义：
```proto
// Mechanism 定义支持的 SASL 认证机制。
enum Mechanism {
  // 未指定。
  MECHANISM_UNSPECIFIED = 0;
  // SASL/PLAIN。
  MECHANISM_PLAIN = 1;
  // SASL/SCRAM-SHA-256。
  MECHANISM_SCRAM_SHA_256 = 2;
  // SASL/SCRAM-SHA-512。
  MECHANISM_SCRAM_SHA_512 = 3;
}
```
- `Kafka.required_acks`（field 4）：`RequiredAcks required_acks = 4 [(buf.validate.field).enum.defined_only = true];`
  - `kafka.go` 映射：`UNSPECIFIED` 不额外追加（`franz-go` 默认即 `AllISRAcks`），`NONE -> kgo.NoAck()`，`LEADER -> kgo.LeaderAck()`，`ALL -> kgo.AllISRAcks()`。
- `Kafka.compression`（field 10）：`Compression compression = 10 [(buf.validate.field).enum.defined_only = true];`
- `Kafka.SASL.mechanism`（field 1）：`Mechanism mechanism = 1 [(buf.validate.field).enum = {defined_only: true, not_in: [0]}];`（声明了 `sasl` 子块时必须在 `Apply()` 期显式指定认证机制）。

### 2.3 `servora.infra.consul.v1` (`proto/servora/infra/consul/v1/config.proto`)

包顶层定义：
```proto
// Scheme 定义 Consul HTTP API 传输协议方案。
enum Scheme {
  // 未指定（未启用 TLS 时沿用 SDK 默认 http，启用 TLS 时自动设为 https）。
  SCHEME_UNSPECIFIED = 0;
  // 明文 HTTP。
  SCHEME_HTTP = 1;
  // 加密 HTTPS。
  SCHEME_HTTPS = 2;
}
```
- `Consul.scheme`（field 2）：`Scheme scheme = 2 [(buf.validate.field).enum.defined_only = true];`
- `infra/consul/client.go`：若 `cloned.GetScheme() == SCHEME_HTTP && tlsCfg != nil` 立即返回配置冲突错误 `consul: cannot enable tls with explicit http scheme`；其余情况按 `SCHEME_HTTP -> "http"`、`SCHEME_HTTPS -> "https"`、`SCHEME_UNSPECIFIED && tlsCfg != nil -> "https"` 设置。

### 2.4 `servora.security.session.v1` (`proto/servora/security/session/v1/config.proto`)

包顶层定义：
```proto
// SameSite 定义会话 Cookie 的跨站携带策略。
enum SameSite {
  // 未指定（默认采用 Lax）。
  SAME_SITE_UNSPECIFIED = 0;
  // Lax 模式。
  SAME_SITE_LAX = 1;
  // Strict 模式。
  SAME_SITE_STRICT = 2;
  // None 模式（必须同时启用 Secure）。
  SAME_SITE_NONE = 3;
}
```
- `Cookie.same_site`（field 6）：`SameSite same_site = 6 [(buf.validate.field).enum.defined_only = true];`
- `security/session/session.go`：`UNSPECIFIED` / `LAX` -> `http.SameSiteLaxMode`；`STRICT` -> `http.SameSiteStrictMode`；`NONE` -> 校验 `secure` 后设为 `http.SameSiteNoneMode`。

### 2.5 `servora.infra.redis.v1`、`openfga.v1`、`mail.v1`

- 脱敏补齐：`Redis.password`、`OpenFGA.api_token`、`Mail.SMTP.password` 均添加 `[(servora.redact.v3.value).string = ""]`。
- `infra/redis/redis.go`：删除导出的 `type Config struct` 及 `configFromProto` / `newClient` / `newRedisOptions`，在 `New(cfg *redispb.Redis)` 中直接 `proto.Clone` -> `Apply()` -> 校验 TLS `host:port` -> 构造 `*goredis.Options` -> `Ping`。
- `infra/openfga/client.go`：`New` 入口在 `Apply()` 前先 `config = proto.Clone(config).(*openfgaconfpb.OpenFGA)`。

### 2.6 `servora.infra.db.v1.Database` 与 `servora/infra/entgo`

#### Proto 定义 (`proto/servora/infra/db/v1/config.proto`)
```proto
// Database 定义通用关系型数据库连接配置（对应顶层 database 配置段）。
message Database {
  option (servora.conf.v1.section) = true;

  // 带协议前缀的数据库连接串（支持 postgres://、postgresql://、pgx://、mysql://、sqlite://、sqlite3://）。
  string dsn = 1 [
    (buf.validate.field).string.min_len = 1,
    (servora.redact.v3.value).string = ""
  ];
}
```

#### DSN 解析与归一化规则 (`servora/infra/entgo`)
`resolveDSN(cfg *dbv1.Database) (sqlDriver, entDialect, driverDSN string, err error)`：
1. `cfg == nil` 返回错误；`cloned := proto.Clone(cfg).(*dbv1.Database)`；调用 `cloned.Apply()`。
2. 对 `raw := strings.TrimSpace(cloned.GetDsn())` 按 `"://"` 切分 `scheme, rest, ok := strings.Cut(raw, "://")`（`!ok` 或 `scheme == ""` 返回 `invalid database dsn: missing scheme`）。
3. 按 `strings.ToLower(scheme)` 分发：
   - `"postgres"`, `"postgresql"`：返回 `("pgx", dialect.Postgres, raw, nil)`（需实际 `sql.Open` 时要求 `rest != ""`）。
   - `"pgx"`：返回 `("pgx", dialect.Postgres, "postgres://"+rest, nil)`。
   - `"mysql"`：
     - 若 `rest` 已是 `go-sql-driver/mysql` 原生网络括号格式（如 `[user[:pass]@](tcp|unix|...)(...)/dbname...` 或 `/dbname...`），剥离 `"mysql://"` 使用 `rest`；
     - 否则按标准 RFC 3986 URL `url.Parse(raw)` 解析：校验 `u.Host != ""`，提取解码后的 `u.User.Username()` 与 `u.User.Password()`，组装为 `[user[:pass]@]tcp(host)/dbname[?rawQuery]`。
   - `"sqlite"`, `"sqlite3"`：校验 `rest != ""`，剥离 `<scheme>://` 前缀，返回 `("sqlite3", dialect.SQLite, rest, nil)`。
   - 其他：返回 `unsupported database scheme %q`。

#### 连接池构造辅助 (`entgo.OpenDB`)
- `type OpenOption func(*openConfig)`
- `WithRequiredDialect(entDialect string) OpenOption`：限定允许的方言（如 `dialect.Postgres`），不匹配时在建连前返回错误。
- `WithPingTimeout(d time.Duration) OpenOption`：探活超时（默认 `10 * time.Second`）。
- `OpenDB(cfg *dbv1.Database, opts ...OpenOption) (*sql.DB, func(), error)`：解析 `cfg` -> 检查可选 `requiredDialect` -> `sql.Open(sqlDriver, driverDSN)` -> `db.PingContext`（失败自动 `db.Close()`） -> 返回 `(db, func() { _ = db.Close() }, nil)`。
- `NewDriver(cfg *dbv1.Database, options ...DriverOption) (dialect.Driver, error)`：克隆 `cfg` + `Apply()` + `resolveDSN`；若通过 `WithDB(db)` 借用外部连接池则仅使用 `entDialect`，否则自建并托管 `*sql.DB`。

### 2.7 `plateau` Identity OIDC 私有配置 (`app/identity/service/internal/conf/identity_oidc.proto`)

在 `plateau.internal.identity.conf` 包顶层定义（保持私有配置模块零跨模块 RPC 依赖，全面使用中文注释）：
```proto
// ApplicationType 定义静态引导 OAuth 客户端的运行形态。
enum ApplicationType {
  // 未指定（默认按 Web 应用处理）。
  APPLICATION_TYPE_UNSPECIFIED = 0;
  // 服务端 Web 应用。
  APPLICATION_TYPE_WEB = 1;
  // 浏览器单页应用（User-Agent / SPA）。
  APPLICATION_TYPE_USER_AGENT = 2;
  // 原生桌面或移动/CLI 应用。
  APPLICATION_TYPE_NATIVE = 3;
}

// TokenEndpointAuthMethod 定义静态引导客户端在令牌端点的认证方式。
enum TokenEndpointAuthMethod {
  // 未指定（默认按 client_secret_basic 处理）。
  TOKEN_ENDPOINT_AUTH_METHOD_UNSPECIFIED = 0;
  // HTTP Basic 客户端密钥认证。
  TOKEN_ENDPOINT_AUTH_METHOD_CLIENT_SECRET_BASIC = 1;
  // 表单正文客户端密钥认证。
  TOKEN_ENDPOINT_AUTH_METHOD_CLIENT_SECRET_POST = 2;
  // 公开客户端无密钥认证。
  TOKEN_ENDPOINT_AUTH_METHOD_NONE = 3;
}
```
- `OAuthClient.application_type`（field 12）：`ApplicationType application_type = 12 [(buf.validate.field).enum.defined_only = true];`
- `OAuthClient.token_endpoint_auth_method`（field 13）：`TokenEndpointAuthMethod token_endpoint_auth_method = 13 [(buf.validate.field).enum.defined_only = true];`
- `app/identity/service/internal/oidc/initializer.go`：移除字符串裁剪与 `FromStorage` 解析，直接映射为 `identityv1.ApplicationType` 与 `identityv1.TokenEndpointAuthMethod`。

---

## 3. 兼容性、跨仓联调与回滚控制

1. **Proto `0.x` 演进与前端生成物**：
   - `../servora` 执行 `just gen` 时同步更新 `api/go` 与 `web/packages/proto-utils/src/gen`，由 `just lint` / `just web-test` 验证 TS 编译与单测无破坏。
   - `plateau` 执行 `just conf` 更新 `app/identity/service/internal/conf/gen/`。
2. **跨仓 `go.work` 预验证与 `GOWORK=off` 独立校验**：
   - `../servora` 全量 26 个模块在 `GOWORK=off` 下独立跑通全部门禁。
   - `plateau` 通过父目录现有 `go.work` 链接本地 `../servora` 完成全量编译、Kustomize 渲染与竞态单测（本地 `git commit` 的 `pre-commit` 钩子仅运行格式检查，不受未发版 tag 影响；`pre-push` 门禁待用户后续决定发版 `servora` 并升级 `plateau/go.mod` 后闭合）。
3. **环境变量干净切换**：
   - `IDENTITY_DATABASE_SOURCE`、`BLOG_DATABASE_SOURCE`、`RESOURCEMANAGER_DATABASE_SOURCE`、`CLOUDRUN_DATABASE_SOURCE` 统一重命名为 `*_DATABASE_DSN`，覆盖 `bootstrap.yaml`、`deploy/k8s` 3 份 Secret 清单、`deploy/k8s/README.md` 与 `config_test.go`。
