# 策略与授权执行边界

- 将已验证的 `security.Actor` 通过可信 mapper 转换为授权模型定义的主体标识；无效或未知类型失败，不从未验证输入生成主体。
- PDP 适配仅负责策略判定；资源关系管理（PAP）和受保护操作处的执行（PEP）归对应领域与接收服务，身份认证或 client 构造不能替代授权。
- `platform:default` 区分人类管理权和服务调用权。Identity 的 `UserService.{GetUser,ListUsers}` 要求 `service_read_users`（含 `service_manage_users`），写操作要求 `service_manage_users`，永久删除另需 `service_expunge_users`。`OAuthClientService` 与 `IdentityProviderService` 分别检查 `service_manage_clients`、`service_manage_idps`。模型和部署见 [OpenFGA](../plateau/infra/openfga.md)，服务认证见 [OIDC](oidc.md)。
- 身份目录变更不自动授予业务权限；tuple 生命周期归资源领域，测试夹具不作为运行关系数据。
