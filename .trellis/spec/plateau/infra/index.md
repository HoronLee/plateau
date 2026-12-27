# 平台基础设施规范

通用连接与客户端由 [Servora 独立子模块](../../servora/framework/providers.md) 提供。开发、生产依赖及边界见[开发约定](../project/development.md)。

`infra/` 保留 Asynq 和 LRO。授权、审计组合共享能力与应用规则：

| 主题 | 何时读取 |
| --- | --- |
| [NATS JetStream](nats.md) / [Audit](../../audit/backend.md) | 审计消费、ClickHouse 持久化、按事件时间计算的 TTL 与内部查询 |
| [实验期 Asynq 队列与调度](asynq.md) | 命名空间任务入队客户端 `infra/asynq`、双模编解码、`Snooze`/`Terminal` 控制与 `transport/server/asynq` 周期/消费服务 |
| [强类型 LRO](lro.md) | 实验期 17 列 `OperationMixin`、`Start`/`CreateTx`、15s 滞留自愈、两段式协作取消、CRUD 列表复用与 SSE `WatchOperation` |
| [OpenFGA 授权模型与部署](openfga.md) | 人类操作与后台服务调用的独立授权、模型与元组分层维护 |

检查入口：`GOWORK=off go test -race ./infra/...`。
