# Plateau Cloud Console 初版实施计划

## 实施步骤清单（Ordered Checklist）

### 阶段 1：契约与最小权限后端补齐（OpenFGA + Proto + Identity + ResourceManager）
- [x] **1.1 OpenFGA 模型与静态客户端配置**
  - 在 `manifests/openfga/platform.fga` 新增 `define service_read_users: [service] or service_manage_users`。
  - 在 `manifests/openfga/tuples/platform-services.yaml` 绑定 `service:resourcemanager -> service_read_users -> platform:default`，并补充 `manifests/openfga/platform.fga.yaml` 测试用例。
  - 在 `app/identity/service/configs/oidc.yaml` 新增 `console` 静态客户端配置（受众指向 `${CLOUD_API_PUBLIC_ORIGIN}`）。
- [x] **1.2 Proto 契约更新与代码生成**
  - 更新 `proto/plateau/identity/v1/user.proto`：将 `GetUser` 与 `ListUsers` 方法级鉴权规则切至 `service_read_users`。
  - 更新 `proto/plateau/resourcemanager/v1/membership.proto`：`MembershipErrorReason` 新增 `USER_NOT_FOUND = 13`；`OrganizationMember.user_id` 改为 `OPTIONAL` + `IMMUTABLE`；`AddOrganizationMemberRequest` 新增可选 `email`；`OrganizationMember` 与 `ProjectMember` 新增 `OUTPUT_ONLY` 展示字段（`email`、`display_name`、`avatar_uri`、`service_account_id`）。
  - 执行 `GOWORK=off mise exec -- just gen` 生成 Go、TypeScript 与 OpenAPI 产物。
- [x] **1.3 ResourceManager 邮箱解析与成员展示信息批量关联**
  - 将 `app/resourcemanager/service/internal/data/oauth_client.go` 整理为 `identity_client.go`，基于 `platgrpc.DialClient` 同时提供 `identityv1.OAuthClientServiceClient` 与 `identityv1.UserServiceClient`，重新执行 `just service::resourcemanager::wire`。
  - 在 `app/resourcemanager/service/internal/biz/membership.go` 与 `app/resourcemanager/service/internal/service/membership.go` 实现 `email` 精确查找活跃用户、当页人类成员 `ListUsers` 批量信息关联、服务账号成员本地批量信息关联及下游读异常优雅降级。
  - 补充 `app/resourcemanager/service/internal/biz/membership_test.go` 与集成测试覆盖，运行 `just openfga-model-test`、`just lint`、`just test` 验证后端全绿。

### 阶段 2：设计系统与 `@plateau/console-web` 宿主框架搭建
- [x] **2.1 初始化官方标准 Vite + TanStack Router + Tailwind v4 + shadcn/ui 工程**
  - 创建 `app/console/web/`（`package.json`、`tsconfig.json`、`tsconfig.app.json`、`tsconfig.node.json`、`vite.config.ts`、`components.json`、`eslint.config.js`、`justfile`），接入 `just/webs.just` 并执行根级 `pnpm install`。
- [x] **2.2 编写并校验 `app/console/web/DESIGN.md` 与全局主题**
  - 按 `@google/design.md` 规范编写 `app/console/web/DESIGN.md`（Geist Precision 12 令牌亮/暗色值、`Geist Sans` + `Geist Mono` 排版、`6px/8px` 圆角、8 章节规范），运行 `mise exec -- design.md lint app/console/web/DESIGN.md` 确保零错误零警告，导出 `src/styles/design-tokens.css` 并在 `src/styles/globals.css` 映射明暗主题变量。
  - 安装所需 `shadcn/ui` 基础组件（Button、Input、Dialog、Sheet、DropdownMenu、Command、Select、Table、Tabs、Badge、Checkbox、Switch、Tooltip、Sonner 等）。
- [x] **2.3 实现可插拔宿主壳（Console Shell）与公共通信层**
  - 实现 `src/api/client.ts`（`@servora/plateau-utils/client` + `/userinfo` + `401` 重认证拦截）、`src/api/errors.ts`、`src/api/queries.ts`。
  - 实现 `src/modules/registry.ts`（声明式 `ConsoleModuleRegistry`）、`<ConsoleBrandMark />`、顶栏斜杠上下文切换器（`[Organization ▾] / [Project ▾]` + 新建入口）、`⌘K` 命令跳转面板、亮暗主题切换、右上角个人菜单（外链 Account Center + `/oauth2/logout`）、可折叠单列常驻侧边栏及组织冻结告警横幅。

