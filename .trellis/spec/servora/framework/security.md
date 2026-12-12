# 零业务身份安全工具（`security/*`）

`../servora/security/` 仅提供 100% 业务身份无关的安全底层构件（根目录零 `.go` 文件），具体身份解析、登录状态和授权引擎（如 Plateau `Actor`、OpenFGA、Casbin）由消费方拥有。

## 根模块轻量安全子包

1. **`security/tls`**：见 [tls](tls.md)。
2. **`security/loopback`**：
   - `IsLoopbackHost(host)`：判定 IP 回环字面量（`127.0.0.0/8`、`::1`）或 RFC 6761 `localhost` / 非空 `*.localhost`；
   - `IsInternalServiceHost(host)`：判定受信任配置中的 Kubernetes 集群内部服务名（单标签 RFC 1123 服务名或 `*.svc` / `*.svc.cluster.local`，**严禁用于外部客户端可控输入**）；
   - `NewDialContext(dialer)` 与 `NewHTTPClient(timeout)`：对 RFC 6761 `localhost` / `*.localhost` 直接拨号回环地址且绕过系统代理，保留 HTTP `Host` 与 TLS SNI。
3. **`security/authz`**：引擎无关、零身份模型的 `servora.security.authz.v1.AuthzRule` 目标解析与预分类纯函数：
   - `ParseResourceNamePatternVariables(pattern)` 与 `ResolveResourceNameRuleTarget(target)`：校验无首尾 `/` 的相对 AIP-122 模板与 `literal/{var}` 严格交替（单变量模板省略 `variable` 时自动推导）；
   - `ResolveTargetResourceID(rule, request)`：支持静态 `resource_id`、标量字符串/整数字段路径 `resource_id_field`（拒绝经过 repeated/map/真实 oneof）与 `resource_name` 裸变量段提取；规则配置错误返回普通错误（500），请求载荷缺失/格式错误/目标变量为通配符 `"-"` 包装 `ErrInvalidTarget`（400，非目标变量段允许 `"-"`）；
   - `ClassifyStaticOperations(rules, operations)`：面向批量能力过滤（如 MCP `tools/list`），未声明或配置非法的 operation 归为 `false`，`AUTHZ_MODE_NONE` 与合法动态目标归为 `true`，静态 `resource_id` 按 `TargetTuple{Action, ResourceType, ResourceID}` 去重返回待查列表与索引表。

## 独立 `go.mod` 令牌与会话子模块

1. **`security/jwt`**：
   - `Signer` / `Verifier` 支持 RSA PKCS1/PKCS8 签名与 RS256 验签、字符串 KID 与公钥隔离；`VerifySignature` 只负责签名核验，issuer/audience/过期与业务声明策略由上层认证器校验；
   - `NewJWKS(ctx, cfg)` 返回 verifier 与 cleanup（初始加载失败快速报错；明文 `http://` 仅放行 `loopback.IsLoopbackHost` 与受信任配置中的 `loopback.IsInternalServiceHost`；创建方负责调用 cleanup 释放后台刷新协程）。
2. **`security/session` 与 `security/session/postgres`**：
   - `session.New(cfg, store)` 克隆并校验 `servora.security.session.v1.Session`（lifetime、idle timeout、cookie path、SameSite 及前缀约束，默认启用 token hash 存储）；`LoadAndSave` 写入 manager 专属装载标记并在保存失败时中断成功响应正文；
   - `session.NewFilter` 按 `JSONPrefixes`、`SameOriginPaths` 与 `CrossOriginPaths` 分流同源/JSON 校验与 `LoadAndSave`，对三类浏览器会话路径默认补齐 `Cache-Control: no-store`；
   - PostgreSQL 会话持久化搭配 `servora/infra/entgo/mixin.HTTPSessionMixin` 与 `servora/security/session/postgres.New(cfg, db)`（配置校验失败时立即 `StopCleanup()` 防止后台协程泄漏）。
