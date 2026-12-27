# 历史资料（不适用于 framework）：顶层多租户资源目录规范（ResourceManager）

适用于 `app/resourcemanager/`，承载 SaaS 顶层 `Organization -> Project` 租户目录、成员关系与生命周期管理，当前仅包含独立后端服务 `app/resourcemanager/service`（不含前端 UI）。

| 层/职责 | 规范 |
| --- | --- |
| 领域所有权与租户模型 | [架构](architecture.md) |
| 四层持久化、双入口鉴权与 OpenFGA 同步 | [后端](backend.md) |
