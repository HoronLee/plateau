# D1 应用、仓库连接与项目授权技术设计

[D1 需求与验收](prd.md) · [D1 实施计划](implement.md) · [DevOps 总体设计](../DevOpsRoadMap/design.md) · [D0 基础设施归档](../archive/2026-12/12-18-devops-infra/implement.md)

## 1. 架构与职责划分

D1 由两个无自有数据库的平台进程与 Console 前端协同组成，均以管理集群 `pcp-*` 命名空间下的 Kubernetes 资源为单一数据源：

| 模块 | 端口 / 身份 | 核心职责 | 不承担的职责 |
| --- | --- | --- | --- |
| `app/devops/service` | HTTP `:20060`、gRPC `:20061`；`client_id: devops` | ① 校验租户 `TenantClaims` / `ServiceClaims` 与 OpenFGA `project` 级权限（`can_view_devops` / `can_manage_devops`）及控制面审计；② 调用 `pool.EnsureWorkloadNamespace` 确保项目 `pcp-*` 命名空间就绪，直接读写 `RepositoryConnection`、`Application` CR 与 Git 凭据 Secret（`metadata.uid` ↔ `uid`，`metadata.resourceVersion` ↔ `etag`）；③ 暴露 `GET /v2/token` 执行 Zot OCI Distribution Bearer Token 动态换票 | 不建 PostgreSQL / Ent 表；不直接创建 PaC `Repository`、Argo CD 资源或 `Secret/plateau-registry` |
| `plateau-controller-manager` | 探针 `:8081`；`client_id: controller`（`service:controller`） | ① Watch `RepositoryConnection`、`Application` 与相关 Secret，水平触发幂等对账；② 当项目存在 `Application` 且 `Secret/plateau-registry` 缺失时，读取 Namespace `plateau.dev/project-id` 注解并通过 `resourcemanagerv1` gRPC 声明式初始化/自愈受管机器账号 `devops-registry` 与 `Secret/plateau-registry`；③ 按引用派生同命名空间 PaC `Repository`、`argocd` 命名空间仓库 Secret、`AppProject/<pcp-ns>` 与 Argo CD `Application/<pcp-ns>-<app>-<env>`，维护 Finalizer 与 `Status` | 不介入日常代码推送构建与 Argo CD 持续同步；不引入 `argoproj/argo-cd` 或 `pipelines-as-code` 重型 Go 依赖（外部 CRD 统一使用 `unstructured.Unstructured` 访问） |
| `app/console/web` | Web `:20042` | 全局导航增加分组标题（`DevOps` 一级入口、`计算 -> Cloud Run`），`DevOps` 侧栏分组展示「应用工作台」「仓库连接」及 CI/CD 占位分组，提供仓库连接与应用生命周期交互 | 按钮仅写简短自然操作名（如「创建应用」「删除」），风险后果写在附近说明文案中 |

---

## 2. 身份、OpenFGA 授权与服务间机器账号编排

1. **项目级 DevOps 权限扩展（`manifests/openfga/devops.fga` & `fga.mod`）**：
   - `extend type project` 定义 `can_view_devops: can_view` 与 `can_manage_devops: can_edit`，自动继承 `resourcemanager.fga` 中软删项目读写拦截（`but not deleted`）与冻结组织写拦截（`but not write_blocked`）。
2. **控制器受信任机器账号编排授权（最简配置，零前缀/角色特判）**：
   - 在 `manifests/openfga/platform.fga` 的 `type platform` 下新增 `define service_manage_service_accounts: [service]`。
   - 在 `manifests/openfga/tuples/platform-services.yaml` 为 `service:controller` 绑定 `platform:default` 的 `service_read_resourcemanager` 与 `service_manage_service_accounts`（并为 `service:devops` 绑定 `service_read_resourcemanager`）。
   - 在 `app/resourcemanager/service/internal/biz/{consts.go,service_account.go,membership.go}` 中新增常量 `RelationServiceManageServiceAccounts = "service_manage_service_accounts"`，将其传入 `ServiceAccountUsecase`（`CreateServiceAccount`、`IssueServiceAccountKey`、`DeleteServiceAccountKey`）及 `MembershipUsecase`（`AddProjectMember`、`UpdateProjectMemberRoles`）的 `authorizeActor(..., serviceRelation)` 参数。
