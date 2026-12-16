# 技术设计：使用 NATS JetStream 替换 Plateau Kafka 并统一 Servora Infra 构造契约

## 1. 总体架构与双仓职责划分

```mermaid
flowchart LR
  subgraph Producers["Plateau 业务服务"]
    ID["identity.service"]
    RM["resourcemanager.service"]
    CR["cloudrun.service"]
    AD["admin.service"]
    BL["blog.service"]
  end

  subgraph AuditLib["plateau security/audit/nats"]
    ENC["CloudEvents v1.0 NATS 绑定"]
    PUB["PublishMsgAsync 与 Nats-Msg-Id 去重"]
  end

  subgraph Servora["servora 通用独立子模块"]
    INATS["infra/nats"]
    SNATS["transport/server/nats"]
  end

  NATS[("NATS JetStream: PLATEAU_AUDIT")]

  subgraph AuditSvc["app/audit/service"]
    NSRV["server.NewNATSServer"]
    SVC["EventService.IngestEvents"]
    CH[("ClickHouse: audit.events")]
  end

  Producers --> ENC
  ENC --> PUB
  PUB -.-> INATS
  PUB -->|"异步非阻塞发布"| NATS
  NATS -->|"Durable Pull · audit-consumer"| SNATS
  SNATS --> NSRV
  NSRV --> SVC
  SVC --> CH
```

### 双仓职责与模块分布

| 仓库与路径 | 定位 | 说明 |
| --- | --- | --- |
| `../servora/proto/servora/infra/nats/v1/config.proto` | 通用 NATS 连接配置 Proto | 精简 5 字段，全中文注释，`section_key = "nats"`，生成 `api/go/servora/infra/nats/v1` |
| `../servora/infra/nats/`（独立 `go.mod`） | Layer 1 客户端构造子模块 | 仅暴露 `BuildOptions`、`New`、`NewOptional`，接入 `servora/security/tls` |
| `../servora/transport/server/nats/`（独立 `go.mod`） | Layer 2 批消费传输服务端 | 实现 Kratos `transport.Server`，面向 JetStream Durable Pull Consumer |
| `../servora/infra/{kafka,clickhouse,redis,meilisearch,s3,openfga}/` | 既有通用中间件子模块 | **保留全部模块**，统一 `New`（必填）/ `NewOptional`（可选 + 非 `nil` noop cleanup）契约 |
| `plateau/security/audit/nats/` | 云平台审计 NATS 后端 | 注册 `"nats"` 后端与 `EncodeMsg`/`DecodeMsg`（删除 `security/audit/kafka/`） |
| `plateau/app/audit/service/` | 审计入站消费服务 | 私有 `conf/audit.proto` 切为 NATS 字段，`internal/server/nats.go` 替换 `kafka.go`，`data.go` 改用 `clickhouse.New` |
| `plateau/app/{identity,admin,resourcemanager,cloudrun,blog}/service/` | 审计生产服务 | 配置 `nats.yaml` + `audit_emitter.yaml`、Wire 与 `data.go` / `server.go` 切换 |
| `plateau/deploy/k8s/` & `Tiltfile` | 本地与生产部署编排 | `nats.yaml` 替代 `kafka.yaml` + `create-topics.sh`，取消 `provision` Job |

---

## 2. 配置 Proto 契约设计

### 2.1 `../servora/proto/servora/infra/nats/v1/config.proto`（精简 5 字段）

只保留实际会通过 YAML/环境变量配置的核心连接与认证参数，不堆砌日常不调的底层参数（`DrainTimeout = 5s`、`PublishAsyncMaxPending = 4096`、`ReconnectWait`、`MaxReconnects` 采用代码常量或 `nats.go` 默认值，特殊需求走 `nats.Option` 透传）：

