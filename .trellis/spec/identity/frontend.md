# 认证页面、请求与状态

适用于 `app/identity/web/`（`@plateau/identity-web`，品牌 **Plateau Account Center**）。跨端约定见 [架构](architecture.md)，交互生命周期见 [认证流程](auth-flows.md)，HTTP 规则见 [Servora 客户端](../servora/web/http.md)。

- Next.js App Router 的页面负责提交与导航，组件负责布局和可访问字段，hook 负责复用状态，lib 负责请求装配、校验与错误映射；不把 transport 或敏感值处理复制进页面。
- 浏览器 API、state 和事件处理使用 `"use client"`；认证流程保持 CSR，不混入未经设计的 SSR 数据获取。
- 页面调用统一装配的生成 API（`@plateau/api/plateau/identity/v1` 与对应的 `*.crud` / `*.errors`）和 `@servora/proto-utils/client`，不另造客户端。`/login/` 与 `/register/` 复用 `IdpButtonGroup` 渲染外部身份源入口和 `CONFIRM_IDP_LINK` 验密步骤。`/consent/` 承载第三方应用授权确认与拒绝跳转；`/account/`、`/account/security/`、`/account/applications/` 共用 `AccountShell`。外部图标和头像只允许 HTTPS 或本地回环 HTTP，加载失败回退首字母徽标。
- 提交采用单飞控制与 AbortController，卸载取消活动请求；敏感输入在提交结束后显式清除，卸载清理不能替代提交后的清理。含响应式状态的自定义 hook 返回对象（如 `useSensitiveValue()`）不得整对象写入 `useCallback`/`useEffect` 依赖数组，须解构稳定回调（如 `clear`）后再依赖，避免重渲染触发请求死循环。`/login/` 直接通过 `GetAuthFlow`/`CreateAuthFlow` 判定会话与跳转目标，不使用 `useGuestSession`。
