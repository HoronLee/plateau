# NATS / JetStream 连接与消费传输

适用于 `../servora/infra/nats` 客户端构造子模块与 `../servora/transport/server/nats` 非泛型 JetStream 拉取批消费 `transport.Server` 子模块。

## 1. 核心签名

- 配置源：[`proto/servora/infra/nats/v1/config.proto`](../../../../../servora/proto/servora/infra/nats/v1/config.proto)（`package servora.infra.nats.v1`，`message NATS`，`section = true` 且 `section_key = "nats"` 对应 `nats:` 段，仅保留 `urls`、`name`、`timeout`、`tls`、`auth` 5 个核心字段）。
- 连接构造（`github.com/Servora-Kit/servora/infra/nats`）：
  - `BuildOptions(cfg *natspb.NATS, extra ...nats.Option) ([]nats.Option, error)`
  - `New(cfg *natspb.NATS, l *slog.Logger) (jetstream.JetStream, func(), error)`
  - `NewOptional(cfg *natspb.NATS, l *slog.Logger) (jetstream.JetStream, func(), error)`
- 入站消费传输层（`github.com/Servora-Kit/servora/transport/server/nats`）：
  - `type BatchHandler func(ctx context.Context, msgs []jetstream.Msg) error`
  - `type Subscription struct { Stream, Consumer, FilterSubject string; FilterSubjects []string; StreamConfig *jetstream.StreamConfig; ConsumerConfig *jetstream.ConsumerConfig; Handler BatchHandler }`
  - `NewServer(cfg *natspb.NATS, opts ...ServerOption) (*Server, error)`（实现 Kratos `transport.Server`）
  - 配置项：`WithSubscription`、`WithBatchSize`、`WithFlushInterval`、`WithRetryBackoff`、`WithStopTimeout`、`WithLogger`、`WithConnOptions`、`WithJetStreamOptions`

## 2. 行为契约

- **直返官方接口**：`infra/nats.New` / `NewOptional` 直接返回官方现代 `jetstream.JetStream`（不定义冗余包装结构体）；调用方如需 Core NATS 连接可直接通过 `js.Conn()` 获取。
- **必填与可选构造**：
  - `New` 为必填构造器：`cfg == nil`、`urls` 为空或包含空白元素时返回错误；连接并启用 JetStream 后返回带异步发布排空与连接 `Drain` 等待（`ClosedHandler` + `DefaultDrainTimeout`）的幂等 `cleanup`；
  - `NewOptional` 为可选构造器：`cfg == nil` 或 `urls` 全为空白（兼容 YAML 空环境变量占位符 `["${NATS_URL:}"]`）返回 `(nil, func() {}, nil)`（保证 `cleanup` 非 `nil`），已配置时委托 `New`。
- **认证互斥与脱敏**：`auth` 支持 `token`、`username+password`、`credentials_file` 三选一互斥（缺半或并存直接报错）；`NATS.auth` 标注 `(servora.redact.v3.value).message.apply = true`，连同 `token`/`password` 确保 `NATS.Redact()` 递归脱敏。
- **入站批消费与流创建策略（`transport/server/nats.Server`）**：
  - 自持独立 NATS 连接，启动前校验 `js.AccountInfo` 确认 JetStream 可用；
  - 仅在 `Subscription.StreamConfig != nil` 且 `js.Stream` 返回 `jetstream.ErrStreamNotFound` 时执行 `js.CreateStream`（绝不覆写既有运维流配置）；`StreamConfig == nil` 时要求 Stream 已由运维预建，缺失则立即失败；
  - 通过 `stream.CreateOrUpdateConsumer` 幂等确保持久化 Pull Consumer（强制 `Durable = Name = Consumer` 与 `AckExplicitPolicy`），按 `batch_size` / `flush_interval` 攒批拉取；
  - **整批原子确认**：仅当 `BatchHandler(ctx, batch)` 返回 `nil` 时逐条 `msg.Ack()`；返回错误时逐条 `msg.NakWithDelay(retryBackoff)` 触发退避重投；`Stop(ctx)` 先取消拉取、在独立有界上下文冲刷尾批，最后等待 `Drain` 完成关闭连接。

## 3. 验证

- 在对应子模块运行 `GOWORK=off go test -race -count=1 ./...`（内嵌 `nats-server/v2` JetStream 自包含测试，无需外部进程）。
