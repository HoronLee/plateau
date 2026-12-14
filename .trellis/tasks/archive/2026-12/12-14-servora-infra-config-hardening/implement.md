# Implementation Plan: Servora 与 Plateau 基础设施配置契约强类型化与适配层优化

## 1. Ordered Execution Checklist

### Stage 1: 更新 `servora` 配置 Proto 与生成物
- [x] 编辑 `../servora/proto/servora/infra/clickhouse/v1/config.proto`：包顶层新增 `enum Compression`（`UNSPECIFIED`、`NONE`、`LZ4`、`LZ4HC`、`ZSTD`），更新 `compression` 字段并加 `defined_only = true`；为 `password` 添加 `(servora.redact.v3.value).string = ""`。
- [x] 编辑 `../servora/proto/servora/infra/kafka/v1/config.proto`：包顶层新增 `enum RequiredAcks`、`enum Compression`，`SASL` 内嵌套新增 `enum Mechanism`；更新 `required_acks`、`compression`（`defined_only = true`）与 `SASL.mechanism`（`defined_only = true, not_in: [0]`）。
- [x] 编辑 `../servora/proto/servora/infra/consul/v1/config.proto`：包顶层新增 `enum Scheme`（`UNSPECIFIED`、`HTTP`、`HTTPS`），更新 `scheme` 字段并加 `defined_only = true`。
- [x] 编辑 `../servora/proto/servora/security/session/v1/config.proto`：包顶层新增 `enum SameSite`（`UNSPECIFIED`、`LAX`、`STRICT`、`NONE`），更新 `Cookie.same_site` 并加 `defined_only = true`。
- [x] 编辑 `../servora/proto/servora/infra/redis/v1/config.proto`、`../servora/proto/servora/infra/openfga/v1/config.proto`、`../servora/proto/servora/infra/mail/v1/config.proto`：分别为 `Redis.password`、`OpenFGA.api_token`、`SMTP.password` 添加 `(servora.redact.v3.value).string = ""`（并为含敏感子消息的父字段补充 `(servora.redact.v3.value).message.apply = true`）。
- [x] 编辑 `../servora/proto/servora/infra/db/v1/config.proto`：移除 `driver`，替换为单一 `string dsn = 1 [(buf.validate.field).string.min_len = 1, (servora.redact.v3.value).string = ""]`。
- [x] 在 `../servora` 执行 `buf format -w`、`just lint-proto` 与 `GOWORK=off just gen`（必要时 `just gen-fresh`），更新 Go（`api/go`）与 TS（`web/packages/proto-utils/src/gen`）生成物。

### Stage 2: 更新 `servora` 各子模块适配实现与单元测试
- [x] 更新 `../servora/infra/clickhouse/clickhouse.go` 与 `clickhouse_test.go`：移除 `applyCompression` 与 `"strings"`，按 `Compression` 枚举映射（含 `LZ4HC`），复用 `svrtls.BuildClientTLS`，补充枚举校验与 `password` 脱敏单测。
- [x] 更新 `../servora/infra/kafka/kafka.go` 与 `kafka_test.go`：按强类型枚举映射 `RequiredAcks`（含显式 `REQUIRED_ACKS_NONE` / `REQUIRED_ACKS_LEADER` 自动配合 `kgo.DisableIdempotentWrite()`）、`Compression`、`SASL.Mechanism`，复用 `svrtls.BuildClientTLS`，覆盖缺失 `mechanism` 与非法枚举拦截单测。
- [x] 更新 `../servora/infra/consul/client.go` 与 `client_test.go`：按 `Scheme` 枚举映射并拒绝显式 `SCHEME_HTTP` + `tls.enable: true` 冲突组合。
- [x] 更新 `../servora/security/session/session.go` 与 `session_test.go`：按 `SameSite` 枚举映射并测试非法枚举拦截。
- [x] 更新 `../servora/infra/redis/redis.go` 与 `redis_test.go`：移除冗余导出结构体 `Config` 及多层私有包装函数，直接基于克隆并 `Apply()` 后的 `*redispb.Redis` 构造客户端，补充 `password` 脱敏断言。
- [x] 更新 `../servora/infra/openfga/client.go` 与 `client_test.go`：在 `New` 中先 `proto.Clone` 再 `Apply()`，补充入参不变性与 `OpenFGA.api_token`、`Mail.SMTP.password` 脱敏单测。
- [x] 更新 `../servora/infra/entgo/driver.go` 与 `driver_test.go`：实现 `proto.Clone` + `Apply()`、URL scheme 自动识别与 MySQL/SQLite DSN 归一化，新增 `OpenDB`（支持 `WithRequiredDialect`、`WithPingTimeout`）及完整表驱动单测。

