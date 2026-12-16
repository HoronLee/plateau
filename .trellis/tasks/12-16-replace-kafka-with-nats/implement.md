# 实施计划：使用 NATS JetStream 替换 Plateau Kafka 并统一 Servora Infra 构造契约

> 按真实依赖顺序编排：先完成母框架 `../servora` 的 NATS 新增与既有 `infra/*` 构造统一并通过其独立 `GOWORK=off` 门禁，再在跨仓联调下完成 `plateau` 全量替换、单测与本地 Tilt 实测验收，最后更新文档规范并在 `../servora` 发版后锁定 `plateau/go.mod`。

---

## 阶段 1：母框架 `../servora` 新增 NATS 模块与统一 `infra/*` 构造契约

### 步骤 1.1：新增精简 NATS 配置 Proto 并生成产物
- [x] 新增 `../servora/proto/servora/infra/nats/v1/config.proto`（全中文注释、`section = true`、`section_key = "nats"`，仅含 `urls`、`name`、`timeout`、`tls`、`auth{token, username, password, credentials_file}` 及脱敏标注）。
- [x] 执行代码生成输出 `../servora/api/go/servora/infra/nats/v1/` 及对应 TS 生成物，确认 `Apply()` 与递归 `Redact()` 生效。
- [x] 验证通过：
  ```bash
  cd ../servora && GOWORK=off just fmt-proto-check && GOWORK=off just lint-proto && GOWORK=off just gen && GOWORK=off just gen-check
  ```

### 步骤 1.2：新增独立子模块 `../servora/infra/nats`
- [x] 新增 `../servora/infra/nats/go.mod`（模块名 `github.com/Servora-Kit/servora/infra/nats`，`go`/`toolchain` 与锁版本同仓对齐，相对路径 `replace github.com/Servora-Kit/servora => ../..`，引入 `github.com/nats-io/nats.go` 最新稳定版与测试依赖 `github.com/nats-io/nats-server/v2`）。
- [x] 新增 `../servora/infra/nats/nats.go`：仅暴露 `BuildOptions`、`New`（必填）、`NewOptional`（可选，未配置返回 `(nil, func() {}, nil)`），内含 `proto.Clone` + `Apply()`、`Auth` 互斥校验、`svrtls.BuildClientTLS`、`slog` 连接与异步发布错误回调、`cleanup` 优雅 `PublishAsyncComplete` + `Drain`。
- [x] 新增 `../servora/infra/nats/nats_test.go`：覆盖配置校验、互斥认证、脱敏、入参不可变、`NewOptional` 返回非 `nil` noop cleanup，以及嵌入式 `nats-server/v2` 真实连通、Token/UserPass 认证、JetStream 发布与排空。
- [x] 验证通过：
  ```bash
  cd ../servora/infra/nats && GOWORK=off go mod tidy && GOWORK=off go test -race -count=1 ./...
  ```

### 步骤 1.3：新增独立子模块 `../servora/transport/server/nats`
- [x] 新增 `../servora/transport/server/nats/go.mod`（相对路径 `replace` 指向 `../../..` 与 `../../../infra/nats`）。
- [x] 新增 `../servora/transport/server/nats/options.go` 与 `server.go`：实现 `BatchHandler`、`Subscription`、`ServerOption` 与 Kratos `transport.Server`（启动期 `AccountInfo` 探活 + 仅 `ErrStreamNotFound` 且 `StreamConfig != nil` 时建流 + `CreateOrUpdateConsumer`、基于 `cons.Messages()` 批聚合、成功 `Ack`、失败 `NakWithDelay` + 退避节流、`Stop` 尾批排空）。
- [x] 新增 `../servora/transport/server/nats/server_test.go`：嵌入式 `nats-server/v2` 覆盖多订阅聚批、定时刷盘、缺流快速失败、缺失自建且不覆写已有流配置、失败 `NakWithDelay` 重投及停机排空。
- [x] 验证通过：
  ```bash
  cd ../servora/transport/server/nats && GOWORK=off go mod tidy && GOWORK=off go test -race -count=1 ./...
  ```

