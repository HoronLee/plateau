# 平台安全能力规范

适用于 `plateau/security` 云平台安全运行时。底层 RSA/JWKS 签名验签、SCS 会话管理/PostgreSQL Store、回环主机识别与引擎无关的 `AuthzRule` 目标解析已归口至 [Servora 安全工具](../../servora/framework/security.md)；身份策略、密码哈希、防 SSRF 客户端、前置网关请求元数据提取与授权规则留在 `plateau`。

| 主题 | 何时读取 |
| --- | --- |
| [Actor](actor.md) | 定义和传递云平台四类可信执行主体（`human` / `service_account` / `service` / `anonymous`） |
| [AuthN](authN.md) | JWT／Session 认证运行时、云平台标准 Claims 与路由规则装配 |
| [AuthZ](authZ.md) | OpenFGA 主体映射、路由鉴权、静态操作过滤与错误分类 |
| [Audit](audit.md) | CloudEvents 审计契约、RPC 中间件、403 拒绝捕获与 NATS JetStream 后端适配 |
| [CAP](capabilities.md) | PoW challenge 与一次性消费 |
| [OIDC、密码与安全辅助](credentials.md) | 云平台 OIDC `RelyingParty` / `ServiceTokenMiddleware`、Argon2id 密码、`safehttp`、邮箱规范化与请求元数据提取 |

开发前确认源 Proto、生成规则、运行时和应用 mapper 的分工。质量检查关注默认拒绝、匿名/可信身份区分、scope、并发隔离、provider 失败与资源清理。检查入口：`GOWORK=off go test -race ./security/...`。
