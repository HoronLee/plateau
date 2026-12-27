# 历史资料（不适用于 framework）：Serverless 容器托管控制面规范（CloudRun）

适用于 `app/cloudrun/`，承载多地域无状态容器托管、流量切分、受管密钥与实时容器排障控制面，当前包含独立后端服务 `app/cloudrun/service`。

| 层/职责 | 规范 |
| --- | --- |
| 领域所有权、存储分工与网关拓扑 | [架构](architecture.md) |
| 四层编排、双端流式鉴权与回滚降级契约 | [后端](backend.md) |
