# 博客服务一期 MVP 详细设计（Detailed Design）

## 1. 基础设施与平台配置登记

### 1.1 容器与全栈编排
- **`docker-compose.yaml`**：
  - `postgres-provision`：`POSTGRES_SERVICE_DATABASES` 默认值更新为 `openfga,iam,admin,blog`，自动幂等初始化隔离的 `blog` 数据库。
  - `meilisearch`：新增 `getmeili/meilisearch:v1.58` 服务，监听 `127.0.0.1:${MEILI_PORT:-7700}:7700`，配置 `MEILI_MASTER_KEY: "${MEILI_MASTER_KEY:-dev-meili-master-key-plateau}"`、`MEILI_NO_ANALYTICS: "true"`，挂载 `meilisearch-data:/meili_data` 并配置 `/health` 健康检查；同步纳入 `process-compose.yaml` 的 `compose-up` 健康等待列表。
- **网关、构建与进程注册**：
  - `manifests/traefik/routes.yaml`：新增 `blog-web`（`priority: 10`，`Host(\`blog.plateau.localhost\`)` 且排除 `/metrics`、`/healthz`、`/readyz`，转发至 `http://host.docker.internal:10032`）。
  - `app/iam/service/configs/{local,docker}/oidc.yaml`：在 `oidc.clients` 追加第一方受信静态客户端 `client_id: blog`（`redirect_uris: ["https://blog.plateau.localhost:8443/v1/blog/auth/callback"]`，`allowed_scopes: [openid, profile, email]`，`trusted: true`，`allowed_grant_types: [authorization_code]`）。
  - `just/services.just`、`just/webs.just`、`process-compose.yaml`：按 `10030`（HTTP）、`10031`（gRPC）、`10032`（Web）注册 `blog` 服务与前端进程。

### 1.2 OpenFGA 极简模型与两层 PEP 校验衔接
- **`manifests/openfga/blog.fga`**（加入 `fga.mod` 并补充 `blog.fga.yaml` 模型单测）：
  ```fga
  module blog

  type blog
    relations
      define admin: [user, admin#admin]
      define author: [user] or admin

  type blog_post
    relations
      define site: [blog]
      define owner: [user]
      define can_manage: owner or admin from site
  ```
- **静态元组（`manifests/openfga/tuples/platform-services.yaml`）**：新增 `user: admin:global#admin, relation: admin, object: blog:default`。
- **路由中间件与 Usecase 两层 PEP 配合**：
  - 核查 `security/authz/openfga/middleware.go` 可知，`resource_id_field` 原样读取 Proto 字段字符串而不剥离 `"posts/"` 前缀。为保证 OpenFGA 元组存储纯净裸 UUID（`blog_post:<uuid>`，使 `ListAllowed` 直接返回裸 UUID）：
    1. **路由层（`openfga.Server`）**：对 `/studio` 服务统一配置静态站点级准入（`PostService` 要求 `blog:default#author`，`SiteService` 要求 `blog:default#admin`），在进入 handler 前以 `403` 拦截未获创作授权的请求并自动记录审计；
    2. **用例层（`PostUsecase`）**：创建文章时同步写入 `site: blog:default` 与 `owner: user:<actor_id>` 元组；单篇读取草稿、更新、发布、下线与软删在 `ParsePostName` 提取裸 `post_id` 后调用 `authorizer.Check(ctx, actor, "can_manage", "blog_post", postID)`，拒绝时返回 `securityerrorspb.ErrorSecurityErrorReasonPermissionDenied`，由外层 `audit.Server` 统一捕获记录 `403` 审计事件。

---

## 2. Proto 契约清单（`api/protos/plateau/`）

### 2.1 契约文件与接口定义
1. **`plateau/infra/meilisearch/v1/config.proto`**：
   - 定义共享配置 `message Meilisearch { option (servora.conf.v1.section) = true; optional string host = 1; string api_key = 2; string index_prefix = 3; }`，对应在平台 `infra/meilisearch` 封装官方 `meilisearch-go` 客户端构造、超时与关闭逻辑。
2. **`plateau/blog/conf/v1/blog.proto`**：
   - 定义服务专属轻量配置（如 `site_id`，默认 `"default"`）。
