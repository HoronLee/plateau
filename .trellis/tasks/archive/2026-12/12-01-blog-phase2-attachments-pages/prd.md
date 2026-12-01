# 博客服务二期：附件中心、独立页友链与前台视觉对齐（PRD）

## Goal

在父任务 [11-27-blog-service](../11-27-blog-service/prd.md) 一期闭环基础上，交付博客服务第二阶段完整能力：沉淀平台共享 S3 对象存储客户端（`infra/s3`）与本地 RustFS 环境，落地扁平化统一附件管理与编辑器即传即插体验，支持独立页面（`/:slug`）与结构化友链（`/links`），并将公开阅读端整体布局、动效与排版细节完整对齐参考项目 `blog-v3`（Clarity）。

## Confirmed Context & Scope Constraints

- **不做审稿发布流**：文章与独立页面保持直接草稿/发布模式，不引入待审与退回流转。
- **实用优先、不做过度防御**：附件上传面向已获授权的 `author` / `admin` 创作者，不做繁琐后缀黑名单或魔数拦截，仅保留单文件最大体积配置上限；Markdown/MDC 渲染放宽不必要的标签与嵌入限制，完整支持 `blog-v3` 内容组件生态。
- **不做成复杂网盘**：附件中心不引入多层目录树、移动重命名或复杂分享权限，统一采用单张 `attachments` 表 + 扁平时间流 + 自动媒体分类筛选（全部 / 图片 / 音视频 / 文件）。
- **本地网关与存储拓扑**：[`docker-compose.yaml`](../../../../docker-compose.yaml) 宿主机 `:9000` / `:9001` 端口空闲，[`local-tls.sh`](../../../../manifests/scripts/tls/local-tls.sh) 已签发 `*.plateau.localhost` 泛域名证书，可通过 Traefik 暴露 `https://s3.plateau.localhost:8443` 消除浏览器 HTTPS 页面直传 S3 时的 Mixed Content 与签名 Host 差异。
- **子任务归档策略**：一期子任务 `11-30-blog-phase1-mvp` 保持现存状态暂不归档，待博客全部阶段完成后统一归档。

## Requirements

### R1. 平台 S3 对象存储底座与统一附件中心（`infra/s3` + `AttachmentService`）
- 沉淀平台共享配置契约 `plateau.infra.s3.v1.S3` 与 Go 适配包 `infra/s3`（基于官方 `aws-sdk-go-v2`），区分内部访问地址 `endpoint` 与外部公开/预签名地址 `public_endpoint`，确保预签名 `PUT` URL 的 SigV4 `Host` 头与浏览器经 Traefik 访问 `https://s3.plateau.localhost:8443` 一致。
- 在 `docker-compose.yaml` 编排 `rustfs/rustfs` 服务（S3 `:9000`、控制台 `:9001`、单卷持久化与跨域允许配置），`blog-service` 自动幂等初始化默认存储桶与对象公开只读策略。
- 提供统一 `AttachmentService`（Ent 表 `attachments`）：
  - 支持签发短期 `PUT` 预签名直传凭证 + 上传完成后确认落库（按 `mime_type` 自动归类为 `IMAGE`、`MEDIA` 音视频、`FILE` 普通文件）；
  - 权限遵循 `blog_attachment` 归属模型：所有 `author` 可上传、查看与删除本人附件，`admin` 可查看与删除全站附件，删除时同步清理对象存储文件；
  - `/studio/attachments` 提供扁平网格/列表筛选、文件名搜索、拖拽上传与快捷语法复制；
  - CodeMirror 编辑器支持直接拖拽或粘贴文件自动直传并在光标处插入对应语法（图片插 `:pic` 或 Markdown 图片、视频插 `:video-embed{type="raw" ...}`、音频插 `<audio controls>`、普通文件插 `:link-card` 下载卡片），同时提供工具栏「从附件库选入」抽屉。

### R2. 独立页面（`PageService`）与结构化友链（`LinkService`）
- **独立页面（`pages` 表）**：
  - 站长可在 `/studio/pages` 创建、编辑、发布与删除独立 Markdown 页面（复用 CodeMirror 6 分栏编辑器、`etag` 乐观并发与 `previous_slugs` `301` 重定向）；
  - 支持配置 `slug`、标题、副标题、封面图、`show_in_nav`（是否在左侧导航栏展示）、导航图标 `icon` 与 `sort_order`；后端校验系统保留路由词（`posts`、`categories`、`tags`、`authors`、`archives`、`archive`、`link`、`studio`、`api`、`v1` 等；允许 `slug = "links"` 作为友链页申请说明正文）；
  - 公开端通过根级动态路由 `/:slug`（`pages/[...slug].vue`）SSR 渲染已发布独立页面。
