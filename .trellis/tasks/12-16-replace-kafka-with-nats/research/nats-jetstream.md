# NATS JetStream 选型与 SDK 调研笔记

## 1. 候选中间件对比

| 维度 | NATS JetStream | Redpanda（Kafka 兼容） | Tansu / Nisshi（Kafka 兼容） |
| --- | --- | --- | --- |
| 实现语言与形态 | Go 单静态二进制 | C++（Seastar） | Rust 单二进制（无状态 Broker） |
| 官方容器镜像 | `nats:2.15-alpine`（压缩 ~10MB，解压 ~20MB） | ~500MB+ | 轻量 Rust 镜像 |
| 本地内存占用 | 开启 JetStream 文件存储空闲 **~30–60MB** | Seastar 预分配，最低约 **1GB RAM**（需 `--memory=1G --smp=1`） | ~几十 MB（存储外置 PostgreSQL / S3 / SQLite） |
| 开源协议 | **Apache 2.0**（CNCF 孵化） | Source-Available（免费社区版全球限 50 核，商业托管受限） | **Apache 2.0** |
| 生产高可用 | 内置 3 节点 Raft 集群，官方 `nats-io/k8s` Helm Chart | 内置 Raft，但硬件门槛高 | 较新（并入 Solace 更名 Nisshi），写压力转嫁底层 PG/S3 |
| Go 测试生态 | `github.com/nats-io/nats-server/v2/server` 支持进程内毫秒级启动真实 JetStream | 需外部容器 | 需外部容器或额外存储 |

## 2. 最新稳定版本（2026-12 实查）

- Go 客户端：`github.com/nats-io/nats.go` 最新稳定版 **`v1.56.0`**（`go list -m -versions` 核实）
- 嵌入式测试服务端：`github.com/nats-io/nats-server/v2` 最新稳定版 **`v2.15.4`**（`go list -m -versions` 核实）
- 容器镜像：官方 Docker Hub `nats` 镜像支持 `nats:2.15.4-alpine` / `nats:2.15-alpine`（不附加 `@sha256`）

## 3. `nats.go` 现代 JetStream API 要点（Context7 核实）

- **入口**：`js, err := jetstream.New(nc, opts...)`，分离管理接口与核心连接；常用构造选项含 `jetstream.WithDefaultTimeout(d)`、`jetstream.WithPublishAsyncMaxPending(n)`、`jetstream.WithPublishAsyncErrHandler(cb)`。
- **异步发布与去重**：
  - `ackF, err := js.PublishMsgAsync(msg, jetstream.WithMsgID(id))`（现代 `jetstream` 包的异步发布不传 `ctx`，立即返回 `PubAckFuture`）；
  - `jetstream.WithMsgID(event.ID())` 写入 `Nats-Msg-Id` 头，配合 Stream `Duplicates` 窗口实现服务端幂等去重；
  - 优雅关闭前可通过 `select { case <-js.PublishAsyncComplete(): case <-ctx.Done(): }` 有界等待在途发布确认，再调用 `nc.Drain()`。
- **流与消费者管理**：
  - `js.Stream(ctx, name)` 查询已有 Stream，`js.CreateStream(ctx, cfg)` / `js.CreateOrUpdateStream(ctx, cfg)` 幂等创建或更新；
  - `js.CreateOrUpdateConsumer(ctx, stream, jetstream.ConsumerConfig{Durable: name, FilterSubject: subject, AckPolicy: jetstream.AckExplicitPolicy, ...})` 幂等确保持久化 Pull Consumer。
- **拉取批消费与显式确认**：
  - `cons.Fetch(batchSize, jetstream.FetchMaxWait(d))` 或 `cons.Messages(jetstream.PullMaxMessages(n), ...)`；
  - 消息确认：`msg.Ack()`（批处理成功后确认）、`msg.NakWithDelay(backoff)`（批处理失败后由服务端退避重投）、`msg.InProgress()`（长处理续期）。
- **认证与加密选项**：
  - `nats.Token(token)`、`nats.UserInfo(user, pass)`、`nats.NkeyOptionFromSeed(seedFile)` / `nats.Nkey(pub, sigCB)`、`nats.UserCredentials(credsFile)`、`nats.Secure(tlsCfg)`（直接接入 `servora/security/tls.BuildClientTLS`）。

## 4. CloudEvents v1.0 NATS 协议绑定要点

- 与 Kafka 的 `ce_` 下划线前缀不同，CloudEvents 官方 NATS 协议绑定规定 Binary 模式使用 **`ce-`** 连字符前缀（与 HTTP 协议绑定一致）：
  - `ce-specversion`、`ce-id`、`ce-source`、`ce-type`、`ce-subject`、`ce-dataschema`、`ce-time`、`ce-<extension>`（含 `ce-traceparent`、`ce-tracestate`）；
  - `content-type` 承载载荷媒体类型（Structured JSON 模式为 `application/cloudevents+json`）。
- NATS `nats.Header` 底层为 `textproto.MIMEHeader` 映射（`Get`/`Set` 做规范大小写归一，如 `Ce-Specversion`），解码端统一按 `strings.ToLower` 匹配 `ce-` 前缀和 `content-type` 即可做到大小写无关兼容。

## 5. Kubernetes 部署与探针要点

- 单节点本地启动参数：`-js -sd /data -m 8222`（开启 JetStream、文件存储目录 `/data`、HTTP 监控端口 `8222`）。
- 官方推荐 K8s 探针：
  - `readinessProbe`：`httpGet` `/healthz?js-server-only=true` on `:8222`（确认节点与 JetStream 服务端就绪，避免因个别客户端流状态波动导致误摘流）；
  - `livenessProbe`：`httpGet` `/healthz?js-enabled-only=true` on `:8222`（仅在 JetStream 子系统故障时触发重启）。
- 生产环境高可用部署参考官方 `https://github.com/nats-io/k8s` Helm Chart（3 节点 StatefulSet + Raft JetStream + TLS/Auth）。
