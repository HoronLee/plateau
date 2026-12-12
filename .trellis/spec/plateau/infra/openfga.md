# OpenFGA 接入与平台授权模型

OpenFGA 官方 SDK 客户端构造（`github.com/Servora-Kit/servora/infra/openfga`）与配置契约（`servora.infra.openfga.v1.OpenFGA`，显式 `section_key = "openfga"` 对应 YAML 顶层 `openfga:` 段）由 [Servora 子模块](../../servora/framework/providers.md) 提供：
- 显式配置 `store_id` 时优先使用 `store_id`，构造期不发起网络请求；
- 仅配置 `store_name` 时，构造期带 10s 超时调用 `ListStores` 精确匹配唯一 Store，并在 `model_id` 留空时锁定最新模型版本；
- 配置 `api_token` 时强制合法 HTTPS URL 且禁用重定向。具体主体映射与路由鉴权归 [AuthZ](../security/authZ.md)。

## 平台授权模型、关系与部署

模型集中在 `manifests/openfga/fga.mod` 下，由 `platform.fga`、`blog.fga`、`resourcemanager.fga` 与 `cloudrun.fga` 组成：
- **`platform.fga`（单实例 `platform:default`，声明顶层类型 `user`、`service_account`、`service`）**：集中定义平台人类运营角色（`super_admin`、`operator` 派生 `access_admin`、`manage_users`、`expunge_users`、`manage_clients`、`manage_idps`、`read_audit`、`view_tenants`、`manage_tenants`）与平台核心内部 S2S 通道白名单（`[service]` 专属 `service_*` 关系）；人类、租户机器账号与内部服务主体互不冒充。
- **`blog.fga`**：站点顶层 `blog` 通过 `platform: [platform]` 显式挂接 `platform:default`，与 `resourcemanager` 租户树横向隔离。
- **`resourcemanager.fga`（`organization -> project` 两层多租户树与状态排除）**：
  - `organization` 挂接 `platform: [platform]`，声明纯人类租户角色 `owner` -> `admin` -> `member`（仅 `[user]`）、冻结标记 `frozen` 与受控操作关系（`can_view`、`can_inspect`、`can_manage`、`can_manage_members`、`can_create_project`、`can_delete`、`can_freeze`）；
  - `project` 挂接 `organization: [organization]`，声明软删标记 `deleted`、`write_blocked: deleted or frozen from organization` 及角色 `admin: [user, service_account] or admin from organization` -> `editor` -> `viewer`，通过 `but not` 自动传播租户状态阻断；
  - 仅 Org `owner`/`admin` 自动继承下属项目 `admin`，普通 Org `member` 对未显式授权的 `project` 无读取权限；平台 `operator` / `super_admin` 仅能通过 `can_inspect` 查看元数据及通过 `can_freeze` 冻结/解冻，绝不隐式获得客户项目的业务读写权限。

关系元组按职责分层维护，SDK 构造函数不自动同步授权关系，模型测试夹具也不等同于运行环境关系已写入：
- **Store 与模型层**（`init` / `apply`）：模型修改先 `just openfga-model-validate` / `just openfga-model-test`，再向明确环境 apply；`init` 与 `apply` 均不自动写入关系元组。
- **平台静态服务元组层**（`sync-tuples`）：声明于 `manifests/openfga/tuples/platform-services.yaml`，通过 `just openfga-tuple-sync` 幂等写入；本地开发可通过 `just openfga-setup` 一键串联。
- **动态人类与业务元组层**：由拥有对应业务流程的应用（如 `admin.service` 启动期 `SeedInitializer` 及管理 API）写入与撤销。
