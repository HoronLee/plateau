# 博客服务技术选型与架构设计（Design）

## 1. 整体架构、网关分流与 SSR 双通道拓扑

### 1.1 进程拓扑与端口规划
- **端口分配**（遵循 `AGENTS.md` 10 端口段规范）：
  - `app/blog/service`（Go 后端，Kratos + Ent + Wire）：HTTP `:10030`，gRPC `:10031`
  - `app/blog/web`（Nuxt 4 全栈前端，Nitro SSR）：Web `:10032`
- **本地网关与路由**：
  - 公开访问入口：`https://blog.plateau.localhost:8443`（由 Traefik 统一终止 TLS）。
  - `blog.service` 通过 `bootstrap.yaml` 的 `registry.consul.tags` 自治声明高优先级（`priority=100`）API 与文档路由：`Host(\`blog.plateau.localhost\`) && (PathPrefix(\`/v1/\`) || Path(\`/docs\`) || PathPrefix(\`/docs/\`))`。
  - `manifests/traefik/routes.yaml` 配置低优先级（`priority=10`）页面兜底路由转发至 `blog-web`（`:10032`），屏蔽 `/metrics`、`/healthz`、`/readyz`。

```mermaid
flowchart LR
  Browser["浏览器客户端"] -->|"HTTPS :8443"| Traefik["Traefik 边缘网关"]
  Traefik -->|"priority=100 /v1/*, /docs"| BlogSvc["app/blog/service (:10030)"]
  Traefik -->|"priority=10 页面与 /rss.xml"| BlogWeb["app/blog/web Nuxt 4 (:10032)"]
  BlogWeb -->|"SSR 内部直连 HTTP :10030"| BlogSvc
  BlogSvc -->|"OIDC 授权码登录"| IAM["app/iam (:10000)"]
  BlogSvc -->|"Check / Write Tuples"| FGA["OpenFGA"]
  BlogSvc -->|"CloudEvents"| Kafka["Kafka (plateau.audit.events)"]
  BlogSvc --> PG[("PostgreSQL (blog 库)")]
  BlogSvc --> Meili[("Meilisearch (:7700)")]
  BlogSvc -.->|"Phase 2 Presigned S3"| RustFS[("RustFS (:9000)")]
```

### 1.2 Nuxt 4 SSR 双通道请求与订阅源归属
- **双通道 API 通信**（基于框架无关的 `@servora/plateau-utils` + `@plateau/api`）：
  1. **SSR 服务端渲染期**：Nitro 服务端进程通过内部环境变量 `BLOG_INTERNAL_API_BASE`（本地默认 `http://127.0.0.1:10030`，容器内走服务地址）直连 Go 后端，按需透传请求 `Cookie` 与转发头，省去回环 TLS 握手与网关跳转开销。
  2. **CSR 浏览器水合后**：客户端交互请求统一走同源相对路径 `/v1/blog/...`（`same-origin` Cookie 语义），经 Traefik 高优先级规则直达 `blog.service`。
- **RSS / Atom / Sitemap 生成**：`/rss.xml`、`/atom.xml`、`/sitemap.xml` 由 **Nuxt Nitro Server Routes** 调用 `ReaderService` 公开列表接口动态拼装并附带 `Cache-Control` 缓存响应头。

---

## 2. 身份认证、OpenFGA 极简权限模型与多租户演进

### 2.1 第一方受信 OIDC 客户端与本地会话
- **客户端静态预置**：在 `app/iam/service/configs/*/oidc.yaml` 预置官方第一方受信客户端 `client_id: blog`（`trusted: true` 免内部统一账号登录时弹出第三方授权同意页；仅启用 `authorization_code` + PKCE S256，不授予 `client_credentials` 或内部服务 `audiences`），保证 `just dev` 一键拉起开箱即用。
- **握手与会话存储**：`blog.service` 使用 `security/oidc.RelyingParty` 完成回调验证，`CompleteLogin` 返回标准 `plateau.iam.user.v1.User`，一边通过 `security/authn/session` 存入 `blog` 自身的 PostgreSQL SCS 会话表（`http_sessions`），一边在本地 `profiles` 表幂等刷新该用户的 OIDC 基础资料快照。登出仅销毁本地会话。
- **零启动期种子配置、零 IAM gRPC 与零团队邀请模块**：不编写 `SeedInitializer`，不设 `bootstrap_admin_email` 配置文件，不申请 IAM M2M 查询权限，也不引入 Org/Team 或邀请码模块；任何用户完成一次 OIDC 登录即在 `profiles` 表留痕，站长可在 `/studio/settings` 直接切换其站点角色。

