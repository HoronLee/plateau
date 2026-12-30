# DevOps 技术选型与产品设计

[DevOpsRoadMap](prd.md) · [平台共用架构](../PlateauRoadMap/design.md) · [DevOps 控制面规范](../../spec/devops/index.md) · [Console 前端规范](../../spec/console/frontend.md)

> **归档说明**：已完成的 `D0`–`D4`（Operator 编排、`Application`/`RepoConn` 控制器、Zot `/v2/token` 换票、`.tekton/` 流水线发现、阶段 DAG 与实时/S3 步骤日志、不可变 Digest 制品聚合）详细设计与验收样本已归档至 [`12-18-devops-infra`](../archive/2026-12/12-18-devops-infra/design.md)（[证据](../archive/2026-12/12-18-devops-infra/evidence.md)）、[`12-23-devops-app-repo-auth`](../archive/2026-12/12-23-devops-app-repo-auth/design.md)、[`12-24-devops-source-pipelines`](../archive/2026-12/12-24-devops-source-pipelines/design.md)、[`12-25-devops-run-detail-logs`](../archive/2026-12/12-25-devops-run-detail-logs/design.md)、[`12-26-devops-artifacts`](../archive/2026-12/12-26-devops-artifacts/design.md) 及 [`spec/devops`](../../spec/devops/index.md)。本文仅保留全局架构准则及**尚未交付的 CD（D5–D6）、端到端追踪（D7）与 P1/P2 扩展设计**。

## 核心架构准则

1. **薄业务层与原生界面协同**：Forgejo、Zot、Argo CD 保留原生 Web UI 与 Identity OIDC 登录，复杂资源树、Manifest Diff 与仓库治理直接单点跳转原生界面；Console 专注跨组件应用视角、CI 可视化及 CD 运行诊断。
2. **应用粒度与产品分工**：一个 Plateau `Application`（`projects/{project}/applications/{application}`）对应一个独立构建、版本、部署与回滚的服务，不嵌套 `components[]`。同一系统的多个微服务在同一项目中管理，后续按需增加标签或分组。DevOps 与 CloudRun 共用多集群连接池，不互调业务 API；管理、CI、各 CD 环境、CloudRun 分别使用[独立命名空间](../../spec/plateau/infra/k8s.md)。DevOps 通过 Argo CD 交付目标集群允许的 Kubernetes 清单，不依赖 Knative；CloudRun 保留 Knative。首期不引入 KubeVela、`Cluster Gateway` 或 `Topology Policy`。以后接入应用商店或自部署 KubeVela 时可按需组合多个应用渲染 OAM；非 Kubernetes 目标可另行探索 SSH / Docker Compose 或 Terraform Provider，不预设空字段。
3. **资源建模与存储选型判据**：`app/devops` 服务副本无状态与使用数据库可以并存。① 生命周期与父资源同生共死、不被其他资源共享的配置仅作为现有 CR 的子字段；② 只有同时满足「拥有独立生命周期且被多处共享引用（需 `Finalizer` 引用保护）」与「需要 Kubernetes Controller 持续 Watch 并调谐派生集群资源」两个条件时才新建独立 CRD；③ 跨项目高频复杂检索、审批单据与统计流水使用 PostgreSQL。

## CD 架构与设计重点

### 项目环境与部署目标（D5）

