# Servora 与 Plateau 基础设施配置契约强类型化与适配层优化

## Goal

消除 `servora` 与 `plateau` 配置契约中针对“封闭协议/标准选项集合”使用的裸字符串与魔法整数、手写解析样板、滞后校验、冗余配置字段及日志脱敏遗漏：统一升级为包顶层强类型 Protobuf `enum` + `protovalidate` 配置加载期校验（同时保留开放式插件/驱动扩展点的 `string` 灵活性），将 `Database` 简化为单一带协议前缀的 `dsn` 字段并在 `entgo` 提供共享连接池构造能力，完成两仓配置、代码与测试的干净切换。

## Background & Evidence

1. **`servora/infra/clickhouse`**：
   - `servora/proto/servora/infra/clickhouse/v1/config.proto:38` 将 `compression` 定义为无约束 `optional string`；`servora/infra/clickhouse/clickhouse.go:93-106` 手写 `applyCompression` 仅枚举 `none`/`lz4`/`zstd`，遗漏了 ClickHouse 原生 TCP 协议（`ch-go/compress.Method`）原生支持的 `lz4hc`（`clickhouse.CompressionLZ4HC`），且非法值在 `Apply()` 期无法拦截。
   - `config.proto:24` 的 `password` 未标注 `servora.redact.v3` 脱敏。
2. **`servora/infra/kafka`**：
   - `servora/proto/servora/infra/kafka/v1/config.proto:24,36,43` 与 `servora/infra/kafka/kafka.go:76-89,176-226` 中，`compression` 与 `sasl.mechanism` 均为裸 `string` + 手写 `switch`（`compressionCodec`、`buildSASL`），`Apply()` 期无校验。
   - `required_acks` 为无 `optional` 的 `int32`（`0 / 1 / -1`）；`kafka.go:76` 判断 `if config.GetRequiredAcks() != 0` 后才调用 `requiredAcks`，导致 `kafka.go:202` 的 `case 0: return kgo.NoAck()` 永远不可达，显式配置 `0` 时静默退回 `franz-go` 默认的 `AllISRAcks`（`-1`）。
   - `plateau` 中 `app/{identity,audit,admin,resourcemanager,cloudrun,blog}/service/configs/kafka.yaml`、`app/{cloudrun,resourcemanager}/service/cmd/server/config_test.go` 及 `app/admin/service/internal/server/audit_integration_test.go` 存在 `required_acks: -1` / `RequiredAcks: -1` 存量引用。
3. **`servora/infra/consul`**：
   - `servora/proto/servora/infra/consul/v1/config.proto:19` 中 `scheme` 为无约束 `string`；`servora/infra/consul/client.go:45-50` 存在冗余嵌套判断，且未拒绝显式 `http` 与 `tls.enable: true` 的冲突配置。
4. **`servora/security/session`**：
   - `servora/proto/servora/security/session/v1/config.proto:39` 与 `servora/security/session/session.go:35-46` 中 `Cookie.same_site` 为 `optional string` + 区分大小写的手写 `switch`，`Apply()` 期无校验；`plateau` 存量 `session.yaml` 未显式设置该字段。
5. **`servora/infra/redis`**：
   - `servora/infra/redis/redis.go:19-65,89-122` 导出了无任何外部引用的中间结构体 `Config` 并拆分了 `configFromProto`、`newClient`、`newRedisOptions` 三层无复用包装；`servora/proto/servora/infra/redis/v1/config.proto:22` 的 `password` 未标注脱敏。
6. **`servora/infra/openfga` 与 `infra/mail`**：
   - `servora/infra/openfga/client.go:30` 直接对入参指针调用 `config.Apply()` 而未先 `proto.Clone`，违反 `providers.md` 不原地修改输入 Proto 消息的契约。
   - `servora/proto/servora/infra/openfga/v1/config.proto:30` 的 `api_token` 与 `servora/proto/servora/infra/mail/v1/config.proto:29` 的 `SMTP.password` 未标注脱敏。
7. **`servora/infra/db`、`infra/entgo` 与 `plateau` 数据层**：
   - `servora/proto/servora/infra/db/v1/config.proto:15-17` 同时要求填写 `driver` 与 `source`，与连接串自身携带的 URL scheme 重复；`servora/infra/entgo/driver.go:61` 的 `NewDriver` 未执行 `proto.Clone` + `Apply()`。
   - `plateau` 中 `app/{identity,blog,resourcemanager,cloudrun}/service/configs/bootstrap.yaml`、`deploy/k8s/` 下 3 份 Secret 清单及文档、各服务 `config_test.go` 与 `admin` 集成测试均使用 `driver` + `source`（`*_DATABASE_SOURCE`）；`app/identity/service/internal/data/data.go:94-114` 与 `app/blog/service/internal/data/data.go:96-116` 存在逐行重复的 `NewSQLDB` 连接池构造代码。
