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

入口：`GOWORK=off go test -race ./cmd/... ./config/... ./bootstrap/...`。
