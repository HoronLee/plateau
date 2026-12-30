# Plateau Kubernetes 命名空间重构：技术设计

本设计对应 [R1–R6](prd.md)，与[实施及验收清单](implement.md)对齐。统一切换读写路径，不做新旧空间双读、双写或按前缀批量接管。资源归属校验用于防止跨租户撞名和调谐误操作，不改变用户、服务账号、Git、OCI、OpenFGA 或网关的授权策略，也不为集群管理员手工篡改受管对象标签等极端外部操作维护自愈状态机。

## 1. 空间划分与规则接口（R1、R2）

`H` = 对原始不可变项目 ID 的 UTF-8 字节做 SHA-256，取前 10 字节，无填充小写 Base32 编码（16 位）。它只负责定位；原始项目 ID 注解才是核对依据。例：`demo-shop` 对应 `65erd6a6ooggqdrg`。

| 规则及文件（根 `internal/ns/`） | 目标与名称 | 首次创建方 | 保存的资源 |
| --- | --- | --- | --- |
| `devops.go` · `ns.DevOps` | 管理集群 `pdo-H` | DevOps 首次创建项目内对象 | `RepoConn`、`Application`、`Env`、受管 Git 原件和项目镜像凭据原件 |
| `devops.go` · `ns.DevOpsCI` | 管理集群 `pdoi-H` | `RepoConnReconciler` 确认需要 PaC 后 | PaC Repository 与投影 Secret、Tekton 执行及其 Pod |
| `devops.go` · `ns.DevOpsCD` | `Env.spec.location` 的 `pdod-H-<envID>` | `EnvReconciler` | 环境共享工作负载与镜像凭据副本 |
| `cloudrun.go` · `ns.CloudRun` | 服务地域的 `pcr-H` | CloudRun 首次部署运行态 | Knative 资源与版本凭据快照 |

`plateau` 继续承载平台及内置 Task，`argocd` 继续承载 GitOps 派生对象。项目本身不建空间；应用删除或流水线解绑不回收项目级管理/CI 空间；仅环境空间随 `Env` 显式删除回收。

### `infra/k8s` 规则契约

`infra/k8s` 提供 `ProjectNsRule` 与 `ScopedNsRule` 两个具名结构体（仅含 `Product`、`Prefix` 字段，前缀不含尾部连字符）。`internal/ns` 集中声明四条规则实例，`infra/k8s` 不反向导入业务包。

- `ProjectNsRule.Name(projectID)` 与 `ScopedNsRule.Name(projectID, scope)` 只计算名称，校验项目 ID 与 DNS-1123 标签合法性；`ScopedNsRule` 限定 `scope` 为 1–40 字符，`pdod-H-<envID>` 整名最长 62 字符。
- 读路径调用 `Get` / `Verify` 核对现存 Namespace，绝不调用 `Ensure`；列表查询在按地域/项目读取前核对一次空间，不存在返回空列表或未找到，归属不符返回冲突错误。
- 写路径调用 `Ensure` 按需创建并返回已核对的 `*corev1.Namespace`（并发 `AlreadyExists` 时重读核对归属）。管理与 CI 空间传空 `location`；地域工作负载空间（CD、CloudRun）传入目标地域。
- 环境回收调用 `ScopedNsRule.Delete`，先核对归属（含 `owner-uid == Env.UID`），再以 `Preconditions{UID: &obj.UID}` 发起条件删除；仅在目标集群确认 `NotFound` 时返回 `gone=true`，处于 `Terminating` 时返回 `gone=false` 继续等待。
- 迁移全部调用方后移除旧 `WorkloadNSName`、`ScopedWorkloadNSName`、`EnsureWorkloadNS`、`EnsureScopedWorkloadNS`、`DeleteScopedWorkloadNS`。

## 2. 归属元数据与调谐原则（R1、R3）

### Namespace 元数据

下表键名均带 `plateau.dev/` 前缀（原有 `managed-by=plateau` 继续支持 trust-manager 分发本地 CA）：

