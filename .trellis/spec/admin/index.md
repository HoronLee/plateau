# 平台管理应用规范

适用于 `app/admin/` 的 Go 服务和 Vben 静态 SPA。登录、退出和权限变更同时检查两端与 [Identity 的 OIDC 契约](../identity/oidc.md)。

| 层/职责 | 规范 |
| --- | --- |
| 领域所有权与接入 | [架构](architecture.md) |
| 管理界面与工程边界 | [前端](frontend.md) |
| 服务调用与两层授权 | [后端](backend.md) |