### Stage 3: `servora` 全仓独立质量门禁验证
- [x] 在 `../servora` 下以 `GOWORK=off` 依次跑通 `just fmt-proto-check`、`just lint-proto`、`just gen-check`、`just verify-versions`、`just web-test`、`just lint`、`just build`、`just test`。

### Stage 4: 同步更新 `plateau` 配置、私有配置 Proto、数据层与测试
- [x] 编辑 `app/identity/service/internal/conf/identity_oidc.proto`（补齐中文注释，包顶层新增 `enum ApplicationType` 与 `enum TokenEndpointAuthMethod` 并更新字段），执行 `just conf` 重新生成配置代码，并简化 `app/identity/service/internal/oidc/initializer.go`（补充/更新相关单测）。
- [x] 更新 `app/identity/service/internal/data/data.go` 与 `app/blog/service/internal/data/data.go` 中的 `NewSQLDB`，复用 `entdriver.OpenDB(config, entdriver.WithRequiredDialect(dialect.Postgres))`。
- [x] 更新 `app/{identity,blog,resourcemanager,cloudrun}/service/configs/bootstrap.yaml`、`deploy/k8s/overlays/local/secrets.yaml`、`deploy/k8s/overlays/prod/secret-env.example.yaml`、`deploy/k8s/apps/secret-env.example.yaml`、`deploy/k8s/README.md`：切换为 `dsn` 与 `*_DATABASE_DSN`。
- [x] 更新 `app/{identity,audit,admin,resourcemanager,cloudrun,blog}/service/configs/kafka.yaml`：`required_acks: -1` 改为 `required_acks: REQUIRED_ACKS_ALL`。
- [x] 同步更新 `app/{identity,blog,resourcemanager,cloudrun}/service/cmd/server/config_test.go`、`app/identity/service/internal/server/fixture_test.go`、`app/admin/service/internal/server/integration_test.go`、`app/admin/service/internal/server/audit_integration_test.go`。
- [x] 主动巡检两仓改动文件，确认无可进一步合并的重复私有辅助函数与无意义判空防御代码。
- [x] 执行 `plateau` 的 `just fmt-proto-check`、`just k8s::validate`、`golangci-lint` 与全量 Go 竞态单元测试。

### Stage 5: 更新 Trellis Spec 规范文档
- [x] 更新 `.trellis/spec/servora/proto/annotations.md` 与 `.trellis/spec/servora/framework/providers.md`（及 `kafka.md`），沉淀“封闭选项用 `enum` + `defined_only`、开放式插件扩展点保持 `string`”、凭据 `redact` 规则与 `Database.dsn` / `entgo.OpenDB` 规范。

---

## 2. Validation Commands

### `servora` (`../servora`, `GOWORK=off`)
```bash
GOWORK=off just fmt-proto-check
GOWORK=off just lint-proto
GOWORK=off just gen-check
GOWORK=off just verify-versions
GOWORK=off just web-test
GOWORK=off just lint
GOWORK=off just build
GOWORK=off just test
```

### `plateau` (`.`)
```bash
just conf
just fmt-proto-check
just k8s::validate
go test -race -count=1 ./app/... ./infra/... ./security/... ./transport/...
golangci-lint run ./...
```
*(注：修改具体导出符号前通过 GitNexus `impact` 分析影响，提交前分别执行 `detect_changes`。)*

---

## 3. Risky Files & Rollback Points

- **高关注点 1**：`../servora/infra/entgo` 的 MySQL / SQLite URL DSN 归一化 —— 若 URL 中密码含百分号编码特殊字符（如 `%40`、`%2F`）或 SQLite URI 含 `?mode=memory&cache=shared`，必须确保 `url.Parse` / 前缀裁剪不丢失 query 参数或破坏路径；通过表驱动单测全覆盖后再进入 Stage 4。
- **高关注点 2**：`plateau/app/admin/service/internal/server/{integration_test,audit_integration_test}.go` —— 内嵌了多段动态拼接的 YAML 字符串，必须逐处核对 `database.dsn` 与 `kafka.required_acks`，避免遗漏导致集成测试启动子进程解码失败。
- **回滚点**：Stage 3 完成代表 `../servora` 自身 26 个 Go 模块与 TS 包在 `GOWORK=off` 下全部绿灯；若 Stage 4 发现平台侧未预期的契约阻碍，可回退 Stage 4 调整契约后再重新生成。
