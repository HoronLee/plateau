# Plateau Cloud Console 初版技术设计

## 1. 架构概览与跨层职责

`Plateau Cloud Console` 作为纯静态 CSR 单页应用部署于 `app/console/web`（监听 `:20042`，容器内由非特权 Nginx `:8080` 托管），与后端微服务完全解耦，所有认证卸载与同源 API 转发由 **Envoy Gateway** 统一承载：

```mermaid
flowchart LR
    Browser["浏览器 (https://console.plateau.localhost)"] --> EG["Envoy Gateway (:443)\nconsole-app-route + console-oidc-policy"]
    EG -->|"/ (SPA 静态资源)"| CW["console-web (:20042 -> :8080 Nginx)"]
    EG -->|"Exact /userinfo\n+ Bearer AccessToken"| ID["identity-service (:20000)"]
    EG -->|"/v1/resourcemanager/*\n+ Bearer AccessToken (aud=api.plateau.*)"| RM["resourcemanager-service (:20030)\njwt.TenantClaims"]
    RM -->|"内部 gRPC (ServiceClaims)\nUserService (service_read_users)\nOAuthClientService (service_manage_clients)"| IDG["identity-service (:20001)"]
```

- **零专属 BFF 原则**：控制台不设 `app/console/service` Go 后端。当前登录者资料由同源 `GET /userinfo` 提供，租户目录、IAM 与机器身份全部直调同源 `/v1/resourcemanager/*`，未来新增 `cloudrun`、`cloudsql` 等云产品只需在 `console-app-route` 追加一条 `/v1/<service>` 转发规则并在前端 `ConsoleModuleRegistry` 注册菜单模块。

## 2. 后端最小扩展契约（OpenFGA + Proto + ResourceManager）

### 2.1 OpenFGA 最小只读服务权限（`service_read_users`）

- **`manifests/openfga/platform.fga`**：
  新增只读服务关系（仅限平台微服务 `[service]` 主体或已持有 `service_manage_users` 的主体，自然人 `user` 与租户 `service_account` 永不可绑定）：
  ```fga
  define service_read_users: [service] or service_manage_users
  ```
- **`manifests/openfga/tuples/platform-services.yaml`** 及 **`.fga.yaml` 单测**：
  绑定 `user: service:resourcemanager, relation: service_read_users, object: platform:default`，并补充正反向断言（验证 `service:resourcemanager` 可读用户但不可触发 `service_manage_users` / `service_expunge_users`）。
- **`proto/plateau/identity/v1/user.proto`**：
  在 `GetUser` 与 `ListUsers` 两个只读 RPC 上覆盖方法级规则 `action: "service_read_users"`，其余全部写 RPC 维持 `service_default` 的 `service_manage_users`（及 `ExpungeUser` 的 `service_expunge_users`）不变。
- **`app/identity/service/configs/oidc.yaml`**：
  1. 为已有 `resourcemanager` 静态客户端的 `audiences` 保持 `[identity]`（其 M2M Token 已可调用 `Identity.UserService`）；
  2. 新增静态客户端 `console`：
     - `client_id: console`
     - `client_secret: "${IDENTITY_CONSOLE_CLIENT_SECRET:dev-console-oidc-client-secret-32bytes}"`
     - `redirect_uris: ["${CONSOLE_OIDC_REDIRECT_URI:https://console.plateau.localhost/oauth2/callback}"]`
     - `post_logout_redirect_uris: ["${CONSOLE_OIDC_POST_LOGOUT_REDIRECT_URI:https://console.plateau.localhost/}", "${CONSOLE_PUBLIC_ORIGIN:https://console.plateau.localhost}"]`
     - `allowed_scopes: [openid, profile, email, offline_access]`
     - `trusted: true`
     - `allowed_grant_types: [authorization_code, refresh_token]`
     - `audiences: ["${CLOUD_API_PUBLIC_ORIGIN:https://api.plateau.localhost}"]`

### 2.2 `plateau.resourcemanager.v1` 成员邮箱匹配与展示信息关联

修改 `proto/plateau/resourcemanager/v1/membership.proto`：

1. **错误枚举 `MembershipErrorReason`**：
   - 新增 `MEMBERSHIP_ERROR_REASON_USER_NOT_FOUND = 13 [(servora.errors.v1.code) = 404];`（按邮箱添加组织成员时未找到活跃且未软删除的账号）。
