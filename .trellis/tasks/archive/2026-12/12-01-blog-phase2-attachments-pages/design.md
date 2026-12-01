# 博客服务二期技术设计（Design）

## 1. 架构与基础设施扩展

### 1.1 RustFS 容器编排与 Traefik HTTPS 路由
- **`docker-compose.yaml`**：
  - 新增 `rustfs` 服务（镜像 `rustfs/rustfs:latest`，单卷挂载 `rustfs-data:/data`），映射宿主机 `127.0.0.1:${RUSTFS_PORT:-9000}:9000`（S3 API）与 `127.0.0.1:${RUSTFS_CONSOLE_PORT:-9001}:9001`（Web 控制台）；
  - 配置环境变量 `RUSTFS_ACCESS_KEY` / `RUSTFS_SECRET_KEY`（开发默认 `rustfsadmin`）、`RUSTFS_CONSOLE_ENABLE: "true"`、`RUSTFS_CORS_ALLOWED_ORIGINS: "*"`，并挂载 `http://127.0.0.1:9000/health` 健康检查，同步加入 `process-compose.yaml` 的 `compose-up` 等待列表。
- **`manifests/traefik/routes.yaml`**：
  - 新增 `s3` 路由规则：`Host(\`{{ env "S3_TRAEFIK_HOST" | default "s3.plateau.localhost" }}\`)`，启用 TLS（自动匹配 `*.plateau.localhost` 泛域名本地开发证书），`passHostHeader: true` 转发至容器网络 `http://rustfs:9000`（支持环境变量覆盖）。

```mermaid
flowchart LR
  Browser["浏览器 (/studio & 读者端)"] -->|"PUT 预签名直传 / GET 公开读取"| Traefik["Traefik (:8443 s3.plateau.localhost)"]
  Traefik -->|"passHostHeader=true"| RustFS["RustFS (:9000 S3 API)"]
  BlogSvc["app/blog/service (:10030)"] -->|"内部 S3 管理 (127.0.0.1:9000 / rustfs:9000)"| RustFS
  BlogSvc -->|"PresignClient 按 public_endpoint 签名"| Browser
```

### 1.2 平台共享包 `infra/s3` 与双地址签名设计
- **配置契约 `api/protos/plateau/infra/s3/v1/config.proto`**：
  ```protobuf
  message S3 {
    option (servora.conf.v1.section) = true;
    optional string endpoint = 1;
    string public_endpoint = 2;
    string region = 3;
    string access_key_id = 4;
    string secret_access_key = 5 [(servora.conf.v1.debug_redact) = true];
    string bucket = 6;
    optional bool use_path_style = 7;
    google.protobuf.Duration timeout = 8;
  }
  ```
- **`infra/s3` Go 客户端封装（基于官方 `aws-sdk-go-v2/service/s3`）**：
  - 提供 `NewOptional(cfg)` 与 `New(cfg)`，返回不可变 `*Client` 封装：
    - `API *s3.Client`：绑定内部 `endpoint`（本地 `http://127.0.0.1:9000`，容器 `http://rustfs:9000`），默认 `UsePathStyle = true`、`Region = "us-east-1"`，供服务端执行 `HeadBucket`、`CreateBucket`、`PutBucketPolicy`、`HeadObject`、`DeleteObject`；
    - `Presign *s3.PresignClient`：绑定 `public_endpoint`（未配置时回退 `endpoint`；本地全栈配置为 `https://s3.plateau.localhost:8443`），保证 AWS SigV4 计算签名时使用的 `Host` 与浏览器实际发往 Traefik 的 `Host` 完全一致，彻底避免 `SignatureDoesNotMatch`；
    - 辅助方法：`Bucket() string`、`ObjectURL(key string) string`、`EnsurePublicReadBucket(ctx)`（幂等建桶并设置 `s3:GetObject` 匿名只读 Bucket Policy）。

### 1.3 OpenFGA 归属模型扩展
- 在 [`blog.fga`](../../../../manifests/openfga/blog.fga) 新增 `blog_attachment` 类型（与 `blog_post` 完全对称），并补充 [`blog.fga.yaml`](../../../../manifests/openfga/blog.fga.yaml) 模型测试：
  ```fga
  type blog_attachment
    relations
      define site: [blog]
      define owner: [user]
      define can_manage: owner or admin from site
  ```