### 步骤 1.4：统一既有 `../servora/infra/*` 构造契约并修复 `NewOptional` nil-cleanup
- [x] 修改前对受影响符号执行 GitNexus `impact` 分析。
- [x] 更新 `../servora/infra/redis/{redis,redis_test}.go`：`NewOptional` 未配置返回 `(nil, func() {}, nil)`，补充调用 `cleanup()` 不 panic 断言。
- [x] 更新 `../servora/infra/meilisearch/{meilisearch,meilisearch_test}.go`：同上。
- [x] 更新 `../servora/infra/s3/{s3,s3_test}.go`：同上。
- [x] 更新 `../servora/infra/clickhouse/{clickhouse,clickhouse_test}.go`：将 `NewConnOptional(ctx, cfg)` 统一替换为 `New(cfg) (driver.Conn, func(), error)` 与 `NewOptional(cfg) (driver.Conn, func(), error)`（未配返回 `(nil, func() {}, nil)`）。
- [x] 更新 `../servora/infra/kafka/{kafka,kafka_test}.go` 与 `../servora/transport/server/kafka/server.go`：`BuildOpts` → `BuildOptions`，`New(cfg, l)` 改为必填（未配报错），`NewOptional(cfg, l)` 改为可选并返回 `(nil, func() {}, nil)`，移除冗余 `NewClient`。
- [x] 更新 `../servora/infra/openfga/{client,client_test}.go`：补充对称 `NewOptional(cfg) (*fgaclient.OpenFgaClient, error)`。
- [x] 确认 `../servora/go.mod` 零 `nats.go` / `nats-server` 依赖，并验证 `../servora` 全量独立门禁通过：
  ```bash
  cd ../servora && GOWORK=off just verify-versions && GOWORK=off just lint && GOWORK=off just build && GOWORK=off just test && GOWORK=off just web-test
  ```

---

## 阶段 2：Plateau 审计后端、6 个微服务与 ClickHouse 调用方切换

> 联调准备：在 `../servora` 正式发版前，通过父目录未跟踪的 `go.work` 关联 `../servora`、`../servora/infra/{nats,clickhouse,redis,meilisearch,s3,openfga}`、`../servora/transport/server/nats` 与 `plateau`。

### 步骤 2.1：新增 `plateau/security/audit/nats`、删除 `security/audit/kafka` 并精简 `AuditEmitter`
- [x] 精简 `proto/plateau/security/audit/v1/config.proto`（仅保留 `enabled` 与 `subject`，移除冗余 `backend` 字段）与 `security/audit/auditor.go`（移除 `WithBackend` / `New` 分发层），重新生成公开 Proto 产物。
- [x] 新增 `security/audit/nats/nats.go` 与 `security/audit/nats/nats_test.go`（`NewDefault`、`New`、`EncodeMsg`、`DecodeMsg`；CloudEvents v1.0 NATS `ce-` 头双模式、大小写不敏感解码、`PublishMsgAsync` + `WithMsgID(event.ID())` 非阻塞发布；测试内嵌 `nats-server/v2`）。
- [x] 删除 `security/audit/kafka/`，清理 `security/audit/{auditor,event,audit_test}.go` 残留引用。
- [x] 验证通过：
  ```bash
  go test -race -count=1 ./security/audit/...
  ```

### 步骤 2.2：同步 `plateau` 中 `infra/clickhouse` 新构造器调用方
- [x] 更新 `infra/logging/reader.go` 与 `infra/logging/reader_test.go`：`pkgch.NewConnOptional` → `pkgch.New`（复用返回的 `cleanup`）。
- [x] 更新 `app/audit/service/internal/data/data.go` 与 `event_test.go`：移除手写 `NewClickHouseConn`，直接在 `ProviderSet` 注入 `pkgch.New`；测试切至 `pkgch.New`。
- [x] 更新 `app/cloudrun/service/internal/data/revision_logs_test.go`：`pkgch.NewConnOptional` → `pkgch.New`。

### 步骤 2.3：改造 `app/audit/service` 私有配置与入站 NATS 服务端
- [x] 更新 `app/audit/service/internal/conf/audit.proto`（`stream` / `subject` / `consumer` / `auto_create_stream` / `batch_size` / `flush_interval` / `retention_days`）并执行 `just conf`。
- [x] 更新 `app/audit/service/configs/audit.yaml`，删除 `configs/kafka.yaml`，新增 `configs/nats.yaml`。
- [x] 新增 `app/audit/service/internal/server/nats.go` 与 `nats_test.go`（`NewNATSServer` + 嵌入式 `nats-server/v2` 测试双模式解码、坏帧跳过、ClickHouse 写失败退避重试与成功后再确认），删除 `kafka.go` 与 `kafka_test.go`。
- [x] 更新 `app/audit/service/internal/server/server.go`、`internal/service/event.go`、`cmd/server/{main,wire,config_test}.go`。
- [x] 验证通过：
  ```bash
  just conf && just wire && go test -race -count=1 ./app/audit/...
  ```

### 步骤 2.4：切换 5 个业务生产服务并清理 Plateau Kafka 依赖
- [x] 切换 `identity`、`admin`、`resourcemanager`、`cloudrun`、`blog` 的配置文件：删除 `configs/kafka.yaml`，新增 `configs/nats.yaml`（`urls`、`name`、`auth.token: "${NATS_TOKEN:}"`），精简 `configs/audit_emitter.yaml`（仅保留 `enabled` 与 `subject: "${AUDIT_NATS_SUBJECT:plateau.audit.events}"`）。
- [x] 切换上述 5 个服务的 Go 装配与配置测试：`internal/data/data.go`（`infrakafka.New` → `infranats.NewOptional`）、`internal/server/server.go`（`auditkafka.NewDefault` → `auditnats.NewDefault`）、`cmd/server/{main,wire,config_test}.go`。
- [x] 更新 `app/admin/service/internal/server/audit_integration_test.go`：切换为嵌入式 `nats-server/v2` + `pkgch.New`，同步动态生成的 `nats.yaml` / `audit.yaml` / `audit_emitter.yaml`。
- [x] 运行 `just wire` 重生全部 6 个服务 `wire_gen.go`，清理 `go.mod`、`renovate.json5` 中的 `franz-go` 与 `servora/*/kafka` 依赖，验证全仓零 Kafka 残留并通过编译与竞态单测。

