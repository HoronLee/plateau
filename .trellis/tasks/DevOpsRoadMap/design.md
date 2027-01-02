# DevOps 技术选型与产品设计

[DevOpsRoadMap](prd.md) · [平台共用架构](../PlateauRoadMap/design.md) · [DevOps 控制面规范](../../spec/devops/index.md) · [Console 前端规范](../../spec/console/frontend.md)

> **归档说明**：已完成的 `D0`–`D6`（Operator 编排、`Application`/`RepoConn`/`Env` 控制器、分职责命名空间隔离、Zot `/v2/token` 换票、`.tekton/` 流水线发现、阶段 DAG 与实时/S3 步骤日志、不可变 Digest 制品聚合、Argo CD 租户隔离及部署详情排障抽屉）详细设计与验收样本已归档至 [`12-18-devops-infra`](../archive/2026-12/12-18-devops-infra/design.md)（[证据](../archive/2026-12/12-18-devops-infra/evidence.md)）、[`12-23-devops-app-repo-auth`](../archive/2026-12/12-23-devops-app-repo-auth/design.md)、[`12-24-devops-source-pipelines`](../archive/2026-12/12-24-devops-source-pipelines/design.md)、[`12-25-devops-run-detail-logs`](../archive/2026-12/12-25-devops-run-detail-logs/design.md)、[`12-26-devops-artifacts`](../archive/2026-12/12-26-devops-artifacts/design.md)、[`12-28-devops-environments`](../archive/2026-12/12-28-devops-environments/design.md)、[`12-29-plateau-k8s-namespaces`](../archive/2026-12/12-29-plateau-k8s-namespaces/design.md)、[`01-02-devops-deployments`](../archive/2027-01/01-02-devops-deployments/design.md) 及 [`spec/devops`](../../spec/devops/index.md)、[`spec/console`](../../spec/console/frontend.md)。本文仅保留全局架构准则及**尚未交付的端到端追踪（D7）与 P1/P2 扩展设计**。

## 核心架构准则

1. **薄业务层与平替 Web UI 而非重造引擎**：Forgejo、Zot、Argo CD 在自部署形态下保留原生 Web UI 与 Identity OIDC 登录供对照；Console 负责整合跨组件应用视角、CI 可视化及 CD 部署排障。**Console DevOps CD 的定位是渐进平替 Argo CD Web UI，绝不是重造 Argo CD 后端引擎或 API**——`app/devops/service` 在自身入口完成 OpenFGA 项目鉴权与归属核验后，直接以平台服务身份调用集群内 `argocd-server` 现成接口（消费其跨集群资源树、内置 Secret 脱敏清单、资源事件与跨集群容器日志代理），严禁用 `client-go` 手写资源父子树拼装、工作负载健康度计算或多集群工作负载扫描。
2. **应用粒度与产品分工**：一个 Plateau `Application`（`projects/{project}/applications/{application}`）对应一个独立构建、版本、部署与回滚的服务，不嵌套 `components[]`。同一系统的多个微服务在同一项目中管理，后续按需增加标签或分组。DevOps 与 CloudRun 共用多集群连接池，不互调业务 API；管理、CI、各 CD 环境、CloudRun 分别使用[独立命名空间](../../spec/plateau/infra/k8s.md)。DevOps 通过 Argo CD 交付目标集群允许的 Kubernetes 清单，不依赖 Knative；CloudRun 保留 Knative。首期不引入 KubeVela、`Cluster Gateway` 或 `Topology Policy`。以后接入应用商店或自部署 KubeVela 时可按需组合多个应用渲染 OAM；非 Kubernetes 目标可另行探索 SSH / Docker Compose 或 Terraform Provider，不预设空字段。
3. **资源建模与存储选型判据**：`app/devops` 服务副本无状态与使用数据库可以并存。① 生命周期与父资源同生共死、不被其他资源共享的配置仅作为现有 CR 的子字段；② 只有同时满足「拥有独立生命周期且被多处共享引用（需 `Finalizer` 引用保护）」与「需要 Kubernetes Controller 持续 Watch 并调谐派生集群资源」两个条件时才新建独立 CRD；③ 跨项目高频复杂检索、审批单据与统计流水使用 PostgreSQL。

## Console 导航与流水线模板

项目侧栏提供「应用」「流水线」「制品」「环境」与底部「设置」（仓库连接）；进入应用后切换为应用侧栏，按已启用能力展示「持续集成」与「持续部署」（见 [`spec/console`](../../spec/console/frontend.md)）。以下为 P1 / P2 阶段的扩展设计预留：

### 流水线模板与组件

- **流水线 → 模板（P1）**：在流水线页操作区提供「模板」按钮，包含系统内置模板（PR 检查、测试、Dockerfile 构建）与用户自建模板（引用选定 Git 仓库的固定提交版本，实例化时预览变更并提交到应用仓库，模板升级不自动改写已合并流水线）。
- **组件 → 社区 / 自制（P2）**：
  - **社区**：Console 浏览器端无凭据直连 [Artifact Hub API](https://artifacthub.io/docs/api/)（`GET /api/v1/packages/search` 与 `/summary` 支持跨域 CORS，仅发送公开搜索词与类型，不附带内部项目或身份信息；无 CORS 的完整详情与版本页外跳官方包页面；离线内网环境仅社区目录不可用，不影响内置与私有模板）。
  - **自制**：企业与项目自有的 Tekton Task / Pipeline / StepAction 由 Git 仓库或 Zot OCI Bundle 维护，按来源仓库权限展示与固定版本引用；默认不额外部署自建 Artifact Hub 实例。

### 未同步态期望与实时清单 Diff（P2 平替 Argo CD Web UI）

- 在 D6 已落地的原生 `资源` 层级表、实时脱敏 `清单` 抽屉与按需加载的 Shiki 双主题 YAML 高亮能力之上，面向后续不对外暴露 `argocd.*` 的托管 SaaS 形态，复用同一 `argocd_client` 对接 `GET /api/v1/applications/{name}/managed-resources` 获取未同步态的 Git 期望清单（`targetState`）与集群实时清单（`normalizedLiveState`），在抽屉内提供双栏/行内 YAML 高亮 Diff 对比，配合 P1 的手动同步、强制刷新与工作负载滚动重启，完整替代原生 Argo CD Web UI。

## 跨组件版本追踪

以「应用 + 环境」定位目标集群中的实际运行工作负载，再按不可变标识双向串联，不按时间最近、同名、短 SHA 或可移动 Tag 猜测来源：

| 追踪段 | 不可变关联依据 | 缺失或外部接入时的呈现 |
| --- | --- | --- |
| 源码 ↔ CI ↔ 制品（已具备） | Git 完整提交 SHA、`PipelineRun` UID、`TaskRun` / `PipelineRun` 输出的镜像仓库与 `sha256` Digest | 失败构建无制品；外部直接推送至 Zot 的镜像标记外部来源 |
| 制品 → 交付（D6 / D7） | 部署仓库及清单路径、实际部署提交 SHA、目标环境、Argo CD `Application` 同步记录及该部署提交实际引用的镜像 `sha256` Digest | 仅使用外部镜像 + 部署仓库时从本段起算；区分配置提交作者与同步发起主体，不把自动同步当成人工审批 |
| 交付 → 运行（D6 / D7） | 目标集群、`pdod-*` 环境 Namespace、受管工作负载 UID 与具体版本（对照目标镜像摘要/标签、`observedGeneration` 与当前在线副本） | `Synced` 与新版本可用分开展示；不引入流量切分百分比概念；跨项目引用或权限不足时严格拒绝借关联跳转读取其他项目数据 |
