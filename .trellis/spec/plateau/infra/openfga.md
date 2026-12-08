# OpenFGA 配置与官方 SDK

本包只将 Plateau 配置映射到官方 SDK client，不封装业务授权数据面。具体主体、资源、检查结果归 [AuthZ](../security/authZ.md)。

[New](../../../../infra/openfga/client.go) 接收生成的 OpenFGA 配置并执行 Apply，将 api_url、store_id、model_id 传给 SDK。`store_id` 与 `store_name` 至少须配置一项：
- 显式配置 `store_id` 时优先使用 `store_id`，构造期不发起任何网络请求，空 `model_id` 保持未设置（不能据此宣称已固定模型版本）。
- 仅配置 `store_name`（未填 `store_id`）时，构造期会带 10s 超时分页调用 `ListStores` 按精确名称唯一匹配 Store（0 个或多个均 fail-fast），并在 `model_id` 留空时调用 `ReadLatestAuthorizationModel` 自动锁定当前最新模型版本（无模型时 fail-fast）；发现请求复用相同的 HTTPS / 禁重定向 / Bearer token 安全约束。构造仍不执行 model apply 或业务授权请求。

配置 api_token 时要求合法 HTTPS URL、有效 hostname 且不含 userinfo；克隆 HTTP client 并禁用重定向，避免凭据随重定向泄漏。不修改全局默认 HTTP client，也不为了开发便利放宽带 token 的明文 URL。

配置源：[config.proto](../../../../proto/plateau/infra/openfga/v1/config.proto)。模型文件和脚本位于 manifests，命令入口见 [development](../project/development.md)。构造 SDK 成功不代表服务可访问或模型已部署。

## 模型、关系与部署

模型集中在 `manifests/openfga/fga.mod` 下，由 `platform.fga`、`blog.fga` 与 `resourcemanager.fga` 三个模块组成：
- **`platform.fga`（单实例 `platform:default`，声明顶层类型 `user`、`service_account`、`service`）**：收敛平台人类运营角色（`super_admin`、`operator` 派生 `access_admin`、`manage_users`、`expunge_users`、`manage_clients`、`manage_idps`、`read_audit`、`view_tenants`、`manage_tenants`）与平台核心内部 S2S 通道白名单（`[service]` 专属的 `service_manage_users`、`service_expunge_users`、`service_manage_clients`、`service_manage_idps`、`service_read_audit`、`service_read_resourcemanager`、`service_manage_tenants`）；人类、租户机器账号与内部服务主体互不冒充。
- **`blog.fga`**：站点顶层 `blog` 通过 `platform: [platform]` 显式挂接 `platform:default`，由 `operator from platform` 派生站点管理权限，与 `resourcemanager` 租户树横向完全隔离。
- **`resourcemanager.fga`（`organization -> project` 两层多租户树与状态排除）**：
  - `organization` 挂接 `platform: [platform]`，声明纯人类租户角色 `owner` -> `admin` -> `member`（仅 `[user]`，`service_account` 禁止进入组织级人类角色）、冻结状态标记 `frozen: [user:*, service_account:*]` 与受控操作关系：`can_view`（`member`）、`can_inspect`（`member or platform_viewer`，其中 `platform_viewer: view_tenants from platform`）、`can_manage` / `can_manage_members` / `can_create_project`（`admin but not frozen`）、`can_delete`（`owner but not frozen`）及 `can_freeze`（仅 `manage_tenants from platform`，租户 `owner` 无法自行解冻）；
  - `project` 挂接 `organization: [organization]`，声明软删状态标记 `deleted: [user:*, service_account:*]`、`write_blocked: deleted or frozen from organization` 及角色 `admin: [user, service_account] or admin from organization` -> `editor` -> `viewer`；对外权限通过 `but not` 自动传播租户状态阻断：`can_view: viewer but not deleted`（组织冻结期仍可读，项目软删后拒绝常规读取）、`can_edit: editor but not write_blocked`、`can_admin` / `can_manage_members` / `can_delete: admin but not write_blocked`，同时保留无排除的 `can_inspect: viewer or platform_viewer from organization` 供目录巡检与墓碑恢复使用；
  - 关键安全约束：仅 Org `owner`/`admin` 自动继承下属全部项目的 `admin`，普通 Org `member` 对未显式授权的 `project` 无 `can_view` / `can_inspect`；平台 `operator` / `super_admin` 仅能通过 `can_inspect` 查看元数据及通过 `can_freeze` 冻结/解冻，绝不隐式获得客户项目的 `can_view` / `can_edit` / `can_admin` 业务数据权限。
- 关系主体与受保护对象必须匹配，不能把人类身份与服务身份混用。

关系元组按职责分层维护，SDK 构造函数不自动同步身份或授权关系，模型测试夹具也不代表运行环境关系已写入：
- **Store 与模型层**（`init` / `apply`）：模型修改先 validate/test，再向明确环境 apply。`apply` 写入远端模型并更新目标 env 文件的 `FGA_MODEL_ID`，`init` 还可创建 store；二者均不自动写入任何关系元组，确保测试临时 Store 零预设元组隔离。
- **平台静态服务元组层**（`sync-tuples`）：不含动态 UUID 与个人信息的跨服务调用关系集中声明于 `manifests/openfga/tuples/platform-services.yaml`，通过 `just openfga-tuple-sync`（要求显式固定 `FGA_STORE_ID` 与 `FGA_MODEL_ID`，`--on-duplicate ignore`）幂等写入；本地开发可通过 `just openfga-setup` 一键串联 `openfga-init` 与 `openfga-tuple-sync`。
- **动态人类与业务元组层**：由拥有对应业务流程的应用（如 `admin.service` 启动期 `SeedInitializer` 及管理 API）写入与撤销。模型、model ID、元组状态与接收服务 PEP 的装配须分别核验，apply 成功不等同于权限闭环。

检查无构造网络、参数映射、token/redirect 限制和空 model。入口：`go test ./infra/openfga`。应用不要绕开 SubjectMapper 在中间件任意拼接身份。