### 2.2 面向多站长、个人归属与未来多空间的 OpenFGA 模型
在 `manifests/openfga/fga.mod` 新增极简 `blog.fga` 模块，业务站点去除 `:global` 命名，统一按实例 ID 建模（单站阶段固定使用 `blog:default`）：

```fga
module blog

type blog
  relations
    # 支持绑定任意多个独立博客站长 user:<id>，同时允许按实例挂接平台管理员集合
    define admin: [user, admin#admin]
    # 站长天然具备作者全部能力
    define author: [user] or admin

type blog_post
  relations
    define site: [blog]
    define owner: [user]
    define can_manage: owner or admin from site
```

- **权限运行与演进机制**：
  1. **文章归属极简化**：每篇文章绑定唯一 `owner`；仅作者本人（`owner`）或站点 `admin` 可编辑、发布、下线与删除该文章（未来若需支持单篇多协作者，增量添加 `define editor: [user]` 即可无损扩展）。
  2. **多站长与平台管理员关系**：可在 `blog:default` 绑定任意多个非平台管理员的专职博客站长 `user:<id>`（无法访问 `app/admin`）；同时在 `manifests/openfga/tuples/platform-services.yaml` 登记静态元组 `user: admin:global#admin, relation: admin, object: blog:default` 实现平台管理员免配置初始接管（站点权限界面仅管理 `user:<id>` 直接主体，自动过滤 `admin:global#admin` 集合元组）。
  3. **未来多租户平滑隔离**：演进外部客户空间时，在线创建仅绑定创建者 `user:<creator_id> admin blog:<space_id>`，不写入 `admin:global#admin` 元组，保持平台与租户严格隔离。
- **控制面审计**：挂载 `security/audit` + `security/audit/kafka`，按 `AuthN → Audit → AuthZ → Handler` 顺序将工作台写操作与 `403` 鉴权拒绝事件投递至 `plateau.audit.events`。

---

## 3. API 契约拆分与无前缀数据模型

### 3.1 公开只读契约与工作台 CRUD 契约物理拆分（双标识模型）
源 Proto 统一定义于 `api/protos/plateau/blog/**/v1`（共享检索配置位于 `api/protos/plateau/infra/meilisearch/v1/config.proto`）：
1. **公开只读契约（`ReaderService`，路由 `/v1/blog/public/...`）**：`AUTHN_MODE_PUBLIC` + `AUTHZ_MODE_NONE` + `AUDIT_MODE_DISABLED`。对外暴露 SEO 友好的语义化 `slug` 查询（支持 `previous_slugs` 历史别名 `301` 重定向）与 Meilisearch 搜索代理，仓储层硬编码限定 `status = PUBLISHED AND delete_time IS NULL`。
2. **认证与个人画像契约（`AuthService`，路由 `/v1/blog/auth/...`）**：`AUTHN_MODE_REQUIRED` + `AUTHZ_MODE_NONE`。承载 `GetSession`（直接 `import` 复用 `plateau.iam.user.v1.User`）、`Logout` 以及全体已登录用户可用的 `GetMyProfile` / `UpdateMyProfile`（内嵌 `plateau.iam.user.v1.UserProfile` 对照展示上游默认值，公开 `Author` 投影彻底隔绝 `email` 等敏感字段）。
3. **工作台管理契约（`/studio` 对应的 `PostService`、`TaxonomyService`、`SiteService`，二期扩展 `PageService`、`MediaService`，三期扩展 `CommentService`）**：标准 AIP 资源名绑定**不可变 `UUIDv7`** 并一步到位携带 `etag` 乐观并发字段；分类写操作与标签删改归 `blog:default#admin`，标签新建与文章创建归 `blog:default#author`，单篇文章修改/发布/下线/删除校验 `blog_post:<uuid>#can_manage`。

