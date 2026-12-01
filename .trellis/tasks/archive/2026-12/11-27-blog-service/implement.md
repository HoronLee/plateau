# 博客服务分阶段路线图与实施计划（Implement）

## 1. 分阶段推进方式

当前父任务按 Phase 1 → Phase 2 → Phase 3 拆分子任务依次推进：
- **Phase 1 子任务（已完成，暂不归档）**：[11-30-blog-phase1-mvp](../11-30-blog-phase1-mvp/prd.md)
- **Phase 2 子任务（已完成，暂不归档）**：[12-01-blog-phase2-attachments-pages](../12-01-blog-phase2-attachments-pages/prd.md)
- **Phase 3 子任务（规划中）**：[12-01-blog-phase3-comments-stats](../12-01-blog-phase3-comments-stats/prd.md)

---

## 2. 分阶段实施路线图（Roadmap Checklist）

### Phase 1：MVP 核心创作与阅读闭环（子任务：`11-30-blog-phase1-mvp`，已完成）
- [x] **1.1 基础设施与平台注册**：PostgreSQL `blog` 库、Meilisearch（`:7700`）、`manifests/openfga/blog.fga` 与 `blog:default` 静态继承元组、`iam` 静态受信客户端 `client_id: blog`、Traefik/Just/Process-Compose 端口登记（`10030–10032`）。
- [x] **1.2 Proto 契约与平台 CRUD 能力沉淀**：`infra/meilisearch` 配置契约、按 AIP 资源域拆分的 `AuthService` / `ProfileService` / `SiteService` / `CategoryService` / `TagService` / `PostService`（含 `etag` 与 `previous_slugs`）；同步补强 `crud/mapper`、`crud.ListResult.TotalSizePtr()`、`infra/entgo.InTx` 与前端 `@servora/plateau-utils`（`buildUpdatePatch`、`enumFilterValue`、`CursorPaginationState`、`classifyApiError`）。
- [x] **1.3 Go 后端实现**：`infra/meilisearch` 共享包、7 张无前缀精简 Ent 表、OIDC + SCS 会话、`profiles` 快照与覆盖、OpenFGA 个人文章归属与站点角色开关、审计上报、Meilisearch 同步与检索，及全栈端到端集成测试。
- [x] **1.4 Nuxt 4 前端实现**：全站统一 Clarity 视觉组件体系、`@comark/vue` 安全白名单 SSR 阅读端 + Nitro RSS/Atom/Sitemap、同源视觉 `/studio`（CodeMirror 6 分栏实时预览、`buildUpdatePatch` 差分清空、双向游标分页、五领域生成错误枚举解析、文章/分类标签/站点与角色设置）。

### Phase 2：统一附件中心、独立页面友链与 `blog-v3` 视觉对齐（子任务：`12-01-blog-phase2-attachments-pages`，已完成）
- [x] **2.1 RustFS 对象存储与统一附件中心**：`docker-compose.yaml` 新增 `rustfs`（`:9000`/`:9001`）与 Traefik `s3.plateau.localhost` 路由，沉淀 `infra/s3`（`aws-sdk-go-v2` 双地址预签名直传）与 `attachments` 扁平化附件管理，编辑器支持拖拽/粘贴直传并按类型自动插入 `:pic` / `:video-embed` / `:link-card`。
- [x] **2.2 独立页面与结构化友链**：新增 `pages`、`link_groups`、`friend_links` 表，支持根级 `/:slug` 独立页（如 `/about`）与 `/links` 友链页（复刻 `blog-v3` `FeedGroup` / `FeedCard` 与底部双标签页）；不做审稿发布流。
- [x] **2.3 公开阅读端补齐 `blog-v3` 视觉与交互一致性**：补齐首页 `PostSlide` 轮播、`PostOrderToggle`、粘性伸缩分页、归档页描边渐变年份与密度调节、详情页文字分享与滚动高亮 `Toc`、`:video-embed` 与图片灯箱 `BlogLightbox`、左下角三段主题胶囊与右下角悬浮 `BlogPanel`。

### Phase 3：自托管双模站内评论与轻量限流（子任务：`12-01-blog-phase3-comments-stats`）
- [x] **3.1 自托管双模评论与 Redis 轻量限流（对标 `blog-v3` Twikoo 体验）**：新增 `comments` 表与 `CommentService`，同时支持 OIDC 登录用户与匿名访客在文章、独立页及友链页发表先发后审的二级嵌套评论（公开接口零邮箱泄露、站点匿名开关、Redis 按匿名 IP / 登录用户双档限流 + 隐藏蜜罐字段、Markdown 编辑预览、`站长`/`作者` 认证角标、评论置顶、外链跳转确认气泡），支持登录用户自删与作者/站长在公开页及 `/studio/comments` 管理删除；顺手补齐右侧统计卡片「上次更新」字段。

### 远期可选扩展（Backlog，暂不排入前三期）
- [ ] 单篇文章多人协作者（`blog_post#editor`）与文章历史版本快照回滚（`post_revisions`）。
- [ ] 平台 `/mcp` 辅助创作端点暴露与多专栏空间扩展。

---

## 3. 全局验证命令

```bash
just openfga-model-test
just gen-check
just lint
just test
just web::lint
just web::build
```
