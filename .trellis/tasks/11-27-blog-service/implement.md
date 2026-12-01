# 博客服务分阶段路线图与实施计划（Implement）

## 1. 分阶段推进方式

当前父任务按 Phase 1 → Phase 2 → Phase 3 拆分子任务依次推进：
- **Phase 1 子任务（已完成）**：[11-30-blog-phase1-mvp](../11-30-blog-phase1-mvp/prd.md)

---

## 2. 分阶段实施路线图（Roadmap Checklist）

### Phase 1：MVP 核心创作与阅读闭环（子任务：`11-30-blog-phase1-mvp`，已完成）
- [x] **1.1 基础设施与平台注册**：PostgreSQL `blog` 库、Meilisearch（`:7700`）、`manifests/openfga/blog.fga` 与 `blog:default` 静态继承元组、`iam` 静态受信客户端 `client_id: blog`、Traefik/Just/Process-Compose 端口登记（`10030–10032`）。
- [x] **1.2 Proto 契约与平台 CRUD 能力沉淀**：`infra/meilisearch` 配置契约、按 AIP 资源域拆分的 `AuthService` / `ProfileService` / `SiteService` / `CategoryService` / `TagService` / `PostService`（含 `etag` 与 `previous_slugs`）；同步补强 `crud/mapper`、`crud.ListResult.TotalSizePtr()`、`infra/entgo.InTx` 与前端 `@servora/plateau-utils`（`buildUpdatePatch`、`enumFilterValue`、`CursorPaginationState`、`classifyApiError`）。
- [x] **1.3 Go 后端实现**：`infra/meilisearch` 共享包、7 张无前缀精简 Ent 表、OIDC + SCS 会话、`profiles` 快照与覆盖、OpenFGA 个人文章归属与站点角色开关、审计上报、Meilisearch 同步与检索，及全栈端到端集成测试。
- [x] **1.4 Nuxt 4 前端实现**：全站统一 Clarity 视觉组件体系、`@comark/vue` 安全白名单 SSR 阅读端 + Nitro RSS/Atom/Sitemap、同源视觉 `/studio`（CodeMirror 6 分栏实时预览、`buildUpdatePatch` 差分清空、双向游标分页、五领域生成错误枚举解析、文章/分类标签/站点与角色设置）。

### Phase 2：媒体运营、审稿流与独立页面（依赖 Phase 1 完成）
- [ ] **2.1 RustFS 对象存储与媒体中心**：`docker-compose.yaml` 新增 `rustfs`（`:9000`/`:9001`），基于 `aws-sdk-go-v2` 实现 S3 预签名直传与 `media_assets` 管理，编辑器支持拖拽/粘贴上传与选图。
- [ ] **2.2 独立页面与可选审稿流**：新增 `pages` 表支持 `/about`、`/links`（引入 `FeedCard`/`FeedGroup` 友链组件）；按需扩展待审/退回审核发布流。

### Phase 3：社区互动与运营增强（依赖 Phase 1 完成）
- [ ] **3.1 站内评论与防刷**：新增 `comments` 表，支持全体 OIDC 登录用户发表嵌套评论，提供审核删除与 Redis 频率限制。
- [ ] **3.2 轻量阅读统计**：文章阅读计数防抖汇总与热门内容挂件。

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