2. **`AddOrganizationMemberRequest` 支持精确邮箱输入**：
   - 将 `OrganizationMember.user_id` 的字段行为从 `REQUIRED` 调整为 `OPTIONAL` + `IMMUTABLE`（兼容传入 `organization_member.user_id` 的现有调用方如集成测试与内部编排），并在 `AddOrganizationMemberRequest` 增加：
     ```protobuf
     // Exact email address of an active registered user; mutually alternative with organization_member.user_id.
     string email = 3 [(google.api.field_behavior) = OPTIONAL];
     ```
   - 业务规则（`app/resourcemanager/service/internal/biz/membership.go`）：
     - `user_id` 与 `email` 至少提供一个；若同时提供则校验指向同一用户，否则返回 `400 INVALID_ARGUMENT`；
     - 当仅提供 `email` 时，经规范化后通过注入的 `identityv1.UserServiceClient.ListUsers(ctx, &ListUsersRequest{PageSize: 2, Filter: fmt.Sprintf("email = %q", normalizedEmail)})` 精确查找未软删除且状态为 `USER_STATUS_ACTIVE` 的用户，未命中返回 `ErrUserNotFound`（映射 `MEMBERSHIP_ERROR_REASON_USER_NOT_FOUND` `404`）。
3. **`OrganizationMember` 与 `ProjectMember` 增加 `OUTPUT_ONLY` 展示字段**：
   - `OrganizationMember` 追加：
     - `string email = 7 [(google.api.field_behavior) = OUTPUT_ONLY];`
     - `string display_name = 8 [(google.api.field_behavior) = OUTPUT_ONLY];`
     - `string avatar_uri = 9 [(google.api.field_behavior) = OUTPUT_ONLY];`
   - `ProjectMember` 追加：
     - `string email = 8 [(google.api.field_behavior) = OUTPUT_ONLY];`（人类成员填充邮箱；服务账号成员留空）
     - `string display_name = 9 [(google.api.field_behavior) = OUTPUT_ONLY];`（人类填充显示名或昵称回退，服务账号填充 `display_name`）
     - `string avatar_uri = 10 [(google.api.field_behavior) = OUTPUT_ONLY];`
     - `string service_account_id = 11 [(google.api.field_behavior) = OUTPUT_ONLY];`（服务账号填充可读 `account_id`，便于前端直观识别如 `ci-deployer`）
4. **跨服务批量关联组装策略（复用 `.pb.go` 客户端，零手写样板包装）**：
   - 在 `app/resourcemanager/service/internal/data/oauth_client.go`（或重命名为 `identity_client.go` 统一提供两个下游 `identityv1` gRPC Client）中直接复用 `platgrpc.DialClient(dialer, identityServiceTarget, identityv1.NewUserServiceClient)` 注入 `biz.MembershipUsecase`，不额外手写重复 Repo 接口。
   - 在 `ListOrganizationMembers` / `AddOrganizationMember` / `UpdateOrganizationMember` 及 `ListProjectMembers` / `AddProjectMember` / `UpdateProjectMember` 返回前，收集去重后的人类 `user_id` 列表，单次调用 `UserServiceClient.ListUsers`（构造 `user_id = "..." OR user_id = "..."` 过滤表达式）填充展示字段；收集去重后的机器 `actor_id` 从本地 `ServiceAccountRepo` 批量查询填充 `service_account_id` 与 `display_name`。
   - **故障容错**：成员读路径填充若遇 `identity` 瞬时网络异常，仅记录 `Warn` 日志并保留原始 `user_id` 返回，不让下游瞬断拖垮 `resourcemanager` 成员列表读取；而按 `email` 添加成员的写路径若遇 `identity` 不可用，则返回明确的 `503 DOWNSTREAM_UNAVAILABLE`。

## 3. 网关、容器构建与部署编排设计

1. **通用 Vite 静态镜像 `deploy/docker/vite-web.Dockerfile`**：
   - Stage 1（`deps`）：基于 `node:26-alpine3.24` + `pnpm@12.25.1`，利用 BuildKit cache mount 执行 `pnpm fetch` 与 `pnpm install --frozen-lockfile --offline --filter "${PACKAGE}..."`。
   - Stage 2（`builder`）：复制 `api/gen`、`web/packages`、`app/${APP}/web`，构建 `@servora/plateau-utils` 与目标包 `pnpm --filter "${PACKAGE}" run build`。
   - Stage 3（`runner`）：基于 `nginx/nginx-unprivileged:1.31-alpine`（UID `101`，只读根文件系统兼容），挂载现有 `deploy/docker/spa.nginx.conf` 并将 `dist/` 复制至 `/usr/share/nginx/html`。
