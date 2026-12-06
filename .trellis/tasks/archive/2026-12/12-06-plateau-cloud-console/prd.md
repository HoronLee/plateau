# Plateau Cloud Console 初版搭建

## Goal

围绕路线图阶段二任务 2.2（`.trellis/tasks/12-04-cloud-platform-roadmap/prd.md:75-78`）与 `TODO.md:5` 边缘网关治理项，交付面向云计算租户客户的统一工作台 **Plateau Cloud Console**（`console.plateau.*` / `app/console/web`）初版并同步补齐网关全局 `BackendTrafficPolicy`：确立融合 Vercel Geist 高对比黑白灰骨架与 Cloudflare 工程可读性的设计系统（`app/console/web/DESIGN.md`），构建与具体云产品解耦的可插拔宿主框架（Console Shell），打通 Envoy Gateway `console-oidc-policy` 同源路由、边缘本地 `401`/`429` 标准 JSON 响应覆写与最小只读权限成员信息关联契约，完整落地首次登录初始化、组织与项目生命周期管理、IAM 成员授权及项目级 `ServiceAccount` 密钥管理界面。

## Background & Constraints

1. **单一控制面受众与网关同源卸载**：
   - 依循跨阶段架构约定（`.trellis/tasks/12-04-cloud-platform-roadmap/design.md:9-15`），`console.plateau.*` 挂载浏览器 `console-oidc-policy`（Envoy Gateway `SecurityPolicy.oidc`），同源转发 `/v1/resourcemanager` 至 `resourcemanager-service:20030`、`Exact /userinfo` 至 `identity-service:20000`（经核验 `security/session/filter.go:30,100` 与 `app/identity/service/internal/oidc/provider.go:84`，`GET /userinfo` 为纯 Bearer 静态 Issuer 端点，不受同源 Cookie 过滤器拦截），无需额外部署 Console 专属后端 BFF。
   - `app/identity/service/configs/oidc.yaml:8-30` 静态注册 `console` 客户端并声明受众 `${CLOUD_API_PUBLIC_ORIGIN:https://api.plateau.localhost}`，签发的人类 JWT 直接通过控制面 `jwt.TenantClaims` 验签。
2. **端口段、Monorepo 工作区与工具链规范**：
   - 按 `AGENTS.md:8-24` 端口顺延规则，`console` 分配 `20040–20049` 段，Web 固定监听 `20042`；目录定为 `app/console/web`（包名 `@plateau/console-web`，由根 `pnpm-workspace.yaml:5` 自动纳管并接入 `.github/workflows/ci.yml:320-359` 的 `web` 任务）。
   - `mise.toml:11` 已固定 `@google/design.md` CLI，用于校验 `app/console/web/DESIGN.md` 的 WCAG AA 对比度与引用完整性并导出 Tailwind CSS v4 `@theme`。
   - `manifests/openfga/platform.fga:23-29` 中 `service_*` 系列关系仅接纳平台内部微服务主体 `[service]`（绝不接纳 `user` 或 `service_account`）。

## Requirements

1. **R1 — 设计系统（`app/console/web/DESIGN.md`）与独立品牌占位组件**：
   - 采用 **Geist Precision** 工程视觉语言：维护亮/暗双主题 12 核心语义色令牌（亮色画布 `#FAFAFA`、台面 `#FFFFFF`、`1px` 细线 `#E5E5E5`、主文字与主按钮 `#171717`、辅助文字 `#525252`、唯一工程蓝强调色 `#005FCC`；暗色画布 `#0A0A0A`、台面 `#111111`、细线 `#262626`、主文字与主按钮 `#EDEDED`、辅助文字 `#A1A1A1`、强调色 `#52A8FF`；配套语义成功/警告/危险色），所有文本与背景对满足 WCAG AA（`>= 4.5:1`）。
   - 严格双字体纪律：`Geist Sans`（配系统中文回退，数字开启 `tabular-nums`）承载界面与正文，`Geist Mono` 专用于资源 ID、`sa_` 凭据与命令代码；控件统一 `6px` 圆角、面板 `8px` 圆角，禁止装饰插画、全大写微标签与多层嵌套卡片框。
   - 封装全局唯一的 `<ConsoleBrandMark />` 极简几何线条单色 SVG + `Plateau Cloud` 字标组件，支持后续独立替换正式品牌 Logo。
