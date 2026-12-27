# 持久化层

仓储文件命名与结构：新增服务与新增仓储实现统一命名为 `<resource>_repo.go`（对应 `<resource>_repo_test.go`），与同包内不带 `_repo` 后缀的外部客户端或公共辅助文件区分（存量老服务保持现状按需演进）；文件内顺序为 import → 私有 `xxxRepo` → `NewXxxRepo` → 实现 `biz.XxxRepo` 的方法。

`data.go` 只承担共享资源、`NewData`、cleanup 和 ProviderSet；资源清理见 [启动装配](bootstrap.md)。Repo 用显式 Ent setter 写入，以 mapper 映射读取结果；仅在有恢复分支时使用 Try 变体。

Ent schema 是应用持久化模型的唯一来源，明确 optional/nillable、immutable、default、sensitive 与唯一约束。开发、生产都在启动时执行 `client.Schema.Create`，失败阻止启动。连接池由服务创建，先建表再启用 PostgreSQL Session Store；同服务的 Ent 和会话共用池，不跨服务共享表。参考 [Identity](../../../../app/identity/service/internal/data/data.go)。

共享软删除使用 Servora `infra/entgo/mixin`：`SoftDeleteMixin` 提供 tombstone 字段、默认查询过滤和 Delete/DeleteOne 改写，不拦截 `Update`/`UpdateOneID`；常规写路径须在查询锁或更新条件中显式限定 `DeleteTimeIsNil()`。`SkipSoftDelete` 仅在局部查询或硬删除语句中使用，不在上层调用链透传。`show_deleted` 对应的可见性须写入固定 page-token scope fingerprint。

跨实体不变量或并发锁定由 data Repo 的事务保护，确保失败或 panic 回滚、成功提交；不自动为简单单实体操作增加事务。存储语义应在所选 dialect 的真实环境验证，见 [测试](testing.md)。

条件更新零行须返回可检查的并发失败结果。错误和日志边界见 [共同编码](coding.md)；列表、映射和字段清空见 [CRUD](crud.md)。
