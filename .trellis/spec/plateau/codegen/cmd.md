# 平台代码生成命令

根 `cmd/` 的安全与 CRUD protoc 插件及 `internal/codegen/`（`optionmerge`、`ruleplan`、`plugintest`、`protoreach`）属于平台代码生成能力。应用启动入口见 [bootstrap](../../service/backend/bootstrap.md)，微内核通用插件见 [servora/cmd](../../servora/cmd/index.md)。

## 插件契约

| 插件 | 输出与入口 |
| --- | --- |
| protoc-gen-plateau-authn | 每个有规则的 Go 输出目录生成 authn_rules.gen.go，公开 AuthnRules() |
| protoc-gen-plateau-authz | 同理生成 authz_rules.gen.go，公开 AuthzRules() |
| protoc-gen-plateau-audit | 同理生成 audit_rules.gen.go，公开 AuditRules() |
| protoc-gen-plateau-crud | `target=go` 生成 `*_crud.pb.go`（`<Resource>ResourceType`、descriptor、`<Resource>Fields`、客户端可写字段集 `<Resource>UpdateFields`、带 `Validate`/`Format`/`MustFormat` 的资源名 helper，错误引用 `plateau/crud/v1`）；`target=ts` 生成 `*.crud.ts`（`<Resource>ResourceType`、资源名、`*Fields` 与 `*UpdateFields` 常量，导入 `@horonlee/plateau-utils/crud`） |
| protoc-gen-plateau-mcp | 对含至少一个合并后 `MCP_MODE_ENABLED` 一元 RPC 的文件生成 `*_mcp.pb.go`（`<Service>MCPServer` 接口、`Register*MCPServer`、编译期 Draft 2020-12 `InputSchema`，仅引用 `transport/server/mcp`） |

三者使用 protogen、支持 proto3 optional，经 [ruleplan](ruleplan.md) 合并规则和确定分组。输出由 operation 排序；公开函数每次返回新 map 和克隆规则，调用方改返回值不能污染下一次调用。

插件统一在根 `go.mod` `tool` 声明，Buf 经 `go tool` 调用（见 [generation](../../api/proto/generation.md)）。

## 校验归属

AuthN 检查声明 mode；Audit 检查声明 mode 与 category。AuthZ 还校验合并后 REQUIRED 规则的 action、resource_type 和唯一目标，沿 RPC input descriptor 校验字段路径。MCP 校验 `McpMode`/`ToolSafety`、禁止 `service_default` 设 `name`、强制方法覆盖显式设 `mode`、拒绝流式 `ENABLED`、校验工具名 `^[a-zA-Z0-9_-]{1,64}$` 唯一性，并在生成 `InputSchema` 时区分资源创建与局部更新上下文（创建隐藏 `IDENTIFIER`，更新保留 `etag` 且仅强制 `IDENTIFIER`）、投影 `resource_reference` 与 `buf.validate` 约束、处理循环引用 `$defs`。被覆盖声明中的未知枚举也必须检查。

检查合并、未知枚举、字段路径、资源 pattern 冲突、无规则无输出、冲突 Go package、输出排序与返回值隔离。入口：`go test ./cmd/protoc-gen-plateau-authn ./cmd/protoc-gen-plateau-authz ./cmd/protoc-gen-plateau-audit ./cmd/protoc-gen-plateau-crud ./cmd/protoc-gen-plateau-mcp`；同时审阅生成 diff，不手改产物。
