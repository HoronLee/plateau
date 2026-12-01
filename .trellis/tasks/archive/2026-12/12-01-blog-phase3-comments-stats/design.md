# 博客服务三期架构与技术设计（Design）

## 1. 关键设计决策

### 1.1 双模评论（OIDC 登录 + 匿名访客，完整对标 Twikoo）
- **已登录用户（OIDC 会话）**：调用 `CreateComment`（`POST /v1/blog/auth/comments`，`AUTHN_MODE_REQUIRED`），绑定 `owner_id = user_id`，动态读取 `profiles` 画像昵称与头像；若属于站长或当前文章作者则自动授予 `站长` / `作者` 认证角标，并支持本人删除。
- **匿名访客（免登录）**：当站点 `allow_anonymous_comment` 开启（默认 `true`）时，调用 `CreateAnonymousComment`（`POST /v1/blog/auth/comments:anonymous`，`AUTHN_MODE_PUBLIC` 且复用 `/v1/blog/auth/` 同源 `jsonWriteGuard` 校验），提交 `guest_name`（必填，1–40 字）、`guest_email`（选填，用于服务端计算 MD5 拼接 Cravatar 头像 `https://cn.cravatar.com/avatar/{md5}?d=mp`，并在管理端留底，**公开 DTO 绝不包含邮箱字段**）、`guest_website`（选填 `http/https` 网址）；标记为 `COMMENT_AUTHOR_BADGE_GUEST`（`访客`），不可伪造认证角标。
- **站点一键兜底开关**：`Site` 新增 `allow_anonymous_comment` 布尔字段（默认 `true`），万一遭遇集中灌水，站长在 `/studio/settings` 一键关闭即可切为仅 OIDC 登录评论。

### 1.2 轻量实用限流与防脚本组合（不接复杂验证码）
1. **Redis 双档固定窗口限流（复用平台 `infra/redis`）**：
   - 在 `infra/redis/redis.go` 补充 `NewOptional`（未配置 Redis 时返回 `nil` 优雅跳过，不二次封装 KV 方法，遵循 `.trellis/spec/plateau/infra/index.md`）；
   - 将 `security/audit/event.go` 已有的 `X-Forwarded-For / X-Real-Ip / RemoteAddr / gRPC peer` 客户端元信息解析提炼为可复用的公开方法 `security.ClientMetaFromContext(ctx)`，`security/audit` 与 `app/blog` 共同复用；
   - 在 `app/blog/service/internal/data/comment.go` 用单条 Lua 脚本执行原子 `INCR + EXPIRE` 检查：
     - **匿名访客（按 `blog:rl:comment:ip:{ip}:*`）**：**15 秒最多 1 条** + **10 分钟最多 5 条**；
     - **登录用户（按 `blog:rl:comment:uid:{uid}:*`）**：**3 秒最多 1 条** + **5 分钟最多 20 条**（避免同出口 NAT 下登录读者被匿名 IP 误伤）；
   - 触发阈值返回 `COMMENT_ERROR_REASON_RATE_LIMITED`（HTTP `429`）。
2. **零打扰防扫站脚本**：
   - **同源校验**：`POST /v1/blog/auth/comments` 直接受现有 `security/session/filter.go` `jsonWriteGuard` 保护，自动拒绝非 `application/json` 或非同源 `Origin` / `Sec-Fetch-Site` 盲发请求；
   - **隐藏蜜罐字段（Honeypot）**：`CreateCommentRequest` 提供 `honeypot` 字符串字段，前端隐藏渲染（`tabindex="-1" autocomplete="off"`），机器脚本填值非空时直接拒绝。

### 1.3 OpenFGA 归属与管理权限（`manifests/openfga/blog.fga`）
```fga
type blog_comment
  relations
    define site: [blog]
    define post: [blog_post]
    define owner: [user]
    define can_moderate: can_manage from post or admin from site
    define can_manage: owner or can_moderate
```
- 创建评论时写入 `blog_comment:{id}#site@blog:default`；若为登录用户写入 `owner@user:{uid}`；若目标为文章写入 `post@blog_post:{post_id}`。
- 匿名评论无 `owner` 元组，发送后不支持访客自删（对齐 Twikoo 原生逻辑），仅允许所属文章作者与全站站长执行删除与置顶。
- **楼中楼保护删除语义**：无子回复的评论直接物理删除并解绑元组；若顶层评论下已存在子回复，普通登录读者自删时仅将该顶层评论置为 `deleted = true`（清空正文并展示「该评论已删除」占位，避免误删楼下他人回复），而站长或文章作者管理删除时直接级联清理整棵子回复树。

