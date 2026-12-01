# 博客后端分层、授权与检索同步

分层遵循 [共享微服务规范](../service/backend/index.md)，领域归属见 [架构](architecture.md)。

- `Profile`、`Site`、`Category`、`Tag`、`Post`、`Attachment`、`Page`、`LinkGroup`、`FriendLink` 持久化资源全部接入 `crud.ResourcePlan`、`crud/mapper.ResourceMapper` 与 `infra/entgo/crud.ClearHelper`；所有可变更新统一走 `FieldMask` 与 `etag` 乐观并发校验（不匹配返回 `409 *_ETAG_MISMATCH`）。
- 浏览器会话通过 `security/oidc.RelyingParty` 与 PostgreSQL SCS（`http_session`）管理，登录回调幂等刷新 `profiles` 的 OIDC 上游字段且不覆盖用户本地自定义项；退出仅销毁博客本地会话。
- OpenFGA 采用路由层与用例层双层校验：`openfga.Server` 在路由入口拦截站点级准入（`blog:default#author` 或 `blog:default#admin`），`PostUsecase` 与 `AttachmentUsecase` 在解析资源 ID 后分别校验 `blog_post:<post_id>#can_manage` 与 `blog_attachment:<attachment_id>#can_manage`（仅创建者本人或站长可管理）；`PageService` 与 `LinkService` 写接口要求 `blog:default#admin`。`SiteService` 列举与修改成员角色时仅读写直接人类元组 `user:<id>`，忽略集合元组 `admin:global#admin`，且禁止操作者移除自身 `ADMIN` 角色（`SITE_ERROR_REASON_SELF_DEMOTION_FORBIDDEN`）。
- 附件中心通过 `infra/s3.Client` 双地址（内部 `endpoint` 管理 + 外部 `public_endpoint` 预签名）签发短期 `PUT` URL，上传确认时经 `HeadObject` 核实字节大小并按 MIME 归类为 `IMAGE`、`MEDIA` 或 `FILE`；删除附件时先清理 S3 对象再删除数据库记录与 OpenFGA 元组。
- 文章与独立页面保存时剥离 Markdown/MDC 标记计算纯文本、字数、阅读时长及回退摘要；已发布文章或独立页面修改 `slug` 时自动将旧值追加至 `previous_slugs`，公开查询命中历史短链时返回 `redirected=true` 供前端执行 `301` 重定向。独立页保留词校验拒绝内置路由名，但允许 `slug="links"` 作为友链页申请说明。Meilisearch 仅索引 `status == published && delete_time == nil` 的文章，单次同步异常记日志不回滚主库事务，由 `PostService.RebuildPostIndex` 提供全量重建。
- 修改源码后执行 `just service::blog::lint-go`、`go test -race -count=1 ./app/blog/service/...` 与 `just openfga-model-test`。