```proto
syntax = "proto3";

package servora.infra.nats.v1;

import "buf/validate/validate.proto";
import "google/protobuf/duration.proto";
import "servora/conf/v1/annotations.proto";
import "servora/redact/v3/redact.proto";
import "servora/security/tls/v1/config.proto";

option go_package = "github.com/Servora-Kit/servora/api/go/servora/infra/nats/v1;natspb";

// NATS 定义通用 NATS / JetStream 客户端连接配置（对应顶层 nats 配置段）。
message NATS {
  option (servora.conf.v1.section) = true;
  option (servora.conf.v1.section_key) = "nats";

  // NATS 节点地址列表（至少包含 1 个地址，如 nats://nats:4222）。
  repeated string urls = 1 [(buf.validate.field).repeated = {
    min_items: 1
    items: {
      string: {min_len: 1}
    }
  }];
  // 客户端连接标识名称（可选，便于 NATS 服务端监控与日志排查）。
  string name = 2;
  // 建连与管理请求超时时间（默认 5s）。
  google.protobuf.Duration timeout = 3 [(servora.conf.v1.field) = {default: "5s"}];
  // 可选 TLS 传输加密配置。
  servora.security.tls.v1.TLS tls = 4;

  // Auth 定义 NATS 客户端身份认证参数（多种方式互斥，全留空表示无认证）。
  message Auth {
    // 静态认证令牌（日志自动脱敏）。
    string token = 1 [(servora.redact.v3.value).string = ""];
    // 认证用户名（需与 password 成对提供）。
    string username = 2;
    // 认证密码（日志自动脱敏，需与 username 成对提供）。
    string password = 3 [(servora.redact.v3.value).string = ""];
    // NATS 凭据文件（.creds，包含 User JWT 与 NKey）路径。
    string credentials_file = 4;
  }
  // 可选身份认证配置。
  Auth auth = 5 [(servora.redact.v3.value).message.apply = true];
}
```

### 2.2 公开 `plateau/proto/plateau/security/audit/v1/config.proto`

**保持无破坏变更**：`AuditEmitter` 作为传输中立配置，继续保留 `enabled`、`backend`（默认 `"noop"`，Plateau 服务配置为 `"nats"`）与 `topic`（默认 `"plateau.audit.events"`，在 NATS 后端映射为发布 Subject）。

### 2.3 私有 `plateau/app/audit/service/internal/conf/audit.proto`

升级为清晰的 NATS JetStream 消费配置（全中文注释，经 `just conf` 重生 `internal/conf/gen/`）：

```proto
syntax = "proto3";

package plateau.internal.audit.conf;

import "buf/validate/validate.proto";
import "google/protobuf/duration.proto";
import "servora/conf/v1/annotations.proto";

option go_package = "github.com/HoronLee/plateau/app/audit/service/internal/conf/gen;conf";

// Audit 定义控制面审计事件的 NATS JetStream 消费与 ClickHouse 保留策略配置。
message Audit {
  option (servora.conf.v1.section) = true;

  // JetStream 审计存储流名称（默认 PLATEAU_AUDIT）。
  optional string stream = 1 [
    (servora.conf.v1.field) = {default: "PLATEAU_AUDIT"},
    (buf.validate.field).string.min_len = 1
  ];
  // 订阅的审计事件 NATS Subject（默认 plateau.audit.events）。
  optional string subject = 2 [
    (servora.conf.v1.field) = {default: "plateau.audit.events"},
    (buf.validate.field).string.min_len = 1
  ];
  // 持久化 Pull Consumer 名称（默认 audit-consumer）。
  optional string consumer = 3 [
    (servora.conf.v1.field) = {default: "audit-consumer"},
    (buf.validate.field).string.min_len = 1
  ];
  // 是否在目标 Stream 不存在时自动创建（本地默认 true；生产交由运维预建并收紧权限时设为 false）。
  optional bool auto_create_stream = 4 [(servora.conf.v1.field) = {default: "true"}];
  // 单批写入 ClickHouse 的最大事件数（默认 200）。
  optional int32 batch_size = 5 [
    (servora.conf.v1.field) = {default: "200"},
    (buf.validate.field).int32 = {
      gt: 0
      lte: 5000
    }
  ];
  // 未满批时的最大刷盘间隔（默认 1s）。
  google.protobuf.Duration flush_interval = 6 [
    (servora.conf.v1.field) = {default: "1s"},
    (buf.validate.field).duration = {
      gt: {seconds: 0}
    }
  ];
  // ClickHouse 审计事件保留天数（默认 180）。
  optional int32 retention_days = 7 [
    (servora.conf.v1.field) = {default: "180"},
    (buf.validate.field).int32 = {
      gte: 1
      lte: 3650
    }
  ];
}
```

---