2. **Kubernetes 清单与网关策略**：
   - `deploy/k8s/apps/console-web.yaml`（纳入 `deploy/k8s/apps/kustomization.yaml`）：参照 `admin-web.yaml` 声明非特权 Deployment（`runAsNonRoot: true`, `uid: 101`, `readOnlyRootFilesystem: true`, `emptyDir` 挂载 `/var/cache/nginx` 与 `/tmp`，`/healthz` 探针）及 Service `console-web:20042 -> 8080`。
   - `deploy/k8s/gateway/httproutes.yaml`：新增 `console-app-route`（主机名 `console.plateau.localhost`）：
     - `/v1/resourcemanager`（`PathPrefix`）$\rightarrow$ `resourcemanager-service:20030`
     - `/userinfo`（`Exact`）$\rightarrow$ `identity-service:20000`
     - `/`（`PathPrefix`）$\rightarrow$ `console-web:20042`
   - `deploy/k8s/gateway/security-policies.yaml`：新增 `console-oidc-policy` 绑定 `console-app-route`（`clientID: "console"`、`clientSecret.name: console-oidc-client-secret`、`redirectURL: "https://console.plateau.localhost/oauth2/callback"`、`logoutPath: "/oauth2/logout"`、`postLogoutRedirect.uri: "https://console.plateau.localhost/"`、`forwardAccessToken: true`、`refreshToken: true`、`Sec-Fetch-Dest: empty` `denyRedirect`）。
   - 同步更新 `deploy/k8s/apps/configmap-env.yaml`、`deploy/k8s/overlays/local/secrets.yaml`（`IDENTITY_CONSOLE_CLIENT_SECRET` 与 `console-oidc-client-secret`）、`deploy/k8s/overlays/prod/kustomization.yaml`（`console.example.com` 补丁）、`Tiltfile`、`.env.example`、`just/webs.just`、`AGENTS.md` 与 `app/AGENTS.md`。
3. **全局边缘流量与错误标准化策略 `deploy/k8s/gateway/traffic-policy.yaml`**：
   - 资源类型：`gateway.envoyproxy.io/v1alpha1` `BackendTrafficPolicy`，名称 `plateau-gateway-traffic-policy`（纳入 `deploy/k8s/gateway/kustomization.yaml` 与 `Tiltfile` `gateway_objects`）。
   - 挂载目标：`targetRefs` 指向 `Gateway/plateau-gateway`（`sectionName: https`），以常数级单条策略覆盖全平台 HTTPS 流量。
   - 超时与本地限流：
     - `timeout`: `tcp.connectTimeout: 5s`、`http.requestTimeout: 30s`（不设置 `requestBuffer: BufferAndLimit`，确保 HTTP Upgrade 对后续 SSE / WebSocket / gRPC 流保持畅通）。
     - `rateLimit.local`: 单规则 `limit: { requests: 300, unit: Second }`，无需外部 Redis 服务即可防止单路由死循环洪峰，同时为前端首屏静态 chunk 并发加载留足余量。
   - 本地错误 JSON 覆写（`responseOverride`）：
     - 严格显式声明 `source: Local`（仅改写 Envoy 自身拦截产生的本地响应，绝不改写上游微服务业务响应）：
       - 匹配 `statusCodes: [{ type: Value, value: 401 }]` $\rightarrow$ `contentType: application/json`，内联 Body `{"code":401,"reason":"SECURITY_ERROR_REASON_UNAUTHENTICATED","message":"authentication required"}`（与 `@servora/plateau-utils` `classifyApiError` 完全对齐）；
       - 匹配 `statusCodes: [{ type: Value, value: 429 }]` $\rightarrow$ `contentType: application/json`，内联 Body `{"code":429,"reason":"RATE_LIMITED","message":"too many requests"}`。

## 4. 前端工程架构（`app/console/web`）

### 4.1 目录与官方工具链装配

遵循 Context7 调研的官方推荐结构（详见 `research/vite-tanstack-shadcn-conventions.md`）：