- **结构化友链（`link_groups` + `friend_links` 表）**：
  - 站长可在 `/studio/links` 维护友链分组（名称、描述、排序、组内随机开关）与友链条目（作者、站点简称 `sitenick`、完整标题、网址、RSS 地址、图标、头像、技术架构标签 `archs`、收录日期、备注与异常说明）；
  - 公开端 `/links`（同时兼容 `/link` `301` 跳转）完整复刻 `blog-v3` 友链页：上方渲染分组描边大标题 `FeedGroup` 与悬浮气泡详情卡片 `FeedCard`，下方渲染「我的博客信息（含可编辑 `Copy` 一键复制框）/ 申请友链说明（自动读取 `slug="links"` 独立页正文）」双标签页。

### R3. 公开阅读端与 MDC 组件补齐至 `blog-v3` 视觉一致性
- **全局框架与导航**：对齐 `blog-v3` 三栏 Grid 细节，替换简陋移动端顶栏为正文顶部 `BlogHeader`（含可变字体字重呼吸动效与鹅卵石圆角头像）+ 右下角悬浮毛玻璃胶囊 `BlogPanel`（切换移动端左侧抽屉与平板端右侧小组件抽屉）；左侧栏底部升级为三段胶囊式 `ThemeToggle` 与图标社交栏，并动态展示独立页面与友链导航；页脚升级为多列分组导航 `BlogFooter`；右侧栏提取通用 `BlogWidget` 容器。
- **首页（`/`）**：新增置顶精选横向轮播画廊 `PostSlide`（遮罩大标题、悬停毛玻璃详情、左右按钮与 Shift 横向滚轮）、分类下拉与创建/更新日期升降序切换栏 `PostOrderToggle`（同步扩展后端 `ListPublicPosts` 排序参数）、对齐 `blog-v3` 封面遮罩融合与窄屏叠字阴影的文章卡片，以及底部粘性伸缩分页器 `PostPagination`。
- **归档页（`/archives`，兼容 `/archive`）**：复刻 `blog-v3` 粘性描边渐变年份大字、当年总字数与篇数统计、`gradient-card` 单行流式条目（左侧等宽月日、分类图标、右侧悬停 `#标签`），支持分类过滤、排序切换与列数/间距密度调节。
- **文章与独立页详情**：头部 `PostHeader` 增加右上角悬停「文字分享」一键复制按钮；右侧 `Toc` 支持阅读滚动自动追踪高亮当前章节与左侧指示条；文末升级圆角许可协议 `PostFooter` 与对称图标位移动效的 `PostSurround`（含首尾尽头占位提示）。
- **MDC 内容组件补齐**：新增 `MdcVideoEmbed`（支持 `raw` 直链视频及 `bilibili` / `bilibili-nano` / `youtube` / `douyin` / `tiktok` 嵌入）、`MdcPic` 点击全屏灯箱缩放预览（`BlogLightbox`），并将 `MdcCopy` 升级为带提示符与一键复制按钮的命令行组件。

## Acceptance Criteria

- [x] **AC1（构建与门禁）**：新增 `infra/s3`、OpenFGA `blog_attachment` 模型、Proto 契约、Ent Schema、Wire、OpenAPI 与前后端代码全部通过 `just openfga-model-test`、`just gen-check`、`just lint`、`just test`、`just web::blog::lint`、`just web::blog::test` 与 `just web::blog::build`。
- [x] **AC2（RustFS 直传与编辑器即传即插）**：本地 `just dev` 下浏览器可通过预签名 `PUT` URL 将图片、MP4 视频与普通文档直传至 `https://s3.plateau.localhost:8443` 并确认落库；编辑器拖拽/粘贴文件后自动上传并按类型插入对应 MDC 语法，公开页内图片（含点击灯箱放大）、直链视频与下载卡片正常展示；作者仅能删除本人附件，站长可管理全站附件。
- [x] **AC3（独立页面与友链闭环）**：站长发布 `about` 独立页并勾选导航展示后，左侧导航栏出现入口且访问 `/about` 正确 SSR 渲染；站长配置友链分组、友链条目及 `links` 独立页后，访问 `/links`（及 `/link` 跳转）完整展示 `FeedGroup`、`FeedCard` 悬浮详情气泡与底部双标签页一键复制体验；系统保留词被后端拒绝创建为独立页 `slug`。
- [x] **AC4（`blog-v3` 前台视觉一致性）**：首页置顶轮播 `PostSlide`、排序分类栏 `PostOrderToggle`、粘性伸缩分页、归档页描边年份与密度调节、文章页文字分享与滚动高亮 `Toc`、左下角三段主题胶囊及右下角悬浮 `BlogPanel` 均与 `blog-v3` 交互和样式对齐。

## Out of Scope

- 文章与独立页面的多级审稿流转（待审/退回）。
- 多层目录树文件夹、文件在线编辑或网盘式外链分享权限。
- 站内嵌套评论与阅读量统计（归属 Phase 3）。