---

## 阶段 3：Kubernetes 清单、Tiltfile 与本地集群实测验收

### 步骤 3.1：替换 K8s 基础设施清单与 Tilt 编排
- [x] 新增 `deploy/k8s/infra/nats.yaml`（`nats-data` 1Gi PVC、`Deployment/nats` 使用 `nats:2.15.4-alpine` + `-js -sd /data -m 8222` + `/healthz?js-server-only=true` 与 `/healthz?js-enabled-only=true` 探针、`Service/nats`）。
- [x] 删除 `deploy/k8s/infra/kafka.yaml` 与 `deploy/k8s/infra/configs/create-topics.sh`。
- [x] 更新 `deploy/k8s/infra/kustomization.yaml`、`deploy/k8s/apps/configmap-env.yaml`、`deploy/k8s/overlays/prod/{kustomization,secret-env.example}.yaml`（注明生产参考 `https://github.com/nats-io/k8s`）与 `Tiltfile`。
- [x] 验证清单渲染通过：
  ```bash
  just k8s::validate
  ```

### 步骤 3.2：复用本地 Tilt K8s 集群端到端验收
- [x] 在当前本地 Tilt K8s 集群应用更新，确认 `nats` Pod Ready 且集群内无 `kafka` 与 `kafka-provision` 负载。
- [x] 核查 `nats` Pod 内存占用（实测 14.67MB，远低于 100MB 目标）及 `audit-service` 自动建流与消费绑定日志。
- [x] 触发真实认证操作，验证事件经 NATS JetStream 批写入 ClickHouse 并携带完整 `trace_id`。

---

## 阶段 4：代码巡检、文档规范同步与双仓门禁收尾

### 步骤 4.1：跨文件巡检与静态门禁
- [x] 巡检新增与修改文件：合并可复用私有辅助函数、清理多余 `nil` 判空；运行 GitNexus `detect_changes` 核查变更影响。
- [x] 执行全仓静态检查：
  ```bash
  just lint && just fmt-proto-check && just k8s::validate
  ```

### 步骤 4.2：同步文档与 Trellis 规范
- [x] 更新 `README.md`、`AGENTS.md`、`TODO.md`、`app/AGENTS.md`、`security/AGENTS.md`、`manifests/AGENTS.md`、`docs/identity.md`、`deploy/k8s/README.md`、`../servora/AGENTS.md`。
- [x] 更新 `.trellis/spec/servora/framework/{index,providers,transport,kafka,nats}.md`、`.trellis/spec/servora/proto/annotations.md`、`.trellis/spec/servora/index.md`。
- [x] 更新 `.trellis/spec/plateau/infra/{index,clickhouse,nats}.md`（替换 `kafka.md`）、`.trellis/spec/plateau/security/audit.md`、`.trellis/spec/audit/backend.md`、`.trellis/spec/plateau/project/boundaries.md`。

### 步骤 4.3：双仓锁版本闭环（用户确认发版后执行）
- [x] 提交 `../servora` 并经用户确认发布新版本（`v0.19.1`）。
- [x] 在 `plateau` 升级 `go.mod` 指向 `v0.19.1` 并脱离临时 `go.work`，运行最终独立门禁：
  ```bash
  GOWORK=off just gen-check && GOWORK=off just lint && GOWORK=off CGO_ENABLED=0 go build ./... && GOWORK=off just test && just k8s::validate
  ```

---

## 高风险点与回退点

1. **高关注点 1（`servora` 根模块纯净度）**：新增 `infra/nats` 与 `transport/server/nats` 时严禁污染 `../servora/go.mod`，务必在 `../servora` 下以 `GOWORK=off` 通过 `just verify-versions` 与 `just build`。
2. **高关注点 2（`infra/clickhouse` 构造签名迁移）**：`NewConnOptional` 替换为 `New` / `NewOptional` 后，确认 `plateau/infra/logging/reader.go`、`app/audit/service/internal/data/data.go` 及全部测试正确调用返回的 `cleanup` 防止连接泄漏。
3. **高关注点 3（`audit_integration_test.go` 动态 YAML）**：同步更新测试内嵌的多段动态 YAML 字符串为 `nats.yaml` / `audit.yaml` / `audit_emitter.yaml`。
4. **回退点**：`../servora` 完整保留 `infra/kafka` 与 `transport/server/kafka`；`plateau` 侧任何步骤受阻可直接 `git checkout` 回退，ClickHouse 表与历史审计数据不受影响。
