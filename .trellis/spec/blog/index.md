# 历史资料（不适用于 framework）：平台博客应用规范

适用于 `app/blog/`，承载公开技术阅读站点与创作者管理工作台。当前处于暂停功能维护状态：`Tiltfile`（`just dev`）默认过滤跳过 `blog` 与 `meilisearch`（支持 `just dev -- --blog` 按需开启），Kustomize 部署清单与根级构建/CI 检查继续保留以支撑展示部署。

| 层/职责 | 规范 |
| --- | --- |
| 领域所有权与资源划分 | [架构](architecture.md) |
| 阅读与创作界面规范 | [前端](frontend.md) |
| 四层持久化、权限与检索 | [后端](backend.md) |
