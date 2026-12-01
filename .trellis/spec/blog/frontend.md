# 博客前端渲染与工作台规范

适用于 `app/blog/web`（Nuxt 4，纳入根 `pnpm-workspace.yaml`），负责公开阅读端 SSR 页面、XML 订阅源与 `/studio` 创作管理工作台；领域范围见 [架构](architecture.md)。

- API 客户端集中在 `app/composables/useBlogApi.ts` 与 `server/utils/blogApi.ts` 通过 `@servora/plateau-utils/client`（`createHttpClient` + `createTransport`）装配：SSR 与 Nitro 服务端使用绝对地址 `runtimeConfig.internalApiBase`（默认 `http://127.0.0.1:10030`）并显式转发请求 `cookie` 头，浏览器端使用同源 `/`（`credentials: 'same-origin'`），配合 `server/routes/v1/blog/[...path].ts` 支持独立端口 `:10032` 本地联调。
- 全站共享 Clarity 纯 CSS 变量体系（`app/assets/css/`），不混用第二套重型管理后台组件库；`/studio` 交互弹层、抽屉与标签页统一使用无样式 `reka-ui`，编辑器采用客户端按需挂载的 CodeMirror 6。
- 正文渲染集中在 `BlogMarkdown.vue`（`@comark/vue`），必须启用 `@comark/vue/plugins/security` 的显式标签白名单（`BLOG_ALLOWED_TAGS`）与协议限制（仅允许 `http`、`https`、`mailto`，禁用 `data:` 图片），防止非白名单全局组件解析与脚本注入；代码块经 Shiki 双主题高亮，公式经 KaTeX 渲染，Mermaid 代码块转为客户端懒加载且启用 `securityLevel: 'strict'`。搜索结果高亮片段经 `sanitizeHighlightHtml` 仅保留字面 `<mark>` 标签。
- `/posts/[slug]` 在 SSR 检测到 `redirected === true` 时立即向新短链发起 `301` 重定向；编辑器提交命中 `409 PostErrorReason.POST_ERROR_REASON_ETAG_MISMATCH` 时必须完整保留本地未保存正文并提供复制与远端重载选项。
- `/studio` 统一通过 `app/utils/errors.ts`（基于 `@servora/plateau-utils/client` `classifyApiError` 与五个生成的 `@plateau/api/plateau/blog/*/v1/*.errors` 枚举守卫）解析错误；文章/分类/标签/个人画像/站点配置更新统一经 `buildUpdatePatch(..., { clearableFields })` 做差分提交与显式清空；文章列表使用 `enumFilterValue<PostStatus>`、`buildOrderBy` 与双向 `CursorPaginationState` 游标分页。修改源码后执行 `just web::blog::lint`、`just web::blog::test` 与 `just web::blog::build`。
