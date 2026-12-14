# 公共 Proto 注解、错误与配置契约

框架源 Proto 统一位于 `proto/servora/<namespace>/v1/`（`redact` 为 `v3`），`option go_package` 指向 `github.com/Servora-Kit/servora/api/go/servora/<namespace>/v1;<alias>`。彻底废弃 `servora.core.v1` 大一统包，所有配置、注解与错误契约按职责就近定义：

- **运行时与治理配置**（全部采用中文注释）：`bootstrap/v1`、`obs/v1`、`transport/{server,client}/v1`、`transport/http/{apidocs,cors}/v1`、`infra/{db,k8s,etcd,consul,nacos,redis,kafka,openfga,clickhouse,meilisearch,s3,mail}/v1`、`config/{etcd,consul,nacos}/v1`、`registry/{k8s,etcd,consul,nacos}/v1`、`security/{tls,jwt,session}/v1`。其中 `OpenFGA` 与 `ClickHouse` 显式声明 `option (servora.conf.v1.section_key) = "openfga"` 与 `"clickhouse"`（YAML 顶层键为 `openfga:` 与 `clickhouse:`）。
- **CRUD 与共享安全错误**：`crud/v1/{errors,page_token}.proto`（`CrudErrorReason`）与 `security/errors/v1/errors.proto`（`SecurityErrorReason`）。
- **安全路由规则注解**：`security/{authn,authz,audit}/v1/annotations.proto`：
  - `AuthnRule`（`50100` `rule` / `50101` `service_default`）：`UNSPECIFIED` / `PUBLIC` / `REQUIRED`；
  - `AuthzRule`（`50100` `rule` / `50101` `service_default`）：`UNSPECIFIED` / `NONE` / `REQUIRED`，`REQUIRED` 必填 `action`、`resource_type` 及唯一 `target`（`resource_id`、`resource_id_field` 或 `resource_name`）；
  - `AuditRule`（`50100` `rule` / `50101` `service_default`）：`UNSPECIFIED` / `DISABLED` / `ENABLED` 及可选 `AuditCategory`（`AUTHN` / `RESOURCE` / `AUTHZ`）。
  - 合并规则遵循 `optionmerge` 语义：方法非零 `mode` 整体替换 `service_default`（不跨层局部补齐 `action` 或 `target`），缺失或零 `mode` 继承非零 `service_default`，双侧无非零 `mode` 不生成该方法规则。

`servora.conf.v1.section`（`50400`）标记顶层配置段，可选 `servora.conf.v1.section_key`（`50402`，必须搭配 `section = true`）显式覆写 YAML 顶层键名；`field`（`50401`）声明互斥的 `default` / `required`；`servora.errors.v1` 为错误枚举声明 HTTP 状态码。

## 配置处理契约

- 配置段、声明字段规则的消息及其父子配置参与生成；普通业务消息不因仅有值约束而批量生成配置方法。
- 唯一接口为 `Apply() error`：成功时默认值补齐、配置检查通过；不读文件、创建连接或启动服务。`config.Scan` / `bootstrap.Scan` 自动调用，独立解码/构造入口须在使用前克隆并调用 `Apply()`；有效对象重复 `Apply` 结果不变。
- `section` 标记默认按消息短名转 `snake_case` 段名（除非显式声明非空 `section_key`），不裁剪后缀；无标记时扫描整份配置。缺段跳过且不填默认值，实际消费模块仍须检查必需参数。
- 默认值只补未设置字段，保留明确的 `0`、`false` 和空字符串；普通父对象缺失时不创建，`Duration` 自身有默认值时可补值。
- 标量需要 `optional` 等原生 presence。`required` 只检查是否明确设置，非空、范围和集合大小由 `buf.validate` 单独声明。

| 输入 | 结果 |
| --- | --- |
| `section_key` 未搭配 `section = true` 或取值为空白 | 生成期报错，包含消息位置 |
| `default` 与 `required` 同时声明，或默认类型不支持 | 生成期报错，包含字段位置 |
| 普通非必填父块缺失 | 保持缺失，不处理子字段 |
| 必填字段缺失 | `Apply` 返回字段路径错误 |
| 明确空字符串且声明最小长度为 1 | 值校验失败 |
| 列表或映射中的消息值为 `nil` | 返回元素位置错误 |

## 配置枚举建模与嵌套脱敏（Code-Spec）

### 1. Scope / Trigger
- 新增或修改 `proto/servora/**/v1/config.proto` 与各服务私有 `app/*/service/internal/conf/*.proto` 时触发。

