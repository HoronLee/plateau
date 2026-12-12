# CRUD 运行时与适配契约（已归口 Servora）

通用 AIP CRUD Go 运行时（`crud`、`crud/mapper`）、Ent ORM 适配（`infra/entgo/crud`）及跨语言测试向量已整体回沉至母框架 `../servora`：
- 框架层运行时与 Ent 适配权威契约见 [Servora CRUD 规范](../../servora/framework/crud.md)；
- 代码生成插件（`protoc-gen-servora-crud`）契约见 [Servora `protoc` 插件](../../servora/cmd/plugins.md)；
- 前端 `./crud` 辅助工具契约见 [`@servora/proto-utils`](../../servora/web/proto-utils.md)；
- Plateau 微服务内的标准消费模式见 [服务 CRUD 消费规范](../../service/backend/crud.md)。
