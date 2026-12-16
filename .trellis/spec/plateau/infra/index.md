# 平台基础设施规范

通用数据库（`entgo`、`gorm`）、内存与 Redis 缓存（`cache`、`cache/redis`）、Redis 客户端与分布式锁（`redis`）、NATS JetStream（`nats` 与 `transport/server/nats`）、Kafka（`kafka` 与 `transport/server/kafka`）、OpenFGA SDK 客户端（`openfga`）、ClickHouse（`clickhouse`）、Meilisearch（`meilisearch`）、S3 对象存储（`s3`）及邮件配置 Schema（`servora.infra.mail.v1`）均已归口至母框架 `../servora`，规范详见 [Servora 独立子模块](../../servora/framework/providers.md) 与 [Servora NATS](../../servora/framework/nats.md)。

`plateau/infra/` 仅承载云平台专属控制面与孵化期组件：

| 主题 | 何时读取 |
| --- | --- |
| [Kubernetes 多集群与 Locations](k8s.md) | `plateau.infra.k8s.v1.Cluster` 多集群连接池、集群 UID 解析、`pcp-*` 定长工作负载 Namespace、`ProtoTimestamp` 与 `infra/location` 共享只读处理器 |
| [应用日志和 ClickHouse](clickhouse.md) | `infra/logging` 只读工作负载日志查询、历史翻页与实时追踪 |
| [实验期 Asynq 队列与调度](asynq.md) | 命名空间任务入队客户端 `infra/asynq`、双模编解码、`Snooze`/`Terminal` 控制与 `transport/server/asynq` 周期/消费服务 |
| [强类型 LRO](lro.md) | 实验期 17 列 `OperationMixin`、`Start`/`CreateTx`、15s 滞留自愈、两段式协作取消、CRUD 列表复用与 SSE `WatchOperation` |
| [OpenFGA 平台授权模型与部署](openfga.md) | `manifests/openfga/*.fga` 平台/多租户授权模型、关系元组分层维护与 `servora/infra/openfga` 接入约定 |

检查入口：`GOWORK=off go test -race ./infra/...`。
