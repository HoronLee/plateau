# Kafka 连接与消费传输

适用于 `../servora/infra/kafka` 客户端构造子模块与 `../servora/transport/server/kafka` 非泛型入站批消费 `transport.Server` 子模块。

## 1. 核心签名

- 配置源：[`proto/servora/infra/kafka/v1/config.proto`](../../../../../servora/proto/servora/infra/kafka/v1/config.proto)（`package servora.infra.kafka.v1`，`message Kafka`，`section = true` 对应 `kafka:` 段）。
- 连接构造（`github.com/Servora-Kit/servora/infra/kafka`）：
  - `BuildOpts(cfg *kafkapb.Kafka, extra ...kgo.Opt) ([]kgo.Opt, error)`
  - `NewClient(ctx context.Context, cfg *kafkapb.Kafka, extra ...kgo.Opt) (*kgo.Client, error)`
  - `NewOptional(ctx context.Context, cfg *kafkapb.Kafka, extra ...kgo.Opt) (*kgo.Client, error)`
  - `WithSlogLogger(l *slog.Logger) kgo.Opt`
  - `New(cfg *kafkapb.Kafka, l *slog.Logger) (*kgo.Client, func(), error)`
- 入站消费传输层（`github.com/Servora-Kit/servora/transport/server/kafka`）：
  - `type BatchHandler func(ctx context.Context, records []*kgo.Record) error`
  - `NewServer(cfg *kafkapb.Kafka, opts ...ServerOption) (*Server, error)`（实现 Kratos `transport.Server`）

## 2. 行为契约

- `NewOptional` 返回三态语义：`cfg == nil` 或 `brokers` 为空返回 `(nil, nil)`；配置非法或 `Ping` 失败关闭临时客户端并返回 `(nil, err)`；成功返回 `(client, nil)`。
- `New` 面向 DI 注入：`cfg == nil` 或 `brokers` 为空返回 `(nil, noopCleanup, nil)`；已配置时执行 `Ping` 校验并返回清理函数，清理函数在 `client.Close()` 前以 `DefaultCloseFlushTimeout`（5s）执行 `client.Flush` 刷空缓冲尾批。
- `BuildOpts` 先深克隆 `cfg` 再执行 `Apply()`，默认注入 `MaxBufferedRecords(4096)` 与 `RecordDeliveryTimeout(max(10s, write_timeout))`，并在 `retry_max > 0` 时同步映射 `RequestRetries`、`RecordRetries` 与 `UnknownTopicRetries`；不默认开启 `AllowAutoTopicCreation()`。
- **强类型枚举与幂等写联动**：`required_acks`（`RequiredAcks`）、`compression`（`Compression`）与 `sasl.mechanism`（`Kafka.SASL.Mechanism`，配置 `sasl` 时 `not_in: [0]` 必填）均采用强类型枚举。`REQUIRED_ACKS_UNSPECIFIED` 与 `REQUIRED_ACKS_ALL` 保持 `franz-go` 默认 `AllISRAcks` + 幂等生产写入；当显式配置为 `REQUIRED_ACKS_NONE`（`NoAck`）或 `REQUIRED_ACKS_LEADER`（`LeaderAck`）时，`BuildOpts` 自动附加 `kgo.DisableIdempotentWrite()` 以满足 Kafka 幂等协议约束。`Kafka.sasl` 字段标注 `(servora.redact.v3.value).message.apply = true`，连同 `SASL.password` 的 `(servora.redact.v3.value).string = ""` 保证 `Kafka.Redact()` 递归脱敏。
- `transport/server/kafka.Server` 单实例通过 `WithTopicHandler(topic, handler)` 挂载一个或多个 Topic：
  - 构造期末尾强制注入 `ConsumerGroup`、`ConsumeTopics` 与 `DisableAutoCommit()`（拒绝缺少 `consumer_group`、未注册 `TopicHandler`、空/重复 Topic 或 `AutoCommitMarks`）；
  - 按 Topic 聚合缓冲，达到 `batch_size` 或 `flush_interval` 触发 `BatchHandler(ctx, batch)`；
  - **累积位点提交不变量**：仅当 `BatchHandler` 返回 `nil` 时才统一调用 `CommitRecords(ctx, batch...)`；返回错误时保留整批未提交记录并按 `retry_backoff` 退避重试，严禁在批内前序缓冲未落库时对单条坏消息单独 `CommitRecords`；
  - `Stop(stopCtx)` 先取消拉取，再以独立超时上下文刷空尾批并提交成功批次位点，最后关闭底层客户端。

## 3. 验证

- 在对应子模块运行 `GOWORK=off go test -race -count=1 ./...`。