- `Page` 与 `LinkGroup` / `FriendLink` 属于全站公共编排内容，写接口直接在路由层要求 `blog:default#admin`，无需单实例元组。

---

## 2. Proto 契约与后端数据模型

### 2.1 新增与增量扩展的 Proto 契约
1. **`api/protos/plateau/blog/attachment/v1/attachment.proto`（`AttachmentService`）**：
   - 枚举：`AttachmentKind`（`IMAGE`、`MEDIA`、`FILE`）、`AttachmentStatus`（`UPLOADING`、`READY`）、`AttachmentErrorReason`（`NOT_FOUND`、`UPLOAD_NOT_COMPLETED`、`FILE_TOO_LARGE`、`ETAG_MISMATCH`、`DOWNSTREAM_UNAVAILABLE`）。
   - 资源 `Attachment`（`pattern: "attachments/{attachment}"`）：`name`、`attachment_id`、`filename`、`mime_type`、`kind`、`size_bytes`、`object_key`、`url`、`status`、`owner`（`Author`）、`etag`、`create_time`、`update_time`。
   - 方法（服务默认 `AUTHN_MODE_REQUIRED` + `blog:default#author`）：
     - `CreateUploadTicket`（`POST /v1/blog/studio/attachments:createUploadTicket`）：校验文件名与可选预设大小不超过 `blog.max_upload_bytes`（默认 `200MB`），生成对象键 `attachments/<yyyy>/<mm>/<uuid>.<ext>`，创建 `UPLOADING` 记录并返回 `Attachment`、预签名 `upload_url`、`upload_headers` 与过期时间；
     - `CompleteAttachmentUpload`（`POST /v1/blog/studio/{name=attachments/*}:complete`）：校验调用者为创建者或站长，调用 S3 `HeadObject` 核实对象已上传并回填真实 `size_bytes`，状态置为 `READY`；
     - `GetAttachment`、`ListAttachments`（支持按 `kind`、`filename` 过滤、`order_by`、游标分页及站长 `all_authors`）、`DeleteAttachment`（校验 `blog_attachment#can_manage`，先删 S3 对象再删数据库记录并解绑 OpenFGA 元组）。
2. **`api/protos/plateau/blog/page/v1/page.proto`（`PageService`）**：
   - 枚举：`PageStatus`（`DRAFT`、`PUBLISHED`）、`PageErrorReason`（`NOT_FOUND`、`SLUG_ALREADY_EXISTS`、`RESERVED_SLUG`、`ETAG_MISMATCH`）。
   - 资源 `Page`（`pattern: "pages/{page}"`）：`name`、`page_id`、`slug`、`previous_slugs`、`title`、`summary`、`cover_uri`、`icon`、`content_markdown`、`reading_time_minutes`、`word_count`、`show_in_nav`、`sort_order`、`status`、`etag`、`publish_time`、`create_time`、`update_time`。
   - 管理方法（`blog:default#admin`）：`CreatePage`、`GetPage`、`ListPages`、`UpdatePage`、`DeletePage`。
   - 公开方法（`AUTHN_MODE_PUBLIC`）：`ListPublicNavPages`（`GET /v1/blog/public/pages/nav`）、`GetPublicPage`（`GET /v1/blog/public/pages/{slug}`，含 `redirected` 标记）。
3. **`api/protos/plateau/blog/link/v1/link.proto`（`LinkService`）**：
   - 错误枚举：`LinkErrorReason`（`GROUP_NOT_FOUND`、`LINK_NOT_FOUND`、`GROUP_NOT_EMPTY`、`ETAG_MISMATCH`）。
   - 资源 `LinkGroup`（`pattern: "linkGroups/{link_group}"`）：`name`、`link_group_id`、`title`、`description`、`sort_order`、`random_in_group`、`etag`、`create_time`、`update_time`。
   - 资源 `FriendLink`（`pattern: "friendLinks/{friend_link}"`）：`name`、`friend_link_id`、`group`、`author`、`sitenick`、`title`、`description`、`site_uri`、`feed_uri`、`icon_uri`、`avatar_uri`、`archs`、`established_date`、`comment`、`error_note`、`sort_order`、`etag`、`create_time`、`update_time`。
   - 管理方法（`blog:default#admin`）：`CreateLinkGroup`、`ListLinkGroups`、`UpdateLinkGroup`、`DeleteLinkGroup`（非空分组拒绝误删）；`CreateFriendLink`、`ListFriendLinks`、`UpdateFriendLink`、`DeleteFriendLink`。
   - 公开方法（`AUTHN_MODE_PUBLIC`）：`ListPublicLinks`（`GET /v1/blog/public/links`，聚合返回按 `sort_order` 排列的分组+友链树以及从 `Site` 配置派生的本站友链名片 `my_feed`）。
