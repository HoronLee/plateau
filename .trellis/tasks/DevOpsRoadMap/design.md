# DevOps 技术选型与产品设计

[DevOpsRoadMap](prd.md) · [平台共用架构](../PlateauRoadMap/design.md) · [基础设施实施归档](../archive/2026-12/12-18-devops-infra/implement.md) · [D0 脱敏证据样本](../archive/2026-12/12-18-devops-infra/evidence.md) · [CloudRun 冻结参考](../12-13-cloudrun-roadmap/prd.md)

**先让开发者看清一次交付，再提供编辑和操作入口。** 首期以项目内的 Application 为中心，串联 Git 提交、Tekton 执行、Zot 制品、Argo CD 发布和实际运行版本。配置、执行和权限规则由各组件按原生契约维护。交付顺序见[基础设施归档](../archive/2026-12/12-18-devops-infra/prd.md)和[首期产品验收](prd.md#首期产品验收p0)。

### 薄业务层定位与组件分工

为避免重蹈重型云原生平台“黑盒套壳、重复造 UI、维护失控”的覆辙，Plateau DevOps 业务层严格限制在原生组件缺失的三项跨系统能力上：

1. **原生界面优先，重点补齐 CI 可视化（类 Blue Ocean 视图）**：Forgejo、Zot、Argo CD 均具备成熟的原生 Web UI 与完整的 Identity OIDC 登录及细粒度权限模型，代码评审、镜像仓库治理、复杂资源树与 Manifest Diff 直接单点跳转原生界面，Console 不重复封装。唯独 Tekton Dashboard 既无多租户认证授权，也不读取 Tekton Results 归档至 S3 的历史日志，因此 Console 重点承接类似 Jenkins Blue Ocean / GitHub Actions 的清爽横向阶段依赖图（DAG）、点击节点查看实时/历史 Step 终端输出、跳过状态与失败高亮定位。待 Console 执行详情页就绪后，可直接通过 PaC 官方 `ConfigMap/pipelines-as-code` 内置的 `custom-console-name` 与 `custom-console-url-pr-details` / `custom-console-url-pr-steplog` 模板，将 Forgejo 提交与 PR 状态点直接跳回 Console 对应执行页。
2. **现阶段的数据归属**：D1、D2 中 `Application` 和 `RepoConn` 由管理集群项目命名空间内的 CR 维护，凭据写入受管 Secret。`metadata.uid` 对应 `uid`，`metadata.resourceVersion` 对应 `etag`。Git 保存定义；通过 OpenFGA 项目鉴权后，DevOps 按 UID 合并实时 Tekton 记录与 Results 归档。当前服务无需自建表；新的业务数据是否使用数据库按其生命周期、事务和查询需求选择，不因服务副本无状态而排除 PostgreSQL。
3. **事件驱动的幂等装配控制器（不介入日常构建与发布调度）**：`Application` Reconciler 基于 `controller-runtime` Watch 事件唤醒与水平触发，平时零空转，仅负责把跨组件的命名空间、仓库绑定、项目级凭据和 `AppProject` 隔离规则幂等配齐并回写 `status.conditions`；一旦关联建立，日常每次代码提交触发构建由 PaC + Tekton 自行驱动，每次部署清单变更触发同步由 Argo CD 自行驱动。

## 应用与资源归属

首期按一个 `devops` 微服务和一个独立的 Controller Manager 规划，复用 Identity、ResourceManager、OpenFGA、Audit 和 Console。服务提供应用与环境管理、上游资源查询、日志订阅和跨组件追踪。Manager 只调谐声明的关联。基础设施任务先交付类型、Manager 和探针，跨系统调谐随业务服务另行开发。

遵循[平台共用原则](../PlateauRoadMap/prd.md#平台共用原则)。只接入 CI 时无需填写部署仓库和环境，只接入 CD 时无需填写构建配置。已有原生配置可以直接使用。用户按权限查看原始配置和执行结果，区分上游默认值、平台明确设置的值和用户覆盖。首期通过 Git 编辑原生 YAML，后续模板编辑先预览 Git 差异。

Plateau Application 的资源名为 `projects/{project}/applications/{application}`，显式仓库连接的资源名为 `projects/{project}/repoConns/{repo_conn}`。两者均作为 `devops.plateau.dev/v1alpha1` 命名空间级 CR 存放在管理集群对应项目的 `pcp-*` 命名空间内，地域放在环境的部署目标中。一个应用可以交付到多个集群，多个应用可以直接引用同一个 `RepoConn`。项目归属取自受管 Namespace 与 ResourceManager 的映射，用户不能通过任意填写集群或 Namespace 获取权限。

**原子化应用粒度与外部编排解耦**。一个 Plateau `Application` 固定代表一个独立构建、独立版本、独立部署与回滚的原子服务单元，不在 `Application` 内部嵌套 `components[]` 子层级。同一业务系统的多个微服务直接作为同一 `Project` 下的多个 `Application` 管理，后续按需通过轻量标签或分组属性归类。首期内置 Argo CD 完成 Kubernetes 交付，不引入 KubeVela、`Cluster Gateway` 或 `Topology Policy` 作为平台内置依赖，多集群继续在自研 `infra/k8s` 上渐进解耦产品地域（`Location`）与物理集群。未来云应用商店或对接自部署 KubeVela 时，由上层组合多个原子 `Application` 渲染 OAM（1 个 Plateau `Application` 对应 1 个 OAM `Component`）；面向无 Kubernetes 集群的普通服务器与云资源交付，后续直接在受控任务中通过 SSH / Docker Compose 或 Terraform Provider 扩展，未落地前遵循 YAGNI 不预留空壳类型字段。

**资源建模与新增 CRD 判据**。生命周期与父资源同生共死、不被其他资源共享的配置仅作为现有 CR 的子字段；只有同时满足「拥有独立生命周期且被多处共享引用（需 `Finalizer` 引用保护）」与「需要 Kubernetes Controller 持续 Watch 并调谐派生集群资源」两个条件时才新建独立 CRD；跨项目高频复杂检索、审批单据与统计流水使用 PostgreSQL。

| Application 草案 | 表达的关系 | 实际配置或状态的维护方 |
| --- | --- | --- |
| `spec.source` | 引用的同项目 `RepoConn`（或公开仓直填 URL）与工作子目录 `contextDir` | `RepoConn` 统一将内建 Forgejo 简写展开为规范化完整 URL 并持有同命名空间 K8s Secret 引用，供 Monorepo 多应用直接下拉复用 |
| `spec.build` | 可选的仓库内流水线关联 | PaC 为具体事件读取的 `.tekton/` 文件决定任务和触发规则。首期提供可复用的原生示例 |
| `spec.artifact` | OCI 仓库引用和项目内镜像路径 | Zot 保存制品，构建结果记录镜像摘要。[缓存路径](../archive/2026-12/12-18-devops-infra/design.md#zot-构建缓存)由内置构建 Task 派生，应用无需单独登记缓存仓库 |
| `spec.delivery.targets[]` | 每个 `DeliveryTarget` 关联一个环境、部署仓 `RepoConn`、Git 引用、清单路径与同步选项 | Controller 关联或创建各目标的 Argo CD `Application`，受项目级 `AppProject` 约束 |
| `status` | 已处理代次、条件、最近构建引用、各目标同步与健康摘要 | 完整执行记录和资源状态向相应组件查询 |

Controller 维护上述跨系统关系。Plateau 的 CR 与 `argoproj.io/Application` 分属不同 API 组，后者表示一份清单到一个目标的同步关系。Git 保存运行参数和部署期望，避免数据库再存一份可单独编辑的 Spec。导入已有连接或应用时记录其所有者，解绑应用时保留共享仓库、镜像和外部资源。删除是否影响线上工作负载需要明确提示并单独授权。

**调谐职责**。按应用关联现有仓库和凭据，按项目与仓库复用 PaC Repository，按环境解析交付目标、校验授权并关联或创建 `argoproj.io/Application`。控制器只维护明确委托给平台的关系；不重放 Git 事件、不复刻合并规则、不代替 Argo CD 持续同步。共享资源的管理权与某个应用对它的使用权分开处理。

### 项目环境与部署目标（D5）

- **环境**是可先于应用创建、可独立存在的项目资源 `projects/{project}/environments/{environment}`，维护用途、部署位置和共享策略。多个应用可以使用同一环境，一个应用也可以发布到多个环境。环境不是全局筛选器，不改变源码、构建和制品的查询范围。
- **部署目标**是应用与环境的关联，当前内嵌于 `Application.spec.delivery.targets[]`，不单设 `DeliveryTarget` CRD。环境管理共享配置，应用维护部署仓、Git 引用、清单路径与同步选项。同一应用在同一环境只关联一次。解绑只移除该目标，不删除共享环境；环境仍被引用时禁止删除。
- **查看部署**：从应用看各环境，从环境看各应用。两个入口都按项目、应用和环境定位同一份部署详情和发布历史，沿用 Git、Argo CD 与实际工作负载的状态，不为每次发布复制一份平台 CR。
- **存储决策留到 D5**：现有目标聚合无法保留空环境。独立管理环境时，按共享配置的调谐需求、应用关联与引用保护的事务要求、列表查询方式评估 CRD、PostgreSQL / Ent 或两者分工，避免同一字段存在两处可编辑来源。迁移前检查同名目标的地域和策略冲突，不按名称强行合并或改变现有部署目的地。

### 控制器工程与清单生成

确定复用[根 Go 模块](../../../go.mod#L1-L3) `github.com/HoronLee/plateau`，`controller/` 下不建 `go.mod`。采用 [Kubebuilder 多组布局](https://book.kubebuilder.io/migration/multi-group)，`controller/api/devops/v1alpha1` 放可导入的 Application 类型，`controller/internal/controller/devops` 放调谐器，`controller/cmd` 注册并启动独立 Manager。DevOps 服务直接导入 `github.com/HoronLee/plateau/controller/api/devops/v1alpha1`。独立发布 API 和隔离传递依赖才是[子模块布局](https://book.kubebuilder.io/reference/submodule-layouts)的典型使用场景。

**脚手架扩展与日常生成**。通过 [`just/controller.just`](../../../just/controller.just) 在 `controller/` 原地调用 Kubebuilder（`just controller::create-api` / `create-webhook`），自动保留 Ginkgo/Gomega `envtest` 测试套件、修正外部 CRD 路径并清理临时 `controller/config/`。日常通过 `just controller::generate` 与 `just controller::manifests` 生成 DeepCopy 及 `deploy/k8s/controller/` 下的 CRD、RBAC 清单，通过 `just controller::test` 运行 `envtest` 套件。

```sh
just controller::version
just controller::generate
just controller::manifests
just controller::test
```

运行时使用 `controller-runtime` 的 Manager 和 Reconciler。按需关联 PaC Repository、按交付目标维护 Argo CD Application，通过 `/status` 回写 `observedGeneration` 和 `conditions`。同一输入重复调谐不重复创建资源或触发构建。验证删除一个应用后同仓的其他应用仍能构建，导入的 Argo CD 应用仍然存在。跨 Namespace 或跨集群关联通过显式引用管理。

## 运行依赖清单

下表列的是平台安装与运行依赖。实施时通过项目 `deploy/k8s/` 和 `Tiltfile` 编排本地 Kubernetes 环境，按模块启用。各服务只在实际调用组件 API 时引入对应 SDK。安装基础设施和控制面所需的镜像继续从独立运维仓获取，避免集群冷启动依赖业务 Zot、Identity 或 Forgejo。

| 组件 | 启用场景 | 交付责任 |
| --- | --- | --- |
| [Forgejo](https://forgejo.org/docs/latest/) | 内建 Git 默认启用，允许接入已有企业 Git | 仓库、PR、分支保护、评审和 Git 访问。初始化数据库、持久卷、域名、证书和登录源 |
| [Knative Operator](https://knative.dev/docs/install/operator/knative-with-operators/) | HTTP 运行时 | 管理 Serving 和 `net-gateway-api`，保留平台的内外 Gateway 与证书 |
| [Zot](https://zotregistry.dev/general/architecture/) | 内建 OCI 仓库 | 存储、TLS、项目路径授权、推拉凭据和留存策略。已有企业 OCI 仓库可通过引用接入 |
| [Tekton Operator](https://tekton.dev/docs/operator/install/) | 自建 CI | 管理选定的 Tekton 组件和升级。Kustomize 维护 Operator 安装清单与配置 CR |
| [Tekton Pipelines](https://tekton.dev/docs/pipelines/) 与 [Pipelines-as-Code](https://tekton.dev/docs/pipelines-as-code/) | 自建 CI | 安装控制器与 CRD，按项目配置构建身份、工作空间及 Git 事件入口 |
| [BuildKit](https://github.com/moby/buildkit) | 构建容器镜像时 | 默认 Daemonless，优先 Rootless。`just dev` 必要时可显式选择 Rootful。内置受信构建 Task 默认按项目和应用复用 [Zot 构建缓存](../archive/2026-12/12-18-devops-infra/design.md#zot-构建缓存)，无需开发者填写缓存参数或额外分配 PVC |
| [Tekton Results](https://tekton.dev/docs/results/) | CI 历史与日志 | Watcher 和 API 归档执行记录至 PostgreSQL，原生 S3 日志后端复用 RustFS |
| [Tekton Pruner](https://tekton.dev/docs/operator/tektonpruner/) | Run 清理 | 由运维配置事件驱动的 Pruner，DevOps 服务仅查询运行与历史记录 |
| [Argo CD Operator](https://argocd-operator.readthedocs.io/en/latest/install/manual/) | GitOps CD | 用 `ArgoCD` CR 安装和维护控制面。Argo CD 通过 `AppProject` 限制仓库和目标，通过 `Application` 同步资源，可独立于 Tekton 使用 |
| [Tekton Dashboard](https://tekton.dev/docs/dashboard/) | 开发环境随 Tekton 默认开启 | 沿用 [RustFS、OpenObserve 的 Tilt 本机端口转发](../../../Tiltfile#L284-L295)，不挂用户网关，不进入项目导航或角色授权 |

### Tekton 组件取舍

- **安装**。按稳定版本的 Kubernetes 安装清单核对自带的 `TektonConfig` 和 profile。优先从 `lite` 开始，选配 [Dashboard](https://tekton.dev/docs/operator/tektondashboard/)、[Results](https://tekton.dev/docs/operator/tektonresult/) 和 Pruner。检查实际安装的资源和就绪状态，避免默认安装包带入暂缓的组件。PaC 是依赖 Pipelines 的独立 Git 事件组件，普通 Kubernetes 按[上游安装文档](https://pipelinesascode.com/docs/installation/kubernetes/)另行部署。Git 以外的事件源按需评估 [Triggers](https://tekton.dev/docs/triggers/)。
- **清理**。归档回查验收通过后，启用 `TektonConfig.spec.tektonpruner`，关闭旧的定时任务式 `spec.pruner`。两者互斥。按保留条数或时长删除已结束的 PipelineRun、TaskRun。任一阈值满足即可触发清理，需验证突发构建时的归档结果。避免同时启用 Results Watcher 的定时删除。PostgreSQL 记录和 RustFS 日志对象另设留存策略。
- **供应链**。主流程的构建、发布和诊断功能交付后，再引入 [Chains](https://tekton.dev/docs/chains/)，验证制品来源、签名和发布前校验。

### 集群安装和共用地址建议

遵循[平台组件安装与运维选型](../PlateauRoadMap/design.md#集群组件的安装与运维)。先安装 Operator 和 CRD，待接口可用后提交配置 CR，再等待对应组件就绪。Operator 持续维护的子资源只通过其支持的配置调整。

1. 集群内首先使用稳定的 Service DNS。跨 Namespace 使用带命名空间的服务名。后端 Pod 或地址变化时优先让服务发现处理。
2. 同一 Namespace 内复用公共 ConfigMap 的地址键。现有 [Redis 参数](../../../deploy/k8s/apps/configmap-env.yaml#L47-L48)值相同，可让不同环境变量名引用同一个键。跨 Namespace 的 CR 或不同键名通过同一 overlay 的 `replacements` 写到明确的目标字段。各应用的数据库、账号和凭据单独配置，完整 DSN 内嵌的主机名需要显式拆分或渲染。
3. 环境变量方式加载配置的 Pod 需要滚动更新。优先使用带内容哈希的生成配置和可追踪的名称引用。验收改址时各渲染一次本地和生产清单，确认同环境所有使用方均已更新，另一环境保持不变。
4. 对外分发时再评估 [Helm 全局值](https://helm.sh/docs/chart_template_guide/subcharts_and_globals/)。消费模板需显式读取 `.Values.global`。

## 身份、登录与授权

### Forgejo 统一登录

1. 在 [Identity 的客户端清单](../../../app/identity/service/configs/oidc.yaml#L8) 中独立登记 `forgejo` 机密客户端，使用授权码流程及 `openid profile email` 所需的最小授权。密钥与 Admin、Console 分开，按部署环境管理。[Admin 的客户端配置](../../../app/admin/service/configs/oidc_client.yaml)仅供 Admin 自身使用。
2. 约定 Forgejo 外部地址及登录源名称。以 `https://git.plateau.localhost` 和 `plateau` 为例，回调精确登记为 `https://git.plateau.localhost/user/oauth2/plateau/callback`。配套网关与证书允许 Git HTTPS、浏览器登录和回调。Forgejo 作为 OIDC 客户端访问 Identity 的 `/.well-known/openid-configuration`，验证声明的 issuer、签名密钥和令牌端点。集群内 `.localhost` 需配置可达的解析和本地 CA 信任，浏览器能访问不足以验证服务间连通。
3. 在 Forgejo 初始化时用 [Forgejo admin auth](https://forgejo.org/docs/latest/admin/command-line/) 幂等配置登录源。Plateau 内建配置开启 [`[oauth2_client] ENABLE_AUTO_REGISTRATION=true`](https://forgejo.org/docs/latest/admin/config-cheat-sheet/)。验收首次登录自动建号、再次登录复用原账号及同名账号冲突处理。
4. Identity 仅提供统一登录。组织、团队、仓库成员与 Git HTTPS、SSH 认证由各 Git 平台管理。Plateau Project 的成员变更不写入 Forgejo 或外部 Git 平台。项目撤权后验证 Plateau 应用、构建记录和日志访问已撤销，Git 原有授权保持独立。

### 仓库地址与事件接入建议

应用创建时只填仓库地址。`owner/repo` 按安装时配置的内建 Forgejo 基址展开，`owner` 可为用户或组织，`repo` 是仓库名。外部仓库填完整 URL，保留 GitLab 子组路径。保存解析后的 URL，避免修改默认地址时已有应用指向其他仓库。仅在需要区分自建实例、Webhook 类型或私库集成时配置提供商与自动化凭据引用。凭据按连接绑定，禁止随意转发到其他主机。

**仓库连接的渐进式接入层次**：首期夯实通用的 `Host URL + PAT + Webhook Secret` 方案，并在 `D2` 顺手补齐凭 PAT 拉取个人/组织可见仓库下拉点选及保存时自动幂等注册远端 PaC Webhook；后续面向企业自部署、商业版与公网托管形态再叠加第三方 Git OAuth 账号绑定与自配置 GitHub App / GitLab OAuth App（内置页内配置向导），兼顾内网零额外应用注册与公网一键授权体验。

手动构建可以只在 YAML 里给检出任务填写地址。自动 CI 需要在读取 `.tekton/` 前通过 [PaC Repository](https://pipelinesascode.com/docs/guides/repository-crd/) 匹配事件和仓库。流水线直接用 [PaC 注入的 `{{ repo_url }}` 和 `{{ revision }}`](https://pipelinesascode.com/docs/guides/creating-pipelines/) 检出触发提交。仅使用 CD 时配置 Argo CD 的部署仓库即可。

**Forgejo 与 Gitea**。[PaC Repository 规范](https://pipelinesascode.com/docs/api/repository-spec/)将 `gitea` 列为 `forgejo` 的兼容别名，两者共用[事件适配代码](https://github.com/tektoncd/pipelines-as-code/blob/main/pkg/provider/gitea/detect.go)。[Forgejo 适配目前处于技术预览](https://pipelinesascode.com/docs/providers/forgejo/)，仅更换 Git 服务无法取得另一套稳定适配器。保留内建 Forgejo，按固定版本[验收 PR、标签与状态回写](../archive/2026-12/12-18-devops-infra/implement.md#d-tekton-与构建)。

**已有 CI 的接入**。已有 GitHub Actions、[Forgejo Actions](https://forgejo.org/docs/latest/user/actions/overview/) 或 [Gitea Actions](https://docs.gitea.com/usage/actions/overview/) 时可保留原执行器和工作流。最少只需提供目标集群可拉取的镜像摘要与适用的部署目标；需要持续发布时，由原工作流或发布人更新 Git 部署清单。无需再跑 Tekton，不为接入强制导入执行历史。若 Runner 已直接部署某个资源，不让 Argo CD 同时改写同一配置。首期不新增第二套内建 CI 执行器。

**为何保留 Tekton**。Git 平台与 CI 引擎分别选型。参考 [Forgejo Actions](https://forgejo.org/docs/latest/user/actions/quick-start/) 的工作流列表、单次执行和步骤日志交互。即使 [Gitea Runner 已支持按作业创建 Pod](https://docs.gitea.com/runner/installation/kubernetes/)，也不为更换执行器而迁移 Git。选择 Tekton 是为了通过 Kubernetes 原生资源调谐、复用同一执行模型和 Results 历史查询，并允许团队更换 Git 平台。Forgejo 与 Gitea Runner 均不作为平台启动依赖。

### 开发者与机器身份

沿用[平台三类主体](../PlateauRoadMap/design.md#2-三主体正交身份openfga-状态排除与-aip-多段资源名鉴权)。自然人使用 Identity 登录，自动化调用 Plateau API 时可使用项目 `service_account`。平台微服务间调用使用 `service`。DevOps 先检查项目权限及资源归属，再用受限的下游凭据执行操作。审计记录发起人、项目、操作和运行标识。

- **Tekton**。CI 独立于应用运行空间。Kubernetes ServiceAccount 按构建权限划分，PR 验证任务拿不到生产部署、仓库管理或制品推送凭据。受信任构建仅能写本项目的镜像路径。限制用户流水线可选择的 ServiceAccount、Secret、工作空间与特权执行能力，避免任意修改 `.tekton/` 后获得更高权限。
- **Argo CD**。可接[已有 OIDC 身份源](https://argo-cd.readthedocs.io/en/stable/operator-manual/user-management/)，用 [RBAC](https://argo-cd.readthedocs.io/en/stable/operator-manual/rbac/) 与 `AppProject` 限制仓库、集群、Namespace 和资源种类。当前 `defaultPolicy` 置空（仅本地管理员绑定全局 `role:admin`，普通成员默认无越权可见性但也尚未映射项目角色），D5 在调谐项目级 `AppProject/pcp-<16位>` 时一并同步 `spec.roles` 与目标集群地址，使项目成员登录 Argo CD 原生界面仅看到所属项目的应用。同步控制器使用受限集群凭据。生产审批、同步与读取日志分别授权，限制部署到管理 Namespace。
- **Zot**。采用标准 [Docker Registry v2 / OCI Distribution Token 换票协议](https://distribution.github.io/distribution/spec/auth/token/)（Zot `http.auth.bearer`：`realm` + `service` + 验签公钥 `cert`，与 `openid` 原生 UI 登录共存）。Zot 自身 `ConfigMap/zot-config` 保持永久静态，不维护动态 `htpasswd` 或按项目追加 `accessControl` 规则。构建推送与工作负载拉取直接复用项目级 `service_account` 凭据（`client_id:client_secret`），由平台 `/v2/token` 换票端点校验身份并实时查询 OpenFGA（`project#can_edit` 签发 `pull,push`，`project#can_view` 仅签发 `pull`）后签发带 `access` 列表的短期 Bearer JWT；自动继承 `resourcemanager.fga` 对软删项目读写拦截与冻结组织写拦截，验证禁止跨项目推拉、列举和删除。
- **操作入口**。自部署环境下开发者和项目管理员均可使用 Forgejo、Argo CD 和 Zot 原生 Web UI，操作范围由各系统实际授权决定。开发期与 DevOps Console 同时开启，对照同一应用的镜像摘要、同步结果和健康状态。[Tekton Dashboard](https://tekton.dev/docs/dashboard/install/) 缺少内建认证授权，限定本地开发和运维访问，项目管理员也没有产品入口。Console 通过业务 API 查询 CI，无需代理 Dashboard。

### 资源与凭据三级颗粒度

Kubernetes `Secret` 与 `ServiceAccount` 天然作用域为 `Namespace`，而 Plateau 固定采用 `1 (Project, 集群) = 1 pcp-* Namespace`。若在同一项目命名空间内按“应用级”拆分多套镜像仓库 Secret，同命名空间的任意 `.tekton/` 流水线仍可直接挂载兄弟应用的 Secret 名，无法构成真实隔离，反而造成凭据数量随应用数线性膨胀。因此跨组件资源与凭据统一按**粗粒度三级**组织：

| 颗粒度层级 | 包含的受管资源与凭据 | 共享范围与回收时机 |
| --- | --- | --- |
| **1. 项目级（`Project` / `pcp-*` Namespace）** | ① 工作负载 `Namespace/pcp-<16位>`；② 内建 Zot `<project_id>/**`（覆盖业务镜像 `<project_id>/<app>` 与缓存 `<project_id>/buildcache/<app>`）的**单个固定名 `.dockerconfigjson` Secret `plateau-registry`**（由控制器以 `service:controller` 身份调用 ResourceManager 声明式维护该项目 `editor` 级 `devops-registry` 机器账号，经 `/v2/token` 换取短期票据，Secret 误删自动重签自愈）；③ Argo CD `AppProject/pcp-<16位>`（锁定 `destinations` 仅允许该项目关联集群的 `pcp-*` Namespace，汇总该项目已绑定的部署仓 `sourceRepos`）；④ Tekton Results `parent` 与命名空间级 `TektonPruner` 配置 | 项目内所有 `Application` 共享。**删除单个 `Application` 时绝不删除**；项目封禁或删除时通过 OpenFGA 实时拒绝 `/v2/token` 换票实现断权，项目整体销毁时统一回收 |
| **2. 项目内仓库连接级（`RepoConn` / `Project + 规范化 Repo URL`）** | ① 显式 `devops.plateau.dev/v1alpha1` `RepoConn` CR 及同命名空间下的 Git 凭据 K8s Secret（保存最小权限 PAT / Deploy Key / Webhook Secret，API 只回显引用与状态，绝不回显明文）；② CI 侧由控制器派生的 Tekton PaC `Repository` CR（同 Namespace 下同一 `spec.url` 唯一）；③ CD 侧由控制器派生的 Argo CD 仓库只读连接 Secret | 项目下显式录入一次连接后，同项目的 Monorepo 多应用或共用部署仓的多环境可直接下拉选择复用。仍被任一 `Application` 引用时拒绝删除，**引用归零时才允许解绑回收** |
| **3. 应用与环境目标级（`Application` / `Target`）** | ① Plateau `devops.plateau.dev/v1alpha1` `Application` CR（位于项目的 `pcp-*` Namespace，仅记录仓库、目录、制品路径与环境目标关联，不重复抄写项目级 Secret 名）；② 每个 `delivery.targets[i]` 对应的一个 Argo CD `argoproj.io/v1alpha1` `Application` CR（归属该项目级 `AppProject`） | 随单个 `Application` 或单个环境目标的创建、解绑、删除独立生命周期管理（删除应用绑定时默认不级联销毁共享仓库或未显式确认销毁的线上工作负载） |

**Zot `/v2/token` 换票定案要点**：
- **零静态配置膨胀**：Zot `config.json` 固定开启 `http.auth.bearer`（在 `registry-route` 上将 `Exact /v2/token` 转发至 `devops-service:20060`，`realm` 同域名指向 `https://registry.<domain>/v2/token`，免额外证书与 CA 配置；`service: "zot"`，`cert` 挂载换票验签公钥），同时保留 `openid` + `adminPolicy` 供管理员登录 Zot 原生 Web UI 巡检对照；无论平台承载 10 个还是 10 万个租户项目，均无需动态改写 `zot-config` 或 `htpasswd`。
- **兼容标准客户端与瞬时撤权**：`buildctl`、`kubelet`（`imagePullSecrets`）与开发者本地 `docker login` 均遵循 OCI Distribution 标准 `401 Bearer` 挑战流程，携带长效 Basic 凭据自动向 `realm` 换取短期（如 5 分钟）签名 JWT；无需在节点宿主机安装额外 Kubelet Credential Provider 插件即可支持 Knative 缩零数日后的唤醒拉取，且项目删除、组织冻结或吊销 `service_account` 后下次换票立即被 OpenFGA 拒绝。
- **显式仓库连接（`RepoConn`）定案要点**：项目下提供独立的「仓库连接」管理，用户输入仓库 URL（内建 Forgejo 支持 `owner/repo` 简写展开为规范化完整 URL）与最小权限 PAT / Deploy Key，`app/devops` 直接将敏感凭据写入该项目 `pcp-*` 命名空间的受管 K8s Secret 并在 `RepoConn` CR 中仅记录 Secret 引用；新建或编辑同项目的 `Application` 时可直接下拉选择已有 `RepoConn` 并填写各自子目录。

## Console 导航与流水线模板

沿用[项目模块注册表](../../../app/console/web/src/modules/registry.ts#L41-L76)与[可折叠的模块侧栏](../../../app/console/web/src/components/shell/console-navigation.tsx#L172-L226)。全局产品菜单默认收起，项目概览保持无常驻侧栏。DevOps 成为一级入口，Cloud Run 归入「计算」分组，保留服务、作业、工作器池各自的模块导航。

DevOps 以项目为入口，选中应用后用应用导航替换项目侧栏，不叠加第二个常驻侧栏。桌面记住折叠选择，窄屏沿用模块下拉。只显示已交付且当前应用可用的功能；中文分组不附英文缩写。

| 所在位置 | 入口 | 行为 |
| --- | --- | --- |
| 项目 | 应用、执行记录、制品（D4）、环境（D5）、底部「设置」 | 应用是默认页。执行记录跨应用查看构建流，制品跨应用展示各仓库最新版本，点击具体行进入对应应用；设置集中维护仓库连接、凭据、Webhook 和引用关系 |
| 应用 | 全部应用、应用切换器、概览、应用设置 | 按名称或 ID 搜索并查看最近访问；切换时保留可用的功能页，不能使用时回概览。不携带其他应用的流水线、分支或表单草稿 |
| 应用 · 持续集成 | 流水线、制品（D4） | 默认查看本应用执行历史；用下拉筛选流水线，按需打开定义和 YAML。制品按镜像摘要关联使用环境 |
| 应用 · 持续部署 | 部署 | D2 查看已有部署目标和 Argo CD 链接；D5 进入部署详情查看发布历史和运行诊断，不另设发布历史菜单 |

### 首期执行可视化

| 页面 | 首期展示与操作 | 复用与约束 |
| --- | --- | --- |
| 应用与概览 | 搜索应用、查看最近构建、仓库目录、环境和制品，进入应用设置修改或解绑。独立创建页支持从 Git 导入或使用已有镜像，在当前流程复用或新建仓库连接 | 不要求先离开页面配置仓库。连接成功后回填发起操作的字段并保留草稿。可按权限跳转 Forgejo、Zot、Argo CD；项目成员无 Tekton Dashboard 入口 |
| 应用流水线 | 执行历史优先。分支、流水线、状态可筛选；「查看定义」展示解析错误数量、仓库、Git 引用、路径、触发条件和原始 YAML。复杂 CEL 保留原文 | 以应用路由确定查询范围，不重复选择应用。区分当前分支定义与当时的执行快照，不从最新文件推断历史拓扑 |
| 项目执行记录 | 跨应用查看事件、触发人、开始时间、耗时与结果，可按应用、分支、状态筛选 | 仅查询实际运行，不读取仓库定义。重跑独立展示；D3 执行详情按项目与运行 UID 定位，不强制归属单个应用 |
| 执行详情（D3） | 应用内最近构建与流水线页进入 `/projects/$projectId/devops/applications/$applicationId/pipelines/$uid`；Forgejo 回跳先落入 `/projects/$projectId/devops/runs/$pr`，解析出唯一归属应用后自动 `replace` 至对应应用详情路由以展示完整应用菜单，跨应用记录或未绑定应用留在 `/projects/$projectId/devops/runs/$uid`。提交号仍跳 Git。采用上下融合布局（顶部只读横向依赖图 + 下方选中任务可折叠步骤终端，工具栏以单个上下双箭头按钮切换展开/收起全部步骤）；支持 `task`、`step` 深链接，失败时默认定位失败步骤与日志 | 以该次执行的快照和实际状态为准，快照缺失时回退任务列表；支持实时跟随、历史回看、搜索和复制。不新增侧栏入口，不实现 DAG 编辑器 |
| 制品 | 项目级按仓库汇总各应用最新制品；应用级按不可变 Digest 横向展示标签、架构、大小、推送时间、关联构建、源码提交与使用环境（D6），可复制带摘要的拉取地址、跳转 Zot | 只列应用制品，过滤构建缓存；镜像扫描、存储策略及仓库治理留在原生 UI |
| 环境与部署 | 创建或关联目标环境，展示目标集群、清单路径、同步策略、期望版本、实际版本及访问地址。发布历史显示配置提交、同步结果、运行诊断和对应时间 | 区分 Git 已合并、Argo CD 已同步、工作负载已就绪、实际流量已切换。完整资源树、Manifest Diff 和深度运维跳转 Argo CD |

**没有执行记录时**，显示「未发现对应的执行记录」。分支或路径过滤是正常行为，不生成模拟运行，也不根据仓库事件推断原因。仓库连接状态在仓库连接页查看，YAML 解析错误标在对应定义上。

**后续操作与待决项**。手动执行、取消、重跑和模板参数配置排在执行可视化之后。生产晋级与回滚先沿用 Git 评审和回退。Console 是否提供代提交入口仍待确认。详见[产品优先级](prd.md#后续优先级与待决事项)。

参考 [CNB 构建流程](https://docs.cnb.cool/zh/build/quick-start.html)和[实际示例](https://cnb.cool/examples/showcase)，从应用可直达源码、分支、构建和制品。代码与 PR 跳转 Git 平台，构建使用 Tekton 原生语法。以后从分支启动的[云端开发工作区](https://docs.cnb.cool/zh/workspaces/workspace-vs-build.html)与 CD 中稳定的测试、预发布、生产环境分开管理。

**CNB 的部署目标**。公开示例展示了多种流水线交付方式，目标取决于任务、凭据和网络可达性。容器可交给 [TKE](https://cnb.cool/examples/ecosystem/deploy-to-tke-demo)、[其他 Kubernetes 集群](https://cnb.cool/looc/helm-example)或[云托管 CloudBase Run](https://cnb.cool/examples/ecosystem/cloudbase-run-demo)。主机部署可使用 [CVM](https://cnb.cool/examples/ecosystem/react-docker)、[SSH](https://cnb.cool/examples/ecosystem/springboot-maven-ssh) 和 [JumpServer 后的内网主机](https://cnb.cool/examples/ecosystem/springboot-maven-docker-jumpserver)。静态站点可发布到 [COS](https://cnb.cool/examples/ecosystem/hexo-cos-demo)、[EdgeOne Pages](https://cnb.cool/arsrna/next-cnb-eo-demo) 或 [CloudBase Hosting](https://cnb.cool/examples/ecosystem/cloudbase-host-demo)。镜像推送属于制品发布。Plateau 首期交付目标仍为 Argo CD 管理的 Kubernetes 集群。

### 首期直接使用原生 Tekton 配置

不定义 `.plateau.yml`，不维护自有流水线语言或 GitHub Actions 转译器。首期直接使用[原生 PipelineRun 示例](https://pipelinesascode.com/docs/guides/creating-pipelines/)和 `.tekton/` 下的 YAML，便于开发者手写或借助 AI 按上游文档生成。平台负责接入、执行反馈与排障。任意 YAML 的可视化编辑及无损回写不列入[首期验收](prd.md#首期产品验收p0)。

| 仓库现状 | 开发者操作 | 平台负责 |
| --- | --- | --- |
| 有 Dockerfile，尚无 CI | 参考示例提交 `.tekton/` 文件，引用项目的测试和构建命令 | 提供已验证的示例、可用 Task 及参数说明，展示事件匹配、构建结果和制品 |
| 已有 Actions 工作流 | 保留已有 `uses`、密钥和执行器。选择接入既有镜像或部署仓库 | 不覆盖 `.github/workflows/`，不自动创建重复的 CI。只展示可验证的来源与发布状态，外部构建详情可跳转原系统 |
| 已有 `.tekton/` 或需复杂编排 | 直接维护原生 YAML，选择组件和任务依赖 | 识别已有配置并展示执行结果。不能无损编辑的条件只提供源码入口，不以模板覆盖 |

首期先展示运行状态、失败命令、对应日志和原始配置入口。部署失败时区分同步、就绪与流量。后续可视化操作以 Git 差异供用户审查，不覆盖无法无损处理的 YAML。

经常变化的构建命令留在项目脚本、`package.json` 或 `justfile`。可通过 [PaC 共享 Pipeline 引用](https://pipelinesascode.com/docs/guides/pipeline-resolution/remote-pipelines/)复用固定版本。即使改用 [Forgejo Actions](https://forgejo.org/docs/latest/user/actions/github-actions/)，GitHub Actions 的 `uses`、表达式、执行环境与凭据语义也需分别确认兼容性。

### 流水线模板与组件

以下为后续产品设计。首期的原生流水线示例不依赖模板页面、组件市场或互联网目录。

- **流水线 → 模板**。在页面操作区提供「模板」按钮，列出系统内置和用户自建流程。内置模板包含 PR 检查、Go 测试和 Dockerfile 镜像构建。自建模板支持复制内置模板或保存已有流水线，由用户选定 Git 仓库，按提交版本复用。只保存参数与凭据引用，实例化时预览变更并提交到应用仓库，模板升级不会自动改写已合并的流水线。
- **组件 → 社区**。发现可复用的 Task、Pipeline、StepAction。Console 无凭据直连 [Artifact Hub API](https://artifacthub.io/docs/api/)，仅发送主动输入的公开搜索词与类型，避免附带内部项目、仓库或身份信息。
- **组件 → 自制**。企业和项目自有的 Tekton 定义由 Forgejo 或已有 Git 仓库维护，按路径及固定版本引用。私有内容沿用来源仓库的权限，页面按可访问的来源展示。可选的 OCI Bundle 发布到 Zot。
- **企业内部目录**。[Artifact Hub](https://github.com/artifacthub/hub) 提供开源的 Web、API、索引器和 PostgreSQL 数据层，可用[官方 Chart](https://artifacthub.io/packages/helm/artifact-hub/artifact-hub)自部署，开启 `hub.server.allowPrivateRepositories` 后索引私库。按 [Tekton 目录规范](https://artifacthub.io/docs/topics/repositories/tekton-tasks/)组织 HTTPS Git 仓库。官方 [FAQ](https://artifacthub.io/docs/topics/faq/) 明确同一实例内的内容无法按用户限制可见性。只为共享范围一致的企业组件提供可选索引，默认不增加这一部署依赖。源码、版本和 OCI 制品仍由 Git、Zot 保存。
- **浏览器可用范围**。`GET /api/v1/packages/search` 和包路径下的 `/summary` 支持跨域查询。完整详情与指定版本的 GET 路由没有同样的 [CORS 配置](https://github.com/artifacthub/hub/blob/master/internal/handlers/handlers.go#L282-L299)，README、参数与版本列表跳转官方包页面。选定来源和版本后，在模板或 `.tekton/` 中预览引用并提交评审，浏览目录不触发执行。自部署环境无法访问外网时仅社区目录受影响，内置模板、可达的私有模板和已有流水线仍可使用。

## 从提交到上线

对照 [CNB 仓库根目录的 `.cnb.yml`](https://docs.cnb.cool/zh/build/configuration.html)，Plateau 的内置 Git CI 沿用 [PaC 的 `.tekton/` 目录](https://pipelinesascode.com/docs/guides/creating-pipelines/)。Tekton 的 `PipelineRun`、`Pipeline` 和 `Task` 描述执行过程，PaC 的注解和变量匹配 Git 事件、分支和提交。

1. **源码事件**。按项目和仓库复用 PaC Repository。[Forgejo](https://pipelinesascode.com/docs/providers/forgejo/) 等 Git 平台把事件直接发给 PaC，由其验证、匹配分支或路径、创建 `PipelineRun` 和回报检查状态。部署仓库由 Argo CD 轮询，必要时[配置 Webhook](https://argo-cd.readthedocs.io/en/stable/operator-manual/webhook/)加快刷新。
2. **CI**。按仓库规则选择 PR 检查、主分支构建和版本发行。Monorepo 的路径规则涵盖共享代码与构建文件，避免仅回写部署配置时重复构建。Tekton 使用原生任务语法，可复用[版本化任务和流水线](https://pipelinesascode.com/docs/guides/pipeline-resolution/)检出、测试和构建，不能直接执行 GitHub Actions 的 `uses`。
3. **晋级**。Plateau 关联应用与环境，展示可选的镜像摘要、审批状态及发布结果。晋级的实际动作是修改部署清单中的镜像引用。开发者可直接提交 Git 变更，启用自动化时也可由获授权的 Tekton Task 发起变更请求。建议生产配置与源码[分仓管理](https://argo-cd.readthedocs.io/en/stable/user-guide/best_practices/)，同仓也可按目录隔离。生产按团队规则评审，复用测试通过的同一摘要。只推送镜像或创建源码 Tag 不会自动改写清单。
4. **CD**。[Tekton Task](https://tekton.dev/docs/pipelines/tasks/) 可以运行部署命令，适用于按次执行的 SSH、云厂商 CLI 等交付。内置 Kubernetes 交付优先让可信 Task 或发布人修改部署 Git，Argo CD 对比[目标版本](https://argo-cd.readthedocs.io/en/stable/user-guide/tracking_strategies/)与集群状态，按策略手动或[自动同步](https://argo-cd.readthedocs.io/en/stable/user-guide/auto_sync/)。CI 无需持有生产集群管理凭据，部署仓库直接变更时也不依赖 PaC。Knative Serving 管理 HTTP 版本、流量与扩缩容。Deployment、Job 也可作为目标。同一份期望配置只由一个系统维护。
5. **核实上线**。关联源码提交、PipelineRun UID、镜像摘要、部署提交、Argo CD 同步结果和实际运行版本。`Synced` 只说明期望配置与集群一致。结合 [Argo CD 健康检查](https://argo-cd.readthedocs.io/en/stable/operator-manual/health/)、Knative 最新创建和就绪 Revision 及实际流量确认发布结果。旧版本可用与新版本失败可以同时成立。

### PR 检查与发行策略建议

关联 Application 不自动给已有仓库开启 PR 检查。`spec.build` 不复制 `prEnabled`、分支或 Tag 规则。维护者直接提交 `.tekton/` 变更。后续内置模板可默认勾选「PR 检查」并允许取消，提交前展示 Git 差异。已有自定义 CEL 等复杂条件直接展示原文件，避免用一个开关改写整条规则。

| 独立流水线示例 | PaC `on-event` / `on-target-branch` | 任务和权限 |
| --- | --- | --- |
| PR 检查 | `pull_request` / `main`（目标分支） | 检查与测试，回报当前提交的结果。不给制品推送和部署凭据 |
| 主线构建 | `push` / `refs/heads/main` | 验证实际主线提交，可信构建推送镜像并记录摘要 |
| 版本发行（按需） | `push` / `refs/tags/v*` 或 `refs/tags/plateau-utils/v*` | 标签只筛选候选。任务另验来源、同一提交的主线 CI 结果和产品版本，再发行制品或提议晋级。生产部署另看部署配置和同步策略 |

[PaC 的事件匹配](https://pipelinesascode.com/docs/guides/event-matching/)决定选中哪些 `PipelineRun`，多条规则可以同时匹配。谁能触发或批准外部贡献者运行由[仓库信任策略](https://pipelinesascode.com/docs/advanced/policy-authorization/)决定。合并是否强制要求成功由 Git 平台分支保护决定。取消 PR 触发前需检查必需状态项，按路径跳过的流水线不能让必需检查一直等待。可参考本仓 [CI 的路径选择](../../../.github/workflows/ci.yml#L22-L42)、[汇总检查](../../../.github/workflows/ci.yml#L411-L448)与[主线发行校验](../../../.github/workflows/release.yml#L24-L48)。

## 跨组件版本追踪

以「应用 + 环境」定位实际运行资源，再按不可变标识回查。一次提交可触发多条流水线，同一提交可重跑，一份制品也可晋级到多个环境。保留这些关系，不按时间最近、同名、短 SHA 或可移动 Tag 猜测来源。

| 追踪段 | 关联依据 | 缺失时的呈现 |
| --- | --- | --- |
| 源码 → CI | Git 仓库、完整提交 SHA、项目内的执行 Namespace 和 PipelineRun UID | 无运行时显示空态，不推断过滤原因。外部 CI 可只保留原系统链接 |
| CI → 制品 | 关联 TaskRun UID、Step 名、受信构建结果中的镜像仓库和 Digest | 失败构建无制品，不能借用上次成功结果。缓存索引不作为发布制品 |
| 制品 → 交付 | 部署仓库及路径、实际部署提交、目标环境、Argo CD Application 和同步操作。以该提交实际引用的镜像摘要核实 | 只导入外部镜像时从此处开始。配置作者、审批人、同步发起人分别按来源展示，不把自动同步账号当成人工审批人 |
| 交付 → 运行 | 用目标集群、Namespace、工作负载 UID 和对应版本区分资源。Knative 对照期望 Revision、就绪 Revision 与实际流量。Deployment 对照目标镜像、已观察代次和就绪副本 | `Synced` 与新版本可用分开显示；无流量信息不展示百分比，历史记录已清理时明确说明可见范围 |

查询每一段时重新核验项目授权与资源归属。仓库或制品跨应用复用时，仅返回当前调用者可见的目标。保留必要的不可变关联和发布诊断摘要，执行记录、日志正文与声明式配置沿用上游来源。基础设施阶段已[用真实样本验证这些关联](../archive/2026-12/12-18-devops-infra/evidence.md)。

## 状态、日志和历史

Console 按一次发布组织查询。执行引擎负责解释运行结果，平台复用现有工作负载日志查询能力。下表为第一版建议，验收时分别验证运行中、执行结束、Pod 删除、日志过期与项目撤权。

| 用户要看什么 | 首选来源 | 留存和授权要点 |
| --- | --- | --- |
| CI 进度、步骤耗时、失败原因 | Tekton `PipelineRun`、`TaskRun` 的状态和事件 | 已完成记录由 Results Watcher 归档，按项目及 Run UID 查询 [Results API](https://tekton.dev/docs/results/api/)，确认归档后再清理原资源 |
| CI 步骤输出 | 运行中由 TaskRun 定位 Pod 和 Step，跟随 Kubernetes `pods/log`。构建步骤使用 `buildctl build --progress=plain`，保留标准输出与标准错误 | 归档后通过 Results Logs API 从 RustFS 按次回看，包含失败步骤。日志缺失时仍能展示构建结果 |
| CD 发布过程 | Argo CD 同步历史、操作结果、资源差异、健康状态和目标集群事件 | 发布记录保留目标配置提交与结果，事件会过期。Hook Job 输出按对应 Pod 授权读取。Argo CD 控制器自身日志仅供运维 |
| 已采集的应用运行输出 | OTel Collector → ClickHouse → `infra/logging` 历史查询和实时追踪 | 当前覆盖 Knative `user-container`。查询前校验项目和工作负载归属，PCR 资源沿用 PCR 授权。持续订阅期间复核权限 |

### BuildKit 遥测

用户排查 Dockerfile 中哪个 `RUN` 失败、编译器报了什么错，直接看上述构建步骤的[纯文本进度](https://github.com/moby/buildkit/blob/master/cmd/buildctl/build.go#L50-L56)。构建结果用退出状态和镜像摘要判定。日志正文只归档一次，DevOps 不另建 CI 日志采集服务。

[BuildKit 的 OpenTelemetry 接入](https://github.com/moby/buildkit#opentelemetry-support)提供 `buildctl` 与 `buildkitd` 的调用追踪。首期关闭，构建耗时或远程调用问题需要细查时再由 `buildkitd` 将 OTLP traces 发给[平台内部 Collector](../../../deploy/k8s/infra/configs/otel-collector.yaml#L31-L36)。`buildctl` 会把 spans 转发给守护进程。按次与常驻模式沿用相同的用户日志路径，运维追踪单独授权。

### Results 历史与存储

- **PostgreSQL** 保存 [Result、Record 及摘要](https://github.com/tektoncd/results/blob/main/proto/v1alpha2/resources.proto)，包括相关 PipelineRun、TaskRun 的资源数据、状态、时间和注解。使用现有 PostgreSQL 实例的独立数据库，便于清理集群 Run 后查询构建历史。
- **RustFS** 存储步骤日志正文。基于现有 RustFS 选择 Results [原生 S3 存储](https://github.com/tektoncd/results/blob/main/pkg/api/server/v1alpha2/log/s3.go)。上游 [API 配置](https://github.com/tektoncd/results/blob/main/cmd/api/README.md) 默认后端为 File。通过 [TektonResult](https://tekton.dev/docs/operator/tektonresult/) 配置日志 API、S3 endpoint、bucket、region 和凭据，核对实际的 `LOGS_API=true`、`LOGS_TYPE=S3` 和 [Watcher](https://github.com/tektoncd/results/blob/main/cmd/watcher/main.go) 的 `--logs_api=true`。`Blob` 是[外部采集器写入的查询模式](https://github.com/tektoncd/results/blob/main/docs/logging-support.md)，当前无需额外部署 Vector。
- **Go 接入**。DevOps 服务直接使用与部署版本匹配的 [Results 官方生成客户端](https://github.com/tektoncd/results/blob/main/proto/v1alpha2/results_go_proto/api_grpc.pb.go)，原生 S3 方案下通过 `NewResultsClient` 查询记录、`NewLogsClient` 流式读取历史输出。保留项目授权与业务 API，避免复制上游 Proto、直连底表或向浏览器发放桶凭据。
- **验收**。实测短任务、失败任务、同名重跑和多步骤构建。分别核对记录、日志上传和删除 Pod 后回查。[Watcher](https://tekton.dev/docs/results/watcher/) 的 finalizer 有超时释放条件，清理策略需覆盖正常归档时间。验证日志先过期时历史状态可读，且相同名字的两次运行按 UID 区分。

[Dashboard](https://tekton.dev/docs/dashboard/logs/) 默认读 Pod 日志，支持外部历史源。是否接入该调试界面不影响 Console 的历史查询。

[`infra/logging`](../../../infra/logging/reader.go#L20-L40) 继续提供已采集应用日志的只读查询。现有[应用日志 Collector](../../../deploy/k8s/otel/configs/otel-application-logs.yaml#L12)按工作负载 Namespace、`user-container` 和 Knative Revision UID 关联输出，Pod 删除后仍能在授权与留存期内回查。CI 输出和 CD 发布记录直接走上表的组件接口，首期不重复写入 ClickHouse。普通 Deployment 或发布 Hook 需要历史回看时，再补采集规则与可信的资源归属映射。