2. **R2 — 业务无关的可插拔宿主框架（Console Shell）**：
   - 采用官方推荐的纯 CSR 单页工程配置：**`Vite + React 19 + @tanstack/react-router（Vite 插件文件路由 + 类型注册）+ @tanstack/react-query + Tailwind CSS v4（@tailwindcss/vite）+ shadcn/ui（radix-nova）`**，生产镜像使用非特权 Nginx（`deploy/docker/spa.nginx.conf`）静态托管。
   - **顶栏（48px）**：左侧 `<ConsoleBrandMark />` + Vercel 式斜杠上下文路径切换器 `[Organization ▾] / [Project ▾]`（支持组织/项目列表检索切换与快捷创建），中间 `⌘K` 全局命令跳转面板，右侧亮/暗主题切换与个人菜单（消费同源 `GET /userinfo`，外链跳转 `https://id.plateau.localhost/account` 账号中心，退出登录整页跳转 `/oauth2/logout`）。
   - **侧边栏（Cloudflare 式单列常驻可折叠侧栏，224px / 图标折叠态）**：基于声明式产品模块注册表 `ConsoleModuleRegistry` 渲染——组织级路由（`/orgs/$orgId/{projects,members,settings}`）展示项目、成员、组织设置；项目级路由（`/projects/$projectId` 及 `{iam,service-accounts,settings}`）展示概览与 IAM 管理分组，不放未开发云产品的空壳菜单。
   - **冻结横幅与鉴权分流**：当前组织处于 `ORGANIZATION_STATE_FROZEN` 时，顶部常驻告警横幅展示 `freeze_reason` 并禁用变更操作；接口返回 `401` 触发网关整页重认证，返回 `403` 呈现无权限提示。
3. **R3 — 首次登录极简初始化（`/onboarding`）**：
   - 登录用户首次进入且名下无可见组织时自动导航至 `/onboarding`：单卡片提供必填组织名称输入框（按 `/userinfo` 预填 `<Name>'s Organization`）与类型切换（默认“个人空间”调用 `EnsurePersonalOrganization`，可选“团队组织”调用 `CreateOrganization`）。
   - 提交后跳转至新组织的项目列表空状态引导页，不自动创建默认空壳 `Project`。
4. **R4 — 组织与项目全生命周期管理（含软删除恢复）**：
   - 组织管理：支持团队组织创建、基本信息编辑（`etag` 并发校验）、软删除（无活跃项目前提）以及已软删除团队组织的筛选查看与恢复（`UndeleteOrganization`）；个人组织对不可变操作做只读提示。
   - 项目管理：支持组织下项目的创建、编辑、软删除、已软删除项目的查看与恢复（`UndeleteProject`），以及项目概览页（展示项目名称、`project_id`、所属组织与 IAM 快捷入口）。
5. **R5 — 最小只读权限成员信息关联与 IAM 授权面板**：
   - 权限与契约扩展：在 `manifests/openfga/platform.fga` 新增微服务只读关系 `service_read_users`（仅允许 `[service]` 或继承 `service_manage_users`）并授予 `service:resourcemanager`，将 `proto/plateau/identity/v1/user.proto:39-49` 的 `GetUser` / `ListUsers` 切换至 `service_read_users`；在 `proto/plateau/resourcemanager/v1/membership.proto` 为 `AddOrganizationMemberRequest` 增加可选精确 `email` 字段（未命中活跃用户返回 `MEMBERSHIP_ERROR_REASON_USER_NOT_FOUND`），并为 `OrganizationMember` / `ProjectMember` 增加 `OUTPUT_ONLY` 展示字段（人类邮箱、显示名、头像及服务账号可读标识，列表按页批量关联组装，下游瞬时不可用时优雅回退展示原始 ID）。
   - 控制台交互：团队组织成员页支持按精确完整邮箱添加成员、修改角色（`OWNER` / `ADMIN` / `MEMBER`，保护最后一名 Owner）、移除成员及当前组织内检索；项目 IAM 页支持从当前组织人类成员或同组织跨项目 `ServiceAccount` 下拉选择授权对象、勾选多角色（`ADMIN` / `EDITOR` / `VIEWER`）与移除绑定。
