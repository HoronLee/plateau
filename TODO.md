# TODO - plateau

## 安全与授权

- [ ] 将 `admin.service` 冷启动管理员引导（`SeedInitializer`）从 Ensure-Seed 调整为“已有管理员则跳过”。
  - 当前 `app/admin/service/internal/biz/auth_seed.go` 每次启动都会确保 `bootstrap_admin_email` 持有 `user:<id> super_admin platform:default`，交接后若撤销该账号权限但未同步清理配置，服务重启时会重新赋权。
  - 调整为写元组前先检查 OpenFGA 中 `platform:default` 的 `super_admin` 关系是否已存在任意成员：若已有至少 1 个超级管理员则跳过，仅在完全无超级管理员时按 `bootstrap_admin_email` 写入兜底。

## 网关与统一入口

- [ ] 规划 SaaS 统一控制台边缘认证入口与生产 K8s Gateway API（Envoy Gateway）演进方案。
  - 本地开发、Docker Compose 与单机 k3s 骨架现阶段保持 Traefik（复用 Consul Catalog Tags 自动路由发现与 k3s 内置 Ingress），不在前置重构中强行替换。
  - 后续建设 SaaS Console Web 时，通过单一边缘会话层（Traefik `ForwardAuth` + 轻量 Auth-Edge / 统一 Console BFF）维护浏览器 `HttpOnly` Cookie 与 OIDC Token 刷新，并向后端微服务透传短时效 Bearer JWT；后端业务服务（`resourcemanager` 及后续云服务）持续保持纯无状态 JWT Resource Server，不各自接入浏览器 Session。
  - 生产 K8s 多租户公网入口（自定义域名、租户限流、原生边缘 OAuth2 Filter 与 `SecurityPolicy`）阶段再引入 Envoy Gateway + Gateway API（`Gateway` / `HTTPRoute`），业务服务代码保持零改动兼容。

## 平台管理（Admin）

- [ ] 在 `app/admin` 新增「租户管理」模块，对接 `resourcemanager.service` gRPC（OpenFGA `service:admin` 已具备 `service_read_resourcemanager` 与 `service_manage_tenants`，`oidc.yaml` 已配置三受众）。
  - 后端：新增 `proto/plateau/admin/v1/tenant.proto`（或 `organization.proto`），面向平台运营（`platform:default#view_tenants` / `manage_tenants`）编排组织全局列表（支持 `show_deleted`）、组织详情、下属项目列表、组织/项目成员只读巡检，以及 `FreezeOrganization` / `UnfreezeOrganization`（带冻结理由、ETag 与审计），并同步暴露 MCP 工具。
  - 前端：在 `app/admin/web` 新增租户管理页面（组织列表 + 详情抽屉含项目与成员只读 Tab + 冻结/解冻操作弹窗）。
  - 极端合规/应急操作演进策略：平台管理员日常不常态持有客户业务数据写权限（不在 OpenFGA 中将 `super_admin` 映射为客户组织 `owner` 或 `project#admin`）；后续如出现唯一 Owner 失联恢复、涉违规 Slug 强制重置或合规强制下架等极端需求，优先在 `resourcemanager` + `admin` 增加显式、限 `super_admin`、强制填写理由并全量落审计的专用应急接口，或按需引入带时效与工单号的 Break-Glass 临时授权机制。
