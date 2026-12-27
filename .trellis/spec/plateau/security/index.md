# 平台安全能力规范

适用于 `plateau/security`。底层 RSA/JWKS、SCS 会话管理与 PostgreSQL Store、回环主机识别和 `AuthzRule` 目标解析归 [Servora 安全工具](../../servora/framework/security.md)；Actor、身份策略、密码哈希、防 SSRF、客户端元数据提取与授权规则归 Plateau。

| 主题 | 何时读取 |
| --- | --- |
| [Actor](actor.md) | 执行主体 `human` / `service_account` / `service` / `anonymous` |
| [AuthN](authN.md) | JWT 与 Session 认证、Claims 与路由规则装配 |
| [AuthZ](authZ.md) | OpenFGA 主体映射、路由鉴权、静态操作过滤与错误分类 |
| [Audit](audit.md) | CloudEvents 审计契约、RPC 中间件、403 拒绝捕获与 NATS JetStream 后端适配 |
| [CAP](capabilities.md) | PoW challenge 与一次性消费 |
| [OIDC、密码与安全辅助](credentials.md) | `RelyingParty` / `ServiceTokenMiddleware`、Argon2id、`safehttp`、邮箱与请求元数据 |

开发前确认源 Proto、生成规则、运行时和应用 mapper 的分工。质量检查关注默认拒绝、匿名/可信身份区分、scope、并发隔离、provider 失败与资源清理。检查入口：`GOWORK=off go test -race ./security/...`。
