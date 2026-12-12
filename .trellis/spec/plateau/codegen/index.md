# 平台代码生成规范

通用安全规则与 AIP CRUD 生成器（`protoc-gen-servora-{authn,authz,audit,crud}`）以及公开可复用的 `protoc` 插件工具库（`github.com/Servora-Kit/servora/codegen/{optionmerge,ruleplan,protoreach,plugintest}`）均已归口至 [Servora `protoc` 插件](../../servora/cmd/plugins.md)。本目录仅规范留守 Plateau 实验演进期的 `cmd/protoc-gen-plateau-mcp`（直接复用 `servora/codegen`）。

| 主题 | 何时读取 |
| --- | --- |
| [命令与输出](cmd.md) | `protoc-gen-plateau-mcp` 入口、校验、安装与生成文件 |
| [共享规划](ruleplan.md) | `servora/codegen/{optionmerge,ruleplan,plugintest}` 合并排序与测试设施 |

质量检查覆盖显式声明校验、整体覆盖、确定性排序、克隆和编译。入口：`GOWORK=off go test -race ./cmd/protoc-gen-plateau-mcp/...`。改生成器后审阅其真实输出，不手改生成文件。
