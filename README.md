<p align="center">
  <img src="./docs/assets/logo.png" alt="Plateau" width="260" />
</p>

# Plateau Framework

基于 [Servora](https://github.com/Servora-Kit/servora) 的 Go 项目模板。开发时在宿主机运行应用，交付时用 Docker Compose 在一台机器上运行全栈。不需要 Kubernetes、Consul 或父级工作区。客户项目可以直接扩展 Admin，也可以另建应用或拆分服务。

| 应用 | 职责 | 开发入口 |
| --- | --- | --- |
| Identity + Next.js 账号中心 | 登录、个人账号、外部身份源、OIDC 签发 | [id.framework.localhost](https://id.framework.localhost) |
| Admin + Vben | 总览、用户、OAuth 客户端、身份提供商、审计日志及 [MCP](docs/mcp.md) | [admin.framework.localhost](https://admin.framework.localhost) |
| Audit | 从 NATS JetStream 消费事件，去重写入 ClickHouse，经内部 gRPC 查询 | 仅从后台访问，无公网业务接口 |

## 本地开发

准备 Git、[Go](go.mod)、Docker（含支持 `--wait` 的 Compose v2）、Bash、`jq` 和已[启用的 mise](https://mise.jdx.dev/getting-started.html#activate-mise)。以下命令均在 `framework` 仓库根目录执行。切换工作树前先停止另一套环境；Caddy 使用 80/443，应用使用[固定端口](AGENTS.md#本地端口)。请勿将开发环境暴露到公网。

```bash
export GOWORK=off
mise trust
mise install
just init
cp .env.example .env    # 仅首次。已有 .env 时保留，不覆盖
just dev
```

`just init` 安装工具、Git 钩子以及根和 Admin 两个 pnpm 工作区的依赖，不创建或改写 `.env`。使用 [开发模板](.env.example) 中的固定凭据，个人改动只写 `.env`。`just dev` 后台启动 [Docker 依赖](docker-compose.yaml)，建库、初始化 OpenFGA、回写本地 Store 和模型 ID，并准备 Identity 密钥。[dekit](dekit.yaml) 管理三个 Go 服务与两个 Web 进程，等应用就绪后命令才成功返回。重复执行复用现有进程。

### 信任本机开发证书

首次启动后，从**本机** Caddy 导出根证书。只信任自己控制的开发环境，不要复制或分享 CA 私钥。

```bash
mkdir -p .cache
docker compose cp caddy:/data/caddy/pki/authorities/local/root.crt .cache/framework-dev.crt
```

- macOS：`sudo security add-trusted-cert -d -r trustRoot -k /Library/Keychains/System.keychain .cache/framework-dev.crt`
- Debian / Ubuntu：`sudo install -m 0644 .cache/framework-dev.crt /usr/local/share/ca-certificates/framework-dev.crt && sudo update-ca-certificates`
- 其他系统或使用独立证书库的浏览器：按 [Caddy 文档](https://caddyserver.com/docs/running#local-https-with-docker) 将导出的证书导入受信任的根证书库。

如有代理，将 `localhost`、`.localhost` 和 `127.0.0.1` 排除。使用上表 HTTPS 入口，不要直接在 Web 开发端口登录。

### 登录与退出

打开[管理后台](https://admin.framework.localhost)，用 `.env` 的 `IDENTITY_BOOTSTRAP_USER_EMAIL`（默认 `admin@framework.local`）与 `IDENTITY_BOOTSTRAP_USER_PASSWORD` 登录，按提示完成首次改密。重启不会覆盖已有密码。开发邮件在 [Mailpit](http://127.0.0.1:8025) 查看。

- **退出后台**只结束当前 Admin 会话，停留在 `/login`。再次点击登录时，账号中心仍有有效会话就能直接 SSO。
- **退出账号中心**撤销当前浏览器的 Identity 登录和关联令牌会话，不保证结束其他应用已建立的本地会话。共享设备上请分别退出。OIDC `/end_session` 仅撤销对应客户端的 OAuth 会话。
- Caddy 只做 HTTPS、静态资源和代理。[Go Admin](docs/identity.md) 处理登录和回调。Cookie 不跨主机，也不能授权 `/mcp`。

### 日常操作与排障

```bash
just dev-ui                              # 附加同一环境；按 q 再按 d 分离，保留进程
dekit ls --json                          # 任务状态
dekit why admin --json                   # 哪个依赖阻塞了 Admin
dekit logs admin -n 30 --json            # 最后 30 行
dekit restart admin --wait --wait-timeout 90s
dekit wait admin --timeout 0 --json      # 立即查看就绪、失败或仍在等待
just dev-down                            # 停止应用和开发容器，保留卷
```

[dekit 等待](https://dekit.run/docs/cli/wait)返回 `1` 表示失败，查看 `blocked_by` 和对应任务日志；`124` 表示超时，并不表示进程已退出。容器或初始化有问题时查看 `dekit logs infra -n 30 --json`、`docker compose ps -a` 和 `docker compose logs --tail 30`，修复依赖后再启动。不要清卷或强制结束其他项目进程。

Go 运行日志默认写标准输出与滚动文件（开发时在 `app/<name>/service/logs/`），默认不推送 OTLP。审计日志独立存储，按事件发生时间默认保留 180 天。可在后台创建测试用户，再到审计日志查询对应操作；只读浏览用户列表不会产生该变更事件。

## 单机交付

目标机只需要项目源码、Docker 和 Compose v2。以下命令从仓库根目录、未加载开发变量的终端运行，不用 `just` 或 dekit。使用独立的生产配置、密钥和数据卷。

```bash
cp deploy/compose/.env.prod.example deploy/compose/.env.prod
chmod 600 deploy/compose/.env.prod
```

按[生产模板](deploy/compose/.env.prod.example)填写所有空项。`PROD_DOMAIN` 只填委派域名，不带协议或路径；将 `id.<域名>`、`admin.<域名>` 都解析到目标机，开放 80/443 供 Caddy 申请证书和提供 HTTPS。填写管理员邮箱、首次密码与支持 TLS 的 SMTP 服务。各项新密码、密钥和令牌使用独立强随机值，数据库密码只用字母、数字、`-`、`_`。不要复制开发凭据，不提交 `.env`、`.env.prod` 或密钥。

```bash
docker compose --env-file deploy/compose/.env.prod -f deploy/compose/docker-compose.prod.yaml config --quiet
docker compose --env-file deploy/compose/.env.prod -f deploy/compose/docker-compose.prod.yaml up -d --build --wait
```

缺少必填项时先补全配置，不要回退到开发值。[生产编排](deploy/compose/docker-compose.prod.yaml) 通过服务名直连，初始化任务将 Identity 密钥和 OpenFGA ID 分别保存在专用卷中。Caddy 提供 Vben 静态文件，账号中心由独立 Web 容器提供。访问 `https://admin.<域名>`，用 `PROD_ADMIN_EMAIL` 和 `PROD_ADMIN_PASSWORD` 首次登录。

本机演练可用 `PROD_DOMAIN=framework.localhost`，先 `just dev-down` 释放端口。演练使用独立 CA：用下方命令前缀将 `down` 换成 `cp caddy:/data/caddy/pki/authorities/local/root.crt .cache/framework-prod.crt`，按上文信任该证书；注意使用不同的证书文件名。

```bash
# 停止交付栈，保留数据库、密钥与证书等卷
docker compose --env-file deploy/compose/.env.prod -f deploy/compose/docker-compose.prod.yaml down
```

## 二次开发

- 公开源契约在 [proto/plateau](proto/plateau/)，`GOWORK=off just api` 生成共享 Go / TypeScript 契约。`GOWORK=off just gen` 同步服务私有配置、OpenAPI、Wire、Ent 等全部生成物；不要手改 `api/gen` 或生成代码。
- `just lint-proto`、`just fmt-proto-check`、`just api-ts-check`、`just openfga-model-test` 分别检查契约、格式、类型与授权；干净候选版本用 `just gen-check` 检查生成漂移。`just web::build` 构建两个 Web。CI 仅做校验，不发布 BSR 或 npm 产物。
- [Identity 与授权](docs/identity.md) · [声明式 MCP](docs/mcp.md) · [CRUD](docs/crud.md) · [项目布局](skills/sva-micro-layout/SKILL.md) · [Go 服务分层](skills/sva-svc-layout/SKILL.md)。共享能力保留 `security/` 的 Actor、`infra/{asynq,lro}`、`transport/` 和 [前端工具包](web/packages/plateau-utils/)。

## 许可证

[Apache License 2.0](LICENSE)
