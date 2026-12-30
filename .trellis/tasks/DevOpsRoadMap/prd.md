# DevOpsRoadMap

[PlateauRoadMap](../PlateauRoadMap/prd.md) · [DevOps 技术与页面设计](design.md) · [DevOps 控制面规范](../../spec/devops/index.md) · [Console 前端规范](../../spec/console/frontend.md)

首期以企业单体 HTTP 应用为例，数据库、会话和文件存储外置。让开发者从一次提交查到执行过程、制品和实际运行版本，能回答「哪些条件会触发构建」「哪一步失败」「旧版本是否仍在服务」。

## 交付顺序

**基础设施、CI 主线与项目环境隔离（D0–D5）已全部验收归档**，工程契约已沉淀至 [`spec/devops`](../../spec/devops/index.md) 与各归档子任务；当前按 **`D6` → `D7`** 两步推进 **部署诊断** 与 **端到端追踪**。

| 阶段 | 前置 | 范围与归档索引 | 完成标准 |
| --- | --- | --- | --- |
| D0–D5 基础设施、CI 与项目环境隔离（已完成） | Tilt 环境 | [D0 基础设施](../archive/2026-12/12-18-devops-infra/prd.md)（[样本](../archive/2026-12/12-18-devops-infra/evidence.md)）· [D1 应用与仓库授权](../archive/2026-12/12-23-devops-app-repo-auth/prd.md) · [D2 源码与流水线](../archive/2026-12/12-24-devops-source-pipelines/prd.md) · [D3 执行详情与日志](../archive/2026-12/12-25-devops-run-detail-logs/prd.md) · [D4 制品关联](../archive/2026-12/12-26-devops-artifacts/prd.md) · [D5 项目环境与租户隔离](../archive/2026-12/12-28-devops-environments/prd.md) · [命名空间与归属重构](../archive/2026-12/12-29-plateau-k8s-namespaces/prd.md) | 已完成三套 Operator 编排、`Application`/`RepoConn`/`Env` 调谐、Zot `/v2/token` OpenFGA 换票、原生 `.tekton/` 发现、阶段依赖图与实时/S3 归档日志、不可变 Digest 制品关联、项目级自定义环境与 `pdo-*` / `pdoi-*` / `pdod-*` 分职责命名空间隔离、远端 Cluster Secret 投影及 Identity 配置驱动 `group_mappings` + Argo CD `AppProject` 细粒度角色隔离 |
| D6 部署详情与工作负载运行诊断 | D5 | 从「项目 → 环境」与「应用 → 部署」双入口查看同一份部署详情、Argo CD 同步状态与发布历史，以及目标集群 `Deployment` 与 `Knative Service` 四段运行诊断、访问 URL、失败原因与运行日志入口 | 明确区分配置已同步、新版本已就绪和流量已切换；仅用部署仓和外部镜像的应用同样完整可用；Argo CD 部署的 Knative `Service` 自动获得平台泛域名 HTTPS 访问地址，与 `CloudRun` 业务 API 零耦合 |
| D7 端到端追踪 | D4、D6 | 在应用概览、制品与环境之间打通双向追踪：按环境反查运行镜像 Digest、CI 构建记录与源码提交，从制品查看当前在用环境 | 同一镜像从测试晋级生产全程可追溯；演练「新版本端口错误但旧版本仍在线」和 Git 回退恢复；外部 CI 仅展示可证实关联，无权限时不可借关联读取跨项目数据 |

## 首期产品验收（P0）

`D7` 是首期产品的整体验收点。