8. **`plateau` 自有配置契约甄别**：
   - `plateau/proto/plateau/security/audit/v1/config.proto:14` 的 `AuditEmitter.backend` 配合 `security/audit/auditor.go:33` 的 `WithBackend(name, fn)` 属于**开放式插件扩展点**（`audit_test.go:419` 明确验证了动态注册 `"custom"` 后端），必须保留 `string` 以免限制外部实现插拔。
   - `plateau/app/identity/service/internal/conf/identity_oidc.proto:62,64` 中静态 `OAuthClient` 的 `application_type` 与 `token_endpoint_auth_method` 属于 OIDC 标准封闭选项（非插件扩展点），当前为裸 `optional string` 并在 `app/identity/service/internal/oidc/initializer.go:331-348` 手写字符串转换，`app/identity/service/configs/oidc.yaml` 未显式覆盖默认值。

## Requirements

- **R1 (`servora/infra/clickhouse`)**：
  - 在 `servora.infra.clickhouse.v1` 包顶层定义 `enum Compression`（`COMPRESSION_UNSPECIFIED = 0`、`COMPRESSION_NONE = 1`、`COMPRESSION_LZ4 = 2`、`COMPRESSION_LZ4HC = 3`、`COMPRESSION_ZSTD = 4`），将 `ClickHouse.compression` 类型改为 `Compression` 并添加 `[(buf.validate.field).enum.defined_only = true]`。
  - 为 `ClickHouse.password` 添加 `[(servora.redact.v3.value).string = ""]`。
  - 移除 `servora/infra/clickhouse/clickhouse.go` 中的 `applyCompression` 私有函数，在 `NewConnOptional` 中直接按枚举常量映射。
- **R2 (`servora/infra/kafka` 及 `plateau` Kafka 配置)**：
  - 在 `servora.infra.kafka.v1` 包顶层定义 `enum Compression`（`UNSPECIFIED`、`NONE`、`GZIP`、`SNAPPY`、`LZ4`、`ZSTD`）与 `enum RequiredAcks`（`REQUIRED_ACKS_UNSPECIFIED = 0` 默认沿用 `franz-go` `AllISRAcks`、`REQUIRED_ACKS_NONE = 1`、`REQUIRED_ACKS_LEADER = 2`、`REQUIRED_ACKS_ALL = 3`），在 `Kafka.SASL` 内嵌套定义 `enum Mechanism`（`MECHANISM_UNSPECIFIED = 0`、`MECHANISM_PLAIN = 1`、`MECHANISM_SCRAM_SHA_256 = 2`、`MECHANISM_SCRAM_SHA_512 = 3`）。
  - 为上述枚举字段添加 `defined_only = true`（`SASL.mechanism` 附加 `not_in: [0]`，确保配置 `sasl` 子块时必须在 `Apply()` 期显式指定认证机制）。
  - 更新 `servora/infra/kafka/kafka.go` 以强类型枚举映射替代字符串/整数解析，修复 `NoAck` 不可达问题。
  - 同步更新 `plateau` 全部 `kafka.yaml`、`config_test.go` 及 `audit_integration_test.go` 中的 `required_acks` 为 `REQUIRED_ACKS_ALL`。
- **R3 (`servora/infra/consul`)**：
  - 在 `servora.infra.consul.v1` 包顶层定义 `enum Scheme`（`SCHEME_UNSPECIFIED = 0`、`SCHEME_HTTP = 1`、`SCHEME_HTTPS = 2`），将 `Consul.scheme` 改为 `Scheme` + `defined_only = true`。
  - 简化 `servora/infra/consul/client.go` 的协议推导分支，并在显式指定 `SCHEME_HTTP` 且 `tls.enable = true` 时返回配置冲突错误。
- **R4 (`servora/security/session`)**：
  - 在 `servora.security.session.v1` 包顶层定义 `enum SameSite`（`SAME_SITE_UNSPECIFIED = 0` 默认 Lax、`SAME_SITE_LAX = 1`、`SAME_SITE_STRICT = 2`、`SAME_SITE_NONE = 3`），将 `Cookie.same_site` 改为 `SameSite` + `defined_only = true`，更新 `servora/security/session/session.go` 直接按枚举映射。
- **R5 (`servora/infra/redis`)**：
  - 为 `Redis.password` 添加 `[(servora.redact.v3.value).string = ""]`。
  - 移除 `servora/infra/redis/redis.go` 中未在外部使用的导出结构体 `Config` 及冗余的 `configFromProto` / `newClient` / `newRedisOptions` 拆分，直接基于克隆并 `Apply()` 后的 `*redispb.Redis` 构造 `*goredis.Options` 与客户端。
- **R6 (`servora/infra/openfga` 与 `infra/mail`)**：
  - 在 `servora/infra/openfga/client.go` 的 `New` 中先执行 `proto.Clone(config)` 再调用 `Apply()`。
  - 为 `OpenFGA.api_token` 与 `Mail.SMTP.password` 添加 `[(servora.redact.v3.value).string = ""]`。
