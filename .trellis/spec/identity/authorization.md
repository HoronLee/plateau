# 策略与授权执行边界

- 将已验证的 `security.Actor` 通过可信 mapper 转换为授权模型定义的主体标识；无效或未知类型失败，不从未验证输入生成主体。
- PDP 适配仅负责策略判定；资源关系管理（PAP）和受保护操作处的执行（PEP）归对应领域与接收服务，身份认证或 client 构造不能替代授权。
- 人员管理关系与服务主体的操作能力分开建模并统一收敛在 `platform:default`（`manifests/openfga/platform.fga`）：Identity 内部 gRPC 服务主体关系含 `service_read_users`（包含 `service_manage_users`）、`service_manage_users`、`service_expunge_users`、`service_manage_clients`、`service_manage_idps`，其中 `UserService.{GetUser,ListUsers}` 要求 `service_read_users`（供 `resourcemanager` 等服务最小权限反查用户展示资料与精确邮箱解析）、`UserService` 写接口要求 `service_manage_users`、`OAuthClientService` 与 `IdentityProviderService` 分别要求对应 `platform:default#service_*` 关系，人类与服务主体互不冒充；模型和部署遵循 [平台 OpenFGA 规范](../plateau/infra/openfga.md)，服务认证条件见 [OIDC](oidc.md)。
- 身份目录变更不自动授予业务权限；tuple 生命周期归资源领域，测试夹具不作为运行关系数据。
