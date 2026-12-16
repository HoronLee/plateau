# 使用 NATS JetStream 替换 Plateau Kafka 并统一 Servora Infra 构造契约

## Goal

将 Plateau 平台控制面异步审计与本地/生产默认消息中间件从重型 JVM Apache Kafka 全面替换为轻量云原生 **NATS JetStream**，在母框架 `../servora` 新增精简且与中间件规范一致的通用 NATS 客户端与批消费服务端独立子模块，同时顺手统一 `../servora/infra/*` 中间件子模块的 `New` / `NewOptional` 公开构造契约（修复可选构造器返回 `nil` cleanup 引发 Wire panic 的隐患），并在 Plateau 仓彻底移除 Kafka 运行时依赖、配置与部署清单。

## Confirmed Facts & Decisions

1. **文档与现状依据**：
   - [TODO.md](../../../TODO.md#L15) 明确规划将重型 JVM `Kafka` 替换为轻量云原生消息中间件（如单 Go 二进制 ~20MB 的 **NATS JetStream**，复用 `security/audit.WithBackend` 与 `[]cloudevents.Event` 解耦层）。
   - 全仓仅控制面异步审计链路依赖 Kafka：5 个生产服务（`identity`、`admin`、`resourcemanager`、`cloudrun`、`blog`）经 [security/audit/auditor.go](../../../security/audit/auditor.go) 与 [security/audit/kafka/kafka.go](../../../security/audit/kafka/kafka.go) 异步发布 CloudEvents；[app/audit/service/internal/server/kafka.go](../../../app/audit/service/internal/server/kafka.go) 批消费后交由传输无关的 [app/audit/service/internal/service/event.go](../../../app/audit/service/internal/service/event.go)（`IngestEvents(ctx, []cloudevents.Event)`）写入 ClickHouse `audit.events`。
   - 平台异步任务队列已选定 `Asynq (Redis)`，长耗时任务已选定 `infra/lro (PostgreSQL + Redis Pub/Sub)`，容器日志已选定 OTel Collector → ClickHouse + `infra/logging`。
   - [deploy/k8s/infra/kafka.yaml](../../../deploy/k8s/infra/kafka.yaml) 运行 `apache/kafka:4.4.0`（JVM `-Xms256m -Xmx512m`），且 `kafka-provision` Job 在 [Tiltfile](../../../Tiltfile) 启动时重复起 JVM 执行 `kafka-topics.sh`。
   - 全量盘点 `../servora/infra/*` 发现中间件构造器签名不统一：`redis`/`meilisearch`/`s3` 的 `NewOptional` 未配置时返回 `(nil, nil, nil)`，在 Google Wire（如 [app/blog/service/cmd/server/wire_gen.go](../../../app/blog/service/cmd/server/wire_gen.go#L106-L132)）失败回滚或停机调用 `cleanup()` 时存在 `nil` 函数 panic 风险；`kafka` 的 `New` 与 `NewOptional` 语义倒置；`clickhouse` 仅有 `NewConnOptional(ctx, cfg)` 且无 `cleanup` 返回。
2. **关键产品与架构决策**：
   - **D1（目标选型）**：选定 **NATS JetStream**（Apache 2.0、单 Go 二进制、镜像解压 ~20MB、JetStream 文件存储空闲 ~30–60MB、支持 3 节点 Raft 生产高可用与嵌入式 `nats-server/v2` 自包含测试）；排除 Redpanda（Seastar 最低 ~1GB RAM 且 Source-Available 受限）与 Tansu/Nisshi（生产成熟度不如 NATS 且将写负载转嫁给 PG/S3）。详见 [research/nats-jetstream.md](research/nats-jetstream.md)。
   - **D2（双仓范围与清理）**：`../servora` 只做增量新增与接口统一，完整保留通用独立子模块 `infra/kafka` 与 `transport/server/kafka`；`plateau` 侧本地开发（`deploy/k8s/infra`、`Tiltfile`）、生产配置模板、`security/audit/kafka` 及全部 6 个微服务（含暂停维护的 `app/blog/service`）一次性统一切换至 NATS 并彻底清除 `plateau/go.mod` 中的 `franz-go` 及全部 Kafka 依赖，不维护双轨方案。
   - **D3（模块归属）**：通用配置 Proto `servora.infra.nats.v1`、`infra/nats` 与 `transport/server/nats` 直接落位 `../servora`（独立子模块，保持根模块纯净）；业务相关的 CloudEvents 审计后端 `security/audit/nats` 留在 `plateau`。
   - **D4（部署与迁移）**：本地在 `deploy/k8s/infra/nats.yaml` 提供单节点 JetStream（PVC 文件持久化），取消独立 `provision` Job；生产延续 `deploy/k8s/overlays/prod/` 惯例，仅同步环境变量/Secret 模板并在注释/文档中指引参考官方 `https://github.com/nats-io/k8s` 部署高可用集群。0.x 阶段直接清理旧 `KAFKA_*` 环境变量与 `kafka-data` PVC，不做旧环境变量双读或旧 PVC 在途消息迁移，ClickHouse `audit.events` 表结构不变。
   - **D5（精简配置与不越界兜底）**：`servora.infra.nats.v1.NATS` 仅保留 5 个高频实用顶层字段（`urls`、`name`、`timeout`、`tls`、`auth`），不为压根用不到的底层参数堆砌 YAML 字段；公开 [proto/plateau/security/audit/v1/config.proto](../../../proto/plateau/security/audit/v1/config.proto) 保持传输中立，保留 `AuditEmitter.topic` 映射到 NATS Subject；[app/audit/service/internal/conf/audit.proto](../../../app/audit/service/internal/conf/audit.proto) 私有配置采用清晰 NATS 字段（`stream`、`subject`、`consumer`、`auto_create_stream`）。消费端仅在 `auto_create_stream=true` 且 Stream 缺失时幂等建流，不覆写运维既有配置，不在代码层为运维故障构建额外补录或重放组件。
   - **D6（统一 `servora/infra/*` 中间件构造契约）**：本次顺手统一 `../servora/infra/{nats,kafka,clickhouse,redis,meilisearch,s3,openfga}` 的 `New`（必填）与 `NewOptional`（可选，带清理函数的子模块统一返回无害 `func() {}` 绝不返回 `nil` cleanup），按需保留 `BuildOptions` 供 `transport/server/*` 复用，并同步迁移 `plateau` 对应调用方。

## Requirements

- **R1（母框架 `../servora` 新增通用 NATS 能力）**：
  - 新增中文注释精简配置 Proto `../servora/proto/servora/infra/nats/v1/config.proto`（`section = true`、`section_key = "nats"`，仅含 `urls`、`name`、`timeout`、`tls`、`auth{token, username, password, credentials_file}` 及脱敏标注），经 `just gen` 生成 Go 与 TS 产物。
  - 新增独立子模块 `../servora/infra/nats`（基于 `nats.go` v1.56+ 与现代 `jetstream` API），仅暴露 `BuildOptions`、`New`（必填）与 `NewOptional`（可选，返回无害 `func() {}` cleanup），保持 `../servora` 根模块零 NATS SDK 依赖。
  - 新增独立子模块 `../servora/transport/server/nats`，提供面向 JetStream Durable Pull Consumer 的批消费 Kratos `transport.Server` 实现，支持按 `batch_size` / `flush_interval` 聚批、显式 `Ack`、失败 `NakWithDelay` 退避重投及停机尾批排空；消费端启动期强校验 JetStream 可用性与 Stream/Consumer 就绪。
- **R2（统一 `../servora/infra/*` 中间件公开构造契约）**：
  - `infra/redis`、`infra/meilisearch`、`infra/s3`：`NewOptional` 未配置时改为返回 `(nil, func() {}, nil)`，消除 Wire 清理链 `nil` 函数 panic 隐患并补全回归单测。
  - `infra/clickhouse`：将 `NewConnOptional(ctx, cfg)` 统一为 `New(cfg) (driver.Conn, func(), error)` 与 `NewOptional(cfg) (driver.Conn, func(), error)`（未配置返回 `(nil, func() {}, nil)`），并同步简化 `plateau` 中 `app/audit`、`infra/logging` 与测试调用方。
  - `infra/kafka`：修正语义倒置，`New(cfg, l)` 改为必填（未配置报错），`NewOptional(cfg, l)` 改为可选（未配置返回 `(nil, func() {}, nil)`），`BuildOpts` 统一命名为 `BuildOptions` 并移除冗余 `NewClient`，同步更新 `../servora/transport/server/kafka` 与单测。
  - `infra/openfga`：保持 `New(cfg)` 必填语义并补充对称 `NewOptional(cfg)`（未配置 `api_url` 返回 `(nil, nil)`）。
- **R3（Plateau 审计 NATS 后端与 Kafka 后端移除）**：
  - 新增 `plateau/security/audit/nats`，实现基于 `jetstream.JetStream` 的异步非阻塞 `audit.Auditor` 后端（`PublishMsgAsync` + `WithMsgID(event.ID())` 服务端去重 + 异步失败日志，绝不阻塞业务 RPC 响应），以及遵循 CloudEvents v1.0 NATS Protocol Binding（`ce-` 头前缀 + `Content-Type`）的 Binary / Structured JSON 双模式编解码（`EncodeMsg` / `DecodeMsg`）。
  - 删除 `plateau/security/audit/kafka`，保持审计事件结构、脱敏逻辑、中间件顺序（`AuthN -> Audit -> AuthZ -> Handler`）及 ClickHouse `audit.events` 表结构不变。
- **R4（Plateau 全量 6 个微服务切换与 Kafka 清理）**：
  - 将 `identity`、`admin`、`resourcemanager`、`cloudrun`、`audit`、`blog` 全部 6 个微服务的配置目录、`cmd/server/{main,wire,config_test}.go` 及 `internal/{data,server}/` 切换为 NATS JetStream。
  - 更新 `app/audit/service/internal/conf/audit.proto` 私有配置并重新生成；将 `internal/server/kafka.go` 替换为 `internal/server/nats.go`（`NewNATSServer`），保持批内坏帧剔除不阻断同批合法事件、ClickHouse 写失败保留未确认状态供重投的既有语义。
  - 彻底移除 `plateau/go.mod`、`go.sum`、`renovate.json5` 中的 `franz-go`、`servora/infra/kafka`、`servora/transport/server/kafka` 依赖与规则。
- **R5（本地 K8s 轻量化部署与生产模板同步）**：
  - 新增 `deploy/k8s/infra/nats.yaml`（单节点 `nats:2.15.4-alpine` + `-js -sd /data -m 8222` + `nats-data` PVC + `/healthz` 就绪/存活探针），删除 `deploy/k8s/infra/kafka.yaml` 与 `deploy/k8s/infra/configs/create-topics.sh`。
  - 同步更新 `deploy/k8s/infra/kustomization.yaml`、`deploy/k8s/apps/configmap-env.yaml`、`deploy/k8s/overlays/prod/{kustomization,secret-env.example}.yaml` 与 `Tiltfile`。
- **R6（自包含测试、本地集群验收与文档规范同步）**：
  - `servora/infra/nats`、`servora/transport/server/nats`、`plateau/security/audit/nats`、`app/audit/service/internal/server/nats_test.go` 与 `app/admin/service/internal/server/audit_integration_test.go` 接入嵌入式 `nats-server/v2` 完成自包含 `-race` 测试。
  - 复用本地 Tilt K8s 集群实测验证 NATS 启动、内存占用及端到端审计落盘与查询。
  - 同步更新 `README.md`、`AGENTS.md`、`TODO.md`、`app/AGENTS.md`、`security/AGENTS.md`、`docs/identity.md`、`deploy/k8s/README.md`、`../servora/AGENTS.md` 与 `.trellis/spec/` 相关规范（含统一后的 `providers.md` 构造契约）。

## Acceptance Criteria

- [ ] **AC1（R1, R2 · Servora 独立门禁与构造统一）**：`../servora` 下 `GOWORK=off` 执行 `just fmt-proto-check`、`just lint-proto`、`just gen-check`、`just verify-versions`、`just lint`、`just build`（`CGO_ENABLED=0`）与 `just test` 全部通过；根 `go.mod` 零 `nats.go` / `nats-server` 依赖；`infra/{nats,kafka,clickhouse,redis,meilisearch,s3}` 全部满足 `New` 必填、`NewOptional` 返回非 `nil` noop cleanup 契约且 `infra/kafka` + `transport/server/kafka` 完整保留通过。
- [ ] **AC2（R3, R4, R5 · Plateau 零 Kafka 残留与构建门禁）**：Plateau 活跃代码、配置、K8s 清单、`Tiltfile` 与 `go.mod` 无 Kafka / `franz-go` 依赖与引用（归档任务与历史日志除外）；`just conf`、`just wire`、`just k8s::validate`、`CGO_ENABLED=0 go build ./...`、`just lint` 与全量 Go 竞态测试通过。
- [ ] **AC3（R3, R4, R6 · 自包含测试覆盖）**：无外部消息中间件时，`go test -race` 直接跑通 `security/audit/nats`、`app/audit/service/internal/server`（Binary/Structured 双模式解码、坏帧跳过、ClickHouse 写失败退避重试与成功后再确认）及 `app/admin/service/internal/server` 跨服务审计测试（NATS 部分嵌入式拉起，验证 Trace ID 透传）。
- [ ] **AC4（R5, R6 · 本地 Tilt 集群实测验收）**：复用当前本地 Tilt K8s 集群验证 `nats` Pod 就绪且常驻内存显著低于原 Kafka JVM（目标 < 100MB），集群内无 `kafka` 与 `kafka-provision` 负载；触发真实登录/资源操作后，审计事件经 NATS JetStream 写入 ClickHouse 并可通过 Admin 审计接口查出。
- [ ] **AC5（R1, R4 · 双仓锁版本闭环）**：在 `../servora` 发布新版本（如 `v0.20.0`）并更新 `plateau/go.mod` 锁版本后，`plateau` 在 `GOWORK=off` 下全量门禁通过（发版前允许经本地父级 `go.work` 联调与验收，发版动作待用户确认后执行）。

## Out of Scope

- 删除 `../servora` 既有的 `infra/kafka` 与 `transport/server/kafka` 通用独立子模块。
- 改写 `infra/{etcd,consul,nacos,k8s,entgo,gorm}` 等偏服务治理或 ORM 底层子模块的专用构造签名。
- 在仓内维护生产多节点 NATS StatefulSet / Operator / Helm Chart（生产交由运维参考官方 `https://github.com/nats-io/k8s` 独立部署）。
- 保留旧 `KAFKA_*` 环境变量双读兼容或迁移本地旧 `kafka-data` PVC 中的未消费消息。
- 破坏性修改公开 `plateau.security.audit.v1.AuditEmitter.topic` 字段名。
- 改造异步任务队列（`Asynq/Redis`）、长耗时任务（`infra/lro`）或容器日志链路（OTel → ClickHouse）。
- 未经确认自动推送远端 Git tag 或触发远端发版流水线。
