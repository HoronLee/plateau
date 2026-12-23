# D1 应用、仓库连接与项目授权

[DevOpsRoadMap](../DevOpsRoadMap/prd.md) · [DevOps 技术与页面设计](../DevOpsRoadMap/design.md) · [D0 基础设施归档](../archive/2026-12/12-18-devops-infra/implement.md) · [D0 脱敏证据样本](../archive/2026-12/12-18-devops-infra/evidence.md)

## 1. 目标与用户价值（Goal）

交付 [DevOpsRoadMap](../DevOpsRoadMap/prd.md#交付顺序) 的 **D1 阶段**：让租户项目成员能够在 Plateau Cloud Console 中统一登记项目级 Git 仓库连接（`RepositoryConnection`）与云原生应用（`Application`），按需自由选择「仅 CI」「仅 CD」或「CI + CD」接入方式，并自动获得受项目权限保护的内建 OCI 镜像推拉能力与跨组件（Tekton Pipelines-as-Code / Argo CD）基础关联，无需手工逐个组件配置凭据或命名空间。

## 2. 背景与既有约束（Background & Constraints）

- **单控制面无状态存储**：D1 业务资源集中存放在管理集群对应项目的 `pcp-*` 定长工作负载命名空间中，`app/devops` 服务（端口段 `20060–20069`：`20060` HTTP、`20061` gRPC）不自建 PostgreSQL 数据库，Console API 操作与声明式 Kubernetes 资源保持一致。
- **项目权威标识**：`ResourceManager` 中 `Project.slug` 仅在组织内唯一且允许修改，`Project.project_id`（UUIDv7）为全局唯一不可变标识，作为授权、工作负载命名空间派生及内建镜像仓库项目级路径前缀的统一依据。
- **原生配置优先**：不引入私有流水线语法，CI 保持仓库内原生 `.tekton/` 定义，CD 保持 Git 部署仓库清单与 Argo CD 同步机制。

## 3. 功能需求（Requirements）

### R1. 项目授权、服务托管凭据与操作审计
- 项目成员按既有项目角色自动获得 DevOps 访问权限：具备项目查看权限（`can_view`）的主体可查看应用、仓库连接与可用部署集群；具备项目编辑权限（`can_edit`）的主体可创建、更新、解绑和删除仓库连接与应用。
- 项目软删除或所属组织冻结时，立即拦截写操作（软删除项目同时拦截读操作）。
- 项目内存在 DevOps 资源时，控制器自动为该项目声明式维护单个项目级机器账号（`devops-registry`）与命名空间镜像凭据（`Secret/plateau-registry`），普通项目编辑者无需额外申请项目管理员手工创建机器账号；当命名空间镜像 Secret 被误删或缺失时由控制器自动自愈重建。
- 所有写操作（仓库连接与应用的增删改）统一记录平台控制面审计事件。

### R2. 内建 OCI 镜像仓库动态换票与隔离（Zot `/v2/token`）
- 内建 Zot 镜像仓库采用标准 OCI Distribution Bearer Token 换票流程（同域 `https://registry.<domain>/v2/token`），业务制品路径规范为 `registry.<domain>/<project_id>/<application>`（构建缓存路径为 `registry.<domain>/<project_id>/buildcache/<application>`）。
- 同时支持两类主体换票：
  1. 项目级 `ServiceAccount` 凭据（供集群内 Tekton 构建任务推送镜像/缓存、工作负载拉取镜像）；
  2. 开发者个人云控制面访问令牌（供开发者本地 `docker login` 临时推拉调试镜像）。
- 每次换票实时校验对应 `project_id` 的项目权限：有项目编辑权限签发 `pull,push` 短期票据，仅有项目查看权限只签发 `pull` 短期票据；严禁跨项目推拉、枚举或覆盖镜像，项目封禁、软删或凭据吊销后下次换票立即失效。保留管理员通过 OIDC 登录 Zot 原生 Web UI 的巡检能力。

### R3. 显式仓库连接管理（`RepositoryConnection`）
- 在项目直属路径 `projects/{project}/repositoryConnections/{repository_connection}` 下提供仓库连接的创建、详情查询、列表分页筛选、更新与删除。
- 支持**免密公开仓库**与 **HTTPS Token / PAT（含可选 Webhook Secret）** 两种认证配置；输入内建 Forgejo `owner/repo` 简写时自动展开为规范化完整 URL，外部 Git 平台保留完整 URL（含多级子组路径）。
- 敏感凭据（Token、Webhook Secret）只写不读，API 与界面仅回显凭据配置状态、引用关系与连通/装配就绪状态，绝不回显明文。
- 按引用与配置自动装配下游连接：用于 CI 或配置了 Webhook Secret 时自动维护同项目命名空间的 Tekton PaC `Repository`；用于 CD 部署仓时自动维护 Argo CD 仓库访问凭据并纳入项目级 `AppProject` 允许源仓列表。
- **引用防误删保护**：当某条 `RepositoryConnection` 仍被同项目下任一 `Application`（源码仓或部署目标仓）引用时，拒绝删除并明确提示引用关系；仅在引用归零后允许删除并清理派生的下游凭据与 PaC `Repository`。

### R4. 应用生命周期与跨组件关联（`Application`）
- 在项目直属路径 `projects/{project}/applications/{application}` 下提供应用的创建、详情查询、列表分页筛选、更新与删除，并提供 `projects/{project}/locations` 查询项目可用的部署目标集群。
- 支持三种接入组合：
  1. **仅 CI**：通过 `connectionRef` 绑定源码 `RepositoryConnection`（及可选工作子目录 `contextDir`）与内建/外部制品路径，无需填写 CD 部署目标；Monorepo 下多个应用可复用同一 `RepositoryConnection` 且互不覆盖。
  2. **仅 CD**：配置一个或多个环境部署目标（环境标识、目标集群 `location`、部署仓 `connectionRef`、Git 分支/标签/提交与清单路径），自动在项目级 `AppProject` 隔离约束下维护对应的 Argo CD `Application`，无需绑定源码构建仓。
  3. **CI + CD**：同时配置上述源码制品与环境部署目标关联。
- **安全解绑与删除保护**：删除单个 `Application` 时，绝不删除项目级共享镜像 Secret、项目级 `AppProject` 或仍被其他应用共享的 `RepositoryConnection`；对已关联的 CD 环境目标，默认仅解绑移除对应的 Argo CD `Application` 控制资源而不级联销毁已上线的运行态工作负载（Knative Service / Deployment），仅当用户显式勾选级联清理选项时才连同目标工作负载一并销毁。

### R5. Console 导航重构与首期管理页面
- **全局与模块导航**：
  - 全局项目导航抽屉（及项目概览快捷区）支持分组标题：基础区展示 `概览` 与一级入口 `DevOps`；新增 `计算` 分类标题并将 `Cloud Run` 归入其下（进入 `Cloud Run` 后模块侧栏保持原有的 `服务`、`作业`、`工作器池` 不变）；管理区保留 `IAM 与管理`。
  - `DevOps` 模块侧栏顶部并列放置项目共享的 **「应用工作台」**（默认首页 `/projects/$projectId/devops`）与 **「仓库连接」**（`/projects/$projectId/devops/repositories`），下方分设 **「持续集成 CI」**（`流水线`、`执行记录`、`制品`）与 **「持续部署 CD」**（`环境`、`部署`、`发布历史`）两个分组（D1 未交付子菜单沿用 `即将支持` 禁用态展示）。
- **仓库连接页**：提供列表展示（名称、规范化 URL、Provider、凭据状态、装配状态、被引用状态）、新建/编辑弹窗（支持 `owner/repo` 简写、只写凭据录入及 Webhook 接入地址指引）与安全删除交互。
- **应用工作台页**：提供应用列表搜索、创建/编辑表单（按启用 CI / CD 动态收拢必填项，下拉复用同项目 `RepositoryConnection` 与可选目标 `Location`）、应用详情抽屉或详情页（展示源码仓与目录、制品仓库地址一键复制、各环境目标装配状态及跳转 Forgejo / Zot / Argo CD 原生 UI 入口）以及带线上影响说明的删除确认弹窗。

## 4. 验收标准（Acceptance Criteria）

- **AC1（多角色项目授权与自动凭据初始化）**：普通项目 `editor` 可成功创建首个 `RepositoryConnection` 与 `Application`，控制器自动在命名空间 `pcp-*` 内生成可用的 `Secret/plateau-registry`；项目 `viewer` 仅可读取列表与详情，发起写请求返回 `403`；手动执行 `kubectl delete secret plateau-registry` 后无需人工重新保存应用，控制器自动重签密钥并自愈重建该 Secret。
- **AC2（Zot `/v2/token` 动态换票与瞬时断权）**：使用项目受管 `devops-registry` 机器账号（`Secret/plateau-registry`）或 `editor` 个人访问令牌可向 `registry.<domain>/<project_id>/<app>` 及 `<project_id>/buildcache/<app>` 完成推拉；仅具 `viewer` 权限的主体（个人令牌或只读机器账号）仅可拉取、推送被拒；跨项目推拉另一 `project_id` 路径被拒；将项目软删除或冻结组织后，再次请求 `/v2/token` 推送票据立即被拒（软删时拉取亦被拒）。
- **AC3（仓库连接复用与引用保护）**：创建一条内建 Forgejo `owner/repo` 连接后自动保存规范化完整 URL 且 API 不泄露明文 Token；同仓创建两个不同 `contextDir` 的应用均正常关联同一连接与单一 PaC `Repository`；当任一应用仍引用该连接时删除连接返回 `409` 被拒，删除/解绑全部引用应用后方可成功删除连接并回收派生 Secret 与 PaC `Repository`。
- **AC4（仅 CI / 仅 CD / 幂等调谐与线上保护）**：分别创建「仅 CI」「仅 CD」「CI + CD」三类应用均能调谐就绪且重复调谐不产生重复子资源；删除「仅 CD」应用（默认不勾选级联销毁工作负载）后，对应的 Argo CD `Application` 被移除，但已部署的运行态工作负载保持在线不受中断。
- **AC5（Console 导航与页面可用性）**：Console 全局导航按分类正确展示 `DevOps` 与 `计算 -> Cloud Run`，`DevOps` 侧栏分组折叠与移动端抽屉工作正常；用户可在浏览器完整跑通仓库连接增删改查与应用创建、查询、更新、删除闭环。

## 5. 明确不包含的范围（Out of Scope）

- 仓库内 `.tekton/` 文件解析、触发规则展示与未触发原因诊断（归属 **D2**）。
- 类 Blue Ocean 阶段依赖图（DAG）、Task/Step 实时日志流与 Tekton Results/S3 历史日志回看、PaC `custom-console-url-*` 回跳（归属 **D3**）。
- Zot 镜像 Tag/Digest 制品列表查询与构建记录关联（归属 **D4**）。
- 独立环境管理页、Argo CD 同步历史与 Deployment / Knative 运行态深度诊断（归属 **D5**）。
- 源码提交 → 构建 → 制品 → 环境运行版本的跨组件端到端双向追溯（归属 **D6**）。
- SSH 私钥仓库认证、流水线可视化 YAML 编辑器与手动触发/重跑操作（归属后续迭代）。