### 3.2 独立库无前缀 Ent 表规划
`blog` 服务独享 PostgreSQL `blog` 库（在 `POSTGRES_SERVICE_DATABASES` 登记），Ent 表名**一律不带 `blog_` 前缀**：
- **Phase 1 表（6+1 张精简表）**：`http_sessions`、`profiles`、`posts`（含 `previous_slugs` 与 `etag`）、`categories`、`tags`、`post_tags`、`site_settings`。
- **Phase 2 增量表**：`pages`（独立页面）、`media_assets`（对象存储媒体元数据）。
- **Phase 3 增量表**：`comments`（嵌套评论与审核状态）。

---

## 4. 前端视觉、扩展语法渲染、检索与对象存储选型

| 决策域 | 选定方案 | 淘汰备选与核心取舍理由 |
| --- | --- | --- |
| **前后台 UI 体系** | 全站统一 **Clarity 纯 CSS 变量系统** + 按需搭配零样式无头库 **`reka-ui`** | **淘汰在 `/studio` 引入 Tailwind CSS 4 + `shadcn-vue`**：消除单 Nuxt 工程内两套全局样式重置冲突，前后台基础组件 100% 通用且亮/暗色主题无缝衔接。 |
| **扩展 Markdown 渲染** | **`@comark/vue`（`>= 0.9.2`）** + `security()` 插件 + 显式安全组件白名单 + Shiki / KaTeX / 懒加载 Mermaid | **淘汰 `@nuxtjs/mdc`（已废弃）与 Markdoc**：原生兼容 `blog-v3` 的 MDC 语法且支持 SSR 动态流；强制开启 `security()` 与组件白名单阻断多作者 SSR 注入风险。 |
| **`/studio` 编辑器** | **CodeMirror 6** 源码编辑器（快捷工具栏/斜杠插入模板）+ 右侧同源 `@comark/vue` 实时预览 | **淘汰 Tiptap / Milkdown 富文本 WYSIWYG**：规避富文本双向 AST 转换对嵌套 MDC 自定义组件的往返格式破坏，维护极简。 |
| **全文检索（一期）** | 独立 **Meilisearch** 服务（共享 `infra/meilisearch`）+ 官方 `meilisearch-go` SDK | **淘汰 PostgreSQL 插件分词**：保持官方 `postgres:18-alpine` 镜像零定制；内置 `Charabia` 原生支持中文分词、拼写容错与高亮摘要。 |
| **媒体存储（二期）** | 本地 **RustFS**（S3 兼容）+ 官方 **`aws-sdk-go-v2`** 预签名直传 | **淘汰传统 MinIO 社区版（已归档停更）**：RustFS（Apache 2.0）轻量提供标准 S3 API，生产环境零代码切换自建 RustFS、R2 或 AWS S3。 |

---

## 5. 核心组件与依赖版本矩阵（最新稳定版）

| 层次 | 组件 / 软件包 | 版本要求（最新稳定版） | 用途说明 |
| --- | --- | --- | --- |
| 前端核心 | `nuxt` | `^4.7.0` | SSR 渲染、Nitro Server Routes 与路由布局 |
| 前端交互 | `reka-ui` | `^2.12.0` | 零样式无头无障碍交互组件（配合 Clarity CSS 变量） |
| 图标体系 | `@iconify/vue` | `^5.0.5` | 统一图标组件（按需加载图标集） |
| 扩展渲染 | `@comark/vue` | `>=0.9.2`（最新 `0.9.x+`） | MDC 继任动态组件渲染引擎 + `security` AST 净化插件 |
| 代码高亮 | `shiki` | `^4.4.3` | 双主题语法高亮 |
| 数学与图表 | `katex` / `mermaid` | 最新稳定主版本 | 数学公式渲染与客户端按需懒加载流程图 |
| 源码编辑器 | `codemirror` / `@codemirror/*` | `^6.x` 最新版 | `/studio` 分栏 Markdown/MDC 编辑器 |
| 平台前端包 | `@plateau/api` / `@servora/plateau-utils` | `workspace:*` | 类型安全 API 客户端、AIP CRUD 辅助与统一错误处理 |
| 搜索服务 | `getmeili/meilisearch` + `meilisearch-go` | Engine `v1.58+` / Go SDK `v0.36.3+` | 原生中文分词全文搜索服务与官方 Go 客户端 |
| 对象存储 | `rustfs/rustfs` + `aws-sdk-go-v2` | RustFS `1.0+` GA / AWS SDK v2 最新版 | S3 兼容轻量对象存储与预签名直传 SDK |
