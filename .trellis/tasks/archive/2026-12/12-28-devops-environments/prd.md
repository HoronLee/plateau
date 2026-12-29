# D5 项目环境与 Argo CD 租户隔离

[DevOpsRoadMap](../DevOpsRoadMap/prd.md#交付顺序) · [技术设计与状态机](design.md) · [分阶段实施计划](implement.md) · [DevOps 技术与页面设计](../DevOpsRoadMap/design.md) · [D0 脱敏证据样本](../archive/2026-12/12-18-devops-infra/evidence.md) · [D1 归档记录](../archive/2026-12/12-23-devops-app-repo-auth/prd.md)

## 背景与目标

`D0` 至 `D4` 已打通应用、仓库连接、`.tekton/` 流水线执行、日志排障与不可变 Digest 制品关联，但持续部署（CD）侧仍停留在 `D1` 的最小骨架：
1. 环境仅是写在单个 `Application.delivery.targets[]` 内部的裸字符串与重复 `location`，无法先于应用独立规划环境，也无法在多个微服务应用之间共享同一环境的地域归属、命名空间隔离与防误删保护；
2. 控制器调谐 `AppProject` 与 `argoproj.io/Application` 时硬编码了本地集群 `https://kubernetes.default.svc` 与单一项目命名空间，尚未与 `infra/k8s` 多集群连接池联动，单集群下同一项目多环境（如 `dev` / `test` / `prod`）部署同名工作负载会发生覆盖冲突；
3. Argo CD 原生界面目前仅有平台管理员可见，普通项目成员通过 Identity OIDC 登录后看不到所属项目的应用，缺乏按项目只读与编辑角色映射的租户隔离。

`D5` 作为 CD 交付体系的基础任务，目标是交付**项目级极简自定义环境（`Env`）**、**业务中立的环境独立工作负载命名空间与多集群目标准备**，以及 **Argo CD 原生界面按项目成员的 OIDC `groups` 细粒度隔离**，为 `D6`（轻量部署详情与运行诊断）和 `D7`（端到端追踪）奠定底座。

## 前置条件与约束

- `Env` 属于低基数、强依赖 Kubernetes 控制器持续调谐目标集群资源并需要 `Finalizer` 引用保护的声明式对象，因此采用管理集群项目主命名空间 `pcp-<16位(project_id)>` 下的 `devops.plateau.dev/v1alpha1` `Env` CRD 存储（与 `RepoConn`、`Application` 同构；后续 `D7` / `P1` 的跨生命周期制品溯源索引与发布历史按需引入 PostgreSQL）。
- 命名统一保持简洁可读：CRD 使用 `Env`（`env_types.go`），Proto 使用 `EnvService` / `Env`（`projects/{project}/envs/{env}`），控制器统一收敛在 `controller/internal/controller/devops/` 内（`ClusterSecretReconciler`、`EnvReconciler`、`AppReconciler`、`RepoConnReconciler`，不新建独立 `cluster/` 子包，公开 `Application` CRD Kind 与 `ApplicationService` 契约名保持不变）。
- `infra/k8s` 保持完全业务中立，不耦合或引入任何 DevOps CRD 概念，仅按纯字符串 `(projectID, product, scope)` 提供通用子作用域 20 字符 `pcp-*` 工作负载命名空间派生、幂等初始化与安全回收能力。
- `0.x` 阶段直接做干净的破坏性契约演进：移除 `DeliveryTarget` 上重复的 `location` 字段并将目标环境字段简化为 `env`（不在 `.proto` 中留 `reserved`，也不写自动补建旧环境的兼容胶水逻辑）。
- `DevOps` 与 `CloudRun` 业务 API 零互调，底层共享 `infra/k8s` 多集群连接池与集群级网关路由；外部组件（Argo CD、Zot、Git）统一通过新标签页外链单点跳转，不使用跨子域 `<iframe>` 嵌套。
- 前端所有导航、表头、分组、按钮与提示禁止出现「XX与XX」并列式复合词，统一采用简短单一核心名词。

## 功能需求

### R1. 项目级极简自定义环境管理（`Env`）
- 在项目直属路径 `projects/{project}/envs/{env}` 下提供环境的创建、详情查询、列表分页筛选、局部更新与删除；读接口校验 `project#can_view_devops`，写接口校验 `project#can_manage_devops` 并记录控制面审计日志。
- **不预设固定环境类型枚举，支持用户自由自定义**：
  - 允许项目按自身发布流程自由创建任意数量与任意 DNS-1123 标识的环境（例如 `dev`、`test`、`uat`、`gray`、`prod`），列表默认按 `create_time asc, name asc` 排序；
  - **极简属性（零冗余字段，编辑态无需触发任何工作负载迁移逻辑）**：
    - **环境 ID**（`metadata.name`，创建时必填，1–40 位 DNS-1123 短标识，创建后不可改）；
    - **显示名称 `display_name`**（选填，最多 64 字符，例如「预发环境」「上海生产」，是环境创建后**唯一允许修改的字段**）；
    - **目标地域 `location`**（创建时必填，关联 `LocationService` 中对 `devops` 启用的工作负载集群地域如 `local`；**创建后不可修改 `IMMUTABLE`**，由 Proto 与 K8s CRD CEL 双重锁定）。
- **空环境起步、引用防误删与专属命名空间回收**：
  - 新项目不后台静默预建默认环境，支持在尚无任何 `Application` 时先创建空环境；
  - 当项目内仍有任一 `Application` 的 `delivery.targets[]` 引用该环境时，删除接口拒绝并返回 `409 IN_USE`（提示占用应用），控制器侧同步通过 Finalizer（`devops.plateau.dev/env`）兜底拦截绕过 API 的直接删除；
  - 当环境已无任何应用引用、用户主动删除该环境时，控制器同步级联清理该环境在目标集群的专属工作负载命名空间（绝不影响管理集群存放平台 CR 与 Tekton CI 的项目主命名空间 `pcp-<16位(project_id)>` 或 `CloudRun` 默认命名空间）。

### R2. 应用部署目标切换引用 `Env`
- `Application` 的 `delivery.targets[]` 移除 `location` 字段，将目标引用字段简化为 `env`（引用同项目已存在的 `Env` ID）；应用自身维护部署仓 `conn_ref`、Git 引用 `target_revision`、清单路径 `path` 与自动同步 `auto_sync`。
- 创建或更新 `Application` 时，强校验每个部署目标引用的 `Env` 必须存在（不存在返回 `404 APPLICATION_ERROR_REASON_ENV_NOT_FOUND`），同一应用对同一 `Env` 最多绑定一次。
- 在「应用设置」中仅移除某个环境目标行（解绑）时，默认仅移除派生的 Argo CD `Application` 同步托管，不主动销毁该环境命名空间内已上线的运行态工作负载。
- 应用接口的只读目标状态（`DeliveryTargetStatus`）补充回显解析自 `Env` 的显示名称 `env_display_name`、`location` 与目标工作负载命名空间 `target_namespace`，供前端应用概览与部署页一次读取展示。

### R3. 业务中立的环境独立工作负载命名空间与多集群目标解析
- **`infra/k8s` 通用子作用域命名空间（保持平台底座中立）**：
  - 将既有 `WorkloadNamespaceName` / `EnsureWorkloadNamespace` 统一精简为 `WorkloadNSName` / `EnsureWorkloadNS`（`0.x` 同步迁移 `CloudRun` 与 `DevOps` 既有调用方，保留 `pcp-<16位(project_id)>` 规则供无环境概念的业务及管理集群存放项目级 CR 与 Tekton CI 使用）；
  - 新增通用子作用域 20 字符定长 `pcp-*` 命名空间派生、幂等初始化与安全回收方法 `ScopedWorkloadNSName`、`EnsureScopedWorkloadNS`、`DeleteScopedWorkloadNS`（输入纯字符串 `(projectID, product, scope)`，写入 `plateau.dev/workload-namespace: "true"`、`plateau.dev/managed-by: "plateau"`、`plateau.dev/project-id`、`plateau.dev/product`、`plateau.dev/scope` 元数据）。
  - `EnvReconciler` 按 `(projectID, "devops", envID)` 为每个 `Env` 在其目标集群幂等准备独立的工作负载命名空间及 `Secret/plateau-registry` 镜像拉取凭据（缺失时自动自愈）：同一项目下多个微服务部署到同一环境时共享该环境命名空间（支持 K8s 内网短域名互通），单集群下多环境之间以及与 `CloudRun` 之间物理隔离、互不重名覆盖，且保持 20 字符定长以兼容 Knative 63 字符 DNS 标签上限与 OTel `pcp-*` 日志采集。
- **多集群目标解析与 Argo CD 集群同步**：
  - 控制器消除硬编码的 `https://kubernetes.default.svc`，统一以管理集群 `plateau` 命名空间的 `plateau.dev/secret-type: cluster`（带 `capability.plateau.dev/devops: "true"`）与本地 `local` 回退作为唯一集群来源；
  - `location` 指向管理集群自身（`local` 或带 `plateau.dev/in-cluster: "true"`）时，Argo CD 目标集群地址为 `https://kubernetes.default.svc`；
  - 远端集群由位于 `controller/internal/controller/devops/` 的轻量 `ClusterSecretReconciler` 按 1:1 单向投影为 `argocd/Secret/cluster-<location>`（`stringData.name: <location>`，当源 Secret 被删除或撤销 `devops` 能力时自动清理）；
  - `EnvReconciler` 与 `AppReconciler` 共用 `syncProjectAppProject` 与 `*k8s.Pool` 汇总每个就绪环境的真实 `(server, targetNamespace)` 写入 `AppProject.spec.destinations` 与 `argoproj.io/Application.spec.destination`；
  - 若 `Env.spec.location` 未注册、未对 `devops` 启用或目标集群不可达，环境与应用状态显式置为 `False` 并给出明确错误原因，**绝不静默回退到本地集群**。

### R4. Argo CD 原生界面租户隔离（OIDC `groups` + 顶层受管只读与子资源排障放行策略）
- **控制器声明式维护 `AppProject.spec.roles`（「顶层受管只读、子资源排障放行」策略，基于 Argo CD v3.3.10 细粒度子资源规则）**：
  - 每个项目的 `AppProject/pcp-<16位>` 声明固定的两个角色并绑定对应的 OIDC 项目用户组（项目成员增删时零 CR 变更）：
    1. **项目只读角色**（映射具备 `can_view_devops` 的成员）：授予该项目下 `applications, get` 与 `logs, get`（可查看应用拓扑树、YAML Diff、事件、同步历史与容器实时日志）；
    2. **项目编辑角色**（映射具备 `can_manage_devops` 的成员）：在只读基础上额外授予 `applications, sync`、`applications, action/*`、`applications, override` 及 Argo CD v3 子资源细粒度权限 **`applications, update/*`** 与 **`applications, delete/*`**（允许在资源树内手动同步、滚动重启、删除卡死 Pod 以及关闭自动同步后手改业务子资源 Live YAML 应急排障；**不授予顶层 `Application` 的 `create / update / delete`**，避免开发者在 Argo CD 误改顶层仓库路径或同步开关后被 Plateau 控制器覆写）。
  - 清理 `deploy/k8s/devops/argocd.yaml`、`deploy/k8s/overlays/local/kustomization.yaml` 与 `deploy/k8s/overlays/prod/kustomization.yaml` 中仅用于 D0 静态演示的 `AppProject/demo` 与 `role:demo-*` 静态 RBAC 规则（保留本地管理员 `g, admin@plateau.local, role:admin`）。
- **Identity `argocd` 客户端按需签发 `groups` claim**：
  - 仅允许 `trusted == true` 的客户端配置 `groups` scope，并在 `app/identity/service/configs/oidc.yaml` 中**仅对 `client_id: argocd` 开启 `groups`**；外部 CIMD 客户端（`newCIMDClient`）与 `console`、`admin`、`forgejo`、`zot`、`api.plateau.*` 均不可请求也不携带 `groups`（防止外部客户端枚举内部项目 ID 及网关令牌膨胀）；
  - 在 `deploy/k8s/devops/argocd.yaml` 请求 `groups` scope 并将 `spec.rbac.scopes` 更新为 `"[groups, sub, email]"`；
  - Identity 在签发包含 `groups` scope 的 ID Token 与 `/userinfo` 响应时，通过直连的 `*openfga.Authorizer.ListAllowed` 实时查询该用户具备 `can_view_devops` 与 `can_manage_devops` 的有效项目（自动排除已软删项目及已冻结组织的编辑权限）；
  - 成员项目权限变更后，在 Argo CD 原生界面重新执行一次 OIDC 登录即可刷新生效。

### R5. Console 项目「环境」管理页与应用表单联动
- **项目左栏新增「环境」**：
  - 在 `app/console/web/src/modules/registry.ts` 项目侧栏「应用」「流水线」「制品」之后新增「环境」（`/projects/$projectId/devops/environments`），点击左栏「环境」保持在项目侧栏。
- **项目「环境」列表与增删改弹窗**：
  - 采用紧凑横向表格，单一核心名词表头：`环境` / `地域` / `应用` / `状态` / 操作；
  - `应用` 列**仅展示当前关联该环境的应用数量**（整数计数，不渲染可跳转的应用芯片或外链按钮，保持列表简洁专注）；
  - 「新建环境」弹窗：仅 3 个字段——`环境 ID`（1–40 位 DNS-1123 标识）、`显示名称`（选填）、`地域`（消费 `useDevOpsLocations`，默认选中首个可用地域）；
  - 「编辑环境」弹窗：`环境 ID` 与 `地域` 锁定只读，仅编辑 `显示名称`；
  - 「删除环境」确认弹窗：若环境仍被应用引用则禁用删除并提示占用状态；无应用引用时明确提示将连同该环境的目标工作负载命名空间一并清理，主按钮文案保持简短自然：「删除环境」。
- **应用新建/设置表单与部署页同步升级**：
  - `application-form.tsx` 的持续部署目标从「手填环境名 + 选地域」升级为「下拉选择已有环境（展示名称与地域）+ 原地『新建环境』按钮（创建成功后自动回填当前行且不丢失表单草稿）」；
  - 应用概览页与应用侧栏「持续部署 → 部署」页同步展示环境的显示名称、目标地域、工作负载命名空间与与制品页一致的紧凑 `↗` Argo CD 外链按钮。

## 验收标准

1. **环境生命周期、命名空间隔离与引用保护**：可在空项目下自由创建任意名称的环境、编辑显示名称、列出（按 `create_time asc, name asc` 排序）和删除环境；单集群 `local` 下同项目创建多个环境（如 `dev`、`prod`）各自派生独立的 20 字符 `pcp-*` 工作负载命名空间（与项目主命名空间及 `CloudRun` 互不冲突）并自动就绪 `Secret/plateau-registry`；尝试修改已创建环境的 `location` 被 Proto 与 K8s CRD CEL 拒绝；当环境被任一 `Application` 引用时 API（`409 IN_USE`）与 `kubectl delete` 均被拦截，解绑全部应用后删除环境可同步回收其专属工作负载命名空间。
2. **应用关联环境与破坏性契约迁移**：`DeliveryTarget` 已移除重复 `location` 字段并切换为 `env`；同一应用同时关联单集群两个环境部署同名工作负载时互不覆盖；新建或编辑应用可下拉选择环境或原地弹窗新建环境且不丢失表单草稿；引用不存在的环境返回 `404`。
3. **多集群目标解析与失败保护**：`local` 环境指向 `https://kubernetes.default.svc`；`ClusterSecretReconciler` 将启用 `devops` 的远端 Cluster Secret 单向投影为 `argocd/Secret/cluster-<location>`（源删除或取消能力时自动回收），`EnvReconciler` 在远端集群初始化环境专属 `pcp-*` 命名空间与镜像拉取凭据，`AppProject.spec.destinations` 与 `argoproj.io/Application.spec.destination` 准确写入远端 API Server 地址与环境命名空间；未启用或不可达 `location` 显式报错且绝不静默回退到本地集群。
4. **Argo CD 原生界面多租户隔离（「顶层受管只读、子资源排障放行」策略）**：
   - 普通项目 `viewer` 通过 Plateau Identity OIDC 登录 `https://argocd.plateau.localhost` 后，严格仅见所属项目的 Argo 应用与容器日志（看不到其他项目应用，无法点 Sync 或编辑资源）；
   - 普通项目 `editor` 登录后仅见所属项目应用，可执行 `Sync`、`Restart` 及修改/删除资源树内子资源（`update/*`、`delete/*`），但尝试删除或修改顶层 Argo `Application` CR 配置时被 Argo CD RBAC 拒绝；
   - `console`、`api.plateau.localhost` 与外部 CIMD 客户端均无法请求或获取 `groups` claim；`local` 与 `prod` 清单中的静态演示 `AppProject/demo` 已清理。
5. **工程门禁与前端规范**：所有新增页面无「XX与XX」并列式文案，项目「环境」列表 `应用` 列仅展示整数数量，外链按钮统一使用简洁 `↗` 图标规范；`just k8s::validate`、`just controller::manifests`、`just controller::test`、`just fmt-proto-check`、`just lint-proto`、`just api-ts-check`、`GOWORK=off just gen-check`、`GOWORK=off CGO_ENABLED=0 go build ./...`、`go test -race`、`golangci-lint`、`just web::lint`、`just web::test`、`just web::build` 与 GitNexus 变更分析全部通过。

## 范围以外

- 轻量部署详情页（读取 Argo CD `status.sync` / `status.health` / `status.history[]` 发布简表、目标集群 `Deployment` 与 `Knative Service` 四段白话状态诊断、访问 URL 提取与运行日志跳转，不重造 Argo CD 资源拓扑树与 YAML Diff）（归属 **`D6`**）。
- 从线上运行镜像 `sha256` Digest 反查 CI `PipelineRun` 与源码提交、以及从制品页查看在用环境的双向追踪（归属 **`D7`**）。
- Console 代提部署仓 Git Commit / PR 的一键镜像晋级辅助、环境默认部署仓模板（归属 **`P1`**）。
- 托管 SaaS 下替代外跳 Argo CD 原生界面的 Console 原生受管资源拓扑与 Manifest Diff 抽屉（归属 **`P2`**）。
- 平台运营后台 `Admin`（`admin.plateau.*`）图形化集群 Secret 登记界面（按需后续迭代，当前直接复用 `infra/k8s` Cluster Secret 与 `local` 零配置回退）。
