# ResourceManager 后端分层、鉴权与同步规范

分层遵循 [共享微服务规范](../service/backend/index.md)，领域归属见 [架构](architecture.md)。

- **双传输无状态认证**：纯 OAuth Resource Server，不维护浏览器 Cookie 会话。HTTP（`:20030`）挂载 `jwt.ServerFor[jwt.HumanClaims]` + `audit.Server` + `openfga.Server`，同时提供 `/healthz`、`/readyz` 与内嵌 OpenAPI `/docs`；gRPC（`:20031`）挂载 `jwt.ServerFor[jwt.ServiceClaims]` + `audit.Server` + `openfga.Server`（面向 `admin` 及下游云业务服务）。
- **资源级与双主体鉴权**：路由中间件拦截未注解 RPC；实例级授权在 `biz` 统一经 `authorizeActor` 执行——人类主体检查 `organization` / `project` 关系（`can_inspect`、`can_manage`、`can_manage_members`、`can_delete`、`can_create_project`、`can_freeze`、`can_admin`），服务主体检查常量平台根 `platform:default` 上的 `service_read_resourcemanager` 或 `service_manage_tenants`；列表接口对人类主体先用 `authorizer.ListAllowed(..., "can_inspect", ...)` 收敛可见 ID 集合再交仓储分页过滤。
- **持久化与 CRUD 契约**：`organizations` 与 `projects` 嵌入 `infra/entgo/mixin.SoftDeleteMixin{}` 并通过 `crud.ResourcePlan`、`crud/mapper.ResourceMapper` 与 `entcrud.ClearHelper` 实现 AIP-158 分页、AIP-160 确定性筛选/排序、FieldMask 局部更新与弱 `etag` 乐观锁；`slug` 仅在活跃资源范围内唯一，`Undelete` 前须校验目标 `slug` 未被新活跃资源占用。
- **核心业务不变量**：
  - 个人组织（`ORGANIZATION_KIND_PERSONAL`）单用户至多 1 个，通过 `EnsurePersonalOrganization` 并发安全幂等创建并同步 OpenFGA；个人组织禁止软删及增删改成员。
  - 冻结态（`ORGANIZATION_STATE_FROZEN`）由平台运营通过 `FreezeOrganization` / `UnfreezeOrganization` 切换；冻结后元数据可读，但组织及其下属全部 Project 与成员的写操作一律拒绝（`ErrOrganizationFrozen`）。
  - 软删组织前拒绝存在未删除 Project（`ErrHasActiveProjects`）；软删资源保留 OpenFGA 元组以支持 `Undelete` 鉴权。
  - 成员管理在 DB 事务内锁定组织行（`ForUpdate`）保护团队组织至少保留 1 名 `owner`（`ErrLastOwnerProtected`），仅 `owner` 可授予/降级/移除 `owner`（`ErrOwnerRoleRestricted`）；加入 Project 前必须先为所属组织成员（`ErrNotOrganizationMember`）；移出组织成员在同一事务内级联清理其在该组织下全部项目成员记录。
- **DB 与 OpenFGA 一致性（`internal/data/authz.go`）**：统一使用 OpenFGA Go SDK 原生幂等写冲突选项（`CLIENT_WRITE_REQUEST_ON_DUPLICATE_WRITES_IGNORE` 与 `CLIENT_WRITE_REQUEST_ON_MISSING_DELETES_IGNORE`），单次 `Write` 完成角色替换或批量删除（超过 50 条自动切分非事务分片），不手写先读再比对样板；DB 提交后若 OpenFGA 同步失败，执行尽力补偿回滚（硬删新建资源或恢复原角色/原成员）并返回 `503`（`ErrDownstreamUnavailable`）。
- 修改源码后执行 `GOWORK=off just service::resourcemanager::lint-go`、`GOWORK=off go test -race -count=1 ./app/resourcemanager/service/...` 与 `just openfga-model-test`。
