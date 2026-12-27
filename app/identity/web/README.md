# Plateau Account Center (Identity Web)

Identity Web（Plateau Account Center）使用 Next.js App Router，通过同源路径调用 Identity、CAP 与 OIDC 接口。Caddy 负责 HTTPS 入口和协议路由，账号中心的登录会话由 Identity 管理。

## 本地开发

推荐在仓库根目录通过一键编排启动全栈环境：

```bash
just init
cp .env.example .env  # 首次配置；已有 .env 时跳过
just dev
```

本地信任 Caddy 开发 CA 后访问 `https://id.framework.localhost`。Caddy 将 API、CAP 和 OIDC 请求转发到 Identity（`20000`），其余页面、`/cap-assets/` 与热更新请求转发到 Next.js（`20002`）。

脱离 Caddy 调试时，保持依赖和密钥可用，将 `IDENTITY_PUBLIC_ORIGIN` 设为 `http://localhost:20002`，在两个终端分别运行 `just service::identity::run` 与 `just web::identity::dev`。仅开发模式启用 Next.js 同源 rewrite，目标为 `IDENTITY_INTERNAL_ORIGIN`（默认 `http://127.0.0.1:20000`）。修改公开入口会同时影响 OIDC issuer 和邮件链接。非回环环境必须使用受信任的 HTTPS。

## 构建与运行

```bash
just web::identity::build
pnpm --filter @plateau/identity-web run preview
```

`dev` 使用 `next dev` 热重载，`preview` 和 `start` 使用 `next start`；默认共用 `20002`，不要同时启动。预览和生产环境需通过 Caddy 访问，生产镜像使用 standalone 输出。
