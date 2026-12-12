# `protoc` 插件

插件生成 descriptor、规则表、资源名及客户端辅助文件，不生成应用 service、biz、data、repository、事务或授权执行器代码。公共注解语义见 [Proto annotations](../proto/annotations.md)，公开可复用的 `protoc` 插件工具库位于根模块 `github.com/Servora-Kit/servora/codegen/{optionmerge,ruleplan,plugintest,protoreach}`（供本仓插件及下游项目自定义 `protoc-gen-*` 插件直接导入，`plugintest` 自动识别调用方单测所在仓库的主模块路径与本地 `go.work`/`replace`）。

## 插件清单与输出契约

| 插件 | 输出与契约 |
| --- | --- |
| `protoc-gen-servora-conf` | 为配置消息生成 `*_conf.pb.go`（`Apply() error`，见 [配置处理](../proto/annotations.md#配置处理契约)） |
| `protoc-gen-go-errors` | `target=go` 生成 Kratos 错误构造与 `IsXxx` 判断；`target=ts` 只为显式 `servora.errors.v1` option 的顶层 enum 生成 `*.errors.ts`（`import type ... from './index.js'`，同名 membership object 与 `isXxx` guard）；双端拒绝 `100..599` 以外的 HTTP code |
| `protoc-gen-redact` | 为标注 `servora.redact.v3` 规则的消息生成 `*_redact.pb.go`（`RedactFields()`） |
| `protoc-gen-typescript-http` | 生成基于 `@servora/proto-utils/transport` 的 ESM HTTP/SSE/WebSocket 客户端 `index.ts`（全部 64 位整数字段映射为 `string` 以对齐 ProtoJSON） |
| `protoc-gen-servora-authn` | 对含合并后有效 `AuthnRule` 的 Go 目录按 operation 排序生成 `authn_rules.gen.go`，公开返回新 map 与深克隆规则的 `AuthnRules()` |
| `protoc-gen-servora-authz` | 对含合并后有效 `AuthzRule` 的 Go 目录生成 `authz_rules.gen.go`，公开 `AuthzRules()`；编译期校验 `REQUIRED` 必填 `action`、`resource_type` 与唯一目标（`resource_id`、沿 input descriptor 校验单值标量路径的 `resource_id_field`、或经 `resourcename.ValidatePattern` + `literal/{var}` 严格交替校验并自动固化单变量的 `resource_name`） |
| `protoc-gen-servora-audit` | 对含合并后有效 `AuditRule` 的 Go 目录生成 `audit_rules.gen.go`，公开 `AuditRules()`（校验已知 `AuditMode` 与 `AuditCategory`） |
| `protoc-gen-servora-crud` | 同时扫描 Message 级 `google.api.resource` 与文件级 `google.api.resource_definition`；`target=go` 生成 `*_crud.pb.go`（`<Type>ResourceType`、descriptor、`*Fields`、`*UpdateFields` 及 `<Type>Name`，错误引用 `github.com/Servora-Kit/servora/api/go/servora/crud/v1`）；`target=ts` 生成 `*.crud.ts`（含 `containsWildcard`，导入 `@servora/proto-utils/crud`）。对 AIP-156 单例资源拒绝同包声明标准 `Create<Type>` / `Delete<Type>` 方法，允许标准 `Create<Type>` 省略服务端分配的 `<singular>_id`，并拦截同包 `<Type>Name` 符号冲突 |

所有插件均由根 `go.mod` 的 `tool` 块固定版本并经 `go tool` 调用，禁止通过 `@latest` 或手动 `go install` 覆盖插件二进制。插件实现改动先运行 `GOWORK=off go test -race ./cmd/...`，再运行 `just gen` 与 `GOWORK=off just gen-check`；涉及 TypeScript 输出时还需运行 `just web-check`、`just web-typecheck`、`just web-test`。保持错误包含方法或字段路径，便于定位不合法 Proto。
