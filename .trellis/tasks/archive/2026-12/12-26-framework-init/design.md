# framework 首次拆分设计

对应 [R1–R4](prd.md#首次拆分要求)。这是一个可运行分支的交付，不把编排、服务裁剪与登录拆成各自可独立发布的产品。`main` 的 Admin 规范描述现状；以下变更只用于 `framework`。

## 代码与运行范围

从本地 `main` 创建 `framework`，工作树放在同级 `../plateau-framework`。保留 Go 模块名、Proto 包名、目录、MCP 插件和两份布局 Skill，方便按提交同步。两个工作树有相同的 Go 模块路径；Framework 用 `GOWORK=off` 独立构建，使用自己的 pnpm workspace 和锁文件，不修改父级 `go.work`、`pnpm-workspace.yaml`。`compose@7528311e` 仅供参考，不移植 Consul、Traefik 或旧版依赖，不改动旧分支。

移除 `controller/`、`deploy/k8s/`、`infra/{k8s,location,logging}`、`Tiltfile` 及集群专用 Just、mise 和 CI 项。移除 `proto/plateau/{infra/k8s,location,blog,cloudrun,devops,resourcemanager}` 和对应生成物。保留 `security/`、`transport/`、`infra/{asynq,lro}`、`proto/plateau/lro`、`cmd/protoc-gen-plateau-mcp/` 和 `web/packages/plateau-utils/`，不因默认应用未使用某个公共组件而删除它。

`app/admin/service/internal/server/http.go:87` 仍注册租户管理，`app/admin/service/internal/biz/access.go:28` 仍暴露租户权限。一起移除相应的 Proto、Wire 依赖、MCP 工具、后台路由与权限码、OpenFGA 关系和元组、Identity 静态客户端与服务受众。保留其他权限、服务身份授权和初始管理员资格协调。不重新设计角色。

## 两种运行方式，一套应用配置

| 项目 | 本地开发 | 单机交付 |
| --- | --- | --- |
| 进程 | dekit 调用 `just service::<name>::run`、`just web::<name>::dev` | Compose 运行三个 Go 服务、Identity Web 和含 Vben 静态资源的 Caddy |
| 地址 | Go 进程使用宿主机回环端口；Caddy 容器经宿主机网关访问应用 | 应用之间只用 Compose 网络服务名与容器端口 |
| 外部入口 | `http://id.framework.localhost`、`http://admin.framework.localhost`，Caddy 仅发布 `127.0.0.1:80` | 客户域名，正式 HTTPS；与开发使用不同的配置和数据卷 |
| 变量 | 根 `.env`，手动复制；Just 和 Compose 从同一文件读取 | 独立 `.env.prod`，直接用 Compose `--env-file`，不从已加载开发配置的 Just 进程继承凭据 |

三个服务从 `cmd/server/main.go` 和 `configs/bootstrap.yaml` 去掉 `registry/k8s` 注册及启用项。`app/admin/service/configs/bootstrap.yaml:14` 的 `discovery:///` 改为直接端点，不引入新注册中心。固定 Identity HTTP/gRPC/Web 为 `20000/20001/20002`，Audit 内部 HTTP/gRPC 为 `20010/20011`，Admin HTTP/Web 为 `20020/20022`。对外的 OIDC issuer、回调、MCP resource URI 应与浏览器入口一致（回环 HTTP、生产 HTTPS）；内部的令牌交换、JWKS 与 gRPC 可走内网，不能改变 issuer 或受众校验。

开发和交付都用 Compose 管理 PostgreSQL、Redis、NATS JetStream、ClickHouse、OpenFGA 与 Caddy。开发可用 Mailpit。数据库初始化、OpenFGA 模型及元组加载按依赖顺序完成；OpenFGA 回写后让后续宿主机进程读取最新 `.env`。开发用固定凭据与签名私钥分开，缺少本地签名材料时复用既有生成入口，已存在时复用。初始管理员只按现有规则首次创建，不在重启时重置密码或重新赋权。生产密钥单独提供，不复制开发文件进镜像。

`just dev` 先确保基础服务及初始化就绪，再通过 [dekit](https://dekit.run/docs/cli/wait) 后台运行并等待。声明 HTTP 就绪检查和一次性作业完成条件；进程存在不等于可用。Identity 可用后启动依赖其密钥及令牌的服务，后台依赖满足后再开放用户操作。重复执行也核对目标进程的实际状态。停止时先停应用，再停本项目的 Compose 资源，不删除数据卷。将日志输出限定为 stdout 和滚动文件。

## 浏览器与服务身份

1. Caddy 按主机和路径分流。Identity 的 API、CAP、OIDC 及发现端点对照 `deploy/k8s/gateway/httproutes.yaml` 迁移，其余请求交给账号中心 Web。Admin 的 `/v1/admin/*`、MCP 及发现端点先于 SPA 回退处理。开发支持前端热更新；生产复用 Vben 构建步骤，将静态文件放入原版 Caddy 运行镜像。Caddy 不做认证，不向 Audit 暴露公网路由。
2. Vben 继续通过 `GET /v1/admin/access` 获取当前用户与实时权限。未登录时显式跳转 Go Admin 的 `/v1/admin/auth/login`，只允许安全的站内返回地址。`403` 显示无权限，依赖不可用不转登录页。替换 `app/admin/web/apps/web-antd/src/store/auth.ts:171`、`:192` 的网关跳转，避免在静态部署下反复重载同一页面。
3. 参考 `1eb000c` 的 `AuthService`，使用现有 `security/oidc` 完成授权码、S256 PKCE、state 和 nonce 校验。将 `/v1/admin/auth/callback` 同步到 Identity 的 Admin 客户端、环境变量与代理路由。登录后轮换会话 ID，通过 Servora Session 和独立的 Admin PostgreSQL 会话表存储登录态；会话 Cookie 设 `HttpOnly`、`Path=/`，不设置 `Domain`。开发 `.env` 覆盖 Cookie 名和 Secure 属性，生产保留 `__Host-` 和 `Secure`。保留同源写请求防护。用 `security/authn/session` 生成 Actor，沿用 OpenFGA 与审计中间件，不恢复旧 `GetSession` 或缓存权限快照。
4. `POST /v1/admin/auth/logout` 结束本应用会话，清理浏览器状态，展示退出结果；再登录才发起 SSO。既不把后台退出解释为撤销所有设备，也不让浏览器 Cookie 进入 MCP 鉴权链。
5. `/mcp` 沿用独立 JWT 校验及 OpenFGA 过滤，资源发现返回元数据。Admin 访问 Identity 和 Audit 继续用 `client_credentials`，用户与服务权限分别验证。审计保持 `NATS JetStream → Audit → ClickHouse`，查询通过内部 gRPC，保留当前保留期限和去重语义。

## 风险与恢复

- 两个工作树不同时运行。切换前先停用原开发环境；若端口仍被占用，指出冲突，不自动换端口或停止其他进程。独立域名用于区分浏览器站点及 Cookie，不能解决端口占用。
- 以空的 Framework 专用卷初始化，避免对主线数据库、静态 OIDC 客户端及授权模型做删改。失败时停止该项目，保留卷和日志；不用清库或强制重置 Git 恢复。
- 当前 `.trellis/spec/admin/` 和部署说明以 Envoy、无状态 Admin 为准。仅在 `framework` 同步实际变更的操作说明和约定，不把差异写回 `main`。
