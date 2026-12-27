# framework-init

## 目标

从 `main` 拆出可独立运行的 `framework` 分支，让外包和个人项目无需 Kubernetes 就能开发、登录管理后台并单机交付。本任务只做首次拆分，不扩展业务功能。

## 原始诉求

> 我想将plateau的compose分支优化一下，其实既然选择了非K8s部署，那么实际上consul都不需要了，可以直接使用docker自己的服务发现，后面用podman部署也是一样的。我希望把plateau的compose分支改名为framework，目标是方便我二次开发（保留actor等各个不方便放到servora主仓的逻辑），也能方便pick main分支的各个mcp、cli proto插件feat以及各个更新改进，我个人回越来越多接外包项目，所以我很需要一个非k8s依赖的开发脚手架。微服务可以很少，当前的audit、admin和identity已经很够用了，再加就不合适了。按照我这个需求，你觉得我们该怎么做？

## 背景与维护方式

- `main` 使用 Kubernetes 服务发现和 Envoy Gateway 浏览器登录。旧 `compose` 含 Consul 和旧网关配置，不能直接替换。新分支以 `main` 的代码为起点，`main` 的运行方式不变。
- `framework` 选择性吸收 `main` 的 MCP、CLI、Proto 插件和其他公共改进，不强求两条分支的登录与部署一致。两个分支都可向 Servora 贡献通用能力；`Actor` 等带业务身份约定的逻辑按[现有分工](../../../../spec/plateau/project/boundaries.md)留在 Plateau。
- 客户项目创建时一次性使用模板，此后独立维护。只统一工程结构和开发规范；可以扩展 Admin 并持有业务数据，也可以另建应用或拆服务。模板预置服务数量不限制客户项目。

## 首次拆分要求

### R1 · 保留三个服务和两个 Web

