# 平台基础设施适配规范

适用于 `infra/` 下的 Kubernetes 多集群连接池（`k8s/`）、地域只读处理器（`location/`）、分布式任务队列（`asynq/`）、零 `Any` 强类型长耗时操作（`lro/`、`lro/ent/`）、OpenFGA、ClickHouse、Kafka、Redis、Meilisearch、S3 对象存储、通用缓存（`cache` / `cache/redis`）、Ent（`driver.go`、`tracing.go`、`crud/`、`mixin/`）与 GORM（`slog.go`、`crud/`），以及 `transport/server/kafka`、`transport/server/asynq` 消费传输层。

Mail 仅提供平台共享配置 schema，见 [API 注解](../../api/proto/annotations.md)；发送行为由消费应用拥有，不在平台 infra 下扩张运行时职责。ClickHouse 连接适配由 Plateau 维护。

| 主题 | 何时读取 |
| --- | --- |
| [Kubernetes 多集群与 Locations](k8s.md) | `plateau.infra.k8s.v1.Cluster` 连接池、Cluster Secret 白名单契约、`pcp-*` 定长工作负载 Namespace 与 `infra/location` 共享只读处理器 |
| [OpenFGA](openfga.md) | 配置到官方 SDK client 的映射 |
| [ClickHouse](clickhouse.md) | 可选连接、TLS 与清理责任 |
| [Kafka](kafka.md) | 可选客户端连接、SASL/TLS 与非泛型批消费 `transport.Server` |
| [Asynq 任务队列](asynq.md) | 借用 `infra/redis` 的 `<namespace>:<queue>` 强类型队列客户端、双模编解码、`Snooze`/`Terminal` 与 `transport/server/asynq` |
| [强类型 LRO](lro.md) | 17 列 `OperationMixin`、`Start`/`CreateTx`、15s 滞留自愈、两段式协作取消、CRUD 列表复用与 SSE `WatchOperation` |
| [Ent 软删除](../../../../infra/entgo/mixin/soft_delete.go) | tombstone 字段、默认查询过滤、删除改写与显式 bypass |
| [Redis 客户端与锁](../../../../infra/redis/redis.go) | `plateau.infra.redis.v1.Redis` 官方客户端构造（`New` 必选 / `NewOptional` 可选降级）、TLS 与分布式锁 |
| [Meilisearch](../../../../infra/meilisearch/meilisearch.go) | `plateau.infra.meilisearch.v1.Meilisearch` 官方客户端构造（`New` 必选 / `NewOptional` 可选降级） |
| [S3 对象存储](../../../../infra/s3/s3.go) | `plateau.infra.s3.v1.S3` 官方 AWS SDK v2 客户端构造（双地址 `endpoint` + `public_endpoint` 预签名与幂等公开桶策略） |
| [Cache](../../../../infra/cache/doc.go) | 内存与 Redis Cache-aside 适配及 keyspace 隔离 |
| [Ent Driver & CRUD](../../../../infra/entgo/driver.go) | 基于 `servora.infra.db.v1.Database` 的 `NewDriver`（`WithDB` 借用连接池）、SQL tracing、泛型事务助手 [`InTx`](../../../../infra/entgo/tx.go) 与 [CRUD adapter](../crud/index.md) |
| [GORM 适配](../../../../infra/gorm/slog.go) | `*slog.Logger` 日志适配与 `infra/gorm/crud` 扩展位 |

开发前检查配置源与消费方，区分未配置、配置错误和运行故障。质量检查覆盖配置校验、输入/全局对象隔离、日志归属和资源关闭。入口：`go test ./infra/...`。