3. **Identity 静态 OIDC 客户端（`app/identity/service/configs/oidc.yaml`）**：
   - 新增 `client_id: devops` 与 `client_id: controller` 两个机密客户端，`allowed_grant_types: [client_credentials]`，`audiences: ["${CLOUD_API_PUBLIC_ORIGIN:https://api.plateau.localhost}"]`。

---

## 3. Proto 契约设计（`proto/plateau/devops/v1/`）

遵循 AIP-191 单包多 service（`package plateau.devops.v1`），HTTP 路径统一挂载于 `/v1/devops/...`，OpenAPI 输出至 `app/devops/service/internal/assets/openapi.yaml`（`/docs/devops`）：

1. **`location.proto`（`LocationService`）**：
   - `ListLocations`（`GET /v1/devops/{parent=projects/*}/locations`）与 `GetLocation`（`GET /v1/devops/{name=projects/*/locations/*}`），复用 `infra/location` + `*k8s.Pool`（产品白名单标签 `capability.plateau.dev/devops=true`，本地默认 `local_fallback: true`），供前端在配置 CD 部署目标时查询可选集群。
2. **`repository_connection.proto`（`RepositoryConnectionService`）**：
   - 资源名：`projects/{project}/repositoryConnections/{repository_connection}`（`repository_connection_id` 匹配 `^[a-z]([a-z0-9-]{0,38}[a-z0-9])?$`）。
   - 标准方法：`CreateRepositoryConnection`、`GetRepositoryConnection`、`ListRepositoryConnections`、`UpdateRepositoryConnection`、`DeleteRepositoryConnection`。
   - 字段契约：
     - 输入：`display_name`、`repo_url`（支持内建 Forgejo `owner/repo` 简写，服务端校验仅接受有效 HTTP/HTTPS Git URL 并统一去除末尾 `/` 与 `.git` 后落盘；同项目内规范化 `repo_url` 唯一，重复创建返回 `409 ALREADY_EXISTS`）、可选 `provider`（`forgejo`/`github`/`gitlab`/`gitea`/`generic`，内建 Forgejo 自动识别）、可选 `provider_url`、只写凭据字段 `username`、`token`、`webhook_secret`（均标注 `INPUT_ONLY` 与 `servora.redact.v3` 脱敏；更新时通过 `update_mask` 指定需要覆盖或清空的凭据项）。
     - 只读投影：`uid`、`etag`、`has_token`、`has_webhook_secret`、`pac_repository_name`、`referenced_by`、`webhook_url`（内建 PaC Webhook 接收地址）、`reconciling`（`observedGeneration != generation`）、`conditions`、`create_time`。
3. **`application.proto`（`ApplicationService`）**：
   - 资源名：`projects/{project}/applications/{application}`（`application_id` 匹配 `^[a-z]([a-z0-9-]{0,38}[a-z0-9])?$`）。
   - 标准方法：`CreateApplication`、`GetApplication`、`ListApplications`、`UpdateApplication`、`DeleteApplication`。
   - 字段契约：
     - `display_name`、可选 `source`（`connection_ref`、`context_dir`）、可选 `artifact`（`repository`，未填且启用 `source` 时默认填充 `<registry_host>/<project_id>/<application_id>`）、可选 `delivery`（`targets[]`：`environment`、`location` 默认 `"local"`、`connection_ref`、`target_revision` 默认 `"HEAD"`、`path`、`optional bool auto_sync` 默认 `true`）。要求 `source` 与 `delivery.targets` 至少配置其一。
     - `DeleteApplicationRequest` 包含 `name`、`etag`、`allow_missing` 与 `bool cascade_delete_workloads`（默认 `false`）。
     - 只读投影：`uid`、`etag`、`reconciling`、`conditions`、`target_statuses[]`（`environment`、`argo_application`、`argo_url`）、`create_time`。

