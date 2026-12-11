# Servora Proto

适用于 `../servora/proto`、根 Buf 配置和 `../servora/api/go` 生成物归属。开发前先确认契约是否为跨业务仓库复用的框架能力；业务 service Proto 不放入 Servora。

- [annotations](annotations.md)：公共 annotation、按职责拆分的命名空间和 `Apply() error` 契约。
- [generation](generation.md)：Buf `proto/` 输入、`go tool` 插件调用、`api/go/` 生成目录与 `gen-check` 校验。

质量检查：变更源 Proto 后运行 `just lint-proto`、`just fmt-proto-check`、`just gen` 与 `GOWORK=off just gen-check`；删除、重命名 Proto 或移除插件时使用 `just gen-fresh`。生成器或 TypeScript 输出受影响时再读取 [cmd/plugins](../cmd/plugins.md) 和 [web/proto-utils](../web/proto-utils.md)。生成目录不可手改。