| 位置 | 键 | 规则 |
| --- | --- | --- |
| Label | `managed-by`、`product` | 固定为 `plateau` 与对应产品（`devops` / `cloudrun`） |
| Label | `scope` | 仅 CD 空间写入并核对环境 ID；项目级空间不带该标签 |
| Label | `project-id` | 项目 ID 满足 K8s Label 值约束（≤63 字符）时创建即写入，供筛选查询；若存在且与项目 ID 不符则报冲突 |
| Label | `workload-namespace` | 仅地域工作负载空间（CD、CloudRun）创建时写 `"true"` 供既有网关路由选择，管理与 CI 空间不写 |
| Annotation | `project-id` | 必填权威项目 ID，逐字节匹配原始 ID |
| Annotation | `location` | CD 与 CloudRun 必填并匹配目标地域，防止不同地域别名静默共用同一物理空间 |
| Annotation | `owner-uid` | CD 空间绑定源 `Env.UID` |

### 派生对象归属与并发约定

1. Controller 仅调谐 `ns.DevOps` 受管管理空间内的源 CR，从管理空间 `project-id` 注解获取权威项目 ID。正在终止的 Namespace 不允许新写入。
2. 跨空间派生对象（PaC `Repository`、投影 Secret、Argo `Application`、`AppProject`）创建时写入 `managed-by=plateau`、业务定位标签及 `plateau.dev/owner-uid`（对应源 CR 或管理 Namespace 的 `UID`）。更新前核对归属，异主或正在终止报冲突，不静默覆盖。
3. 删除受管对象先核对归属，再携带 `Preconditions{UID}` 执行条件删除，防止误删同名重建的替代对象（不附加 `ResourceVersion` 前提，避免因控制器正常刷新 `status` 触发假冲突）。
4. 同步 API 冲突映射为 `409`（各公开 Proto `ErrorReason` 声明对应的 `*_ERROR_REASON_CONFLICT`），集群不可达映射为 `503`。Controller 异步失败写入清晰的 `Ready=False` Condition 与原因，不将令牌、Secret 明文、kubeconfig 或第三方响应正文写入状态与日志。

## 3. CI 按需初始化与读写分流（R2、R5）

- **建连意图与默认行为**：沿用 `RepoConn` 现有 `secretRef`、`auto_setup_webhook`、`SetupRepoWebhook` 与 `Application.spec.source.connRef`，不新增 `ci_enabled` 字段。Console 区分建连入口：项目设置普通建连和部署目标建连默认不勾选自动配置 Webhook，弹窗重开重置初值，编辑不重配旧 Hook；源码建连保留可用时的自动配置默认项。后端 `biz/repo_conn.go` 仅响应显式 Hook 请求，不把“有 Token”当作启用 CI。
- **PaC 与 Secret 投影**：`RepoConnReconciler` 判定非 `generic` 且（存在有效 Webhook 密钥或被活动 `Application.spec.source` 引用）时才 `Ensure` `pdoi-H`，在 `pdoi-H` 内做 URL 冲突检查、同步 Git 凭据/Webhook 副本 Secret 并创建同名 PaC `Repository`（注入 `plateau_project_id`）。无两者时清理该连接在 `pdoi-H` 的投影，清理路径绝不创建 `pdoi-H`。源 Secret 临时读取报错按调谐错误处理，不误判为解绑。
- **管理与执行查询分离**：Git 仓库定义、`RepoConn`、`Application` 从 `pdo-H` 读取；活跃 `PipelineRun`/`TaskRun`/Pod、日志流与 Tekton Results 归档从 `pdoi-H` 读取。无 `pdoi-H` 时执行列表返回空、详情返回未找到。执行诊断脱敏剥离实际 `pdoi-H` 空间名。
- **项目镜像凭据共享原件**：`pdo-H` 中的 `Secret/plateau-registry` 为项目唯一原件，由注入各 Reconciler 的共享协调器通过进程内 `singleflight` 合并同项目并发首次签发并统一规范化 `RegistryHost`；原件有效时零 RPC，读取错误或异主不重签发。`pdoi-H` 与各就绪 `pdod-H-<envID>` 仅同步 `.dockerconfigjson` 副本；本地副本通过 Watch（由所在 Namespace 的 `project-id` 反查管理空间）自愈，远端环境结合周期重调谐同步。

## 4. 环境与 GitOps 派生对象（R2、R3、R5）

