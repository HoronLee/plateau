# 平台实验期代码生成命令（MCP）

根 `cmd/protoc-gen-plateau-mcp/` 属于留守 Plateau 迭代的实验期代码生成能力，直接导入并复用母框架公开的 `github.com/Servora-Kit/servora/codegen/{optionmerge,ruleplan,plugintest}`（`plateau/internal/` 已移除）；通用 AuthN/AuthZ/Audit/CRUD/Conf/Errors/Redact/TypeScript-HTTP 插件均位于 `../servora/cmd/`（见 [servora/cmd/plugins](../../servora/cmd/plugins.md)）。

## 插件契约

| 插件 | 输出与入口 |
| --- | --- |
| `protoc-gen-plateau-mcp` | 对含至少一个合并后 `MCP_MODE_ENABLED` 一元 RPC 的文件生成 `*_mcp.pb.go`（`<Service>MCPServer` 接口、`Register*MCPServer`、编译期 Draft 2020-12 `InputSchema`，仅引用 `github.com/HoronLee/plateau/transport/server/mcp`） |

插件在根 `go.mod` `tool` 块声明，Buf 经 `go tool` 调用（见 [generation](../../api/proto/generation.md)）。输出按 operation 确定性排序。

## 校验归属

`protoc-gen-plateau-mcp` 校验 `McpMode`/`ToolSafety`、禁止 `service_default` 设 `name`、强制方法覆盖显式设非零 `mode`、拒绝流式 RPC 声明 `MCP_MODE_ENABLED`、校验工具名 `^[a-zA-Z0-9_-]{1,64}$` 唯一性，并在生成 `InputSchema` 时区分资源创建与局部更新上下文（创建隐藏 `IDENTIFIER`，更新保留 `etag` 且仅强制 `IDENTIFIER`）、投影 `resource_reference` 与 `buf.validate` 约束、处理循环引用 `$defs`。被覆盖声明中的未知枚举也必须检查。

入口：`GOWORK=off go test -race ./cmd/protoc-gen-plateau-mcp/...`；同时审阅生成 diff，不手改产物。
