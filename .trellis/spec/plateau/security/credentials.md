# OIDC 客户端、密码与安全辅助

底层 RSA/JWKS 签名验签（`servora/security/jwt`）、SCS 会话管理器与过滤器（`servora/security/session`）、PostgreSQL 会话存储（`servora/security/session/postgres` + `servora/infra/entgo/mixin.HTTPSessionMixin`）以及回环主机识别（`servora/security/loopback`）已归口至 [Servora 安全工具](../../servora/framework/security.md)。本页规范留守 `plateau/security` 的云平台 IAM 身份辅助、本地密码哈希、防 SSRF 客户端、请求客户端元数据提取与 OIDC 客户端工具。

## 邮箱规范化与请求客户端元数据

- 账号邮箱比较与落库统一调用 [security.NormalizeEmail](../../../../security/identity.go)（trim + Unicode NFC + Unicode case-fold），避免业务服务各自手写 `strings.ToLower` 导致兼容差异。
- 在云平台前置 Envoy Gateway 已清洗请求头的前提下，通过 [security.ClientMetaFromHTTPRequest](../../../../security/client_meta.go) 与 `security.ClientMetaFromContext` 按 `X-Forwarded-For` 首跳、`X-Real-Ip`、HTTP `RemoteAddr`、gRPC `peer` 顺序提取 `RequestID`、`ClientIP` 与 `UserAgent`。

## 本地账号密码哈希与防 SSRF 出站 HTTP

- [security/password](../../../../security/password/password.go)：`Hash` / `Compare` 固定采用 Argon2id PHC 字符串（每次独立随机盐，`memory=64×1024`、`iterations=3`、`parallelism=1`、`saltLength=16`、`keyLength=32`）；调用 `Compare` 必须分别处理 `match`、`needsRehash`、`err`，仅匹配成功后才考虑重哈希，严禁日志记录明文或哈希。
- [security/keyfile](../../../../security/keyfile/keyfile.go)：`GenerateRSAPKCS8PEM`（强制 `>=2048` 位 PKCS#8 PEM）与 `WriteAtomic`（`0700` 目录 + 同目录临时文件 + 权限设置 + `fsync` + 校验回调 + `os.Rename` 原子替换），供各服务 `cmd/keygen` 共用。
- [security/safehttp](../../../../security/safehttp/client.go)：基于 `doyensec/safeurl` 构造防 SSRF 出站 HTTP 客户端与 `ReadBounded` 有界读取（供 Identity CIMD 元数据拉取等场景拦截私网、回环及云元数据地址，本地联调可通过 `WithAllowLoopbackHTTP` / `WithAllowFakeIP` 放行）。

## OIDC 客户端工具

[security/oidc](../../../../security/oidc/rp.go) 基于 `plateau.security.oidc.v1.OIDCClient`（`oidc_client:` 配置段）提供两类共享能力：
- `NewRelyingParty`：接收 `ctx` 与 `*oidcv1.OIDCClient`，使用 HKDF（SHA-256）从不少于 32 字节的 `cookie_secret` 派生独立签名与加密密钥，维护可配置 `handshake_ttl`（默认 30m，不少于 1s）的单次加密握手 Cookie（`{state, nonce, code_verifier, return_to}`），并在构造期快速失败完成 OIDC Discovery（上游不可达返回 `ErrProviderUnavailable`）；`BeginLogin` 与 `CompleteLogin` 写入 `Cache-Control: no-store`，`CompleteLogin` 严格按「消费握手 Cookie -> 校验 `state` -> 校验 RFC 9207 `iss` 等于配置 `issuer` -> 区分 `error=access_denied`（返回 `ErrAccessDenied`）与其他错误 -> PKCE 换码、签名、`nonce` 与站内相对 `return_to` 校验」顺序执行，直接产出 `*plateau.identity.v1.User`。
- `NewServiceTokenMiddleware`：维护进程内共享的 `client_credentials` 令牌源，通过 `singleflight` 合并冷启动/续期请求并监听当前请求 `ctx.Done()` 立即中断等待；取令牌失败统一包装为脱敏的 `ErrTokenSourceUnavailable`（由 `plateau/transport/client/grpc.NewServiceDialer` 统一装配）。
- `internal_url`（可选集群内部通信地址，如 `http://identity-service:20000`）：配置后，`NewRelyingParty` 与 `NewServiceTokenMiddleware` 将 OIDC Discovery、`/oauth/token`、`/keys` 与 `/userinfo` 等后端请求在 HTTP Transport 层透明转发至集群内服务（经 `servora/security/loopback` 校验集群内服务名与回环规则），同时保持浏览器 `302` 授权跳转与 `iss` 校验严格匹配公开 `issuer`。

检查入口：`GOWORK=off go test -race ./security/...`。