- **项目级环境（`Env` CRD）**：`devops.plateau.dev/v1alpha1` 的 `Env` 与 `RepoConn`、`Application` 同在 `pdo-<项目码>`。对外为 `projects/{project}/envs/{env}`，控制器负责调谐及引用保护。环境 ID、显示名和不可变地域由用户指定，不预设环境类型、部署仓或路径模板，仅显示名可编辑。多个应用可共用同一环境，一个应用也可关联多个环境；环境不改变源码、构建和制品的查询范围。
- **部署目标单一真值与引用保护**：`Application.spec.delivery.targets[]` 直接通过 `env` 字段引用同命名空间 `Env` 名称（按 `0.x` 演进规则移除 `DeliveryTarget` 上重复的 `location` 字段，消除双真值），应用侧维护部署仓 `RepoConn`、Git 引用、清单路径与自动同步开关。同一应用在同一环境最多关联一次；删除应用或移除部署目标默认不销毁共享环境与既有运行态工作负载；环境仍被任一应用引用时，由 `app/devops` 校验与控制器 `Finalizer` 双重拒绝删除，无应用引用后删除环境时级联清理其专属目标工作负载命名空间。
- **双入口统一部署视图（D5 建列表骨架，D6 补齐详情与诊断）**：从「项目 -> 环境」看该环境承载的各应用，从「应用 -> 部署」看该应用关联的各环境；两个入口按 `(project, application, env)` 定位同一份部署详情、发布历史与运行诊断，直接通过 Kubernetes API 直读目标集群与 `argocd` 命名空间内的 `argoproj.io/v1alpha1` `Application` CR（遵循非侵入式集成，不引入 `argocd/v2` 重型 Go 依赖，不启用 Argo CD 本地账号 API Token），不为每次发布复制平台 CR。

### Argo CD 租户隔离与多集群目标（D5）

- **项目级 `AppProject`**：每个项目在 `argocd` 对应唯一 `AppProject/pdo-<项目码>`，约束仓库、目标集群和资源范围，不随单个应用删除。只读组允许读取应用和日志，编辑组另允许同步、动作、覆盖和子资源更新、删除，不能绕过平台直接变更顶层应用。具体角色见 [DevOps 架构](../../spec/devops/architecture.md)。
- **Identity `argocd` 客户端按需签发 OIDC `groups`**：`ArgoCD` CR 的 `spec.rbac.scopes` 更新为 `"[groups, sub, email]"` 并仅对受信任的 `argocd` OIDC 客户端启用 `groups` scope（外部 CIMD 客户端与 `console`、`admin`、`api.plateau.*` 均不可请求也不携带 `groups`）。Identity 在签发含 `groups` scope 的 ID Token / `/userinfo` 时，通过已直连的 OpenFGA `ListAllowed` 实时查询当前用户具备 `can_view_devops` 与 `can_manage_devops` 的有效项目并写入 `groups` claim（自动继承组织冻结与项目软删排除语义，避免污染控制台与网关令牌体积）。
- **多集群目标解析**：沿用 [Cluster Secret](../../spec/plateau/infra/k8s.md) 的 DevOps 产品准入。本地 `local` 指向 `https://kubernetes.default.svc`，远端投影为 `argocd/Secret/cluster-<location>`。环境控制器绑定目标集群 UID 并核验 `pdod-<项目码>-<环境ID>` 归属，同步镜像凭据，汇总已核验的部署目标。远端不可达不回退到本地。

### 部署过程与运行诊断数据源（D6）

| 用户关注点 | 数据来源 | 诊断与授权约束 |
| --- | --- | --- |
| 发布历史与同步状态 | Argo CD `Application` 的 `status.sync`、`status.health`、`status.operationState`、`status.history[]`、受管资源摘要与目标集群事件 | 保留目标配置提交 SHA 与同步结果；完整资源树与 Manifest Diff 一键跳转 Argo CD 原生界面，Argo CD 控制器自身日志仅供运维 |
| 工作负载就绪与流量状态 | 目标环境 `pdod-*` 中的 Kubernetes 工作负载（副本数、`observedGeneration`、Pod 异常原因）及路由 | 明确区分「Git 已合并」「Argo CD `Synced`」「新版本已就绪」「实际流量已切换」，避免把配置同步完成误判为新版本上线成功；仅用部署仓 + 外部镜像的应用同样完整可用 |
| 应用运行日志 | 按已核验归属的目标环境工作负载受控读取容器日志；需离线历史回看时再接入 OTel Collector → ClickHouse → [`infra/logging`](../../../infra/logging/reader.go) | 查询与流式订阅全程校验 OpenFGA 项目权限与工作负载归属；普通 `Deployment` 或发布 Hook Job 需历史回看时再按需补采集映射 |

