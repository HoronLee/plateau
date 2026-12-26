# DevOpsRoadMap

[PlateauRoadMap](../PlateauRoadMap/prd.md) · [DevOps 技术与页面设计](design.md) · [基础设施归档记录](../archive/2026-12/12-18-devops-infra/implement.md) · [D0 脱敏证据样本](../archive/2026-12/12-18-devops-infra/evidence.md)

首期以企业单体 HTTP 应用为例，数据库、会话和文件存储外置。让开发者从一次提交查到执行过程、制品和实际运行版本，能回答「哪些条件会触发构建」「哪一步失败」「旧版本是否仍在服务」。先实现执行可视化和故障定位，流水线继续在 Git 中维护。

## 交付顺序

**D0 至 D4 已验收并归档，下一项是 D5 环境与 GitOps 部署。** 开发者现在可以按项目或应用查看真实构建历史、阶段拓扑、步骤日志及按 Digest 关联的 OCI 镜像制品；下一步独立管理项目级环境与 Argo CD 部署详情。

| 顺序 | 前置 | 可独立交付的范围 | 完成标准 |
| --- | --- | --- | --- |
| D0 基础设施（已完成） | 已有 Tilt 环境 | [12-18-devops-infra](../archive/2026-12/12-18-devops-infra/implement.md) 的 A–F：控制器工程、三套 Operator、仓库、构建和 GitOps 联调 | 已用上游工具跑通内网首发和失败回退，交付[可追踪的脱敏样本](../archive/2026-12/12-18-devops-infra/evidence.md) |
| D1 应用、仓库连接与项目授权（已完成） | D0 | [12-23-devops-app-repo-auth](../archive/2026-12/12-23-devops-app-repo-auth/prd.md)：纯无状态 `app/devops` 服务（`:20060/:20061`）、`devops.fga` 授权与审计、`RepoConn` 与 `Application` 两套 CRD 及控制器调谐、Zot `auth.bearer` `/v2/token` 换票端点与项目级单镜像 Secret（`plateau-registry`）声明式自愈分发、Console 应用工作台与仓库连接页 | 项目内可管理显式仓库连接（派生 PaC `Repository` 与 Argo CD 仓库 Secret，被应用引用时禁止误删）并创建/查询/更新/解绑/删除应用（仅 CI、仅 CD 均可）。Zot 推拉统一经 `/v2/token` + OpenFGA 校验，项目封禁或删除即断权。重复调谐幂等，同仓多应用互不覆盖 |
| D2 源码与流水线（已完成） | D1 | 从 Git 导入应用并就地连接仓库，按应用查看 `.tekton/` 定义、触发条件和运行历史，在项目内集中查看执行记录 | [本地验收](../archive/2026-12/12-24-devops-source-pipelines/implement.md#2026-12-24-本地验收记录)：同仓双应用独立触发，实时和归档记录可按 UID 回查，撤权和项目软删立即拒绝 CI 查询 |
| D3 执行详情与日志（已完成） | D2 | [12-25-devops-run-detail-logs](../archive/2026-12/12-25-devops-run-detail-logs/prd.md)：类 Blue Ocean 只读阶段依赖图（DAG）、Task 与 Step 状态、耗时、错误定位、实时跟随和 Results/S3 历史回看，接入 PaC `custom-console-url-*` 跳回 Console | 并行、跳过、失败和同提交重跑正确展示。清理 Run 和 Pod 后可按 UID 查询留存期内的结果、搜索和复制日志。项目撤权后历史和实时访问均停止 |
| D4 制品关联（已完成） | D3 | [12-26-devops-artifacts](../archive/2026-12/12-26-devops-artifacts/prd.md)：项目级各应用最新制品总览与应用级 Zot 镜像列表、复制拉取地址、关联构建和源码、跳转仓库 | 镜像按 Digest 标识，移动 Tag 不改变历史关联；不把构建缓存当作发布制品。失败构建不沿用上次制品 |
| D5 环境与 GitOps 部署 | D1 | 独立管理项目级[环境](design.md#项目环境与部署目标d5)，多个应用可复用一个环境，一个应用可部署到多个环境。按应用或环境进入同一份部署详情，查看发布历史、运行诊断及 Argo CD；同步项目级 `AppProject` 角色与目标集群地址 | 可先建空环境；仍被引用时拒绝删除。仅使用部署仓库和外部镜像也能工作。普通项目成员登录 Argo CD 原生界面仅可见所属项目的应用。分别观察 Deployment 和 Knative Service，区分配置已同步、新版本已就绪和流量已切换 |
| D6 端到端追踪 | D4、D5 | 在应用概览联通交付各段，按环境反查源码，也能从制品反查使用环境 | 同一镜像从测试晋级生产可追溯。演练「新版本端口错误但旧版本仍在线」和 Git 回退。外部 CI 只展示可证实的关联，权限不足时不能借关联跳转读取其他项目数据 |

## 首期产品验收（P0）

D1–D6 分别拆分、各自验收。D6 是首期产品的整体验收点。D0 已有独立任务，不能以组件安装完成替代产品验收。

- **入口**。项目侧栏提供「应用」「流水线」「制品」（D4）「环境」（D5），底部「设置」管理共享仓库连接。进入应用后切换为应用导航，按已启用能力展示「持续集成」「持续部署」，不展示未交付功能。发布历史在部署详情中查看。Cloud Run 保持在「计算」下。见[导航设计](design.md#console-导航与流水线模板)。
- **最少配置**。用已验证的[原生 PaC 示例](design.md#首期直接使用原生-tekton-配置)入门，参考 [CNB 构建实践](https://docs.cnb.cool/zh/build/quick-start.html)。不发明 `.plateau.yml`，不翻译 Actions 工作流，不要求先建可视化编辑器。已有 Actions 的团队可以保留外部 CI。
- **交付核验**。使用[同一条版本追踪规则](design.md#跨组件版本追踪)核实运行版本。参考 [CNB 多环境审批](https://cnb.cool/examples/ecosystem/deploy-config)和 [KubeSphere 持续交付](https://kubesphere.io/zh/blogs/jenkins+argo-for-single-cluster-cd/)，通过 Git 评审和 Argo CD 同步发布，沿用项目现有的同步策略。

## 后续优先级与待决事项

- **P1 常用操作**：手动运行、取消、重跑；从流水线页的「模板」按钮使用内置和自建模板。先验证授权和审计，再增加写操作。
- **P2 扩展体验**：在流水线内提供「组件」入口，分「社区」与「自制」；扩展 Git 平台账号连接，保留已有的凭令牌选仓与自动配置 Webhook，增加第三方 Git OAuth 与自配置 GitHub App / GitLab OAuth App。可视化配置编辑、复杂模板、审批设计器、研发效能分析和供应链签名放在功能主线之后。见[模板与组件设计](design.md#流水线模板与组件)。
- **多通道扩展候选（主线闭环后按需推进）**：首期聚焦内建 Tekton CI 与 Argo CD Kubernetes 交付；后续可扩展 ① 接入 GitHub Actions、GitLab CI 等外部 CI 的构建状态与跳转外链（不在 Console 重画第三方引擎 DAG）；② 面向没有公网 Kubernetes 集群的小团队交付场景，通过受控任务结合 SSH / Docker Compose 或 Terraform 部署到普通服务器与云资源；③ 接入 Flux CD，或把多个原子应用按「1 个 Plateau Application = 1 个 OAM Component」渲染导出给用户自部署的 KubeVela（供复杂编排与云应用商店复用，不把 KubeVela 或 Cluster Gateway 设为平台必装依赖）。
- [ ] **后续评估：按仓库启用 PaC [`status_checks.mode: per_pipelinerun`](https://github.com/tektoncd/pipelines-as-code/blob/v0.55.0/docs/content/docs/guides/repository-crd/status-checks.md)**。目前保持关闭。验证 Monorepo 的 PR 检查体验，尤其是 Forgejo 将跳过上报为 `success`（描述为 `Skipped`）时对必需检查的影响。Console 仍只展示真实执行记录。
- **尚待决策**：是否允许从 Console 发起生产晋级和回退。首期按 Git 配置评审、合并和回退验收，不把控制台生产写入口设为必需，也不允许绕过 Git 改写同一工作负载。

## 可复用的后续场景

[应用商店模板](https://docs.kubesphere.com.cn/v4.2.1/11-use-extensions/05-app-store/02-app-management/01-app-templates/)可复用环境和发布记录，遇到单写卷再评估停机升级与备份。参考 [CNB Dev Container](https://cnb.cool/examples/ecosystem/devcontainer)，未来从应用分支启动个人工作区，独立处理预览、闲置回收和未提交内容恢复。团队项目管理和 CMDB 的优先级由[平台路线图](../PlateauRoadMap/prd.md#产品顺序)维护。
