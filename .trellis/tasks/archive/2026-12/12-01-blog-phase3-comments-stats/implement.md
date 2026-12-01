# 博客服务三期实施步骤与门禁（Implement）

## 1. 有序实施清单

### Step 1：平台共享小增强、OpenFGA 模型与 Proto 契约
- [x] 在 `infra/redis/redis.go` 补充 `NewOptional` 可选构造及单测；将 `security/audit/event.go` 的客户端 IP / UA 提取逻辑提炼为 `security.ClientMetaFromContext` 供审计与业务层共用。
- [x] 更新 `manifests/openfga/blog.fga` 与 `manifests/openfga/blog.fga.yaml`，新增 `type blog_comment`（`can_moderate` 与 `can_manage`）并通过 `just openfga-model-validate`、`just openfga-model-test`。
- [x] 新建 `api/protos/plateau/blog/comment/v1/comment.proto`，并在 `site.proto`（`allow_anonymous_comment`、`last_updated_time`）与 `page.proto`（`allow_comment`）补充字段；运行 `just gen` 并通过 `just lint-proto`、`just fmt-proto-check`、`just api-ts-check`。

### Step 2：Go 后端实现与端到端集成测试（`app/blog/service`）
- [x] 新增 `configs/{local,docker}/redis.yaml`；新增 Ent Schema `schema/comment.go` 并更新 `schema/{site,page}.go`，重新生成 `internal/data/ent`。
- [x] 实现 `internal/data/comment.go`（含 Redis Lua 双档限流与 Cravatar 头像派生）、`internal/biz/comment.go`、`internal/service/comment.go`，同步更新 `site.go`、`page.go`、`server/{http,grpc}.go` 与 `cmd/server/{main,wire}.go`（运行 `just wire`）。
- [x] 主动巡检合并跨文件可复用辅助函数，清理无意义判空与冗余结构体；在 `internal/data/blog_test.go` 补充三期端到端测试（基于 `miniredis/v2` 覆盖 OIDC 登录评论、匿名评论、公开响应零邮箱泄露、匿名 IP `429` 限流、蜜罐拦截、站点匿名开关、置顶与越权删除拦截）。

### Step 3：Nuxt 4 双模评论区与 `/studio/comments` 管理页（`app/blog/web`）
- [x] 在 `useBlogApi.ts`、`server/utils/blogApi.ts` 与 `utils/errors.ts` 接入 `CommentService` 与 `CommentErrorReason`（含 `429` 友好提示）。
- [x] 实现 `app/components/post/PostComment.vue`（OIDC 登录与 Twikoo 风格匿名三栏 `localStorage` 记忆双模输入、隐藏蜜罐、Markdown 预览、二级楼中楼折叠展开、身份角标、置顶删除与外链确认气泡），挂载至 `posts/[slug].vue`、`[...slug].vue` 与 `links.vue`。
- [x] 在 `BlogAside.vue` 补齐「上次更新」时间展示；在 `/studio/settings` 增加匿名评论开关；在 `StudioPageEditor.vue` 增加页面评论开关；新增 `/studio/comments` 管理页并补充前端单测 `test/phase3.test.ts`。

### Step 4：全栈门禁校验、规范同步与统一归档
- [x] 更新 `.trellis/spec/plateau/infra/index.md` 与 `.trellis/spec/blog/{architecture,backend,frontend}.md` 及父子任务验收勾选。
- [x] 执行全量门禁校验，人工确认后统一归档 `11-30-blog-phase1-mvp`、`12-01-blog-phase2-attachments-pages`、`12-01-blog-phase3-comments-stats` 与父任务 `11-27-blog-service`。

---

## 2. 验证命令

```bash
just openfga-model-validate
just openfga-model-test
just lint-proto
just fmt-proto-check
just api-ts-check
go test -race -count=1 ./security/... ./infra/redis/... ./app/blog/service/...
golangci-lint run ./security/... ./infra/redis/... ./app/blog/service/...
just web::blog::lint
just web::blog::test
just web::blog::build
```