## 3. `../servora/infra/*` 统一构造契约与 `infra/nats` 设计

### 3.1 中间件子模块统一规范

所有带连接生命周期的通用中间件 `infra/*` 子模块统一遵守以下签名与三态约定：
1. **`New(cfg, ...) (T, func(), error)`（必填，Wire 直接注入）**：`cfg == nil`、核心地址为空、配置校验失败或连通失败时均直接返回错误；成功返回 `(client, cleanup, nil)`。
2. **`NewOptional(cfg, ...) (T, func(), error)`（可选，Wire 或按需降级直接注入）**：
   - 未配置（`cfg == nil` 或核心地址/URL 列表为空）→ 统一返回 **`(nil, func() {}, nil)`**（永不返回 `nil` cleanup，杜绝 Wire 清理链 panic）；
   - 配置非法或连通失败 → 返回 `(nil, nil, err)`；
   - 连接成功 → 返回 `(client, cleanup, nil)`。
3. **`BuildOptions(cfg, extra...) ([]SDKOpt, error)`（按需提供）**：仅被 `transport/server/*` 或需要底层原生 SDK 选项透传的子模块提供（`infra/nats`、`infra/kafka`），消除冗余的 `NewClient` / `NewConnOptional` 命名。
4. **纯无状态 HTTP 客户端（如 `infra/openfga`）**：无需 `func()` cleanup，提供对称的 `New(cfg) (T, error)`（必填）与 `NewOptional(cfg) (T, error)`（未配置返回 `(nil, nil)`）。
5. **入参不可变**：所有构造函数执行 `Apply()` 前必须先 `proto.Clone(cfg)`。

### 3.2 各存量模块统一变更明细

| 模块 | 变更前 | 变更后 | 同步受影响调用方 |
| --- | --- | --- | --- |
| `infra/redis` | `NewOptional` 未配返回 `(nil, nil, nil)` | `NewOptional` 未配返回 `(nil, func() {}, nil)` | `infra/redis/redis_test.go` |
| `infra/meilisearch` | `NewOptional` 未配返回 `(nil, nil, nil)` | `NewOptional` 未配返回 `(nil, func() {}, nil)` | `infra/meilisearch/meilisearch_test.go` |
| `infra/s3` | `NewOptional` 未配返回 `(nil, nil, nil)` | `NewOptional` 未配返回 `(nil, func() {}, nil)` | `infra/s3/s3_test.go` |
| `infra/clickhouse` | 仅 `NewConnOptional(ctx, cfg) (driver.Conn, error)` | `New(cfg) (driver.Conn, func(), error)` + `NewOptional(cfg) (driver.Conn, func(), error)` | `plateau/app/audit/service/internal/data/data.go`（直接注入 `pkgch.New` 移除手写 `NewClickHouseConn`）、`plateau/infra/logging/reader.go`、3 处单测/集成测试 |
| `infra/kafka` | `BuildOpts`、`NewClient`、`NewOptional(ctx,...)`、`New(cfg, l)`（实际为可选语义） | `BuildOptions(cfg, extra...)`、`New(cfg, l)`（必填）、`NewOptional(cfg, l)`（可选 + noop cleanup）、`WithSlogLogger` | `../servora/transport/server/kafka/server.go`、`../servora/infra/kafka/kafka_test.go` |
| `infra/openfga` | 仅 `New(cfg)` | `New(cfg)` + `NewOptional(cfg)`（未配 `api_url` 返回 `(nil, nil)`） | `infra/openfga/client_test.go` |

### 3.3 `../servora/infra/nats` 公开 API（仅 3 个函数）

独立 `go.mod`：`module github.com/Servora-Kit/servora/infra/nats`，依赖 `servora`、`github.com/nats-io/nats.go`、`google.golang.org/protobuf`（测试依赖 `github.com/nats-io/nats-server/v2`）。