- **`Env` 与目标集群**：`Env.spec.location` 保持不可变，环境 ID 限定 1–40 字符。`EnvReconciler` 通过 `Pool.ClusterUID`（`kube-system` UID）识别物理集群并记录在 `EnvStatus.targetClusterUID`：首次确认集群与 `Ensure` 目标 `pdod-H-<envID>`（绑定 `owner-uid=Env.UID`）、同步镜像凭据和 `AppProject` 后一次性更新状态；后续若同一 `location` 被改指到不同 `ClusterUID` 的物理集群则报冲突，防止在删环境时误把新集群的 `NotFound` 当作旧集群已回收。删除 `Env` 时核查无 `Application` 引用及在途 Argo 目标，撤出 `AppProject` 目的地并在同一物理集群确认 `pdod-H-<envID>` 实际消失后才移除 Finalizer。
- **消除 Argo Application 拼接碰撞**：`ArgoApplicationName(projectID, appID, envID)` 统一生成 `pdo-<可读前缀>-<16位摘要>`。可读前缀取 `<appID>-<envID>` 前 42 个 ASCII 字符并去尾部连字符；摘要取 `(projectID, appID, envID)` 4 字节大端长度分帧 SHA-256 前 10 字节的无填充小写 Base32（总长 ≤63）。Argo `Application` 标注源 `Application.UID`（`owner-uid`）及业务标签，更新与删除前核对归属；级联删除前额外确认目标 `Env` 的集群与空间归属未变。`Application.status.targets` 保持简洁（记录 `env`、`location`、`targetNamespace`、`argoApplication`），不额外维护多层 UID 检查点。
- **共享 `AppProject`、仓库与集群 Secret**：`AppProject` 以 `pdo-H` 命名并绑定管理空间 `UID`，仅在完整读取项目内 `RepoConn` 与就绪 `Env` 后汇总 `sourceRepos` 和 `destinations`。`argocd` 仓库 Secret 绑定源 `RepoConn.UID`；`ClusterSecretReconciler` 将启用 DevOps 的可移植远端集群 Secret 投影至 `argocd/Secret/cluster-<location>`（记录源 Secret 名称与 `owner-uid`），源删除或失效时按 `source-secret` 标签及记录的归属清理对应投影。

## 5. CloudRun 短码域名与配套设施（R4、R5）

- **标识与短码计算**：服务端与 Console 同步禁止 `service_id`（最长 30）与非空流量 `tag`（最长 15）包含 `--`。地域短码对长度分帧的 `(projectID, locationID)` 取 SHA-256 Base32 前 10 位，独立于 Namespace 项目码。
- **目录与运行态一致性**：PostgreSQL `services` 表仅新增非空不可变列 `route_code` 与 `(route_code, service_id)` 唯一索引（保留原 `(project_id, location_id, service_id)` 唯一索引，不增加可变集群/运行态 UID 列，也不在数据库事务内执行远端 K8s 调用）。创建时先写目录行，再在目标地域 `pcr-H` 创建快照 Secret 与顶层带 `plateau.dev/route-code`、`plateau.dev/service-uid` 的 Knative `Service`；创建失败按本目录 `uid` 补偿清理已建运行态资源后删除目录行。更新与删除核对 `plateau.dev/service-uid == catalog.Uid`，删除采用 `Preconditions{UID}`。
- **Knative 域名模板与可观测配套**：`deploy/k8s/operators/base/knative-serving.yaml` 的 `tag-template` 设为 `{{.Tag}}--{{.Name}}`；域名模板按 `plateau.dev/service-uid` 区分 CloudRun 受管服务（渲染 `{{.Name}}-{{index .Annotations "plateau.dev/route-code"}}.{{.Domain}}`，缺短码拒绝渲染）与非受管服务，内网 `cluster-local` 保持原行为。`deploy/k8s/otel/daemonset.yaml` 采集范围切换为 `pcr-*`；`Tiltfile` 为 `cloudrun`、`devops`、`controller` 增加 `internal/ns` 监听；`deploy/docker/controller.Dockerfile` 包含 `internal/ns` 源码构建范围。

## 6. 本地重置原则（R6）

以 `just dev-reset` 空库和全新部署为唯一初始化路径，不提供旧表增量迁移、旧 `pcp-*` 双读回退或残留对象自动接管清扫逻辑。