---

## 4. CRD 模型、状态机与控制器调谐（`controller/`）

### 4.1 精简 CRD 结构（`devops.plateau.dev/v1alpha1`，Namespaced）

1. **`RepositoryConnection`（`repositoryconnection_types.go`）**：
   - `Spec`：`DisplayName string`、`RepoURL string`（必填，规范化 HTTPS URL）、`Provider string`、`ProviderURL string`、`SecretRef *corev1.LocalObjectReference`（同命名空间受管凭据 Secret，固定键 `username`、`token`、`webhookSecret`）。
   - `Status`：`ObservedGeneration int64`、`Conditions []metav1.Condition`、`HasToken bool`、`HasWebhookSecret bool`、`PaCRepositoryName string`、`ReferencedBy []string`。
2. **`Application`（`application_types.go` 瘦身更新）**：
   - `Spec`：`DisplayName string`、`Source *SourceSpec`（`ConnectionRef string`、`ContextDir string`）、`Artifact *ArtifactSpec`（`Repository string`）、`Delivery *DeliverySpec`（`Targets []DeliveryTarget`：`Environment string`、`Location string`、`ConnectionRef string`、`TargetRevision string`、`Path string`、`AutoSync *bool` 配合 `// +kubebuilder:default=true` 保留省略时默认开启自动同步语义，避免 Go `bool` 零值覆盖）。
   - `Status`：`ObservedGeneration int64`、`Conditions []metav1.Condition`、`Targets []DeliveryTargetStatus`（`Environment string`、`ArgoApplication string`）。

### 4.2 跨资源调谐、状态机与删除生命周期

```mermaid
flowchart LR
  SecretGit["Secret (Git 凭据)"] -->|Watch| RC["RepositoryConnection"]
  App["Application"] <-->|双向 Watch connectionRef| RC
  RC -->|含 webhookSecret 或被 source 引用| PaC["PaC Repository (同 pcp-* ns)"]
  RC -->|被 delivery 引用且含私仓凭据| ArgoRepo["Secret/repo-* (argocd ns)"]
  App -->|缺失时经 resourcemanagerv1 自愈| RegSec["Secret/plateau-registry (同 pcp-* ns)"]
  RegSec -->|Watch 误删唤醒| App
  App -->|含 delivery.targets| AppProj["AppProject/pcp-* (argocd ns)"]
  App -->|每个 environment| ArgoApp["Argo Application (argocd ns)"]
```

- **单项目镜像凭据声明式自愈**：
  - `ApplicationReconciler` 注入 `RegistryCredentialProvisioner` 接口。每次调谐活跃 `Application` 时先查本地缓存 `Secret/plateau-registry`：已存在且含 `.dockerconfigjson` 时直接标记 `RegistrySecretReady=True`，**0 次 gRPC 请求**。
  - 缺失或损坏时，从所在 Namespace 的 `metadata.annotations["plateau.dev/project-id"]` 读取权威 `project_id`，通过 `transport/client/grpc.NewServiceDialer` 调用 `resourcemanagerv1`：幂等查找/创建 `account_id = "devops-registry"` 的 `ServiceAccount`，确保其在项目成员中拥有 `PROJECT_ROLE_EDITOR`，清理该账号下旧的控制器托管密钥后调用 `IssueServiceAccountKey` 签发新密钥，生成标准 `.dockerconfigjson` 写入 `Secret/plateau-registry`。同时 Watch `Secret/plateau-registry` 删除事件，实现误删自动恢复。