- 只预置 Identity、Admin、Audit，保留账号中心和 Vben 管理后台。保留总览、用户、OAuth 客户端、身份提供商和审计日志；移除 ResourceManager 及依赖它的租户管理，不能仅隐藏菜单。
- 移除 Blog、Console、ResourceManager、CloudRun、DevOps、Kubernetes 控制器、Tilt 和云平台专用部署。同步清理对应契约、生成物、权限、预置客户端及构建入口。保留 Actor 等公共安全能力、Asynq、LRO、MCP、代码生成、前端工具包、两份布局 Skill 和 Trellis 历史资料。
- 遵循 [sva-micro-layout](../../../../../skills/sva-micro-layout/SKILL.md)：共用根 `go.mod`、`app/<name>/{service,web}`、`proto/`、`api/gen/` 和 Just 入口。遵循 [sva-svc-layout](../../../../../skills/sva-svc-layout/SKILL.md)：`server → service → biz ← data`，层内按职责平铺，跨服务使用公开契约。使用 Ent 的服务在开发和生产沿用 [Identity 的启动建表方式](../../../../../app/identity/service/internal/data/data.go#L75)。

### R2 · 宿主机开发与单机交付

- [dekit](https://dekit.run/docs/cli) 替代 process-compose。Compose 启动容器依赖，dekit 复用 Just 命令管理宿主机的三个 Go 服务和两个前端。生产全栈由 Docker Compose 运行，不要求 dekit、开发工具链、Kubernetes 或 Consul。宿主机使用本地端口，容器使用服务名。
- 两个工作树交替运行，应用端口不变。开发网关只在 `127.0.0.1:80` 提供 HTTP，不生成本地证书；生产仍使用 80/443 和 HTTPS。
- `just dev` 后台启动全栈，初始化成功且服务就绪后返回；失败或超时返回非零并指出阻塞任务。重复执行复用现有进程。`just dev-ui` 附加同一套进程，退出界面不停止服务；`just dev-down` 停止环境并保留持久化数据。
- 人和 Agent 共用开发环境。通过 dekit CLI 查询结构化状态、依赖、限量日志，重启指定服务并等待新进程就绪；能区分依赖未就绪、进程退出和超时。
- 人工执行 `cp .env.example .env`。仓库提供固定、可用的开发管理员、数据库、Redis 和 OAuth 客户端凭据，不随机生成这些值。`just init` 只安装工具和依赖，不创建、复制或覆盖 `.env`。个人修改与 [OpenFGA 初始化回写](../../../../../manifests/scripts/openfga/openfga.sh#L146) 只进本地文件。
- 生产手动将 `deploy/compose/.env.prod.example` 复制为同目录 `.env.prod` 并填入独立凭据。两份实际环境文件均不提交，生产缺少必填项时不得回退到开发值。

### R3 · Caddy 与应用会话

- 官方原版 Caddy 负责统一入口、静态资源和反向代理。网关不处理 OIDC、会话、刷新或注入 JWT。一个客户委派的三级域名下可划分不同主机，各主机 Cookie 独立，后台页面和 API 同源。仅本地回环使用普通名称的非 Secure 会话 Cookie，生产保留 `__Host-` 和 `Secure`。
- Identity 继续用 [Servora Session](../../../../spec/identity/sessions.md) 维护账号中心登录。参考 `1eb000c`，由 Go Admin 作为 OIDC 客户端办理登录、回调、后台会话及退出；Vben 是静态 SPA，不引入 Node.js BFF。保留 [GetAccess、OpenFGA 和 MCP 独立 Bearer 鉴权](../../../../spec/admin/backend.md)。
- 退出后台只结束当前应用会话，不强退账号中心。[`/end_session`](../../../../../app/identity/service/internal/oidc/op_auth_storage.go#L312) 只撤销对应客户端的 OAuth 会话。若账号中心仍处于登录状态，再次进入后台可直接完成 SSO。交付说明需区分[退出账号中心](../../../../../proto/plateau/identity/v1/session.proto#L17)：后者撤销当前浏览器的 Identity 登录和关联令牌会话，不保证每个应用的本地会话同时消失。

### R4 · 保留现有审计与权限实现

- 保留 PostgreSQL、Redis、OpenFGA、NATS JetStream、ClickHouse。沿用 Redis [CAP](../../../../../security/cap/cap.go#L43) 校验和现有审计入库、查询及 TTL，不引入 River、PGMQ 或新的数据库维护任务。
- 运行日志默认使用标准输出和文件，不启动 OTel Collector、OpenObserve，不向未启用的采集端推送数据。可保留可选配置。运行日志不替代后台审计。

## 验收条件

| 编号 | 可观察结果 |
| --- | --- |
| A1 · R1 | 不依赖父级工作区或集群即可生成并构建保留的应用；无已删除服务的 API、菜单、工具、启动依赖和 CI 构建目标。 |
| A2 · R2 | 手动准备开发配置后可启动、重复启动、附加界面、单独重启和停止再启动；初始化不覆盖配置、用户或密钥，失败能定位到依赖。 |
| A3 · R2/R3 | 使用独立生产配置只靠 Compose 可启动全栈。开发与容器两种方式均可经 Caddy 访问账号中心、登录后台、查看用户和审计日志、退出后台再单点登录。 |
| A4 · R3/R4 | 未登录与无权访问分别返回 401、403。后台 Cookie 不授予 MCP 权限；有效 MCP 令牌仍可访问已授权工具，资源发现不触发网页登录。 |
| A5 · R4 | 执行已有受审计操作后可从 Admin 查到对应事件，重启保留记录。Audit 不开放公网业务接口，NATS 或 ClickHouse 缺失时不报告就绪。 |

## 不在首次拆分内

- **后续独立改造**：Audit 存储与查询迁移到 PostgreSQL，保持重投去重、筛选、分页和按事件发生时间计算的[默认 180 天保留期](../../../../../app/audit/service/configs/audit.yaml#L8)。届时在镜像及 Compose 中安装、预加载和配置 [pg_cron](https://github.com/citusdata/pg_cron#setting-up-pg_cron)，支持已有卷升级，由数据库定期清理，不在 Audit 内增加调度器。
- **可选扩展**：对象存储管理以后再做，不预置独立服务。此次不新增角色管理、动态菜单、其他后台功能、版本化 SQL 迁移或客户前台模板。
- **下游自由选择**：SPA 或仅做 SSR 的前台可使用 Go 会话，SSR 仅向对应服务转发当前请求的 Cookie；[Next.js](https://nextjs.org/docs/app/guides/backend-for-frontend) 或 [Nuxt](https://nuxt.com/docs/4.x/guide/recipes/sessions-and-authentication) 也可自管会话，用目标业务 API 的用户访问令牌在服务端调用 Go。两种方式可复用 Proto 生成的 TypeScript HTTP 客户端，按请求隔离凭据，不强制每个接口兼容两种认证。
- **另行安排**：旧 `compose` 的存档和远端改名、Podman 验收、`sva new` 模板初始化与验收。只推送 `framework` 分支，不修改其他分支或发布软件包，不建设下游长期合并模板的机制。