- **入口**：项目侧栏提供「应用」「流水线」「制品」「环境」，底部「设置」管理仓库连接；进入应用后切换为应用侧栏，按已启用能力展示「持续集成」「持续部署」，不展示未交付功能。见[导航设计](design.md#console-导航与流水线模板)。
- **最少配置**：沿用已归档的[原生 `.tekton/` 起步模板](../archive/2026-12/12-26-devops-artifacts/prd.md)与标准 GitOps 清单，不发明自有流水线语法；已有外部 Actions 的团队可仅接入镜像与部署仓库。
- **交付核验**：使用[跨组件版本追踪规则](design.md#跨组件版本追踪)核实线上实际版本，通过 Git 提交或评审触发 Argo CD 同步发布。

## 后续优先级与待决事项

- **P1 常用操作**：CI 手动运行、取消、重跑；从流水线页「模板」按钮使用内置和自建模板；在 Console 提供不绕过 Git 的镜像发布/环境晋级/回滚辅助（通过 `GitProvider` 代提部署仓 Commit 或 PR）、手动触发 Argo CD 同步及可选的环境默认部署仓路径预设。
- **P2 扩展体验**：在流水线内提供「组件」入口（分「社区」与「自制」，见[模板与组件设计](design.md#流水线模板与组件)）；面向后续托管 SaaS 不对外暴露 `argocd.*` 的形态，在 `app/devops` API 与 OpenFGA 授权之上渐进内建 Console 原生的受管资源拓扑与 Manifest Diff 抽屉（替代外跳 Argo CD 原生界面，不使用 `<iframe>` 嵌套）；扩展第三方 Git OAuth 与自配置 GitHub App / GitLab OAuth App；主线稳定后再评估 Tekton Chains 供应链签名、可视化配置编辑、审批设计器与效能分析。
- **多通道扩展候选（主线闭环后按需推进）**：① 接入 GitHub Actions、GitLab CI 等外部 CI 的构建状态与跳转外链（不在 Console 重画第三方引擎 DAG）；② 面向没有公网 Kubernetes 集群的小团队交付场景，通过受控任务结合 SSH / Docker Compose 或 Terraform 部署到普通服务器与云资源（同时保留 `app/devops` 自身公开 gRPC / OpenAPI 作为外部 Terraform Provider 数据源的能力）；③ 接入 Flux CD，或把多个原子应用按「1 个 Plateau Application = 1 个 OAM Component」渲染导出给用户自部署的 KubeVela（供复杂编排与云应用商店复用，不把 KubeVela 或 Cluster Gateway 设为平台必装依赖）。
- [ ] **P1 待办：通用 GitOps 应用公网 HTTPS 入口与域名防抢占**（[调研与约束](../archive/2026-12/12-29-plateau-k8s-namespaces/research/deferred.md#原-r5通用应用-https-入口与域名准入)）。在 `plateau-gateway` 增设独立的 `apps-https`（`*.apps.<domain>`）入口，让部署到 `pdod-*` 环境的常规应用（及后续应用商店实例）可通过在 Git 提交标准 `HTTPRoute` 自助公开 `<自选入口名>-<10位项目环境短码>.apps.<domain>` 访问地址，并配套主机名归属准入校验防止跨项目或跨环境抢占域名。
- [ ] **P2 待办：CI/CD 受管凭据最小权限与镜像动作独立授权**（[调研与约束](../archive/2026-12/12-29-plateau-k8s-namespaces/research/deferred.md#原-r7cicd-凭据与权限)）。面向外部 PR 构建与后续多租户托管 SaaS，把 OCI 镜像 `pull` / `push` / `delete` 拆为独立授权并收紧受管账号范围：PR 检查只读源码，受信 CI 发布可推拉镜像但默认不可删除，CD 运行环境仅获只读拉取能力，不继承镜像写删、Git 凭据或其他云产品权限。
- [ ] **后续评估：按仓库启用 PaC [`status_checks.mode: per_pipelinerun`](https://github.com/tektoncd/pipelines-as-code/blob/v0.55.0/docs/content/docs/guides/repository-crd/status-checks.md)**。目前保持关闭，后续验证 Monorepo PR 必需检查在 Forgejo 上报 `Skipped` 时的交互影响。

## 可复用的后续场景

[应用商店模板](https://docs.kubesphere.com.cn/v4.2.1/11-use-extensions/05-app-store/02-app-management/01-app-templates/)可复用环境与发布记录。参考 [CNB Dev Container](https://cnb.cool/examples/ecosystem/devcontainer)，未来可从应用分支启动个人工作区（与 CD 稳定环境分开管理）。团队项目管理和 CMDB 的优先级由[平台路线图](../PlateauRoadMap/prd.md#产品顺序)维护。
