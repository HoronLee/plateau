# D4 制品关联

[DevOpsRoadMap](../DevOpsRoadMap/prd.md#交付顺序) · [技术设计与 API 契约](design.md) · [实施计划](implement.md) · [D0 脱敏证据样本](../archive/2026-12/12-18-devops-infra/evidence.md) · [D3 归档记录](../archive/2026-12/12-25-devops-run-detail-logs/prd.md)

## 背景与目标

`D0` 至 `D3` 已交付基础设施、应用与仓库连接、`.tekton/` 流水线发现、阶段依赖图及实时/归档日志排障。但构建产出的 OCI 容器镜像目前仍需跳去 Zot 原生页面人工翻查，开发者无法在 Console 内直接确认某次构建产出了哪个不可变镜像摘要、应用当前有哪些可用镜像版本，或跨应用查看整个项目各服务的最新制品。

`D4` 聚焦 **OCI 容器镜像制品**（语言依赖包与二进制 Release 归属 Git 提供商，云应用商店归属平台独立产品模块），在 Console 内打通项目级各应用最新制品总览与应用级不可变 `sha256` Digest 版本列表，建立源码提交、CI 构建记录与 Zot 镜像之间的双向关联；同时一并完成 `app/devops/service` 内部 `zotauth` 标准分层清理、起步 `.tekton/` YAML `go:embed` 模板化以及 DevOps 前端并列式文案治理。

## 前置条件与约束

- 复用 `D0` 已部署的 Zot（`v2.1.24`，开启 `http.auth.bearer` 与 `extensions.search`）、Tekton Pipelines / Results 以及 `D1`–`D3` 纯无状态 `app/devops/service`（`:20060/:20061`）。
- 制品以不可变 `sha256` Digest 作为唯一标识：移动可变 Tag（如 `main`、`latest`）不得改变历史构建的制品关联；失败、取消、超时或运行中的构建绝不沿用历史成功制品；严格排除 `<project_id>/buildcache/**` 构建缓存路径。
- 集群共享构建 Task `deploy/k8s/devops/tekton-tasks/buildkit-oci.yaml` 继续留在 `deploy/k8s/` 下由 Kustomize 编排和 Renovate 托管，不迁入 Go 代码或经 YAML 序列化生成。
- 前端界面表头、导航、分组、按钮和提示严禁出现「XX与XX」/ `"A and B"` 并列式文案，一律使用简短的单一核心名词。

## 功能需求

### 1. 内部 `zotauth` 标准分层重构与可扩展 OCI 客户端
- 删除 `app/devops/service/internal/zotauth/` 目录（不在 `security/` 或其他位置新建额外子包），使 `app/devops/service/internal/` 严格保持标准 6 目录（`assets`、`biz`、`conf`、`data`、`server`、`service`）。
- 按入站签票与出站查询拆清职责：
  - **入站换票（`oci_token.go`）**：HTTP 协议解析与 `WWW-Authenticate` / OCI Token JSON 响应落在 `internal/service/oci_token.go`，签名器与 OpenFGA 换票用例落在 `internal/biz/oci_token.go`（`cmd/keygen` 直接复用），向 Identity `/oauth/token` 校验 `sa_*` 机器账号的出站 HTTP 请求落在 `internal/data/identity_token.go`；`internal/server/server.go` 恢复纯 `ProviderSet`，`http.go` 仅保留一行路由挂载。
  - **出站镜像库客户端（`oci_registry.go`）**：在 `internal/biz/oci_registry.go` 定义仓库查询接口、在 `internal/data/oci_registry.go` 实现（对称 `git_provider.go`）；首期通过 `registry_internal_url` 集群内直连内建 Zot，并保留标准 OCI Distribution v2 能力，便于后续扩展 Docker Hub、外部 Harbor 与 GHCR。

### 2. 起步 `.tekton/` 流水线模板 `go:embed` 化与产物结果导出
- 将 `app/devops/service/internal/biz/pipeline.go` 中的 `RenderStarterPipeline` 从大段 `fmt.Sprintf` 迁移至 `app/devops/service/internal/assets/tekton/`（`common.yaml.tmpl`、`main-push.yaml.tmpl`、`pr-check.yaml.tmpl`），由 `internal/assets/assets.go` 统一 `//go:embed` 导出 `TektonFS`，保持 `internal/biz/` 为纯 Go 代码。
- 采用标准库 `text/template` 配合 `.Delims("[[", "]]")`（与 PaC 原生 `{{ repo_url }}`、`{{ revision }}`、`{{ git_auth_secret }}` 分隔符错开）和原生 `[[ define ]]` 片段复用公共块（`task-git-clone`、`task-verify-source`、`task-buildkit-oci` 及工作区声明），不引入自定义模板组装引擎。
- 每个 `.yaml.tmpl` 在文件顶部用 `[[/* ... */ -]]` 模板注释标注锁定版本的上游文档与 Task 原稿 URL（Tekton Pipelines `v1.6.10`、Pipelines-as-Code `v0.55.0`、`git-clone` `v1.7.1` 及 `deploy/k8s/devops/tekton-tasks/buildkit-oci.yaml`），维护时便于核对最新语法，渲染给用户仓库时自动剥离。
- `main-push.yaml.tmpl` 在顶层 `pipelineSpec.results` 显式声明并导出 `IMAGE_URL` 与 `IMAGE_DIGEST`（集群共享 Task 保留 `buildkit-oci` 命名），使新创建流水线在归档后可直接由 `PipelineRun.status.results` 提供制品摘要。

### 3. CI 构建产物双级提取
- 在 `PipelineRun` 契约上补充只读 `image_url` 与 `image_digest` 字段，仅当运行状态为 `SUCCEEDED` 且摘要符合规范 `sha256:<64位十六进制>` 且非 `buildcache` 路径时填充；失败、取消、超时或活跃构建保持为空，绝不借用历史结果。
- 优先从 `PipelineRun.status.results` 读取 `IMAGE_URL` / `IMAGE_DIGEST`；对于未在顶层 `pipelineSpec.results` 二次透传的已有 `.tekton/` 流水线，自动从该次成功运行下的 `TaskRun.status.results` 兜底提取（覆盖实时集群与 Tekton Results 归档记录）。

### 4. 项目级与应用级制品查询契约（`ArtifactService`）
- **项目级列表 `ListArtifactRepos`**：返回当前项目下各已关联应用及内建 Zot `<project_id>/*` 独立镜像仓库（严格过滤 `<project_id>/buildcache/**`）的汇总行，包含仓库路径、关联应用、版本总数、最新镜像 Digest/Tags/体积/推送时间、最新关联构建摘要及 Zot 原生链接。
- **应用级列表 `ListArtifacts`**：以不可变 `Digest` 聚合该应用的镜像列表（当前挂载 Tags、架构、压缩体积、推送时间、是否在镜像库中存在），并将每个 `Digest` 关联至产出它的全部成功 `PipelineRun` 记录（按完成时间倒序，支持同提交重跑关联多条构建）；兼容外部直接 `docker push` 无平台构建记录的镜像，以及使用外部镜像仓时基于平台构建记录摘要降级展示。
- 全部 RPC 复用 Servora OpenFGA 鉴权中间件强制校验 `project#can_view_devops`，项目撤权或软删后立即返回 `403`，禁止跨项目列举或越权读取其他项目仓库。

### 5. Console 双层级横向制品视图及执行详情、概览联动
- **导航层级对齐**：
  - 项目级 DevOps 左栏新增「制品」（`/projects/$projectId/devops/artifacts`），与「应用」「执行记录」保持一致的两层交互：点击左栏菜单始终留在项目侧栏展示跨应用视图，点击表中具体应用行才进入该应用侧栏；
  - 应用级左栏「持续集成」下新增「制品」（`/projects/$projectId/devops/applications/$applicationId/artifacts`），只要应用配置了 `artifact.repo` 或 `source.connRef` 即展示，仅外部 CI 推送至内建 Zot 的应用也可独立查看制品。
- **横向表格列表**：项目级与应用级制品页均采用紧凑横向表格行（窄屏自适应单列横条），支持关键字实时搜索、一键复制 `<repo>@sha256:...` 与 `<repo>:<tag>` 拉取地址、展开同 Digest 多次重跑构建、跳转 Zot 原生页面、点击构建进 D3 执行详情以及点击提交跳 Git。
- **详情与概览联动**：
  - D3 执行详情页（`run-detail.tsx`）对产出镜像的成功构建在页头下方展示简洁的「产出制品」条（短 Digest、复制拉取地址、跳应用制品页），失败构建不展示旧制品；
  - 应用概览页（`applications.$applicationId.overview.tsx`）在「最近构建」中补充当次产出的制品摘要与复制按钮，并在「镜像仓库」行补充直达「制品列表」入口。

### 6. 前端文案去 AI 腔清理
- 新增制品页全部使用简短单一核心名词表头（项目制品页：`仓库` / `应用` / `最新版本` / `最近构建` / `推送时间`；应用制品页：`版本` / `构建` / `架构` / `大小` / `推送时间`）。
- 顺手清理 DevOps 既有界面中的并列式文案：`run-history.tsx`（`提交` / `分支` / `时间`）、`settings.repositories.tsx`（`托管平台`）及 `model.ts`（`CI / CD`），并将「禁止在表头、导航、区块标题、按钮与提示中使用『XX与XX』并列文案」沉淀至 `.trellis/spec/console/frontend.md`。

## 验收标准

1. **分层重构与既有鉴权零退化**：`app/devops/service/internal/zotauth/` 已移除且无新增冗余子包；`just service::devops::keygen` 正常校验与生成密钥对；通过 `GET /v2/token` 执行 `docker`/`buildctl` 推拉与跨项目拒绝校验全部通过。
2. **起步模板 `go:embed` 生效**：调用 `GetStarterPipeline` 返回的 `MAIN_BUILD_PUSH`（`main-push.yaml.tmpl`）与 `PULL_REQUEST_CHECK`（`pr-check.yaml.tmpl`）YAML 保持 PaC `{{ repo_url }}` / `{{ revision }}` / `{{ git_auth_secret }}` 占位符完好、自动剥离顶部 `[[/* ... */ -]]` 维护用 URL 注释、主分支模板包含顶层 `pipelineSpec.results`（`IMAGE_URL`、`IMAGE_DIGEST`），可被 `ParseTektonPipelineYAML` 零错误解析并直接在集群触发运行。
3. **项目级与应用级制品聚合准确**：在本地集群向内建 Zot 推送多个版本的业务镜像与 `buildcache` 缓存后，项目级「制品」页展示各应用及独立仓库的最新版本，应用级「制品」页按不可变 `Digest` 准确列出当前 Tags、架构、大小、推送时间与关联 CI 构建；`<project_id>/buildcache/**` 完全不出现在任何制品列表中。
4. **不可变 Digest 语义与反例验证**：
   - 移动可变 Tag（如 `main` 指向新构建）后，旧构建记录仍关联原始 `Digest`，历史关联不漂移；
   - 同一提交重跑产出相同 `Digest` 时，应用制品列表合并为同一 `Digest` 行并可展开查看全部关联构建；
   - 故意触发失败构建，执行详情与制品列表均不沿用上次成功制品；
   - 未写顶层 `pipelineSpec.results` 的旧流水线（仅 `TaskRun` 输出 `IMAGE_DIGEST`）以及外部直接 `docker push` 到 `<project_id>/<app>` 的镜像均能正确关联或展示为「外部推送」。
5. **外部镜像库降级体验**：应用 `artifact.repo` 指向非内建 Zot 地址时，应用制品页明确提示仅展示平台构建记录产出的镜像摘要，不请求外网未知仓库，也不报错崩溃。
6. **双层导航直觉与联动**：项目左栏点击「执行记录」与「制品」均留在项目侧栏，点击具体行进入对应应用侧栏；应用详情与概览页均能一键复制带 `@sha256:` 的完整拉取地址并跳转对应制品页或 Zot 原生界面。
7. **权限隔离与项目软删拦截**：撤除成员项目权限或软删项目后，调用 `ListArtifactRepos`、`ListArtifacts` 立即返回 `403`，无法跨项目列举或读取其他项目的 Zot 仓库。
8. **工程质量门禁与文案检查**：DevOps 前端无「XX与XX」并列表头；`just k8s::validate`、`just fmt-proto-check`、`just lint-proto`、`just api-ts-check`、`GOWORK=off just gen-check`、`GOWORK=off CGO_ENABLED=0 go build ./...`、`go test -race`、`golangci-lint`、`just web::lint`、`just web::test`、`just web::build` 与 GitNexus 变更分析全部通过。

## 范围以外

- 两个制品之间的源码提交区间对比（`compare/<old>...<new>`）及自定义特色功能（留待后续产品沉淀）。
- 镜像漏洞扫描（CVE）、仓库配额清理策略与删除镜像写操作（留在 Zot 原生 UI 治理）。
- 外部私有镜像库（Docker Hub / Harbor / GHCR）凭据连接管理与远端拉取列表（本任务在 `oci_registry.go` 留好扩展结构，接入凭据留待后续需求）。
- 制品到运行环境的反向追踪与部署晋级（归属 **D5 / D6**）。