```go
const (
    DefaultTimeout                = 5 * time.Second
    DefaultDrainTimeout           = 5 * time.Second
    DefaultPublishAsyncMaxPending = 4096
)

// BuildOptions 克隆 cfg 并执行 Apply()，映射为原生 []nats.Option 并追加 extra。
func BuildOptions(cfg *natspb.NATS, extra ...nats.Option) ([]nats.Option, error)

// New 建立必填的 NATS 连接与现代 jetstream.JetStream 句柄（验证连通），返回带排空的 cleanup。
// cleanup 在 DefaultDrainTimeout 内先等待 PublishAsyncComplete()，再执行 nc.Drain()（失败回退 Close）。
// 调用方如需 Core NATS 连接，直接调用 js.Conn()。
func New(cfg *natspb.NATS, l *slog.Logger) (jetstream.JetStream, func(), error)

// NewOptional 为可选 NATS / JetStream 客户端构造器：
//   - cfg 为空或 urls 为空：返回 (nil, func() {}, nil)
//   - 配置非法或建连失败：返回 (nil, nil, err)
//   - 连接成功：返回 (js, cleanup, nil)
func NewOptional(cfg *natspb.NATS, l *slog.Logger) (jetstream.JetStream, func(), error)
```

- **认证校验规则**：`Auth` 下 `token`、`username+password`、`credentials_file` 三类方式互斥；全留空表示无认证（兼容 YAML `token: "${NATS_TOKEN:}"`）；若仅填 `username` 或 `password` 之一、或同时填多种方式，立即返回明确配置错误。
- **TLS 与日志**：调用 `svrtls.BuildClientTLS(config.GetTls())` 传入 `nats.Secure(tlsCfg)`；`New` / `NewOptional` 挂载断连/重连/错误 `slog` 回调及 `jetstream.WithPublishAsyncErrHandler`（记录 `subject`、`msg_id`、`err`），避免每条消息起协程等待 `PubAckFuture`。

---

## 4. `../servora/transport/server/nats` 模块设计

独立 `go.mod`：`module github.com/Servora-Kit/servora/transport/server/nats`，依赖 `servora`、`servora/infra/nats`、`kratos/v3`、`nats.go`（测试依赖 `nats-server/v2`）。

### 4.1 公开契约

```go
// BatchHandler 处理单次聚批拉取的 JetStream 消息切片。
// 返回 nil 时 Server 对批内全部消息调用 Ack()；返回非 nil 错误时调用 NakWithDelay(retryBackoff)。
type BatchHandler func(ctx context.Context, msgs []jetstream.Msg) error

// Subscription 描述单个 JetStream Durable Pull 订阅绑定。
type Subscription struct {
    Stream         string
    Consumer       string
    FilterSubject  string
    FilterSubjects []string
    // StreamConfig 非 nil 时，启动期检查目标 Stream，仅在 ErrStreamNotFound 时执行 CreateStream（不覆写既有流配置）；
    // StreamConfig 为 nil 时，要求 Stream 已由运维预建，缺失即启动失败。
    StreamConfig   *jetstream.StreamConfig
    // ConsumerConfig 可选补充 AckWait / MaxDeliver / MaxAckPending 等；
    // Server 始终强制 Durable = Consumer、AckPolicy = AckExplicitPolicy 及 FilterSubject(s)。
    ConsumerConfig *jetstream.ConsumerConfig
    Handler        BatchHandler
}

func NewServer(cfg *natspb.NATS, opts ...ServerOption) (*Server, error)
```

`ServerOption` 集合（与 `transport/server/kafka` 对称）：`WithSubscription`、`WithBatchSize`（默认 `100`）、`WithFlushInterval`（默认 `1s`）、`WithRetryBackoff`（默认 `500ms`）、`WithStopTimeout`（默认 `10s`）、`WithLogger`、`WithConnOptions`、`WithJetStreamOptions`。

### 4.2 启动校验、批消费状态机与停机排空

1. **启动期快速失败（`NewServer`）**：
   - 校验 `cfg`、各 `Subscription` 必填字段与 `(stream, consumer)` 去重；
   - 经 `infranats.BuildOptions` 连接 `*nats.Conn` 并构造 `jetstream.JetStream`，在超时上下文内执行 `js.AccountInfo(probeCtx)` 确认 NATS 连通且 JetStream 已开启；
   - 对每个 `Subscription`：调用 `js.Stream(probeCtx, sub.Stream)`，仅当 `errors.Is(err, jetstream.ErrStreamNotFound)` 且 `sub.StreamConfig != nil` 时执行 `js.CreateStream`（绝不覆写既有运维配置）；随后调用 `s.CreateOrUpdateConsumer` 绑定 Durable Pull Consumer；
   - 严守克制原则：不建后台运维重同步或离线补偿循环，故障直接暴露。