- **`RepositoryConnection` 状态机与 Finalizer（`devops.plateau.dev/repository-connection`）**：
  - 聚合同命名空间全部未删除 `Application` 计算有序 `status.referencedBy`、是否被 CI 引用（`usedBySource`）、是否被 CD 引用（`usedByDelivery`）。
  - `CredentialsReady` → `PaCRepositoryReady`（同命名空间检查无其他 PaC `Repository` 占用同一 `spec.url`，按需以 `unstructured` 幂等同步 `repositories.pipelinesascode.tekton.dev/v1alpha1`）→ `ArgoRepositoryReady`（被 CD 引用且含 `token` 时，在 `argocd` 命名空间幂等维护带 `argocd.argoproj.io/secret-type: repository` 标签的仓库 Secret）→ 汇总 `Ready`。
  - 删除保护：当 `deletionTimestamp != nil` 且 `len(referencedBy) > 0` 时，置 `Ready=False (Reason=DeletingBlockedInUse)` 并保留 Finalizer，阻止底层 Secret 与 PaC `Repository` 被销毁；待 `len(referencedBy) == 0` 后清理派生 PaC `Repository`、Argo 仓库 Secret（及带受管归属标签的凭据 Secret），再移除 Finalizer。
- **`Application` 状态机与删除分层语义（Finalizer：`devops.plateau.dev/application`）**：
  - 校验 `source.connectionRef`（`SourceReady`）与各 `delivery.targets[i]`（`DeliveryReady`）：幂等维护 `argocd` 命名空间的 `AppProject/<pcp-ns>`（`destinations` 锁定该项目在目标集群的 `<pcp-ns>`，`sourceRepos` 汇总同命名空间被 CD 引用的全部 `RepositoryConnection.spec.repoURL` 及 `.git` 变体，继承 D0 资源黑名单），并按确定性名称 `<pcp-ns>-<app>-<env>`（超 63 字符时带短哈希截断）幂等同步 `applications.argoproj.io/v1alpha1`（`autoSync == nil || *autoSync` 时启用 `automated: { prune: true, selfHeal: true }`）；从 `targets` 中移除的环境自动删除旧 Argo `Application`。
  - **删除时的四层资源处置规则**：
    1. **Git Provider 上的远端代码仓库**：平台**永远不删除**。
    2. **项目共享资源（`RepositoryConnection`、`Secret/plateau-registry`、`AppProject/<pcp-ns>`）**：删除单个 `Application` 时**绝不删除**（仅触发 `RepositoryConnection` 刷新 `referencedBy`）。
    3. **Argo CD 同步控制对象（`argocd` 命名空间下的 `argoproj.io/Application`）**：删除 Plateau `Application` 时**必定删除**，停止持续 GitOps 同步。
    4. **目标集群已部署的运行态业务工作负载（Knative Service / Deployment）**：
       - 默认（无级联注解）：移除关联 Argo `Application` 上的 `resources-finalizer.argocd.argoproj.io` 后再删除 Argo `Application`，**线上已运行容器保持在线不中断**；
       - 显式级联销毁（`DeleteApplicationRequest.cascade_delete_workloads = true` 写入 `devops.plateau.dev/delete-policy: "cascade"` 注解，或 `kubectl` 预打该注解）：为关联 Argo `Application` 确保附加 `resources-finalizer.argocd.argoproj.io` 后发起删除，复用 Argo CD 原生级联回收能力清理完目标工作负载后再摘除自身 Finalizer。

---

## 5. Zot `GET /v2/token` 动态换票与静态配置（`deploy/k8s/devops/` & `gateway/`）

