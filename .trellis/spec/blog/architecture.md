# 博客领域所有权与资源划分

- 博客应用独占 `app/blog/` 领域数据与状态流转（PostgreSQL `blog` 库 12 张单数无前缀表、Meilisearch `<prefix>posts` 索引、Redis `blog:rl:*` 限流键及 S3 `blog` 存储桶），端口段固定为 `10030–10039`（HTTP `:10030`、gRPC `:10031`、Web `:10032`，公开网关域名 `https://blog.plateau.localhost:8443`，本地对象存储网关域名 `https://s3.plateau.localhost:8443`）。
- 公开契约位于 `proto/plateau/blog/{auth,profile,site,category,tag,post,attachment,page,link,comment}/v1/`（私有配置位于 `app/blog/service/internal/conf/blog.proto`），严格按 AIP 资源名词拆包（`Profile`、`Site`、`Category`、`Tag`、`Post`、`Attachment`、`Page`、`LinkGroup` / `FriendLink`、`Comment`），同资源公开查询与管理方法归属同一资源 Service 并通过方法级 `security.v1.rule` 区分权限。
- 身份源来自 Identity OIDC，博客侧允许任意 Identity 账号登录并仅在本地 `profiles` 维护公开笔名、头像、简介与短链覆盖项（同时支持受站点开关控制的免登录匿名评论）；平台管理员经静态元组 `platform:default -> platform -> blog:default`（由 `blog.fga` 中 `operator from platform` 派生 `blog:default#admin`）天然具备站长权限，独立博客站长与创作者权限仅作用域在 `blog:default`、单篇 `blog_post:<uuid>`、单个附件 `blog_attachment:<uuid>` 与单条评论 `blog_comment:<uuid>`，不反向授予 `app/admin` 权限。