```text
app/console/web/
├── DESIGN.md                       # @google/design.md 规范文件（YAML Tokens + 8 章节说明）
├── components.json                 # shadcn/ui 官方配置（style: "radix-nova", rsc: false）
├── index.html
├── justfile                        # dev / build / lint / test
├── package.json                    # @plateau/console-web
├── tsconfig.json                   # 标准 Vite references + @/* 路径别名（纯 JSON 无注释，兼容 prek check-json）
├── tsconfig.app.json
├── tsconfig.node.json
├── vite.config.ts                  # tanstackRouter() -> react() -> tailwindcss()，端口 20042 + 本地代理
└── src/
    ├── main.tsx                    # QueryClientProvider + ThemeProvider + RouterProvider
    ├── router.ts                   # createRouter + declare module '@tanstack/react-router' Register
    ├── routeTree.gen.ts            # TanStack Router 自动生成路由树
    ├── styles/
    │   ├── design-tokens.css       # design.md export --format css-tailwind 产物
    │   └── globals.css             # Tailwind v4 + shadcn 语义变量（Light / Dark 12 令牌映射）
    ├── api/
    │   ├── client.ts               # @servora/plateau-utils createHttpClient + resourcemanager 生成客户端 + /userinfo
    │   ├── errors.ts               # 401 重认证跳转、403/409/404 结构化业务错误文案解析
    │   └── queries.ts              # TanStack Query keys 与 hooks（orgs, projects, members, serviceAccounts, keys）
    ├── modules/
    │   └── registry.ts             # ConsoleModuleRegistry 声明式产品导航注册表（解耦宿主壳与云产品）
    ├── components/
    │   ├── ui/                     # shadcn/ui 标准基础组件
    │   ├── brand/console-brand-mark.tsx  # 全局唯一可替换品牌占位图标 + 字标
    │   └── shell/                  # ConsoleShell、Topbar（斜杠上下文切换器 + ⌘K + 个人菜单）、Sidebar、FrozenBanner
    └── routes/
        ├── __root.tsx
        ├── onboarding.tsx          # 首次无组织单卡初始化页
        └── _console/               # 常驻宿主壳布局路由
            ├── route.tsx
            ├── index.tsx           # 智能上下文落点跳转
            ├── orgs/$orgId/
            │   ├── projects.tsx    # 项目列表（含正常/已删除恢复视图、创建抽屉/弹窗）
            │   ├── members.tsx     # 团队组织成员管理（精确邮箱添加、角色修改、移除、本地筛选）
            │   └── settings.tsx    # 组织信息编辑、软删除与个人组织只读说明
            └── projects/$projectId/
                ├── index.tsx       # 项目概览（元数据复制、快捷入口）
                ├── iam.tsx         # 项目 IAM 面板（人类组织成员 + 同组织跨项目 ServiceAccount 多角色授权）
                ├── service-accounts.tsx # ServiceAccount 列表、创建、启停、永久删除与密钥轮换抽屉/一次性明文弹窗
                └── settings.tsx    # 项目编辑与软删除
```

### 4.2 关键数据流与交互防呆

1. **会话与 `401` 自愈**：
   - 启动时 `useCurrentUser()` 请求同源 `GET /userinfo`（`credentials: 'same-origin'`）。由于网关 `Sec-Fetch-Dest: empty` `denyRedirect` 对异步请求过期返回 `401`，`api/client.ts` 统一拦截 `401` 执行 `window.location.reload()`（或导航至当前 URL），触发网关文档级 OIDC `302` 自动静默续期或重新登录，避免异步 JSON 解析 HTML 登录页报错。
2. **最近上下文记忆（非敏感 UI 偏好）**：
   - 主上下文真相源始终在 URL 路径参数（`$orgId` / `$projectId`）；仅在根路径 `/` 进入时读取 `localStorage` 中非敏感的最近访问组织/项目 ID（若该资源仍可见则跳转，否则回退首个可见组织；若 `ListOrganizations` 为空则跳转 `/onboarding`）。访问令牌与用户身份**绝不**写入 `localStorage` / `sessionStorage`。
3. **一次性密钥明文安全清理**：
   - `IssueServiceAccountKey` 返回的 `client_secret` 仅保存在当前模态框局部 React state 中，提供一键复制与 `curl` 换取 `client_credentials` 令牌示例；弹窗关闭或组件卸载时立即清空内存引用。

## 5. 兼容性、风险与回滚方案

- **向后兼容**：`AddOrganizationMemberRequest` 保留对 `organization_member.user_id` 的完整支持，仅新增可选 `email` 字段与 `OUTPUT_ONLY` 成员展示字段，现有 `admin` 服务与全部集成测试无需破坏性改造即可平滑工作。
- **回滚路径**：`app/console/web` 与 `console-app-route` / `console-oidc-policy` 均为新增独立单元；若需回滚控制台，仅需从 Kustomize 与 `Tiltfile` 移除 `console-*` 资源，不影响 `id`、`admin`、`api`、`blog` 任一现有入口。