6. **R6 — 项目级 `ServiceAccount` 与一次性密钥轮换界面**：
   - 支持创建 `ServiceAccount`（校验可读 `service_account_id` 规则）、查看详情与复制 `oauth2_client_id`、编辑名称与描述、启用/禁用（`Enable` / `Disable`）及二次确认永久删除。
   - 支持查看 `ServiceAccountKey` 列表、签发新密钥（`IssueServiceAccountKey`，可选显示名与过期时间，弹窗一次性展示 `client_secret` 明文与 `client_credentials` 调用示例并支持复制，关闭后清空内存明文）及吊销单把密钥。
7. **R7 — 全局边缘网关 `BackendTrafficPolicy`（`TODO.md:5`）**：
   - 在 `deploy/k8s/gateway/traffic-policy.yaml` 新增挂载于 `Gateway/plateau-gateway`（`sectionName: https`）的全局 `BackendTrafficPolicy`：配置 `timeout`（`tcp.connectTimeout: 5s`、`http.requestTimeout: 30s`）、`rateLimit.local`（每路由默认 `300` requests / `Second`，兼顾防刷与首屏静态分片并发加载，不启用禁用 HTTP Upgrade 的全局 `requestBuffer: BufferAndLimit`），以及 `responseOverride`（限定 `source: Local`，将 Envoy 本地生成的纯文本 `401` 与 `429` 统一覆写为平台标准 JSON 错误结构，不触碰后端上游业务错误响应），并同步完成 `TODO.md` 对应待办清理。

## Out of Scope

- 全平台陌生用户模糊搜索或未注册外部邮箱发信邀请。
- 交互式气泡分步导览（Product Tour，留待产品化阶段）。
- 顶栏 `≡ 所有产品` 遮罩抽屉（待后续云产品模块增多后再基于 `ConsoleModuleRegistry` 扩展）。
- 正式品牌 VI Logo 设计（初版由独立 `<ConsoleBrandMark />` 占位）。
- 尚未开发的云产品（PCR / PCS / PCE / PCN / PKE）菜单或空壳页。

## Acceptance Criteria

- [x] AC1：`app/console/web/DESIGN.md` 包含完整亮/暗 Token 与 8 节规范说明，`mise exec -- design.md lint app/console/web/DESIGN.md` 零错误零警告通过，并纳入 `just web::console::lint`。
- [x] AC2：`GOWORK=off just gen-check`、`just fmt-proto-check`、`just openfga-model-test`、`just k8s::validate`、`just lint`、`just test` 以及 `just web::console::{lint,test,build}` 全部零错误通过。
- [x] AC3：本地 K8s 集群中访问 `https://console.plateau.localhost` 自动经 Envoy `console-oidc-policy` 登录卸载，同源调用 `/userinfo` 与 `/v1/resourcemanager/*` 无跨域预检且鉴权正常，退出登录 `/oauth2/logout` 正常销毁会话。
- [x] AC4：无组织新用户访问自动进入 `/onboarding` 完成首个组织创建且不自动建假项目；已有组织用户可通过顶栏 `[Org] / [Project]` 斜杠路径切换器与 `⌘K` 面板丝滑切换上下文，软删除组织/项目恢复与组织冻结只读横幅符合预期。
- [x] AC5：团队组织管理员可按精确邮箱添加已激活人类成员并在成员表格展示邮箱/显示名；项目管理员可为组织人类成员或同组织跨项目 `ServiceAccount` 绑定多角色，并完成 `ServiceAccount` 启停、一次性密钥签发展示与删除轮换。
- [x] AC6：集群中 Envoy 本地拦截未认证请求（如无令牌请求 `https://api.plateau.localhost/v1/resourcemanager/organizations` 或异步请求 `https://console.plateau.localhost/v1/resourcemanager/organizations`）返回 `application/json` 的标准 `SECURITY_ERROR_REASON_UNAUTHENTICATED` JSON，而后端业务服务自身返回的 `400`/`403`/`409` 错误结构保持原样透传。