2. **批消费循环（`Start(ctx)`）**：
   - 每个 `Subscription` 经 `cons.Messages(jetstream.PullMaxMessages(max(batchSize*2, 100)))` 预取消息并送入批处理循环；
   - 达到 `batchSize` 或 `flushInterval` 触发时执行 `flushBatch`：
     - `Handler` 返回 `nil` → 批内消息逐条 `msg.Ack()`；
     - `Handler` 返回 `err` → 记错误日志、批内消息逐条 `msg.NakWithDelay(s.retryBackoff)` 交由服务端按退避重投，并在本协程等待 `retryBackoff`（可被 `ctx.Done()` 打断）再拉下一批，防止下游 ClickHouse 宕机时高频重试打满负载。
   - `iter.Next()` 遇可恢复错误（如 `jetstream.ErrNoHeartbeat`）记录 `Warn` 后继续；遇 `jetstream.ErrMsgIteratorClosed` 正常退出；遇终端错误（如 `jetstream.ErrConsumerDeleted`）记 `Error` 退出。
3. **优雅停机（`Stop(ctx)`）**：
   - 调用各订阅 `iter.Stop()` 停止拉取新消息；
   - 使用独立有界上下文（继承 `Stop(ctx)` 截止时间或 `s.stopTimeout`）冲刷在途已缓冲尾批（成功 `Ack`，失败立即 `Nak()` 加速重投）；
   - 等待消费协程退出后执行 `nc.Drain()`（失败回退 `nc.Close()`）。

---

## 5. `plateau/security/audit/nats` 与 CloudEvents NATS 协议绑定

新增 `plateau/security/audit/nats` 并**彻底删除 `plateau/security/audit/kafka`**。

### 5.1 公开 API

```go
const (
    DefaultSubject                  = "plateau.audit.events"
    ContentTypeHeader               = "content-type"
    CloudEventsJSONContentType      = "application/cloudevents+json"
    DefaultBinaryDataContentType    = "application/octet-stream"
    CloudEventsHeaderPrefix         = "ce-"
    CloudEventsSpecVersionHeaderKey = "ce-specversion"
)

type Mode int
const (
    BinaryMode Mode = iota
    StructuredJSONMode
)

type Config struct {
    Subject string
    Mode    Mode
    Logger  *slog.Logger
}

func Backend(js jetstream.JetStream) audit.Option
func NewDefault(cfg *auditpb.AuditEmitter, js jetstream.JetStream, l *slog.Logger) (audit.Auditor, error)
func New(js jetstream.JetStream, cfg Config) (audit.Auditor, error)
func EncodeMsg(subject string, event cloudevents.Event, mode Mode) (*nats.Msg, error)
func DecodeMsg(headers nats.Header, data []byte) (*cloudevents.Event, error)
```

### 5.2 协议绑定与异步发布规则

- **Binary Mode（默认）**：按 CloudEvents v1.0 NATS Protocol Binding 写入 `ce-` 连字符头（`ce-specversion`、`ce-id`、`ce-source`、`ce-type`、`ce-subject`、`ce-dataschema`、`ce-time`、`ce-<ext>` 含 `ce-traceparent` / `ce-tracestate`）与 `Content-Type`，`msg.Data` 为载荷副本。
- **Structured JSON Mode**：`Content-Type: application/cloudevents+json`，`msg.Data` 为 `json.Marshal(event)`。
- **解码（`DecodeMsg`）**：遍历 `nats.Header` 对 key 统一 `strings.ToLower`（屏蔽 `textproto.MIMEHeader` 大小写规范化），优先识别 `application/cloudevents+json` 走 Structured，否则按 `ce-specversion` 走 Binary，严格校验必填属性与时间格式。
- **异步发布（`Emit`）**：调用 `a.js.PublishMsgAsync(msg, jetstream.WithMsgID(event.ID()))` 启用 JetStream 去重窗口；编码错误直接返回，发布同步入队失败记结构化错误日志并返回 `nil`（不阻塞业务 RPC），异步 Broker 确认失败由 `infra/nats` 的 `WithPublishAsyncErrHandler` 统一记录。

---

## 6. `app/audit/service` 与 5 个生产服务接入设计

