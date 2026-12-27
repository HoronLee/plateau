# OpenFGA 接入与平台授权模型

OpenFGA 官方 SDK 客户端构造（`github.com/Servora-Kit/servora/infra/openfga`）与配置契约（`servora.infra.openfga.v1.OpenFGA`，显式 `section_key = "openfga"` 对应 YAML 顶层 `openfga:` 段）由 [Servora 子模块](../../servora/framework/providers.md) 提供：
- 显式配置 `store_id` 时优先使用 `store_id`，构造期不发起网络请求；
- 仅配置 `store_name` 时，构造期带 10s 超时调用 `ListStores` 精确匹配唯一 Store，并在 `model_id` 留空时锁定最新模型版本；
- 配置 `api_token` 时强制合法 HTTPS URL 且禁用重定向。具体主体映射与路由鉴权归 [AuthZ](../security/authZ.md)。

## 平台授权模型、关系与部署

[fga.mod](../../../../manifests/openfga/fga.mod) 组合 [platform.fga](../../../../manifests/openfga/platform.fga)。关系收敛在 `platform:default`：

- `operator` 可进入后台、管理用户与查看审计；`super_admin` 继承这些能力，并可永久删除用户、管理 OAuth 客户端和身份提供商。权限码以 [Admin](../../admin/backend.md) 与模型为准。
- `[service]` 关系只授权内部服务。`service_manage_users` 包含读取，但不包含 `service_expunge_users`；客户端管理、身份源管理和审计查询分别授权。注册 OAuth 客户端不会自动写入权限。

关系元组按职责分层维护，SDK 构造函数不自动同步授权关系，模型测试夹具也不等同于运行环境关系已写入：
- **Store 与模型层**（`init` / `apply`）：`FGA_API_URL`、`FGA_STORE_ID`、`FGA_MODEL_ID` 必须对应同一环境；`init` 复用已有 Store 和已持久化的模型 ID。改模型后先 `just openfga-model-validate` / `just openfga-model-test`，再对目标开发环境显式 `just openfga-model-apply`，让各服务重新读取结果。`init` 和 `apply` 均不自动写元组。
- **平台静态服务元组层**（`sync-tuples`）：声明于 `manifests/openfga/tuples/platform-services.yaml`，通过 `just openfga-tuple-sync` 幂等写入；本地开发可通过 `just openfga-setup` 一键串联。
- **动态用户关系层**：由拥有相应流程的应用写入与撤销；Admin 只在缺失超级管理员时协调初始资格。生产初始化使用独立数据卷，不读取或回写开发 `.env`。
