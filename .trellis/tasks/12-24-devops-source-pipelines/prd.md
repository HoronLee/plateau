# D2 源码与流水线

[DevOpsRoadMap](../DevOpsRoadMap/prd.md#交付顺序) · [技术设计与 API 契约](design.md) · [分步实施计划](implement.md) · [D0 脱敏证据样本](../archive/2026-12/12-18-devops-infra/evidence.md) · [D1 归档记录](../archive/2026-12/12-23-devops-app-repo-auth/prd.md)

## 背景与目标

`D0` 基础设施与 `D1` 应用、仓库连接与项目授权均已完成归档。当前项目内已可维护显式 `RepoConnection`、创建 `Application`（自动派生 PaC `Repository`、Argo CD 绑定及项目级 `Secret/plateau-registry`），但在 Console 尚未打通源码仓库 `.tekton/` 流水线定义读取、触发诊断与执行记录列表。

`D2` 是 CI 主线的第一步：让开发者无需登录集群或翻查 Kubernetes CRD，即可在 Console 的类 GitHub Actions 单页「流水线」视图中查看仓库内原生 `.tekton/` 流水线定义、触发条件、原始 YAML、所属提交与构建执行历史，在仓库尚无 `.tekton/` 时一键获取已填入当前应用真实参数的起步 YAML，并在推送代码未触发或触发异常时直接看到上游可证实的诊断依据。

## 前置条件与约束

- 复用 `D0` 已部署的 Forgejo、Tekton Pipelines、Tekton Pipelines-as-Code（`v0.55.0`）、Tekton Results（PostgreSQL + RustFS S3）与 `TektonPruner`，以及内置构建任务 `buildkit-oci`。
- 复用 `D1` 的无状态 `app/devops/service`（`:20060/:20061`，零自建 PostgreSQL 数据库）、OpenFGA `project#can_view_devops` 鉴权、受管命名空间 `pcp-*` 与 `RepoConnection` / `Application` CRD。
- 坚持原生 Tekton PaC `.tekton/` YAML 路线，不发明 `.plateau.yml`，不引入第二套 CI 执行器，不预装语言测试类冗余 Task，不自造事件匹配引擎。
- 公开 Proto 契约以调用方便和语义清晰为先（同时服务 Console Web、未来 CLI 与 MCP 消费者），遵循 AIP-191 单包多 Service 规范。

## 功能需求

### 1. 内置构建基础环境开箱可用
- **离线固化官方 `git-clone` Task**：通过 `just k8s::vendor` 拉取并固化上游 `tektoncd/catalog` 官方原版 `git-clone`（`0.10`）Task 至控制面 `plateau` 命名空间（与既有 `buildkit-oci` 共同构成仅有的 2 个平台内置 Task），消除本地或内网环境每次 Webhook 触发时实时连外网拉取 Task 的失败风险。
- **本地根 CA 自动同步到项目命名空间**：控制器调谐 `Application` 时，若控制面 `plateau` 命名空间存在 `ConfigMap/plateau-local-root-ca`（本地开发环境），自动幂等镜像至该项目 `pcp-*` 命名空间；配合 `.tekton/` 起步示例中对该 ConfigMap 的 `optional: true` 挂载声明，确保同一份 `.tekton/` YAML 在本地自签环境与生产公网证书环境下无需修改即可运行。

### 2. 仓库连接增强：凭令牌下拉选仓与自动配置 PaC Webhook
- **凭 PAT 列举个人与组织仓库**：用户在新建或编辑 `RepoConnection`（支持 `forgejo` / `gitea`、`github`、`gitlab`）填入访问令牌（或复用已保存令牌）后，可一键拉取该令牌可见的个人与组织仓库列表供搜索点选，自动回填仓库地址、默认连接 ID 与显示名称；同时完整保留直接手填 `owner/repo` 或任意公开仓库地址的能力。
- **自动生成密钥并幂等注册远端 PaC Webhook**：新建/编辑 `RepoConnection` 时支持「自动配置仓库 Webhook」（填入访问令牌且平台受支持时默认勾选），并对存量连接提供「一键配置 Webhook」入口。若用户未手填 `webhook_secret` 且连接尚未保存过密钥，服务端自动生成高熵随机密钥落盘至同命名空间受管 Secret，并在远端 Git 仓库幂等创建或更新指向 PaC 的 Webhook（覆盖 `push`、`pull_request`/`merge_requests`、`issue_comment`/`note`、`tag_push` 事件），绝不重复创建多条 Webhook。

### 3. 仓库 `.tekton/` 流水线发现与原始 YAML 查看
- 基于 `RepoConnection` 绑定的仓库 URL 与同命名空间受管凭据 Secret，支持 `forgejo`、`gitea`、`github`、`gitlab` 四类 Provider 只读查询仓库默认分支、列举指定 Git 引用（默认取默认分支）下的 `.tekton/*.{yaml,yml}` 文件并读取原始 YAML、所属提交 SHA 与原生 Git 网页链接。
- 服务端解析 `.tekton/` YAML 中的 `PipelineRun` 名称与 `pipelinesascode.tekton.dev/*` 核心触发注解（`on-event`、`on-target-branch`、`on-path-change`、`on-path-change-ignore`、`on-cel-expression`、`on-comment`）；复杂 CEL 表达式原样保留原文，YAML 语法无效时返回明确解析错误提示而不阻断同仓其他合法文件展示。
- `generic` 类型连接无标准远端目录列表接口，不执行落盘 `git clone`，在页面与接口中明确标示不支持远端目录列举，但仍正常展示该仓库已触发的运行历史。

### 4. 按应用元数据生成的起步 `.tekton/` 示例
- 当应用关联仓库下尚无 `.tekton/` 文件或开发者需要参考模板时，由服务端基于当前应用的真实元数据（项目 ID、应用 ID、`source.context_dir`、内建 Zot 制品路径、`Secret/plateau-registry`、集群内置 `git-clone` 与 `buildkit-oci` Task 引用、可选 `plateau-local-root-ca`）渲染可直接提交的原生 `.tekton/` YAML（提供「主分支构建推送」与「PR 检查」两类常用起步预设），前端支持一键复制并跳转至绑定仓库。

### 5. Monorepo 同仓多应用关联归属
- 同一 `RepoConnection` 被项目内多个 `Application` 共用时（Monorepo 场景），采用「显式标签优先 + 路径规则自动匹配」：
  - 若 `.tekton/*.yaml` 或 `PipelineRun` 带有显式应用标签（`delivery.tekton.dev/application` 或 `devops.plateau.dev/application`），精确归属至对应应用；
  - 未标显式标签时，单仓单应用默认归属该应用；多应用共享仓库时，按应用 `source.context_dir` 与流水线 `on-path-change` 路径规则交集自动匹配，未配置路径限制的公共流水线在同仓各应用下均可见并明确标为「仓库共享」。

### 6. 活跃与归档执行记录合并查询
- 以不可变 `PipelineRun` `uid` 为唯一标识，合并项目 `pcp-*` 命名空间内活跃 K8s `PipelineRun` 与 `Tekton Results` 归档记录（同 UID 优先取 K8s 实时状态，被 `TektonPruner` 清理后由 Results 自动补位）。
- 支持按项目全量查询及按应用、仓库连接、流水线名、运行状态、事件类型、目标分支、Commit SHA 组合筛选与确定性游标分页，列表展示状态、提交信息与 Commit 外链、事件类型、分支/PR 编号、触发人、开始时间与耗时。

### 7. 上游证据驱动的触发诊断
- 聚合 `RepoConnection` Conditions、PaC `Repository` 就绪态与 `status.pipelinerun_status`、以及 `pcp-*` 命名空间下关联至 `Repository/<pac-repo>` 的 Kubernetes 原生 `Events`，向开发者呈现可证实的上游状态分类：
  - **连接或凭据未就绪**（如 Secret 缺失、PaC `Repository` 未就绪）
  - **规则未匹配**（上游 PaC 回报 `cannot match the event...`）
  - **等待授权**（如外部 PR 等待 `/ok-to-test`）
  - **流水线解析或创建失败**（上游 YAML 校验或任务解析报错）
- 无上述上游证据且无运行记录时，只如实展示「未发现对应的执行记录」，并附 Webhook 地址与仓库跳转入口协助排查。

### 8. Console 类 GitHub Actions 单页「流水线」视图与应用联动
- 侧栏 `持续集成 CI` 仅保留单个 **`流水线`** 菜单入口（`/projects/$projectId/devops/pipelines`）及暂未启用的 `制品` 占位项。
- 页面采用类 GitHub Actions 单页双栏结构：顶部支持切换应用（全部应用 / 具体应用）与 Git 分支/引用；左栏展示 `全部流水线` 与识别到的 `.tekton/*.yaml` 定义列表（带触发条件标签、查看原始 YAML 抽屉、前往 Git 编辑外链及空态起步示例）；右栏展示对应范围的 `PipelineRun` 执行历史列表与顶部异常诊断提示条。
- 在「应用工作台」与「应用详情」页补充最近一次构建状态摘要及直达该应用流水线视图的快捷入口；所有前端文案保持简短直接，不堆砌平台实现解释。

## 验收标准

1. **离线构建前提就绪与免手工配 Webhook**：`just k8s::validate` 通过；控制面 `plateau` 命名空间存在上游原版 `git-clone` 与 `buildkit-oci` 两个 Task；新建项目的 `Application` 调谐后自动在对应 `pcp-*` 命名空间生成 `ConfigMap/plateau-local-root-ca`（本地环境）与 `Secret/plateau-registry`；在 Console 添加 Forgejo 仓库连接时填入 PAT 可下拉点选仓库并自动配齐远端 PaC Webhook，无需手工进入 Forgejo 后台配置 Webhook，复制起步 `.tekton/` YAML 提交即可直接跑通镜像构建。
2. **Monorepo 同仓两应用按路径独立触发**：同一 Forgejo 仓库绑定两个子目录应用（如 `apps/api` 与 `apps/worker`）及各自 `.tekton/` 文件后，仅改 A 目录提交仅触发 A 应用流水线，仅改 B 目录提交仅触发 B 应用流水线，Console 按应用切换可准确归属并过滤各自流水线与运行记录。
3. **YAML 与提交可查**：Console 流水线页可列出仓库内 `.tekton/*.yaml` 及其解析后的触发条件（复杂 CEL 保留原文），可打开只读 YAML 查看器核对原始内容与 Commit SHA，并能一键跳转至 Forgejo 源文件页面。
4. **未触发与异常诊断诚实可信**：推送不匹配任何规则的分支/Tag 或提交语法错误的 `.tekton/` 文件时，诊断区能反映 PaC 上游明确回报的未匹配/报错事件；无上游证据时仅显示「未发现对应的执行记录」，绝不伪造原因。
5. **归档回查与即时撤权**：当已完成 `PipelineRun` 被 `TektonPruner`（或手动删除模拟清理）从 K8s 删除后，执行记录列表与单条查询仍可按原 UID 从 Tekton Results 准确返回记录；撤除用户项目查看权限或软删项目后，全部 CI 查询接口立即拒绝访问。
6. **工程质量门禁**：`just gen-check`、`just api-ts-check`、`just k8s::validate`、`go test -race`、`controller::test`、`golangci-lint`、`web::lint`、`web::test`、`web::build` 与 GitNexus 变更分析全部通过。

## 范围以外

- 单次 `PipelineRun` 的横向阶段依赖图（DAG）、Task/Step 实时日志流与 Tekton Results/S3 历史日志回看、PaC `ConfigMap/pipelines-as-code` `custom-console-url-*` 回跳配置（归属 **D3**）。
- Zot OCI 镜像列表、不可变 Digest 关联与构建缓存过滤展示（归属 **D4**）。
- 环境管理、Argo CD 同步状态与工作负载运行诊断（归属 **D5**）。
- 从 Console 手动运行、取消、重跑、一键向 Git 仓库提引导 PR 或可视化 YAML 编辑器（归属后续 **P1/P2**）。
