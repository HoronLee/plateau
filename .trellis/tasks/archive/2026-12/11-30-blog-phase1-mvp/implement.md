# 博客服务一期 MVP 执行计划（Implement）

## 1. 有序实施清单（Checklist）

- [x] **Step 1：基础设施、OpenFGA 模型与平台编排注册**
  - 更新 `docker-compose.yaml`（`POSTGRES_SERVICE_DATABASES` 追加 `blog`，新增 `meilisearch` 容器与数据卷）。
  - 新增 `manifests/openfga/blog.fga`、`manifests/openfga/blog.fga.yaml` 单测并注册进 `manifests/openfga/fga.mod`；在 `manifests/openfga/tuples/platform-services.yaml` 追加 `admin:global#admin -> admin -> blog:default`。
  - 在 `app/iam/service/configs/{local,docker}/oidc.yaml` 预置第一方受信客户端 `client_id: blog`。
  - 在 `manifests/traefik/routes.yaml` 补充 `blog-web` 兜底路由（`:10032`）。
- [x] **Step 2：平台共享 `infra/meilisearch`、CRUD 补强与博客 AIP 资源域 Proto 契约生成**
  - 修复 `crud/mapper/converter.go`、`crud/plan.go` 与 `cmd/protoc-gen-plateau-crud` 嵌套只读子消息及标量指针转换缺口。
  - 新增 `api/protos/plateau/infra/meilisearch/v1/config.proto` 与 `infra/meilisearch` 客户端包及单测。
  - 新增 `api/protos/plateau/blog/conf/v1/blog.proto` 与 AIP 资源域契约 `api/protos/plateau/blog/{auth,profile,site,category,tag,post}/v1/*.proto`。
  - 创建 `app/blog/service/` 骨架（`justfile`、`cmd/server/`、`configs/{local,docker}/`、`internal/`），在 `just/services.just` 注册 `blog`，运行 `just gen` 生成 Go/TS API 与 `internal/assets/openapi.yaml`。
- [x] **Step 3：`app/blog/service` 后端四层与单测实现**
  - 编写 `internal/data/schema/` 下 7 张无前缀单数实体 Schema（`http_session`、`profile`、`post`、`category`、`tag`、`post_tag`、`site_setting`），生成 Ent 代码。
  - 实现 `data` 层仓储（PostgreSQL CRUD adapter + Meilisearch `<prefix>posts` 索引增删与搜索高亮映射）。
  - 实现 `biz` 层用例（OIDC 用户登录 `profiles` 快照刷新与覆盖合并、双层 OpenFGA 权限校验与 `admin:global#admin` 集合元组过滤、站长防自降权保护、文章派生纯文本/摘要/阅读时长/`slug` 生成与 `previous_slugs` 维护、`etag` 并发校验）。
  - 实现 `service` 与 `server` 层（挂载 `/v1/blog/auth/{login,callback}`、SCS 会话过滤、`AuthN → Audit → AuthZ` 中间件链与 Wire 依赖注入），补充核心领域与仓储单测。
- [x] **Step 4：`app/blog/web` Nuxt 4 前端工程与双端视图实现**
  - 在 `app/blog/web/` 初始化 Nuxt 4（`^4.7.0`）工程并注册至 `just/webs.just` 与 `process-compose.yaml`，接入 `@plateau/api` 与 `@servora/plateau-utils`（SSR 内部直连 `:10030` + CSR 同源 `/v1/blog/...`）。
  - 迁移 Clarity（`blog-v3`）6 个纯 CSS 变量文件与基础通用组件，集成 `@comark/vue`（`>=0.9.2` + `security()` 插件 + 首批安全组件白名单 + Shiki `^4.4.3` + KaTeX + 懒加载 Mermaid）。
  - 实现公开阅读端全部页面（首页、详情 + TOC + 历史 `slug` `301` 跳转、归档、分类、标签、作者页、实时搜索弹窗）及 Nitro `/rss.xml`、`/atom.xml`、`/sitemap.xml` 路由。
  - 实现同源视觉 `/studio` 工作台（搭配 `reka-ui ^2.12.0` 与 `codemirror ^6.x` 完成分栏实时预览编辑器、`409` 冲突保留提示、分类标签管理、个人画像覆盖设置、站点配置与极简站点角色开关）。
- [x] **Step 5：全量门禁验证与联调回归**
  - 巡检跨文件可复用辅助函数与代码规范，执行下方全部验证命令确保零漂移、零警告通过。

## 2. 验证命令

```bash
just openfga-model-test
just gen-check
just lint
just test
just web::lint
just web::build
```

## 3. 风险文件与回滚点

- **共享配置改动面**：`docker-compose.yaml`、`manifests/openfga/fga.mod`、`manifests/openfga/tuples/platform-services.yaml`、`app/iam/service/configs/{local,docker}/oidc.yaml`、`manifests/traefik/routes.yaml`、`just/services.just`、`just/webs.just`、`process-compose.yaml`。
- 所有共享配置均为纯增量追加条目，不修改 `iam`、`admin`、`audit` 现有配置值；若局部联调异常可按模块独立回退。