4. **增量扩展一期契约**：
   - `plateau/blog/conf/v1/blog.proto`：新增 `int64 max_upload_bytes`（默认 `209715200` 即 200MB）；`Bootstrap` 配置挂载 `plateau.infra.s3.v1.S3 s3`；
   - `plateau/blog/post/v1/post.proto`：`ListPublicPostsRequest` 新增可选 `string sort_by`（`"publish_time"` 默认 / `"update_time"`）与 `bool ascending`，`GetPublicSiteResponse` 新增 `int64 total_word_count` 与 `string established_time`（或最早文章发布时间），支撑首页 `PostOrderToggle` 与右侧 `BlogStats` 总字数展示。

### 2.2 新增无前缀 Ent Schema（`app/blog/service/internal/data/schema/`）
- `attachment.go`（表 `attachments`）：`id`、`owner_id`、`filename`、`mime_type`、`kind`、`size_bytes`、`object_key`（唯一索引）、`status`、`etag`、`create_time`、`update_time`。
- `page.go`（表 `pages`）：`id`、`slug`（唯一）、`previous_slugs`（jsonb）、`title`、`summary`、`cover_uri`、`icon`、`content_markdown`、`plain_content`、`reading_time_minutes`、`word_count`、`show_in_nav`、`sort_order`、`status`、`etag`、`publish_time`、`create_time`、`update_time`。
- `link_group.go`（表 `link_groups`）：`id`、`title`、`description`、`sort_order`、`random_in_group`、`etag`、`create_time`、`update_time`。
- `friend_link.go`（表 `friend_links`）：`id`、`group_id`（索引）、`author`、`sitenick`、`title`、`description`、`site_uri`、`feed_uri`、`icon_uri`、`avatar_uri`、`archs`（jsonb `[]string`）、`established_date`、`comment`、`error_note`、`sort_order`、`etag`、`create_time`、`update_time`。
- 各领域严格遵循单层文件结构：`service/{attachment,page,link}.go`、`biz/{attachment,page,link}.go`、`data/{attachment,page,link}.go`，全部接入 `ResourcePlan`、`ResourceMapper`、`ClearHelper` 与 `entdriver.InTx`。

---

## 3. 前端架构与 `blog-v3` 视觉对齐方案（`app/blog/web`）

### 3.1 公开阅读端对照 `blog-v3` 逐项升级清单

