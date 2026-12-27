# OIDC 客户端、密码与安全辅助

底层 RSA/JWKS、SCS 会话管理与过滤器、PostgreSQL 会话存储及回环主机识别由 [Servora 安全工具](../../servora/framework/security.md) 提供。本页规范 `plateau/security` 的身份辅助、密码哈希、防 SSRF、请求元数据及 OIDC 客户端。

## 邮箱规范化与请求客户端元数据

- 账号邮箱比较与落库统一调用 [security.NormalizeEmail](../../../../security/identity.go)（trim + Unicode NFC + Unicode case-fold），避免业务服务各自手写 `strings.ToLower` 导致兼容差异。
- 通过 [security.ClientMetaFromHTTPRequest](../../../../security/client_meta.go) 与 `security.ClientMetaFromContext` 提取 `RequestID`、`ClientIP` 与 `UserAgent`。`X-Forwarded-For` 首跳、`X-Real-Ip` 只有在受信代理清洗后才可采信；它们以及 `RemoteAddr`、gRPC `peer` 都不能替代身份认证。交付只对外开放 Caddy。

## 本地账号密码哈希与防 SSRF 出站 HTTP

- [security/password](../../../../security/password/password.go)：`Hash` / `Compare` 固定采用 Argon2id PHC 字符串（每次独立随机盐，`memory=64×1024`、`iterations=3`、`parallelism=1`、`saltLength=16`、`keyLength=32`）；调用 `Compare` 必须分别处理 `match`、`needsRehash`、`err`，仅匹配成功后才考虑重哈希，严禁日志记录明文或哈希。
- [security/keyfile](../../../../security/keyfile/keyfile.go)：`GenerateRSAPKCS8PEM`（强制 `>=2048` 位 PKCS#8 PEM）与 `WriteAtomic`（`0700` 目录 + 同目录临时文件 + 权限设置 + `fsync` + 校验回调 + `os.Rename` 原子替换），供各服务 `cmd/keygen` 共用。
- [security/safehttp](../../../../security/safehttp/client.go)：基于 `doyensec/safeurl` 构造防 SSRF 出站 HTTP 客户端与 `ReadBounded` 有界读取（供 Identity CIMD 元数据拉取等场景拦截私网、回环及云元数据地址，本地联调可通过 `WithAllowLoopbackHTTP` / `WithAllowFakeIP` 放行）。

## OIDC 客户端工具

[security/oidc](../../../../security/oidc/rp.go) 基于 `plateau.security.oidc.v1.OIDCClient`（`oidc_client:` 配置段）提供两类共享能力：
- `NewRelyingParty`：接收 `ctx` 与 `*oidcv1.OIDCClient`，使用 HKDF（SHA-256）从不少于 32 字节的 `cookie_secret` 派生独立签名与加密密钥，维护可配置 `handshake_ttl`（默认 30m，不少于 1s）的单次加密握手 Cookie（`{state, nonce, code_verifier, return_to}`），并在构造期快速失败完成 OIDC Discovery（上游不可达返回 `ErrProviderUnavailable`）；`BeginLogin` 与 `CompleteLogin` 写入 `Cache-Control: no-store`，`CompleteLogin` 严格按「消费握手 Cookie -> 校验 `state` -> 校验 RFC 9207 `iss` 等于配置 `issuer` -> 区分 `error=access_denied`（返回 `ErrAccessDenied`）与其他错误 -> PKCE 换码、签名、`nonce` 与站内相对 `return_to` 校验」顺序执行，直接产出 `*plateau.identity.v1.User`。
- `NewServiceTokenMiddleware`：维护进程内共享的 `client_credentials` 令牌源，通过 `singleflight` 合并冷启动/续期请求并监听当前请求 `ctx.Done()` 立即中断等待；取令牌失败统一包装为脱敏的 `ErrTokenSourceUnavailable`（由 `plateau/transport/client/grpc.NewServiceDialer` 统一装配）。
- `internal_url` 来自 `IDENTITY_INTERNAL_ORIGIN`：开发为 `http://127.0.0.1:20000`，容器为 `http://identity:20000`。OIDC Discovery、`/oauth/token`、`/keys` 和 `/userinfo` 可由后端直连；浏览器授权入口及 `iss` 校验始终使用公开 `IDENTITY_PUBLIC_ORIGIN`。独立 JWT 验签通过 `IDENTITY_JWKS_URI` 指定公钥地址，不能因此放宽 issuer 或受众约束。

检查入口：`GOWORK=off go test -race ./security/...`。
