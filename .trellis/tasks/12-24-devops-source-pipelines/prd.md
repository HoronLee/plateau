# D2 源码与流水线

[DevOpsRoadMap](../DevOpsRoadMap/prd.md#交付顺序) · [技术设计与 API 契约](design.md) · [分步实施计划](implement.md) · [D0 脱敏证据样本](../archive/2026-12/12-18-devops-infra/evidence.md) · [D1 归档记录](../archive/2026-12/12-23-devops-app-repo-auth/prd.md)

## 背景与目标

`D0` 基础设施与 `D1` 应用、仓库连接与项目授权均已完成归档。当前项目内已可维护显式 `RepoConn`、创建 `Application`（自动派生 PaC `Repository`、Argo CD 绑定及项目级 `Secret/plateau-registry`），但在 Console 尚未打通源码仓库 `.tekton/` 流水线定义读取与执行记录列表。

`D2` 让开发者在同一个应用下查看源码、流水线定义、触发条件、原始 YAML、提交和构建历史；项目级执行记录用于跨应用排查。无 `.tekton/` 时可复制已填入当前应用真实参数的起步 YAML。

## 前置条件与约束

- 复用 `D0` 已部署的 Forgejo、Tekton Pipelines、Tekton Pipelines-as-Code（`v0.55.0`）、Tekton Results（PostgreSQL + RustFS S3）与 `TektonPruner`，以及内置构建任务 `buildkit-oci`。
- 复用 `D1` 的无状态 `app/devops/service`（`:20060/:20061`，零自建 PostgreSQL 数据库）、OpenFGA `project#can_view_devops` 鉴权、受管命名空间 `pcp-*` 与 `RepoConn` / `Application` CRD。
- 坚持原生 Tekton PaC `.tekton/` YAML 路线，不发明 `.plateau.yml`，不引入第二套 CI 执行器，不预装语言测试类冗余 Task，不自造事件匹配引擎。
- 公开 Proto 契约以调用方便和语义清晰为先（同时服务 Console Web、未来 CLI 与 MCP 消费者），遵循 AIP-191 单包多 Service 规范。

## 功能需求

### 1. 内置构建基础环境开箱可用
- **离线固化官方 `git-clone` Task**：通过 `just k8s::vendor` 拉取并固化上游 `tektoncd-catalog/git-clone`（`v1.7.1`）官方原版 Task 至控制面 `plateau` 命名空间（与既有 `buildkit-oci` 共同构成仅有的 2 个平台内置 Task），消除本地或内网环境每次 Webhook 触发时实时连外网拉取 Task 的失败风险。
- **本地根 CA 自动同步到项目命名空间**：由运维层 `trust-manager` 的 `Bundle/plateau-local-root-ca` 将本地根 CA 声明式分发至所有 Plateau 托管命名空间（含按需创建的 `pcp-*`），业务控制器不感知 CA；配合 `.tekton/` 起步示例中对该 ConfigMap 的 `optional: true` 挂载声明，确保同一份 `.tekton/` YAML 在本地自签环境与生产公网证书环境下无需修改即可运行。

### 2. 仓库连接增强：凭令牌下拉选仓与自动配置 PaC Webhook
- **凭 PAT 列举个人与组织仓库**：用户在新建或编辑 `RepoConn`（支持 `forgejo` / `gitea`、`github`、`gitlab`）填入访问令牌（或复用已保存令牌）后，可一键拉取该令牌可见的个人与组织仓库列表供搜索点选，自动回填仓库地址、默认连接 ID 与显示名称；同时完整保留直接手填 `owner/repo` 或任意公开仓库地址的能力。
- **自动生成密钥并幂等注册远端 PaC Webhook**：新建/编辑 `RepoConn` 时支持「自动配置仓库 Webhook」（填入访问令牌且平台受支持时默认勾选），并对存量连接提供「一键配置 Webhook」入口。若用户未手填 `webhook_secret` 且连接尚未保存过密钥，服务端自动生成高熵随机密钥落盘至同命名空间受管 Secret，并在远端 Git 仓库幂等创建或更新指向 PaC 的 Webhook（覆盖 `push`、`pull_request`/`merge_requests`、`issue_comment`/`note`、`tag_push` 事件），绝不重复创建多条 Webhook。

### 3. 仓库 `.tekton/` 流水线发现与原始 YAML 查看
- 基于 `RepoConn` 绑定的仓库 URL 与同命名空间受管凭据 Secret，支持 `forgejo`、`gitea`、`github`、`gitlab` 四类 Provider 只读查询仓库默认分支、列举指定 Git 引用（默认取默认分支）下的 `.tekton/*.{yaml,yml}` 文件并读取原始 YAML、所属提交 SHA 与原生 Git 网页链接。
- 服务端解析 `.tekton/` YAML 中的 `PipelineRun` 名称与 `pipelinesascode.tekton.dev/*` 核心触发注解（`on-event`、`on-target-branch`、`on-path-change`、`on-path-change-ignore`、`on-cel-expression`、`on-comment`）；复杂 CEL 表达式原样保留原文，YAML 语法无效时返回明确解析错误提示而不阻断同仓其他合法文件展示。
- `generic` 类型连接无标准远端目录列表接口，不执行落盘 `git clone`，在页面与接口中明确标示不支持远端目录列举，但仍正常展示该仓库已触发的运行历史。

### 4. 按应用元数据生成的起步 `.tekton/` 示例
- 当应用关联仓库下尚无 `.tekton/` 文件或开发者需要参考模板时，由服务端基于当前应用的真实元数据（项目 ID、应用 ID、`source.context_dir`、内建 Zot 制品路径、`Secret/plateau-registry`、集群内置 `git-clone` 与 `buildkit-oci` Task 引用、可选 `plateau-local-root-ca`）渲染可直接提交的原生 `.tekton/` YAML（提供「主分支构建推送」与「PR 检查」两类常用起步预设），前端支持一键复制并跳转至绑定仓库。

### 5. Monorepo 同仓多应用关联归属
- 同一 `RepoConn` 被项目内多个 `Application` 共用时（Monorepo 场景），采用「显式标签优先 + 路径规则自动匹配」：
  - 若 `.tekton/*.yaml` 或 `PipelineRun` 带有显式应用标签（`delivery.tekton.dev/application` 或 `devops.plateau.dev/application`），精确归属至对应应用；
  - 未标显式标签时，单仓单应用默认归属该应用；多应用共享仓库时，按应用 `source.context_dir` 与流水线 `on-path-change` 路径规则交集自动匹配，未配置路径限制的公共流水线在同仓各应用下均可见并明确标为「仓库共享」。

### 6. 活跃与归档执行记录合并查询
- 以不可变 `PipelineRun` `uid` 为唯一标识，合并项目 `pcp-*` 命名空间内活跃 K8s `PipelineRun` 与 `Tekton Results` 归档记录（同 UID 优先取 K8s 实时状态，被 `TektonPruner` 清理后由 Results 自动补位）。
- 支持按项目全量查询及按应用、仓库连接、流水线名、运行状态、事件类型、目标分支、Commit SHA 组合筛选与确定性游标分页，列表展示状态、提交信息与 Commit 外链、事件类型、分支/PR 编号、触发人、开始时间与耗时。

### 7. 项目和应用导航
- 项目默认进入「应用」，保留跨应用的「执行记录」，底部「设置」管理仓库连接。应用列表保留搜索、接入方式、最近构建和已有环境，移除重复操作。
- 新建应用使用独立页面。从 Git 导入或部署已有镜像时，均可直接选择现有连接或就地连接新仓库；保存后回填对应字段，不丢失已填内容。
- 进入应用后侧栏展示「全部应用」、支持搜索和最近访问的应用切换器、「概览」、按能力出现的「持续集成」「持续部署」以及「应用设置」。切换应用尽量留在原功能页，目标应用不支持时回到概览。未交付的功能不显示占位菜单。
- 应用流水线默认展示执行历史，不再选择应用。通过下拉筛选流水线，按需打开定义列表和 YAML；定义入口显示解析错误数量，保留仓库外链和起步示例。项目级执行记录不重复读取 `.tekton/`。无记录时不推断原因。

## 验收标准

1. **离线构建前提就绪与免手工配 Webhook**：`just k8s::validate` 通过；控制面 `plateau` 命名空间存在上游原版 `git-clone` 与 `buildkit-oci` 两个 Task；新建项目的 `pcp-*` 命名空间由 `trust-manager` 自动生成 `ConfigMap/plateau-local-root-ca`（本地环境），`Application` 调谐后生成 `Secret/plateau-registry`；在 Console 添加 Forgejo 仓库连接时填入 PAT 可下拉点选仓库并自动配齐远端 PaC Webhook，无需手工进入 Forgejo 后台配置 Webhook，复制起步 `.tekton/` YAML 提交即可直接跑通镜像构建。
2. **Monorepo 同仓两应用按路径独立触发**：同一 Forgejo 仓库绑定两个子目录应用（如 `apps/api` 与 `apps/worker`）及各自 `.tekton/` 文件后，仅改 A 目录提交仅触发 A 应用流水线，仅改 B 目录提交仅触发 B 应用流水线，Console 按应用切换可准确归属并过滤各自流水线与运行记录。
3. **YAML 与提交可查**：Console 流水线页可列出仓库内 `.tekton/*.yaml` 及其解析后的触发条件（复杂 CEL 保留原文），可打开只读 YAML 查看器核对原始内容与 Commit SHA，并能一键跳转至 Forgejo 源文件页面。
4. **空态与配置错误**：推送不符合触发条件的分支不新增执行记录，筛选该分支时显示「未发现对应的执行记录」。YAML 语法错误标在对应定义上，不妨碍查看其他文件与历史执行。
5. **归档回查与即时撤权**：当已完成 `PipelineRun` 被 `TektonPruner`（或手动删除模拟清理）从 K8s 删除后，执行记录列表与单条查询仍可按原 UID 从 Tekton Results 准确返回记录；撤除用户项目查看权限或软删项目后，全部 CI 查询接口立即拒绝访问。
6. **上下文与创建**：从应用列表和概览直达当前应用的流水线。切换应用、刷新和浏览器前进后退都能恢复对应地址，不串用仓库或定义。自新建应用页添加仓库，原草稿保留并自动选中新连接；只部署已有镜像的应用不要求配置源码。桌面折叠、移动菜单和命令面板定位一致。
7. **工程质量门禁**：`just gen-check`、`just api-ts-check`、`just k8s::validate`、`go test -race`、`controller::test`、`golangci-lint`、`web::lint`、`web::test`、`web::build` 与 GitNexus 变更分析全部通过。

## 范围以外

- 单次 `PipelineRun` 的横向阶段依赖图（DAG）、Task/Step 实时日志流与 Tekton Results/S3 历史日志回看、PaC `ConfigMap/pipelines-as-code` `custom-console-url-*` 回跳配置（归属 **D3**）。
- Zot OCI 镜像列表、不可变 Digest 关联与构建缓存过滤展示（归属 **D4**）。
- 环境管理、Argo CD 同步状态与工作负载运行诊断（归属 **D5**）。
- 从 Console 手动运行、取消、重跑、一键向 Git 仓库提引导 PR 或可视化 YAML 编辑器（归属后续 **P1/P2**）。
