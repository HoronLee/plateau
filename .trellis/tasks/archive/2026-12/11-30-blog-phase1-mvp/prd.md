# 博客服务一期 MVP（PRD）

## Goal

交付 Plateau 博客服务（`app/blog`）第一阶段 MVP 端到端闭环（父任务：[11-27-blog-service](../11-27-blog-service/prd.md)），完成公开阅读端（SSR 扩展组件渲染、SEO 路径、订阅源、Meilisearch 中文实时搜索）与 `/studio` 创作管理工作台（OIDC 登录、个人画像覆盖、CodeMirror 6 分栏实时预览、个人文章发布生命周期、分类标签、站点配置与极简站点角色开关、控制面审计）的落地。

## Background & Scope

- 承接父任务 `11-27-blog-service` 的 **Phase 1（MVP 核心创作与阅读闭环）** 范围。
- 端口占用 `10030–10039`（Go HTTP `:10030`、gRPC `:10031`、Nuxt Web `:10032`），公开访问入口 `https://blog.plateau.localhost:8443`。
- 保持克制极简：每篇文章归属唯一创建作者（仅作者本人与站长可编辑管理），无组织/团队/邀请码模块，不做文章历史版本回滚；一期图片采用外链 URL 过渡。

## Requirements

### R1. 公开阅读、SEO 与实时搜索
- 提供 Clarity 三栏响应式布局的公开阅读页面：首页文章流（置顶优先 + 发布时间倒序分页）、文章详情页（`@comark/vue` 安全白名单扩展组件 SSR 渲染、代码高亮、数学公式、按需加载 Mermaid 与右侧目录 TOC）、归档时间轴页、分类聚合页（`/categories/:slug`）、标签聚合页（`/tags/:slug`）与作者主页（`/authors/:slug`，仅展示真实创作者）。
- 支持文章手动填写或自动生成唯一 `slug`，已发布文章修改 `slug` 后访问旧路径自动执行 `301` 永久重定向；输出 OpenGraph / JSON-LD 元信息及 `/rss.xml`、`/atom.xml`、`/sitemap.xml`。
- 基于独立 Meilisearch 服务提供支持中文分词、拼写容错与摘要高亮的站内实时检索（仅检索已发布且未软删的文章）。

### R2. 身份会话、个人画像与极简站点角色开关
- 预置第一方受信 OIDC 客户端 `client_id: blog` 对接 `app/iam` 授权码登录，维护独立 PostgreSQL SCS 本地会话，登出仅销毁本地会话。
- 任何 IAM 用户登录时自动刷新本地 `profiles` 表的 OIDC 基础资料快照；全体已登录用户均可独立设置博客覆盖笔名、覆盖头像、公开标识 `slug`、个人简介与社交链接，清空覆盖自动恢复跟随 IAM 默认值，公开接口严禁暴露登录邮箱。
- 通过 `manifests/openfga/blog.fga` 与静态元组 `admin:global#admin -> admin -> blog:default` 实现平台管理员免种子配置初始接管；在 `/studio/settings` 站点设置内提供极简站点权限名单（站长可将已登录留痕的用户直接切换为 `admin` 站长 / `author` 作者 / 普通读者，自动过滤 `admin:global#admin` 集合元组，并具备站长防自降权保护）。

### R3. `/studio` 创作工作台与站点管理
- 全站统一采用 Clarity 纯 CSS 变量视觉风格（复杂交互控件按需搭配零样式 `reka-ui`，不引入第二套冲突样式框架）。
- 提供基于 CodeMirror 6（含快捷组件插入工具栏）+ 右侧同源 `@comark/vue` 实时预览的沉浸式编辑器，支持个人文章草稿创建、编辑、直接发布（`PUBLISHED`）、下线归档（`ARCHIVED`）与软删除（站长可管理全站文章，作者仅能管理本人文章）；更新与状态变更强制校验 `etag`，冲突时返回 `409` 并保留本地编辑内容。
- 分类增删改与标签删改仅限站长（`admin`），标签新建与读取向作者（`author`）开放；站点全局配置归站长管理；关键写操作与 `403` 鉴权拒绝统一发送 CloudEvents 审计事件至 `plateau.audit.events`。

## Acceptance Criteria

- [x] **AC1（构建与静态门禁）**：新增 Proto、Ent、Wire、OpenAPI、`infra/meilisearch` 与 OpenFGA 模型全部通过 `just openfga-model-test`、`just gen-check`、`just lint`、`just test`、`just web::lint` 与 `just web::build`。
- [x] **AC2（权限与审计闭环）**：`just dev` 启动后，平台管理员无需任何种子配置即可进入 `/studio` 并在站点设置中将已登录的普通用户设为 `author` 或独立 `admin`（独立博客站长无法访问 `app/admin`，站长无法自降权）；作者 A 无法修改/删除作者 B 的文章（返回 `403`），无创作角色用户访问 `/studio` 管理接口返回 `403` 并产生拒绝审计事件，文章发布/删除与角色变更均产生资源审计事件。
- [x] **AC3（创作、安全渲染、重定向与检索闭环）**：作者编写含白名单 MDC 组件、代码块与公式的文章发布后，`/posts/:slug` 经 Nuxt SSR 正确渲染，已发布文章修改 `slug` 后旧链接 `301` 跳转新链接；正文中注入的 `<script>`、`javascript:` 链接或非白名单组件被 `@comark/vue/plugins/security` 安全剥离；中文关键词实时检索高亮命中，文章下线或软删后立即移出公开列表与搜索索引。
- [x] **AC4（并发保护与订阅源）**：携带过期 `etag` 更新文章返回 `409` 冲突错误且前端不丢失本地草稿；`/rss.xml`、`/atom.xml`、`/sitemap.xml` 返回合法 XML 并包含最新已发布文章链接。

## Out of Scope

- 独立团队/组织管理模块与邀请链接表（`member_invites`）。
- 单篇文章多协作者、文章历史版本记录与回滚。
- 审稿流、独立页面（关于/友链）、RustFS 对象存储媒体上传、评论系统与 `/mcp` 端点。