### 阶段 3：核心业务视图与单元测试
- [x] **3.1 首次登录 `/onboarding` 与组织级视图（`/orgs/$orgId/*`）**
  - 实现 `/onboarding`（预填 `<Name>'s Organization`，支持个人空间/团队组织初始化）。
  - 实现 `/orgs/$orgId/projects`（项目列表、搜索、正常/已软删除视图切换、创建项目、恢复已删除项目）、`/orgs/$orgId/members`（精确邮箱添加成员、角色变更、移除、本地搜索）与 `/orgs/$orgId/settings`（组织编辑、软删除、已软删除团队组织恢复入口）。
- [x] **3.2 项目级视图（`/projects/$projectId/*`）**
  - 实现 `/projects/$projectId`（项目概览、资源 ID 复制、快捷导航卡片）。
  - 实现 `/projects/$projectId/iam`（统一展示人类与机器成员，支持从当前组织成员或同组织跨项目 `ServiceAccount` 选择并分配多角色 `ADMIN`/`EDITOR`/`VIEWER`）。
  - 实现 `/projects/$projectId/service-accounts`（`ServiceAccount` 创建、编辑、启停、永久删除，以及密钥管理抽屉与 `IssueServiceAccountKey` 一次性明文复制弹窗 + `curl` 换票示例）与 `/projects/$projectId/settings`（项目编辑与软删除）。
- [x] **3.3 前端纯函数与状态逻辑单测**
  - 为错误映射、上下文路由解析、模块注册表过滤、角色与表单校验编写 `src/**/*.test.ts` 单测，运行 `just web::console::{lint,test,build}`。

### 阶段 4：容器镜像、K8s 网关编排、文档规范与全栈集群验收
- [x] **4.1 Docker、Kustomize 与 Tilt 接入**
  - 新增 `deploy/docker/vite-web.Dockerfile` 与 `deploy/k8s/apps/console-web.yaml`（纳入 `deploy/k8s/apps/kustomization.yaml`）。
  - 更新 `deploy/k8s/gateway/{httproutes,security-policies}.yaml`（新增 `console-app-route` 与 `console-oidc-policy`），新增 `deploy/k8s/gateway/traffic-policy.yaml`（全局 `BackendTrafficPolicy`：`connectTimeout: 5s`、`requestTimeout: 30s`、`rateLimit.local` `300 req/s`、`source: Local` 覆写 `401`/`429` 为标准 JSON）并注册至 `deploy/k8s/gateway/kustomization.yaml`；同步更新 `deploy/k8s/apps/configmap-env.yaml`、`deploy/k8s/overlays/local/secrets.yaml`、`deploy/k8s/overlays/prod/kustomization.yaml`、`Tiltfile`、`.env.example`、本地 `.env` 及清理 `TODO.md` 第一项。
- [x] **4.2 规范同步与全套门禁 + 真集群端到端验证**
  - 新增 `.trellis/spec/console/{index,architecture,frontend}.md` 并同步更新 `.trellis/spec/index.md`、`.trellis/spec/{identity,resourcemanager}/**`、`AGENTS.md`、`app/AGENTS.md`、`README.md`。
  - 跑通 `GOWORK=off just gen-check`、`just fmt-proto-check`、`just openfga-model-test`、`just k8s::validate`、`just lint`、`just test`、`just web::lint`、`just web::test`、`just web::build`。
  - 执行 `tilt ci` 部署至本地 OrbStack K8s 集群，实测网关本地 `401` JSON 覆写生效且后端业务错误原样透传，并使用浏览器自动化访问 `https://console.plateau.localhost` 实测 OIDC 登录跳转、Onboarding、组织/项目创建与软删除恢复、精确邮箱加人、ServiceAccount 一次性密钥签发与亮/暗视觉截图审查。

## 关键风险文件与验证命令

- **重点关注文件**：
  - `manifests/openfga/platform.fga` & `proto/plateau/identity/v1/user.proto`（确保仅放开只读 `GetUser`/`ListUsers`，不影响任何写接口安全策略）
  - `proto/plateau/resourcemanager/v1/membership.proto`（保持 `user_id` 兼容，避免破坏 `app/admin` 既有调用）
  - `app/console/web/tsconfig*.json`（保持严格标准 JSON 无注释，通过 `prek` `check-json`）
- **核心门禁命令**：
  ```bash
  mise exec -- design.md lint app/console/web/DESIGN.md
  GOWORK=off mise exec -- just gen-check
  GOWORK=off mise exec -- just openfga-model-test
  GOWORK=off mise exec -- just k8s::validate
  GOWORK=off mise exec -- just lint
  GOWORK=off mise exec -- just test
  mise exec -- just web::lint
  mise exec -- just web::test
  mise exec -- just web::build
  ```