### 2. Signatures
- 封闭枚举字段：`MyEnum field = N [(buf.validate.field).enum.defined_only = true];`（必填枚举加 `not_in: [0]`）。
- 标量敏感凭据字段：`string secret = N [(servora.redact.v3.value).string = ""];`
- 含敏感字段的单值嵌套子消息：`SubConfig sub = N [(servora.redact.v3.value).message.apply = true];`

### 3. Contracts
- **封闭选项 vs 开放扩展点**：底层协议或 SDK 选项集合封闭固定时（如 `clickhouse.v1.Compression`、`kafka.v1.{RequiredAcks,Compression,Kafka.SASL.Mechanism}`、`consul.v1.Scheme`、`session.v1.SameSite`、Identity 私有 `conf.{ApplicationType,TokenEndpointAuthMethod}`），必须在包顶层（或紧密归属的子消息内）定义强类型 `enum`（`0` 号保留 `*_UNSPECIFIED` 表示采用默认策略），配合 `defined_only = true` 在解码期直接拦截未知值，禁止在 Go 适配层手写 `strings.ToLower/TrimSpace` 解析。反之，支持运行时通过代码注册自定义实现的开放插件扩展点（如 `AuditEmitter.backend` 配合 `WithBackend(name, fn)`，或透传至 `net.Dial` 的 `Redis.network`）必须保持 `string`，不得改为 `enum`。
- **嵌套凭据脱敏传播**：`protoc-gen-redact` 不会自动递归未标注的子消息。凡子消息内含 `(servora.redact.v3.value)` 敏感字段（如 `Mail.smtp`、`Kafka.sasl`、`config/{consul,etcd,nacos}.Source.client`、`registry/{consul,etcd,nacos}.Registry.client`），父字段必须声明 `(servora.redact.v3.value).message.apply = true`，确保对顶层配置段调用 `.Redact()` 时递归脱敏。

### 4. Validation & Error Matrix
- YAML 传入未定义枚举名 -> `protojson` 解码阶段报错拦截。
- Go 代码构造未定义枚举整数（如 `Compression(99)`） -> `Apply()` 触发 `protovalidate` `enum.defined_only` 报错拦截。
- 必填子块中的枚举为 `0`（如 `Kafka.SASL.mechanism = MECHANISM_UNSPECIFIED`） -> `Apply()` 触发 `enum.not_in` 报错拦截。
- 顶层配置段调用 `.Redact()` -> 所有直接敏感字段与标注 `message.apply = true` 的子消息敏感字段均输出为空串或掩码，且原对象不被修改。

### 5. Good/Base/Bad Cases
- **Good**：`kafka.yaml` 配置 `required_acks: REQUIRED_ACKS_ALL`，`SASL` 字段带 `message.apply = true`，`kafkaCfg.Redact()` 不包含 `sasl.password` 明文。
- **Base**：省略枚举字段时解码为 `*_UNSPECIFIED (0)`，由构造函数映射为组件安全默认值（如 `SameSite` 默认 `Lax`、`RequiredAcks` 默认 `AllISRAcks`）。
- **Bad**：在 YAML 中书写旧式魔法数字 `required_acks: -1` 或拼写错误的字符串，或父消息漏加 `message.apply = true` 导致 `mailCfg.Redact()` 泄露 `smtp.password`。

### 6. Tests Required
- 单测须覆盖：合法枚举值构造（含 `0` 默认分支与显式 `NONE` 分支）、越界整数枚举（如 `99`）被 `Apply()` 拒绝、顶层配置段 `.Redact()` 不含任何子消息明文凭据。

### 7. Wrong vs Correct

#### Wrong
```proto
message Mail {
  option (servora.conf.v1.section) = true;
  SMTP smtp = 1; // 漏加 message.apply，Mail.Redact() 会泄露 smtp.password
}
message ClickHouse {
  optional string compression = 9; // 封闭选项用了自由字符串，需手写 switch 解析且易漏项
}
```

#### Correct
```proto
enum Compression {
  COMPRESSION_UNSPECIFIED = 0;
  COMPRESSION_NONE = 1;
  COMPRESSION_LZ4 = 2;
  COMPRESSION_LZ4HC = 3;
  COMPRESSION_ZSTD = 4;
}
message Mail {
  option (servora.conf.v1.section) = true;
  SMTP smtp = 1 [(servora.redact.v3.value).message.apply = true];
}
message ClickHouse {
  Compression compression = 9 [(buf.validate.field).enum.defined_only = true];
}
```

入口：`GOWORK=off go test -race ./cmd/... ./config/... ./bootstrap/...`。
