# 博客服务三期：自托管双模站内评论与轻量限流（PRD）

## Goal

在父任务 [11-27-blog-service](../11-27-blog-service/prd.md) 一、二期基础上，完整对标 `blog-v3`（Clarity）中基于 Twikoo 的评论区体验，交付原生自托管的「OIDC 登录用户 + 匿名访客」双模嵌套评论与轻量 Redis 防刷限流闭环，并在三期验收完成后统一归档全部父子任务。

## Confirmed Context & Scope Constraints

- **先发后审 + 双模身份（OIDC 登录 & 匿名访客）**：
  - **已登录用户（`reader` / `author` / `admin`）**：自动使用博客画像（昵称、头像、公开主页），免填资料，可获得真实身份认证角标（`站长` / `作者`）并支持删除本人评论；
  - **匿名访客（对标 Twikoo）**：填写昵称（必填）、邮箱（选填，仅后端留档及计算 Cravatar/Gravatar 头像 URL，**公开接口绝不返回邮箱原文**）、个人网址（选填），浏览器 `localStorage` 自动记忆上次输入；站点设置提供 `allow_anonymous_comment` 总开关（默认开启）。
- **轻量实用防刷（不做复杂验证码与重型风控）**：
  - 复用平台已有 [`infra/redis`](../../../../infra/redis/redis.go)（补充 `NewOptional` 可选降级），采用「按匿名客户端 IP 严格限流 + 按登录 `user_id` 宽松限流」双档固定窗口计数，搭配同源 `Origin` 校验与前端隐藏蜜罐字段（Honeypot），不接入繁琐图片/滑块验证码。
- **不堆砌非 `blog-v3` 统计挂件**：不做单篇阅读量防抖计数与热门文章/热门评论轮播，仅在右侧统计卡片补齐 `blog-v3` 的「上次更新」时间展示。
- **统一归档约定**：待三期验收完成后，将 `11-30-blog-phase1-mvp`、`12-01-blog-phase2-attachments-pages`、`12-01-blog-phase3-comments-stats` 与父任务 `11-27-blog-service` 一并归档。

## Requirements

### R1. 双模评论模型、轻量限流与权限契约（`CommentService`）
- **评论挂载目标**：支持文章页（`POST`）、开启评论的独立页面（`PAGE`，`pages.allow_comment` 默认 `true`）与友链页（`LINKS`，对齐 `blog-v3` `link.vue`）。
- **双模发言人表示**：
  - 登录评论：绑定 `owner_id = user_id`，动态投影 `profiles` 最新昵称与头像；
  - 匿名评论：`owner_id` 为空，落库 `guest_name`、`guest_email`（仅内部存储，用于派生头像哈希并在 `/studio/comments` 供站长/作者管理参考，公开 DTO 不含该字段）、`guest_website`；匿名评论标记为访客，不可伪造 `站长` / `作者` 认证角标。
- **Redis 双档频率限制 + 隐藏蜜罐**：
  - 提炼平台通用客户端 IP 提取助手（复用 [`event.go`](../../../../security/audit/event.go) 的 `X-Forwarded-For / X-Real-Ip / RemoteAddr` 解析逻辑）；
  - **匿名访客（按 `ClientIP`）**：15 秒内最多 1 条，且 10 分钟内最多 5 条；
  - **OIDC 登录用户（按 `user_id`）**：3 秒内最多 1 条，且 5 分钟内最多 20 条；
  - 超限返回 `429`（`COMMENT_ERROR_REASON_RATE_LIMITED`）；匿名请求若携带非空隐藏蜜罐字段 `honeypot` 则直接拒绝。
- **二级扁平化嵌套树、置顶与保护性删除（OpenFGA `blog_comment`）**：
  - 顶层评论支持置顶，所有子回复归一化挂在所属 `root_id` 下并保留 `reply_to` 信息；
  - 登录评论者可自删本人评论，匿名评论发出后不支持访客自删（对齐 Twikoo 原生逻辑）；文章作者可置顶/删除本人文章下的任意评论（含匿名评论），站长可置顶/删除全站任意评论并可在站点设置开关 `allow_anonymous_comment`；
  - 删除保护规则：无子回复的评论直接物理删除；若顶层评论下已有他人子回复，普通登录读者自删仅将该条清空置为「该评论已删除」占位以保留楼下回复，而站长或文章作者管理删除直接级联清理整棵子回复树。

### R2. 公开端评论组件（复刻 `blog-v3` `Comment.vue` + Twikoo 交互）
- 新增 `PostComment.vue` 挂载于 `/posts/:slug`、`/:slug`（`allowComment` 开启时）与 `/links`：
  - **双模编辑器**：已登录用户直接展示当前头像与笔名（附快捷退出或切换）；未登录访客若站点开启匿名评论，顶部展示 Twikoo 风格紧凑三栏输入（昵称* / 邮箱 / 网址，自动读写 `localStorage`）并在右侧提供「OIDC 登录（免填资料）」快捷入口；若站点关闭匿名评论则展示登录引导卡片；
  - **编辑预览与楼中楼**：等宽字体 Markdown 输入、轻量内置纯字符 Emoji / 颜文字（OwO 风格，零外部图包依赖）快捷插入面板、「编辑 / 预览」切换、`Ctrl/Cmd + Enter` 发送、超椭圆头像、创意字体昵称、`站长` / `作者` / `访客` 标签、置顶标记、二级回复折叠展开、`#comment-{id}` 锚点滚动高亮，以及复刻 `Comment.vue` 的评论正文与访客网址外链点击确认气泡。
- 右侧 [`BlogAside.vue`](../../../../app/blog/web/app/components/blog/BlogAside.vue) 补齐 `last_updated_time` 相对时间展示。

### R3. `/studio/comments` 评论管理页与站点匿名开关
- `/studio/settings` 站点设置新增「允许未登录访客匿名评论」开关；
- `/studio/comments` 供站长（全站范围）与文章作者（本人文章范围）查看最新评论（含匿名访客留下的联系邮箱展示，仅管理端可见）、一键跳转原文、置顶或删除。

## Acceptance Criteria

- [x] **AC1（构建与门禁）**：`infra/redis.NewOptional`、OpenFGA `blog_comment` 模型、Proto 契约、Ent Schema、Wire、OpenAPI 与前后端代码全部通过 `just openfga-model-test`、`just gen-check`、`just lint`、`just test`、`just web::blog::lint`、`just web::blog::test` 与 `just web::blog::build`。
- [x] **AC2（双模嵌套评论与零邮箱泄露）**：OIDC 登录用户与匿名访客均可发表评论及二级回复；公开评论接口响应中零包含登录邮箱与匿名邮箱原文；登录站长/作者自动显示认证角标，匿名访客无法伪造认证角标。
- [x] **AC3（Redis 双档限流、匿名总开关与管理闭环）**：匿名高频连发按 IP 触发 `429` 限流，蜜罐非空请求被拦截；站长关闭 `allow_anonymous_comment` 后匿名提交返回拒绝；登录用户可自删本人评论，作者与站长可在公开页及 `/studio/comments` 置顶/删除任意评论并产生审计记录。

## Out of Scope

- 先审后发待审队列、第三方图形/滑块验证码、邮件回复通知。
- 单篇阅读量防抖统计、热门文章或热门评论轮播挂件。