---

## 2. Proto 契约与表结构设计

### 2.1 Ent Schema 变更
- `app/blog/service/internal/data/schema/comment.go`（表名 `comments`）：
  - `id`（string UUID）、`target_type`（`post` / `page` / `links`）、`target_id`（string）、`post_owner_id`（optional string）
  - `root_id`（string，顶层为空串）、`parent_id`（string，顶层为空串）、`reply_to_name`（string，冗余记录被回复人显示名以兼容匿名/已删场景）、`reply_to_user_id`（optional string）
  - `owner_id`（optional string，匿名评论为空）
  - `guest_name`（string）、`guest_email`（string）、`guest_website`（string）
  - `content_markdown`（text）、`pinned`（bool，默认 `false`）、`deleted`（bool，默认 `false`，仅用于保留有子回复的已自删顶层占位）、`client_ip`（string，仅管理留底）
  - `create_time`、`update_time`。
- `app/blog/service/internal/data/schema/site.go`：新增 `field.Bool("allow_anonymous_comment").Default(true)`。
- `app/blog/service/internal/data/schema/page.go`：新增 `field.Bool("allow_comment").Default(true)`。

### 2.2 Proto 契约规划
- `api/protos/plateau/blog/comment/v1/comment.proto`：
  - `Comment`（公开安全视图，含展示昵称、头像 URL、个人主页/公开作者信息、角标枚举、回复列表，**不含 `guest_email` 与 `client_ip`**）；
  - `StudioComment`（管理端视图，包装 `Comment` 并附加 `guest_email`、`client_ip`、`target_title`、`target_path` 供作者/站长巡检管理）；
  - `ListPublicComments`（`GET /v1/blog/public/comments`，`AUTHN_MODE_PUBLIC`）、`CreateComment`（`POST /v1/blog/auth/comments`，`AUTHN_MODE_REQUIRED`）、`CreateAnonymousComment`（`POST /v1/blog/auth/comments:anonymous`，`AUTHN_MODE_PUBLIC`）、`DeleteComment`（`DELETE /v1/blog/auth/{name=comments/*}`，`AUTHN_MODE_REQUIRED`）、`SetCommentPinned`（`POST /v1/blog/studio/{name=comments/*}:pin`）、`ListStudioComments`（`GET /v1/blog/studio/comments`）。
- `site.proto`：`Site` 补充 `optional bool allow_anonymous_comment = 13;`，`GetPublicSiteResponse` 补充 `google.protobuf.Timestamp last_updated_time = 7;`。
- `page.proto`：`Page` 补充 `optional bool allow_comment = 14;`。

---

## 3. 前端组件设计（`app/blog/web`）

- **`app/components/post/PostComment.vue`**（对齐 `blog-v3/app/components/post/Comment.vue` + Twikoo）：
  - 登录态直接展示当前用户头像与笔名；未登录态若 `allowAnonymousComment !== false` 展示 Twikoo 风格三栏资料栏（昵称* / 邮箱 / 网址，`localStorage` 自动记忆）+ 右上角「OIDC 登录」快捷按钮 + 隐藏蜜罐 input；
  - 支持等宽字体 Markdown 输入、轻量内置 Emoji/颜文字（OwO 风格纯字符，零外部图包依赖）快捷面板、「编辑 / 预览」切换、`Ctrl/Cmd+Enter` 发送、`站长`/`作者`/`访客` 标签、置顶标记、二级回复折叠展开、`#comment-{id}` 锚点滚动高亮、以及外链点击确认气泡（覆盖评论正文链接与访客网址点击）。
- **管理台**：
  - `/studio/settings`：新增「允许未登录访客匿名评论」开关；
  - `StudioPageEditor.vue`：新增「允许页面评论」开关；
  - `/studio/comments`：展示全站（站长）或本人文章下（作者）的评论流（含匿名访客邮箱/IP 参考、原文跳转、置顶与一键删除）。