## Console 导航与流水线模板

### CD 导航与页面规划

项目侧栏在现有「应用」「流水线」「制品」旁新增「环境」（点击左栏「环境」保持在项目侧栏）；应用侧栏在「持续部署」分组下提供「部署」（发布历史内嵌于部署详情页，不另设独立侧栏菜单）：

- **项目环境页（D5）**：创建、编辑、删除项目级自定义环境，列表采用简短单一核心名词表头展示 `环境`、`地域`、`应用`（仅展示关联应用数量）与 `状态`；应用创建与设置表单支持下拉选择环境及原地弹窗新建环境。
- **部署详情页（D6）**：从「项目 → 环境」或「应用 → 部署」进入同一份详情，统一承载目标地域、部署仓库与清单路径、同步策略、期望镜像版本、实际运行镜像版本、访问地址、四段运行诊断（尤其突出「新版本启动失败但旧版本仍承载 100% 流量」等真实场景）、最近发布历史及跳转 Argo CD / 应用日志入口。

### 流水线模板与组件

以下为 P1 / P2 阶段的 CI 扩展设计预留：

- **流水线 → 模板（P1）**：在流水线页操作区提供「模板」按钮，包含系统内置模板（PR 检查、测试、Dockerfile 构建）与用户自建模板（引用选定 Git 仓库的固定提交版本，实例化时预览变更并提交到应用仓库，模板升级不自动改写已合并流水线）。
- **组件 → 社区 / 自制（P2）**：
  - **社区**：Console 浏览器端无凭据直连 [Artifact Hub API](https://artifacthub.io/docs/api/)（`GET /api/v1/packages/search` 与 `/summary` 支持跨域 CORS，仅发送公开搜索词与类型，不附带内部项目或身份信息；无 CORS 的完整详情与版本页外跳官方包页面；离线内网环境仅社区目录不可用，不影响内置与私有模板）。
  - **自制**：企业与项目自有的 Tekton Task / Pipeline / StepAction 由 Git 仓库或 Zot OCI Bundle 维护，按来源仓库权限展示与固定版本引用；默认不额外部署自建 Artifact Hub 实例。

## 跨组件版本追踪

以「应用 + 环境」定位目标集群中的实际运行工作负载，再按不可变标识双向串联，不按时间最近、同名、短 SHA 或可移动 Tag 猜测来源：

| 追踪段 | 不可变关联依据 | 缺失或外部接入时的呈现 |
| --- | --- | --- |
| 源码 ↔ CI ↔ 制品（已具备） | Git 完整提交 SHA、`PipelineRun` UID、`TaskRun` / `PipelineRun` 输出的镜像仓库与 `sha256` Digest | 失败构建无制品；外部直接推送至 Zot 的镜像标记外部来源 |
| 制品 → 交付（D6 / D7） | 部署仓库及清单路径、实际部署提交 SHA、目标环境、Argo CD `Application` 同步记录及该部署提交实际引用的镜像 `sha256` Digest | 仅使用外部镜像 + 部署仓库时从本段起算；区分配置提交作者与同步发起主体，不把自动同步当成人工审批 |
| 交付 → 运行（D6 / D7） | 目标集群、`pdod-*` 环境 Namespace、受管工作负载 UID 与具体版本（如 `Deployment` 等工作负载对照目标镜像 Digest、`observedGeneration` 与就绪副本） | `Synced` 与新版本可用分开展示；无流量切分能力的普通 `Deployment` 不展示流量百分比；跨项目引用或权限不足时严格拒绝借关联跳转读取其他项目数据 |