| 模块 | 当前一期状态 | Phase 2 对齐 `blog-v3` 目标 |
| --- | --- | --- |
| **全局布局与浮窗** | 移动端固定顶栏 + 右侧栏窄屏直接隐藏 + 单按钮切换主题 + 单行页脚 | 移除固定移动顶栏，改为移动端正文顶 `BlogHeader`（含呼吸字重动效与鹅卵石头像）+ 右下角悬浮磨砂胶囊 `BlogPanel`（窄屏唤出左抽屉、平板唤出右抽屉）；左栏底改为三段胶囊 `ThemeToggle` + 图标社交栏；页脚改为多列分组 `BlogFooter`；右侧统一封装 `BlogWidget`。 |
| **首页 `/` 体验** | 分类胶囊条 + 列表 + 简易分页 | 增加置顶横向轮播 `PostSlide`（大号遮罩标题、悬停毛玻璃浮层、左右切换与 Shift 横向滚轮）、`PostOrderToggle`（分类下拉菜单 + 发布/更新日期与正倒序切换）、右侧渐变融合封面卡片、粘性触底展开 `PostPagination`。 |
| **归档页 `/archives`** | 普通卡片框表格行 | 对齐 `blog-v3` `archive.vue`：粘性镂空描边渐变年份大字 + 当年总字数/篇数、`gradient-card` 单行流式条目（等宽月日 + 分类图标 + 右侧悬停 `#标签`）、分类/排序切换及列数与行距密度调节面板；增加 `/archive` 兼容重定向。 |
| **文章/独立页详情** | 基础头部与静态目录、卡片式上下篇 | `PostHeader` 增加右上角悬停「文字分享」一键复制与底部渐变遮罩；右侧 `Toc` 增加滚动位置追踪高亮竖条；文末升级 `PostFooter`（许可协议框）与 `PostSurround`（对称图标缩放位移动效 + 首尾尽头文案）。 |
| **友链页 `/links` 与独立页 `/:slug`** | 未实现 | 新增 `pages/links.vue`（兼容 `/link`）：上方渲染 `FeedGroup`（描边标题 + 点击随机洗牌）与 `FeedCard`（鹅卵石头像 + `reka-ui` 悬浮详情卡片展示站点域名、技术栈图标、日期水印与描述），下方 `MdcTab` 双标签展示本站信息（含 `MdcCopy`）与 `slug="links"` 独立页说明；新增 `pages/[...slug].vue` 渲染任意已发布独立页，并同步纳入 `/sitemap.xml`。 |
| **MDC 内容组件** | 基础安全过滤（禁用了 `iframe` / `svg` / `video` / `audio`） | 放宽渲染限制，支持原生 `video` / `audio` / `svg`；新增 `MdcVideoEmbed.vue`（支持 `raw` 直链视频及 `bilibili` / `bilibili-nano` / `youtube` / `douyin` / `tiktok`）、`BlogLightbox.vue`（`MdcPic` 与正文图片点击放大预览），升级 `MdcCopy.vue` 可编辑命令行复制框。 |

### 3.2 `/studio` 创作工作台扩展
- **直传封装 `useAttachmentUpload.ts`**：统一编排 `CreateUploadTicket` → 浏览器 `fetch(uploadUrl, { method: 'PUT', headers, body: file })` → `CompleteAttachmentUpload`，并提供根据 `AttachmentKind` 生成 Markdown/MDC 代码片段的纯函数：
  - `IMAGE` → `:pic{src="<url>" caption="<name>"}`
  - `MEDIA`（`video/*`）→ `:video-embed{type="raw" id="<url>"}`；（`audio/*`）→ `<audio controls src="<url>"></audio>`
  - `FILE` → `:link-card{title="<filename>" description="<size>" link="<url>"}`
- **编辑器集成（`CodeMirrorEditor.vue` + `StudioPostEditor.vue`）**：
  - 为 CodeMirror 挂载 ` paste` 与 `drop` 事件拦截：拖入或粘贴文件时原地显示上传状态并在完成后自动在光标处插入对应语法；
  - 工具栏新增「上传/选入附件」抽屉弹窗（复用附件列表组件，点击任意历史附件一键插入正文或设为文章/页面封面）以及「嵌入视频」快捷模板。
- **新增管理页面**：
  - `/studio/attachments`：全站/个人扁平附件管理（类型 Tab 切换、关键词过滤、多文件拖拽直传、预览、复制链接/MDC 代码、删除）；
  - `/studio/pages` & `/studio/pages/new` & `/studio/pages/[id]`：独立页面列表与分栏编辑器（共享文章编辑体验，抽屉设置 `slug`、导航显隐、图标与排序）；
  - `/studio/links`：左分组右卡片（或上下分栏）结构化友链工作台，全部编辑表单采用 `@servora/plateau-utils/crud` 的 `buildUpdatePatch` 与生成错误守卫。

## 4. 兼容性与回退考量

- 所有新增基础设施（`rustfs`、`infra/s3`）支持可选配置：当未配置 S3 `endpoint` 时，`blog-service` 仍可正常启动并提供文章、独立页面、友链与全部公开阅读能力，仅在调用附件直传接口时返回 `503 ATTACHMENT_ERROR_REASON_DOWNSTREAM_UNAVAILABLE`。
- 公开端路由优先级：Nuxt 静态路由（`/`、`/posts/[slug]`、`/categories/*`、`/tags/*`、`/authors/*`、`/archives`、`/links`、`/studio/*`）天然优先于通配路由 `pages/[...slug].vue`，配合后端保留词校验确保互不干扰。
