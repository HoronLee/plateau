# D3 执行详情与日志

[DevOpsRoadMap](../DevOpsRoadMap/prd.md#交付顺序) · [技术设计与 API 契约](design.md) · [实施计划](implement.md) · [D0 脱敏证据样本](../archive/2026-12/12-18-devops-infra/evidence.md) · [D2 归档记录](../archive/2026-12/12-24-devops-source-pipelines/prd.md)

## 背景与目标

`D0` 至 `D2` 已完成基础设施、应用与仓库连接以及 `.tekton/` 定义与构建历史列表。开发者当前能看到每次构建的状态和元信息，但点击执行记录还无法在 Console 内查看阶段依赖、具体哪一步失败以及实时/归档日志，排障仍需切回仅限本地运维的 Tekton Dashboard。

`D3` 补齐面向开发者的 CI 执行可视化与日志排障能力：提供类 Blue Ocean / GitHub Actions 风格的上下融合执行详情页（顶部只读阶段依赖图 + 下方选中任务可折叠步骤日志终端），打通活跃 Pod 实时日志流与 Tekton Results / RustFS S3 归档日志回查，并通过 Pipelines-as-Code 官方 `custom-console-url-*` 将 Forgejo 提交与 PR 状态链接直接回跳至 Console，使普通开发者不再依赖 Tekton Dashboard。

## 前置条件与约束

- 复用 `D0` 已部署的 Tekton Pipelines、Pipelines-as-Code（`v0.55.0`）、Tekton Results（`v0.17.2`，PostgreSQL + RustFS S3）与 `TektonPruner`。
- 复用 `D1`/`D2` 的无状态 `app/devops/service`（`:20060/:20061`）、OpenFGA `project#can_view_devops` 鉴权及 `PipelineRunService` 不可变 UID 双源合并查询模型。
- 坚持**面向开发者**的信息呈现：屏蔽 `pcp-*` 命名空间、`Pod` 名、`ServiceAccount`、`PVC` 以及 `step-` 容器名前缀等底层 Kubernetes 运维细节；保持原生 Tekton 配置不变，不引入 DAG 编辑器。
- 日志正文不重复写入 ClickHouse `infra/logging`：运行中直连 Kubernetes `pods/log` 输出实时流，清理后通过 Tekton Results Logs API 从 RustFS S3 按 UID 回查。

## 功能需求

### 1. 只读横向阶段依赖图（DAG）与无拓扑降级
- 采用**方案 A · 上下融合**布局：页面上方展示本次执行的摘要头（状态、归档标记、提交标题、流水线名称与路径、分支、Commit / PR 外链、触发人、开始时间与动态耗时）和紧凑的横向阶段依赖图；页面下方展示当前选中任务的步骤日志终端。
- 阶段依赖图严格基于该次执行快照（`status.pipelineSpec` / `spec.pipelineSpec`）与实际 `TaskRun` 状态绘制，准确区分串行阶段、并行分支、`finally` 收尾任务，并用清晰连线表达 `runAfter` 与隐式任务结果引用依赖。
- 准确区分 `when` 条件不满足导致的「已跳过」与因前置任务失败而未启动的受阻跳过，均以明确跳过态和原因呈现，不误报为日志缺失错误。
- 当历史记录或外部引用流水线未保留完整依赖拓扑快照时，自动降级为横向任务列表视图并附简短说明，确保任务与步骤日志仍可完整查看。

### 2. 可折叠步骤日志终端与故障直达定位
- 下方终端区采用统一的暗色终端卡片（在 Console 亮色 Latte 与暗色 Mocha 主题下保持一致阅读体验），按步骤顺序渲染可折叠步骤行，展示步骤状态、耗时与非零退出码标记。
- 打开失败的执行记录时，默认自动选中首个失败任务并展开失败步骤；支持识别并醒目呈现非零退出码（如 `退出码 42`）与内存超限终止（`OOMKilled · 退出码 137`）。
- 针对运行级或任务级容器启动前故障（如镜像拉取失败 `ImagePullBackOff`、缺少配置或参数校验失败导致无步骤日志），在页头或终端顶部展示可读的诊断横幅，直接给出失败原因。
- 终端工具栏提供：关键字实时搜索与匹配数量提示（高亮命中词并自动展开含命中行的步骤）、**单个上下双箭头切换按钮（点击在「展开全部」与「收起全部」之间切换）**、自动换行开关、一键复制（自动剥离 ANSI 转义序列的纯文本日志）。

### 3. 实时日志流跟随与 Results/S3 归档无缝回查
- 对运行中的任务步骤通过服务端流式 SSE 增量推送标准输出与标准错误（兼容 BuildKit `--progress=plain` 与 ANSI 彩色文本），自动滚动跟随最新输出；当用户向上滚动阅读历史行时自动暂停跟随并在底部浮出「跳至最新输出」按钮。
- 当运行中容器尚未就绪（排队或镜像拉取中）时保持连接并展示等待态，容器启动后无缝开始推流，结束后清晰结束流而不误报断线。
- 当已完成 `PipelineRun` / `TaskRun` / `Pod` 被 `TektonPruner` 清理后，同一详情页与日志接口按同一不可变 UID 自动从 Tekton Results 与 RustFS S3 读取归档拓扑、步骤退出码与完整步骤日志，同一 Commit SHA 的多次重跑日志严格按各自 UID 隔离。
- 实时与历史日志接口在入口处通过 Servora OpenFGA 鉴权中间件统一校验 `project#can_view_devops` 权限；一旦撤除用户项目权限或软删项目，任何详情查询及 `:watchLogs` 建连/重连请求均立即返回 `403` 拒绝访问。

### 4. PaC `custom-console-url-*` 直跳与完整应用菜单归属
- 控制器在调谐 `RepoConn` 派生的 PaC `Repository` 时注入只读参数 `plateau_project_id`，同时配置 PaC 全局 `ConfigMap/pipelines-as-code` 的 `custom-console-*` 模板，使 Forgejo 提交状态与 PR 检查点直接跳回 Plateau Cloud Console（不再指向本地 `http://localhost:19097`）。
- `GetPipelineRun` 同时兼容按不可变 `uid` 与 `k8s_name` 查询；Console 通过双入口共享同一执行详情视图：
  - 从应用概览或应用「流水线」进入，直接访问 `/projects/$projectId/devops/applications/$applicationId/pipelines/$uid`，保留完整应用侧栏（`← 全部应用`、应用切换器、`概览`、`持续集成 → 流水线`、`持续部署 → 部署`、`应用设置`）。
  - 从 Forgejo 检查链接回跳时先命中 `/projects/$projectId/devops/runs/$pr`（携带可选 `?task=&step=` 深链接）；解析出唯一归属应用后，前端通过一次 `replace` 同步将 `k8s_name` 规范化为不可变 `uid` 并直接切入对应应用详情路由，**同样展示完整应用菜单**。
  - 从项目级「执行记录」跨应用入口点击，或运行未绑定应用 / 同时命中多个应用无法唯一归属时，保留在 `/projects/$projectId/devops/runs/$uid` 展示项目级 DevOps 侧栏，并在页头提供可点击的关联应用入口。

## 验收标准

1. **阶段拓扑、并行、跳过与故障定位**：运行包含并行分支、`when` 条件跳过、`finally` 收尾任务以及故意失败步骤（非零退出码）的流水线，Console 执行详情页正确渲染横向阶段依赖图与依赖连线；打开失败运行自动定位至失败任务与失败步骤并显示退出码；无拓扑快照的记录正常降级为任务列表。
2. **启动前故障与 OOM 诊断**：验证镜像拉取失败（`ImagePullBackOff`）在无容器日志时于界面清晰呈现诊断说明；验证超内存步骤（`OOMKilled`，退出码 `137`）在步骤行与日志区明确标示。
3. **实时日志流与自动跟随交互**：构建运行期间打开执行详情页，实时看到 BuildKit 等步骤日志增量刷出；上滚暂停跟随并出现「跳至最新输出」浮标，点击恢复滚底；工具栏关键字搜索、单个上下双箭头展开/收起全部切换、自动换行与复制纯文本日志均正常工作。
4. **清理后归档回查与同提交重跑隔离**：同一 Commit SHA 连续触发两次运行并由 `TektonPruner` 或手动删除集群内 `PipelineRun`/`TaskRun`/`Pod` 后，分别按原 UID 打开两次执行详情，均能从 Tekton Results / S3 准确还原阶段图、步骤退出码与各自独立日志，无串扰。
5. **Forgejo 回跳完整应用菜单与深链接**：在 Forgejo 提交或 PR 页面点击 PaC 状态详情链接，浏览器直达 Plateau Console，地址栏自动将 `k8s_name` 规范化为不可变 `uid` 并落入所属应用流水线详情路由，左侧展示完整应用菜单，`?task=&step=` 精准展开目标步骤。
6. **权限隔离与项目软删拦截**：撤除查看者项目权限或软删项目后，调用 `GetPipelineRun` 与 `:watchLogs`（含实时流建连与归档回查）均立即返回 `403`。
7. **工程质量门禁**：`just k8s::validate`、`just fmt-proto-check`、`just lint-proto`、`just api-ts-check`、`GOWORK=off just gen-check`、`GOWORK=off CGO_ENABLED=0 go build ./...`、`go test -race`、`just controller::test`、`golangci-lint`、`just web::lint`、`just web::test`、`just web::build` 与 GitNexus 变更分析全部通过。

## 范围以外

- Zot OCI 制品列表、不可变 Digest 关联与构建缓存过滤展示（归属 **D4**）。
- 独立项目环境管理、Argo CD `AppProject` 成员角色映射、目标集群解析与部署诊断（归属 **D5**）。
- 从 Console 触发手动运行、重跑、取消、流水线模板编辑与可视化 DAG 编辑器（归属后续 **P1/P2**）。