- **`app/audit/service/internal/server/nats.go`**：导出 `NewNATSServer`，根据 `auditCfg.GetAutoCreateStream()` 决定传入默认 `StreamConfig`（`FileStorage`、`LimitsPolicy`、`MaxAge: 7d`、`Duplicates: 2m`）或 `nil`；`handleBatch` 逐条调用 `auditnats.DecodeMsg(msg.Headers(), msg.Data())`，坏帧记 `Warn` 剔除，合法事件批传 `events.IngestEvents`；ClickHouse 写失败直接返回错误触发整批 `NakWithDelay`。
- **`app/audit/service/internal/data/data.go`**：复用统一后的 `pkgch.New` 直接放进 Wire `ProviderSet`，移除手写 `NewClickHouseConn` 样板。
- **5 个生产服务（`identity`、`admin`、`resourcemanager`、`cloudrun`、`blog`）**：删除 `configs/kafka.yaml`，新增 `configs/nats.yaml`（含 `urls: ["${NATS_URL:nats://nats:4222}"]`、`name`、`auth.token: "${NATS_TOKEN:}"`）；更新 `audit_emitter.yaml`（`backend: nats`、`topic: "${AUDIT_NATS_SUBJECT:plateau.audit.events}"`）；切换 `main.go`、`wire.go`、`data.go`（`infranats.NewOptional` 或 `infranats.New`——注：审计默认开启，用 `infranats.NewOptional` 兼容单测关闭审计场景，开启 `"nats"` 后端而 `js == nil` 时 `auditnats.NewDefault` 仍会立即启动报错，与原 `infrakafka.New` 行为一致！）、`server.go`（`auditnats.NewDefault`）与 `config_test.go`。

---

## 7. Kubernetes 清单与 Tiltfile 编排设计

- **新增 `deploy/k8s/infra/nats.yaml`**：`PersistentVolumeClaim/nats-data`（`1Gi`）、`Deployment/nats`（`image: nats:2.15.4-alpine`、`args: ["-js", "-sd", "/data", "-m", "8222"]`、`readinessProbe: /healthz?js-server-only=true`、`livenessProbe: /healthz?js-enabled-only=true`）、`Service/nats`（`4222` / `8222`）。**不设 `nats-provision` Job**。
- **删除**：`deploy/k8s/infra/kafka.yaml` 与 `deploy/k8s/infra/configs/create-topics.sh`。
- **更新**：
  - `deploy/k8s/infra/kustomization.yaml`：切换 `nats.yaml`，移除 `kafka-provision-script`。
  - `deploy/k8s/apps/configmap-env.yaml`：替换为 `NATS_URL`、`AUDIT_NATS_STREAM`、`AUDIT_NATS_SUBJECT`、`AUDIT_NATS_CONSUMER`、`AUDIT_NATS_AUTO_CREATE_STREAM`。
  - `deploy/k8s/overlays/prod/{kustomization,secret-env.example}.yaml`：同步环境变量与可选 `NATS_TOKEN: ""` 模板，注明生产高可用部署参考官方 `https://github.com/nats-io/k8s`。
  - `Tiltfile`：`infra_services` 换为 `'nats'`，移除 `'kafka-provision'`，6 个服务依赖项由 `'kafka-provision'` 换为 `'nats'`。

---

## 8. 兼容、风险与回退方案

- **双仓协作节奏**：先完成 `../servora` 增量与统一改造并通过 `GOWORK=off` 全量门禁；再经父目录未跟踪的 `go.work` 联调 `plateau` 并完成测试与本地 Tilt 实测验收；待用户确认发布 `../servora` 新版（如 `v0.20.0`）后更新 `plateau/go.mod` 锁版本并通过 `GOWORK=off` 最终门禁。
- **嵌入式测试隔离**：测试使用 `nats-server/v2/server`（`Port: -1`、`StoreDir: t.TempDir()`、`JetStream: true`、`t.Cleanup(ns.Shutdown)`），彻底消除外部 Broker 依赖与端口冲突。
- **回退策略**：`../servora` 完整保留 `infra/kafka` 与 `transport/server/kafka`，ClickHouse 表结构与公开 `AuditEmitter` 字段均无破坏性变更；`plateau` 侧可按 git 独立回退，历史审计数据零影响。