- **R7 (`servora/infra/db`、`infra/entgo` 与 `plateau` 数据层及环境变量迁移)**：
  - 将 `servora.infra.db.v1.Database` 移除 `driver` 字段，合并为单一必填非空且脱敏的 `string dsn = 1 [(buf.validate.field).string.min_len = 1, (servora.redact.v3.value).string = ""]`。
  - 在 `servora/infra/entgo` 中补齐 `proto.Clone` + `Apply()`，实现基于 URL scheme 前缀（`postgres://`、`postgresql://`、`pgx://`、`mysql://`、`sqlite://`、`sqlite3://`）自动推断 `sqlDriver` 与 `entDialect` 并归一化底层驱动 DSN（含 MySQL RFC URL 到 `tcp(host:port)` DSN 与 SQLite 前缀剥离）。
  - 在 `servora/infra/entgo` 中提供 `OpenDB(cfg *dbv1.Database, opts ...OpenOption) (*sql.DB, func(), error)`（含可选方言约束 `WithRequiredDialect(dialect.Postgres)` 与连接探活 `PingContext`），替换 `plateau` 中 `identity` 与 `blog` 重复的 `NewSQLDB` 实现。
  - 将 `plateau` 各服务 `bootstrap.yaml`、`deploy/k8s` 3 份环境密钥清单、`deploy/k8s/README.md`、`config_test.go` 及集成测试中的 `driver` + `source`（`*_DATABASE_SOURCE`）干净切换为单一 `dsn` 与 `*_DATABASE_DSN`。
- **R8 (`plateau` Identity OIDC 私有配置强类型化)**：
  - 在 `plateau/app/identity/service/internal/conf/identity_oidc.proto` 包顶层定义中文注释的 `enum ApplicationType`（`UNSPECIFIED` 默认 Web、`WEB`、`USER_AGENT`、`NATIVE`）与 `enum TokenEndpointAuthMethod`（`UNSPECIFIED` 默认 Basic、`CLIENT_SECRET_BASIC`、`CLIENT_SECRET_POST`、`NONE`），将 `OAuthClient.application_type` 与 `token_endpoint_auth_method` 改为强类型枚举 + `defined_only = true`，同步简化 `app/identity/service/internal/oidc/initializer.go` 并完善中文配置注释。
- **R9 (规范文档沉淀)**：
  - 更新 `.trellis/spec/servora/proto/annotations.md` 与 `.trellis/spec/servora/framework/providers.md`，明确“封闭协议/标准选项用 `enum` + `defined_only`，开放式可插拔驱动/后端扩展点保持 `string`”、凭据字段 `redact` 必标规则以及 `Database.dsn` / `entgo.OpenDB` 契约。

## Acceptance Criteria

- [ ] `servora` 生成物最新且零漂移：在 `../servora` 下执行 `GOWORK=off just fmt-proto-check`、`GOWORK=off just lint-proto`、`GOWORK=off just gen-check`、`GOWORK=off just verify-versions`、`GOWORK=off just web-test`、`GOWORK=off just lint`、`GOWORK=off just build`、`GOWORK=off just test` 全部通过。
- [ ] `ClickHouse`、`Kafka`、`Consul`、`Cookie` 及 `plateau` `identity_oidc` 的非法枚举值在 `config.Scan` 或 `Apply()` 阶段即返回校验错误；`ClickHouse` 原生支持 `COMPRESSION_LZ4HC`；`Kafka` 配置 `REQUIRED_ACKS_NONE` 时正确产出 `kgo.NoAck()`，未指定时维持 `AllISRAcks()`；`Consul` 显式 `SCHEME_HTTP` + `tls.enable: true` 返回明确错误。
- [ ] `openfga.New`、`entgo.NewDriver`、`entgo.OpenDB` 及所有 `infra` 构造器均不原地修改调用方传入的 Proto 消息指针。
- [ ] `ClickHouse.password`、`Redis.password`、`OpenFGA.api_token`、`Mail.SMTP.password`、`Database.dsn` 的生成代码包含脱敏方法并经测试验证。
- [ ] `entgo` 单测完整覆盖 `postgres://`、`postgresql://`、`pgx://`、`mysql://`（标准 URL 与 `tcp(...)` 形式）、`sqlite://` / `sqlite3://`（内存库与文件路径）、缺失/未知 scheme、`WithDB` 借用连接池以及 `OpenDB` 方言约束校验。
- [ ] `plateau` 全仓执行 `just conf` 后私有配置生成物无漂移，无残留的 `dbCfg.GetDriver()`、`dbCfg.GetSource()`、`*_DATABASE_SOURCE` 或 `required_acks: -1`；在跨仓 `go.work` 环境下 `just k8s::validate`、`golangci-lint` 与全量 Go 竞态单测通过。

## Out of Scope

- **开放式插件/驱动扩展点字段**：如 `plateau.security.audit.v1.AuditEmitter.backend`（支持通过 `WithBackend(name, fn)` 按需插拔任意后端实现），保持 `string` 不枚举化。
- **`Redis.network` 枚举化**：保持 `string` 以原生透传 Go `net.Dial` 支持的 `tcp`、`tcp4`、`tcp6`、`unix`。
- **ClickHouse HTTP 协议模式与压缩级别（`Compression.Level`）参数暴露**。
- **远端 Git tag 推送与发版**：本地提交阶段不自动推送远端标签；`plateau/go.mod` 的正式锁版本号升级待 `servora` 发版后单独执行。
