# TODO - plateau

## 网关与统一入口

- [ ] 规划 SaaS 统一控制台边缘认证入口与生产 K8s Gateway API（Envoy Gateway）演进方案。
  - 本地开发、Docker Compose 与单机 k3s 骨架现阶段保持 Traefik（复用 Consul Catalog Tags 自动路由发现与 k3s 内置 Ingress），不在前置重构中强行替换。
  - 后续建设 SaaS Console Web 时，通过单一边缘会话层（Traefik `ForwardAuth` + 轻量 Auth-Edge / 统一 Console BFF）维护浏览器 `HttpOnly` Cookie 与 OIDC Token 刷新，并向后端微服务透传短时效 Bearer JWT；后端业务服务（`resourcemanager` 及后续云服务）持续保持纯无状态 JWT Resource Server，不各自接入浏览器 Session。
  - 生产 K8s 多租户公网入口（自定义域名、租户限流、原生边缘 OAuth2 Filter 与 `SecurityPolicy`）阶段再引入 Envoy Gateway + Gateway API（`Gateway` / `HTTPRoute`），业务服务代码保持零改动兼容。

## 平台管理（Admin）

- [ ] 后续按业务合规需要，评估在 `resourcemanager` + `admin` 引入限 `super_admin` 的极端合规/应急操作能力。
  - 平台管理员日常保持不常态持有客户业务数据写权限（不在 OpenFGA 中将 `super_admin` 映射为客户组织 `owner` 或 `project#admin`）。
  - 未来如出现唯一 Owner 失联恢复、涉违规 Slug 强制重置或合规强制下架等极端需求，优先增加显式、强制填写理由并全量落审计的专用应急接口，或按需引入带时效与工单号的 Break-Glass 临时授权机制。
