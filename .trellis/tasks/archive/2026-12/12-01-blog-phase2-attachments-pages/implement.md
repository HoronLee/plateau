# 博客服务二期执行计划（Implement）

## 1. 有序实施清单（Checklist）

- [x] **Step 1：RustFS 编排、Traefik S3 路由与平台共享 `infra/s3` 客户端**
  - 更新 `docker-compose.yaml`（新增 `rustfs` 容器与 `rustfs-data` 卷）、`process-compose.yaml`（健康检查依赖）与 `manifests/traefik/routes.yaml`（新增 `s3.plateau.localhost` 路由转发至 `http://rustfs:9000`）。
  - 新增 `api/protos/plateau/infra/s3/v1/config.proto` 与 `infra/s3` 包（基于 `aws-sdk-go-v2/service/s3`，支持内部 `API` 客户端、绑定 `public_endpoint` 的 `Presign` 客户端、`ObjectURL` 与幂等建桶策略助手）及单元测试。
  - 更新 `manifests/openfga/blog.fga` 与 `blog.fga.yaml`（新增 `blog_attachment` 类型及权限单测）。
- [x] **Step 2：博客二期 Proto 契约扩展与代码生成**
  - 新增 `api/protos/plateau/blog/{attachment,page,link}/v1/*.proto`，扩展 `conf/v1/blog.proto`（挂载 `s3` 与 `max_upload_bytes`）、`post/v1/post.proto`（公开列表 `sort_by`/`ascending`）与 `site/v1/site.proto`（公开统计 `total_word_count`）。
  - 执行 `just gen` 生成 Go / TypeScript SDK、`*.crud`、`*.errors` 与 `openapi.yaml`。
- [x] **Step 3：`app/blog/service` 后端四层实现与集成测试**
  - 新增 4 张无前缀 Ent Schema（`attachment.go`、`page.go`、`link_group.go`、`friend_link.go`）并重新生成 Ent 代码。
  - 实现 `data`、`biz`、`service` 三层的 `attachment.go`、`page.go`、`link.go`，更新 `post.go` / `site.go` 排序与总字数统计，并在 `server` 与 Wire 中完成注册。
  - 更新 `app/blog/web/app/utils/errors.ts` 接入新增的 `attachment.errors`、`page.errors`、`link.errors`。
  - 扩充 `app/blog/service/internal/data/blog_test.go` 集成测试（覆盖预签名票据与模拟 S3 完成校验、作者间附件删除隔离、独立页保留词拦截与历史 `slug` `301`、友链分组非空保护与公开聚合返回）。
- [x] **Step 4：公开阅读端对齐 `blog-v3` 视觉、MDC 媒体组件与独立页/友链页**
  - 升级全局布局与挂件：`layouts/default.vue`、`BlogHeader.vue`、`BlogSidebar.vue`（动态独立页导航 + 三段胶囊 `ThemeToggle`）、`BlogAside.vue` + `BlogWidget.vue`、`BlogPanel.vue`（右下角磨砂抽屉开关）、`BlogFooter.vue`。
  - 升级首页、归档与详情页：新增 `PostSlide.vue`、`PostOrderToggle.vue`、粘性伸缩 `PostPagination.vue`，重写 `pages/archives.vue`（描边渐变年份、流式条目、密度调节，并加 `pages/archive.vue` 跳转），升级 `pages/posts/[slug].vue`（文字分享、滚动高亮 `Toc`、圆角许可协议 `PostFooter` 与对称动效 `PostSurround`）。
  - 补齐 MDC 与灯箱：放宽 `app/utils/markdown.ts` 标签限制，新增 `MdcVideoEmbed.vue`、`BlogLightbox.vue`（集成至 `MdcPic.vue`），升级 `MdcCopy.vue`，补充对应单元测试。
  - 新增 `pages/links.vue`（及 `pages/link.vue` 跳转，`FeedGroup.vue` + `FeedCard.vue` + 双标签页）与 `pages/[...slug].vue`（独立页面 SSR 渲染），同步将已发布独立页加入 `server/routes/sitemap.xml.ts`。
- [x] **Step 5：`/studio` 附件中心、编辑器拖拽直传、独立页与友链工作台**
  - 实现 `useAttachmentUpload.ts` 直传与片段生成逻辑；升级 `CodeMirrorEditor.vue`（拖拽/粘贴直传）与编辑器工具栏（附件库选入抽屉、封面选图、视频嵌入模板）。
  - 实现 `/studio/attachments`、`/studio/pages`（含新建/编辑页）与 `/studio/links` 管理视图，统一复用 `buildUpdatePatch` 与 `CursorPaginationState`。
- [x] **Step 6：全量门禁验证与规范同步**
  - 更新 `.trellis/spec/plateau/infra/index.md` 与 `.trellis/spec/blog/{architecture,backend,frontend}.md`，执行下方全部验证门禁。

## 2. 验证命令

```bash
just openfga-model-test
just gen-check
GOWORK=off golangci-lint run ./infra/s3/... ./app/blog/service/...
GOWORK=off go test -race -count=1 ./infra/s3/... ./app/blog/service/...
GOWORK=off CGO_ENABLED=0 go build ./app/blog/service/cmd/server
just web::blog::lint
just web::blog::test
just web::blog::build
```

## 3. 风险点与回退策略

- **预签名 URL `Host` 签名匹配**：必须通过 `infra/s3` 的 `public_endpoint` 独立初始化 `s3.PresignClient`，确保签名头 `Host: s3.plateau.localhost:8443` 与 Traefik 转发头一致。
- **通配路由 `pages/[...slug].vue` 404 状态码**：当 `GetPublicPage` 未命中时，必须在 SSR 阶段显式设置 HTTP `404` 状态码并渲染 Clarity 风格未找到卡片，避免软 404 污染搜索引擎。
- **配置改动隔离**：`docker-compose.yaml`、`manifests/traefik/routes.yaml`、`manifests/openfga/blog.fga` 均为纯增量条目，不影响 `iam`、`admin`、`audit` 现有服务运行。
