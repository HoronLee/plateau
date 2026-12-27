# 管理界面与工程边界

`app/admin/web/apps/web-antd` 是 Vben 静态 SPA（Ant Design Vue、Pinia、VxeTable）。提供总览、用户、OAuth 客户端、身份提供商与审计日志。身份与授权以 [Go Admin](backend.md) 为准，无 Node.js BFF。

## 登录与退出

- 通过 `https://admin.framework.localhost` 使用同源 `/v1/admin/*`。调用 `GET /v1/admin/access` 加载身份与实时权限，只存内存 Pinia，不写入 Web Storage。菜单与按钮显隐不替代服务端授权。
- 受保护页面收到 `401` 时整页导航到 `/v1/admin/auth/login`，通过 `URLSearchParams` 编码站内 `return_to`；`403` 显示无权访问，`503` 保留登录状态并提示服务不可用。禁止将所有失败归为需要重新认证。
- 回调错误留在 `/login?error=<code>`。退出时先同源 POST `/v1/admin/auth/logout`（`application/json`，`{}`），成功后清理本地状态，停留在 `/login`。两种场景都要等用户主动发起登录，不在登录页自动重新进入 SSO。

## 消费与检查

- 独立 pnpm workspace 和锁文件，`just init` 安装。通过 `link:` 引用 `@plateau/api` 与 `@horonlee/plateau-utils`，通过 `catalog:` 引用 `@servora/proto-utils`。`src/api/client.ts` 统一创建 HTTP transport，不自动重试写请求。依赖修改检查两个 workspace。
- OAuth 静态客户端只读；动态密钥只在创建时展示。身份源改密须用 FieldMask 保护。复用 `src/utils/cursor-pagination.ts`，过滤变化重置游标。Ant Design Vue 默认外边距用 Tailwind `!` 前缀覆盖。
- 登录状态变化检查 `src/store/__tests__/auth.test.ts` 的整页跳转、错误区分和本地退出；工程入口为 `just web::admin::lint`、`just web::admin::test`、`just web::admin::build`。