1. **同域网关路由**：在 `deploy/k8s/gateway/httproutes.yaml` 的 `registry-route`（`registry.plateau.localhost`，无网关前置 JWT 拦截）首位新增 `Exact /v2/token` 规则转发至 `devops-service:20060`；同时在 `console-app-route`、`cloud-api-route`、`cloud-api-docs-route` 增加 `/v1/devops` 与 `/docs/devops`。
2. **双主体认证与实时 OpenFGA 授权**：
   - 解析 `Authorization: Basic`：无凭据直接返回 `401` + `WWW-Authenticate: Bearer realm="...",service="zot"`；
   - 若用户名以 `sa_` 开头（机器账号）：向集群内 Identity `POST /oauth/token`（`grant_type=client_credentials`，`resource=CLOUD_API_AUDIENCE`）实时换票验证密钥与活跃状态，提取 `service_account:<sa_id>` Actor；
   - 否则（开发者本地 `docker login -u token -p <access_token>`）：将密码段按 `jwt.TenantClaims` 本地验签提取 `human:<user_id>`（或 `service_account`）Actor；
   - 遍历查询参数 `scope`（`repository:<project_id>/<subpath>:<actions>`）：首段 `<project_id>` 实时查询 OpenFGA——请求 `pull` 校验 `project:<project_id>#can_view_devops`，请求 `push`/`delete`/`*` 校验 `project:<project_id>#can_manage_devops`，仅将获批动作写入 `access` 数组。
3. **独立签名密钥对与静态 `zot-values.yaml`**：
   - 使用独立于 Identity OIDC 的 Zot Token 签名密钥对（RSA-2048 / X.509 自签证书，TTL `300s`，JOSE Header 写入标准 `kid`，提供本地开发固定测试证书与 `just service::devops::keygen` 生成工具），私钥仅挂载 `devops-service`，公钥证书挂载 `zot` `/secret/zot-token.crt`。
   - 更新 `deploy/k8s/devops/zot-values.yaml`：移除 D0 测试用 `htpasswd` 与硬编码 `demo/**`、`other/**` 列表，开启 `http.auth.bearer`（`realm: "https://registry.plateau.localhost/v2/token"`, `service: "zot"`, `cert: "/secret/zot-token.crt"`），保留 `openid` + `adminPolicy` 供管理员登录 Zot UI。

---

## 6. Console 导航重构与首期两张页面（`app/console/web`）

1. **导航扩展（`src/modules/registry.ts` & `src/components/shell/console-navigation.tsx`）**：
   - 全局导航条目支持可选 `category?: string`：无标题基础区展示 `概览` 与 `DevOps`；`计算` 分类标题下展示 `Cloud Run`（点击后侧栏保持 `服务 / 作业 / 工作器池`）；底部展示 `IAM 与管理`。
   - `ConsoleModuleGroup` 支持分组段落 `sections`：`DevOps` 侧栏顶部无标题段并列放置「应用工作台」（`/projects/$projectId/devops`）与「仓库连接」（`/projects/$projectId/devops/repositories`）；下方渲染「持续集成 CI」（`流水线`、`执行记录`、`制品`）与「持续部署 CD」（`环境`、`部署`、`发布历史`）两个带标题分组（D1 阶段子项标记 `disabledReason: "即将支持"`）。
2. **页面与交互约束**：
   - **仓库连接页**：展示连接列表、凭据配置徽章（公开 / Token / Webhook Secret）、PaC 派生状态与引用应用标签；新建/编辑弹窗支持 `owner/repo` 自动补全预览、只写凭据录入及一键复制 PaC Webhook URL；被引用时禁用删除或给出清晰引用说明。
   - **应用工作台页**：支持关键字筛选、三态接入模式切换（「仅 CI」「仅 CD」「CI + CD」）、下拉选择已有 `RepositoryConnection` 与可用 `Location`（`autoSync` 开关默认开启）、一键复制内建制品推拉路径与原生界面（Forgejo / Zot / Argo CD）外链跳转；删除弹窗使用简短按钮「删除应用」，通过复选框与醒目说明文案控制是否同时级联销毁线上已部署工作负载（默认不勾选）。