3. **六包式 AIP 资源域契约（`plateau/blog/{auth,profile,site,category,tag,post}/v1/*.proto`）**：
   - `plateau/blog/auth/v1/auth.proto`（`AuthService`）：
     - `BlogRole`（`BLOG_ROLE_UNSPECIFIED = 0`, `BLOG_ROLE_READER = 1`, `BLOG_ROLE_AUTHOR = 2`, `BLOG_ROLE_ADMIN = 3`），以及浏览器本地会话 `GetSession`（`GET /v1/blog/auth/session`）与 `Logout`（`POST /v1/blog/auth/logout`，开启 AUTHN 审计），外加原生 HTTP 挂载 `/v1/blog/auth/login` 与 `/v1/blog/auth/callback`。
   - `plateau/blog/profile/v1/profile.proto`（`ProfileService`）：
     - 标准 AIP 资源 `Profile`（`pattern: "profiles/{profile}"`）、值对象 `Author` 与 `SocialLink`、`ProfileErrorReason`；包含已登录个人画像 `GetMyProfile`、`UpdateProfile` 以及公开作者目录 `ListPublicAuthors`、`GetPublicAuthor`。
   - `plateau/blog/site/v1/site.proto`（`SiteService`）：
     - 标准 AIP 资源 `Site`（`pattern: "sites/{site}"`）、`SiteUser`、`SiteErrorReason`；包含站长管理方法 `GetSite`、`UpdateSite`、`ListSiteUsers`、`UpdateSiteUserRole`（防自降权保护）与公开方法 `GetPublicSite`。
   - `plateau/blog/category/v1/category.proto`（`CategoryService`）：
     - 标准 AIP 资源 `Category`（`pattern: "categories/{category}"`）、`CategoryErrorReason`；包含管理端 CRUD 与公开列表 `ListPublicCategories`。
   - `plateau/blog/tag/v1/tag.proto`（`TagService`）：
     - 标准 AIP 资源 `Tag`（`pattern: "tags/{tag}"`）、`TagErrorReason`；`CreateTag` 与 `ListTags` 面向 `blog:default#author` 开放，修改与删除要求 `blog:default#admin`，公开读取走 `ListPublicTags`。
   - `plateau/blog/post/v1/post.proto`（`PostService`）：
     - 标准 AIP 资源 `Post`（`pattern: "posts/{post}"`）、`PostSummary`、`PostStatus`、`PostErrorReason`；包含管理端生命周期方法（`CreatePost`、`GetPost`、`ListPosts`、`UpdatePost`、`PublishPost`、`ArchivePost`、`DeletePost`、`RebuildPostIndex`）及公开阅读与检索方法（`ListPublicPosts`、`GetPublicPost`、`ListArchives`、`SearchPublicPosts`）。

---

## 3. 后端分层、持久化与搜索同步（`app/blog/service`）

### 3.1 四层单包文件组织（遵循 `service/backend/layout.md`）
- `internal/server/`：`server.go`、`http.go`（装配 SCS `browserFilter` + `session.Server` → `audit.Server` → `openfga.Server`）、`grpc.go`。
- `internal/service/`、`internal/biz/`、`internal/data/`：按 AIP 资源域单层平铺 `auth.go`、`profile.go`、`site.go`、`category.go`、`tag.go`、`post.go`（`data` 层额外包含 `site_role.go` 与 `post_search.go`）。
- `internal/data/schema/`（共 7 张无 `blog_` 前缀单数实体表）：`http_session.go`、`profile.go`、`post.go`、`category.go`、`tag.go`、`post_tag.go`、`site_setting.go`。

### 3.2 派生元数据与 Meilisearch 同步机制
- **保存期派生计算**：在保存文章时从 Comark/Markdown 源码剥离标记生成纯文本列 `plain_content`，计算预计阅读时长 `reading_time_minutes`，未手填 `summary` 时自动截取前 160 字兜底；未手填 `slug` 时按标题提取 ASCII 词段或追加短随机串生成唯一 `slug`。
- **Meilisearch 索引（`<prefix>posts`）**：仅存储 `status == PUBLISHED && delete_time == nil` 的文章；发布或已发布更新执行 Upsert，下线归档或软删执行 Delete；单次同步异常记录错误日志不阻断主库提交，由 `SiteService.RebuildSearchIndex` 提供一键全量对账重建。

---

## 4. Nuxt 4 前端架构与组件规划（`app/blog/web`）

### 4.1 依赖与双通道客户端
- 最新稳定版核心依赖：`nuxt ^4.7.0`、`reka-ui ^2.12.0`、`@iconify/vue ^5.0.5`、`@comark/vue >=0.9.2`、`shiki ^4.4.3`、`katex`、`mermaid`（客户端懒加载）、`codemirror ^6.x`、`@plateau/api`、`@servora/plateau-utils`。
- 封装统一 API composable：SSR 阶段指向 `runtimeConfig.internalApiBase`（默认 `http://127.0.0.1:10030`）并透传请求 `cookie` 头；CSR 阶段指向同源 `""`（相对路径 `/v1/blog/...`）。

### 4.2 布局与路由结构（全站统一 Clarity 视觉变量）
- **公开阅读端（`layouts/default.vue`：Clarity 三栏 Grid + 6 个原生 CSS 变量文件）**：
  - `/`（首页文章流与置顶）、`/posts/[slug]`（SSR Comark 安全白名单渲染 + 历史别名 `301` 跳转 + 右侧高亮 TOC + 上下篇）、`/archives`、`/categories` & `/categories/[slug]`、`/tags` & `/tags/[slug]`、`/authors` & `/authors/[slug]`，顶栏搜索弹窗实时请求 `SearchPublicPosts`，外加 `server/routes/{rss.xml,atom.xml,sitemap.xml}.ts`。
- **创作与设置端（`layouts/studio.vue`：同源 Clarity CSS 变量沉浸式工作台）**：
  - `/studio`：文章管理列表（无创作角色时展示清晰的读者身份说明与个人资料入口）；
  - `/studio/posts/new` & `/studio/posts/[id]`：CodeMirror 6 分栏编辑器 + 快捷插入 MDC 组件栏 + 右侧同源 `@comark/vue` 实时预览 + 右侧 `reka-ui` 设置抽屉（`slug`、分类、标签随写随建、封面 URL、摘要、置顶）+ `409 ETAG_MISMATCH` 本地内容保留提示；
  - `/studio/taxonomies`：分类与标签管理；
  - `/studio/settings`：个人公开画像覆盖设置（全登录用户可用）+ 全局站点配置与极简站点角色名单开关（仅 `admin` 可见）。
