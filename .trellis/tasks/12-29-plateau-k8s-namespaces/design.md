# Plateau Kubernetes 命名空间重构：技术设计

本设计对应 [R1–R6](prd.md)，与[实施及验收清单](implement.md)一起评审。统一切换读写路径，不做新旧空间双读、双写或按前缀批量接管。这里的资源归属校验用于防止调谐错误，不改变用户、服务账号、Git、OCI、OpenFGA 或网关的授权策略。新增应用网关不在交付范围内。

## 1. 谁创建什么（R1、R2）

`H` = 对原始不可变项目 ID 的 UTF-8 字节做 SHA-256，取前 10 字节，无填充小写 Base32 编码。它只负责定位；原始 ID 才是核对依据。不使用显示名、slug、地域或公网短码。例：`demo-shop` 对应 `65erd6a6ooggqdrg`。

| 规则及文件（根 `internal/ns/`） | 目标与名称 | 首次创建方 | 保存的资源 |
| --- | --- | --- | --- |
| `devops.go` · `ns.DevOps` | 管理集群 `pdo-H` | DevOps 首次创建项目内对象 | `RepoConn`、`Application`、`Env`、受管 Git 原件和项目镜像凭据原件 |
| `devops.go` · `ns.DevOpsCI` | 管理集群 `pdoi-H` | `RepoConnReconciler` 确认需要 PaC 后 | PaC Repository 与所需 Secret、Tekton 执行及其 Pod |
| `devops.go` · `ns.DevOpsCD` | `Env.spec.location` 的 `pdod-H-<envID>` | `EnvReconciler` | 环境共享工作负载与本地镜像凭据副本 |
| `cloudrun.go` · `ns.CloudRun` | 服务地域的 `pcr-H` | CloudRun 首次部署运行态 | Knative 资源与版本凭据快照 |

`plateau` 继续承载平台及内置 Task，`argocd` 继续承载 GitOps 派生对象。项目本身不建空间。应用删除不回收项目级空间；最后一条流水线解绑也不删除 CI 空间和运行历史。仅环境空间跟随 Env 显式删除，不引入扫描清理器、Namespace CRD 或映射表。

### 规则接口

`infra/k8s` 提供两个具名结构体，均只有 `Product`、`Prefix` 两个字段。前缀不含尾部连字符。管理、CI、CD 的产品均为 `devops`，CloudRun 为 `cloudrun`。`internal/ns` 集中声明实例，运行时不改写。产品代码依赖声明，`infra/k8s` 不反向导入业务包。

- `ProjectNsRule.Name(projectID)` 与 `ScopedNsRule.Name(projectID, scope)` 只计算名称，返回 `(string, error)`。保留现有项目 ID 校验，拒绝空前缀、空产品、空作用域和不合法 DNS 名，不隐式裁剪。CD 先用业务规则校验环境 ID（1–40），整名最长 62。四个前缀互异，固定长度项目码后只有一段可变值。
- 读路径使用相同规则验证已存在对象，绝不调用 `Ensure`。将定位与核对分开：名称仅供展示或构造查找键；读取项目内对象前核对空间，批量读按实际集群和空间每次请求只核对一次。不存在按原接口返回空列表或未找到，异主不可作为空结果或返回其内容。
- 写路径使用规则的 `Ensure`，返回已核对的 Namespace（含 UID），而不是只返回名称。管理侧用现有控制集群客户端；地域工作负载用 `Pool.ClientFor(location, rule.Product)`。调用方显式传入实际客户端及所属地域、需要绑定的源 UID；控制面空间不强加地域注解。把校验、首次创建与竞争重读集中在 `infra/k8s/namespace.go`。环境删除调用 `ScopedNsRule.Delete`，需要来源和目标的已核验身份。无泛型、可选参数链或注册表。
- 迁移全部调用方后删除旧 `WorkloadNSName`、`ScopedWorkloadNSName`、`EnsureWorkloadNS`、`EnsureScopedWorkloadNS`、`DeleteScopedWorkloadNS`。不依赖 `pcp-*` 反解项目。当前已部署规则和调用点见[现状记录](research/namespace-ownership.md)。

## 2. 归属和并发（R1、R3）

### Namespace 元数据

下表省略 `plateau.dev/`。`purpose`、`project-hash` 不写入。原有 `managed-by=plateau` 继续支持 trust-manager 分发本地 CA。

| 位置 | 键 | 判定 |
| --- | --- | --- |
| Label | `managed-by`、`product` | 必须为 `plateau` 和预期产品 |
| Label | `scope` | 仅 CD，精确等于环境 ID；项目级不带作用域 |
| Annotation | `project-id` | 必须逐字节等于原始 ID，不回退到查询标签 |
| Label | `project-id` | 值合法时供筛选；缺失可在写路径修复，冲突先停，超长值不截断 |
| Annotation | `location` | CD、CloudRun 必须匹配目标地域；不同地域别名不得静默复用同一空间 |
| Annotation | `owner-uid` | CD 绑定来源 Env 的 `metadata.uid` |

`workload-namespace=true` 是现有访问能力，不是身份证明。保留既有 CD 工作负载与 CloudRun 对现有选择器的依赖，不把它作为公共创建默认值写给管理和 CI 空间。不改 Gateway、监听器、证书或路由授权策略。不得因修复普通标签而给不匹配的空间补上访问能力。

### 创建、更新、清理的共同约定

1. 用可信请求中的项目 ID 或已核对的管理空间注解构造期望身份。Controller 仅处理 `ns.DevOps.Name(projectID)` 精确匹配的受管源 CR；受管候选有冲突时报告错误，不静默接管。以直接读取得到的当前源 UID、删除状态及版本作为写入依据，不能仅信任事件或缓存。
2. 只在明确的创建路径对已确认的 `NotFound` 执行创建。并发 `AlreadyExists` 重读并重新核对；正在终止的空间不得写入或绑定。对缺失、相矛盾的归属数据报冲突，已有对象不是可重用的空壳。先验证，再仅变更归己方维护的字段；保留无关标签、注解、Finalizer、运行状态。不因重复事件无条件更新或自激。
3. 对跨空间对象用来源名称、受管标记、源 UID 和业务键联合校验，不设跨空间或跨集群的 `ownerReferences`。读取、更新、删除、变更级联标记、失败补偿共用相同检查。标签查找只产生候选；对已记录的绑定另按精确键取回，避免对象标签丢失后被漏清理。
4. 更新带 `resourceVersion`；删除带最近一次核对的 UID 和 `resourceVersion` 前提。遇到写冲突重读重判，不把换了 UID 的替代对象当重试目标。已绑定目标缺失时仅在来源仍有效且允许重建的路径重新创建；同名现存替代对象不接管。删除时只把已核实目标集群中对象的 `NotFound` 视为完成。终止中则等待实际消失；无可用连接、读取失败或归属不明保留 Finalizer。
5. 输入错误沿用现有参数错误；同步写入冲突映射既有 `409`，不可达沿用集群不可用错误。异步失败写 `Ready=False` 和具体依赖的 Condition、`observedGeneration`、可定位的对象类别与原因；不得输出令牌、Secret 内容、kubeconfig 或第三方错误正文。依赖变化入队，暂态故障退避重试，不把永久冲突当成功。

## 3. CI 初始化与读写分流（R2、R5）

### 唯一判断

沿用 `RepoConn` 的 `secretRef`、`auto_setup_webhook`、`SetupRepoWebhook` 和 Application 的 `source.connRef`。不新增 `ci_enabled`。Console 传递建连场景，关闭并重开时重置初值，编辑不重配旧 Hook，用户显式操作优先。服务端不把“有 Token”解释成启用 CI。

| 情况 | Console / 后端写入 | Controller 行为 |
| --- | --- | --- |
| 项目设置普通建连、从部署目标建连 | 默认不勾选自动配置；不主动生成 Hook 密钥 | 无源码引用、无 Hook 时不创建 CI 空间，PaC 为 `NotRequired` |
| 主动自动配置、手工配置有效密钥或单独 Setup | 沿用现有 URL、凭据、冲突预检及远端调用 | 支持 PaC 时，即使尚无应用也准备 CI 与 Repository |
| 从源码位置建连或后续绑定已有连接 | 源码新建保留可用时的自动配置选项；应用写入真实 `source.connRef` | 有源码引用即需要 PaC；未完成远端 Hook 不声称可收事件，不隐式改写用户的 Git 设置 |
| 复用、移除或切换引用 | 分别计算活动源码引用和部署引用 | 二者复用不重复投影；最后一个源码引用解除后，仍有独立 Hook 就保留 PaC；无二者才清理该连接的 CI 投影 |
| `generic` 或失效的 Secret 引用 | 保留不支持/凭据错误语义 | `generic` 不建 PaC；缺失的已引用 Secret 先报未就绪，不将临时读取失败解释成解绑 |

### 投影和事件

- `RepoConnReconciler` 从管理空间收集引用及读取原件。需要 PaC 才确保 CI 空间，在 CI 内检查 URL 冲突，按同一连接 ID 生成 Repository。先同步所需的 Git Token、Webhook 密钥到同空间 Secret，再引用副本 `name/key`；用户名仍按已有协议传递。无凭据的公开仓不创建空 Secret。保留 `plateau_project_id` 参数、Console 回跳及现有 `status.pacRepoName`。需要私有部署仓时，Argo 仓库 Secret 仍从管理原件投影，不依赖 CI 是否存在。
- 管理侧原件先创建再写 CR 的窗口沿用冲突预检；失败仅撤销该次创建且 UID 一致的原件。CR 成功后以实际连接 UID 绑定受管原件；绑定前不投影身份不明的同名 Secret。轮换、清空和 URL 改动沿用字段掩码及禁止凭据转投规则，删除无用副本键，不复制非必要字段。
- 对 CI Repository 和副本保存 `project-namespace`、`conn-name`、源 RepoConn UID。源 CR、引用的 Application、源 Secret 及受管投影事件映射回管理空间的连接键；旧、新引用都应入队。更新仅在期望有差异时写入。删除有引用的连接仍阻塞；其他连接先清理自己的 PaC Repository，再清 CI 副本、Argo 仓库 Secret 和受管原件，最后释放 Finalizer。清理路径不创建 CI 空间。
- Git 定义、RepoConn 和 Application 上下文仍从 `pdo` 读取。`pipeline_run_repo.go` 明确区分 `managementNS` 和 `ciNS`，不能整体替换 `resolveProjectNamespace`。活跃 PipelineRun、TaskRun、Pod、详情诊断、制品补查、日志 SSE 和 Tekton Results 的 parent 均走 `pdoi`。无 CI 的新项目列表为空，详情按未找到处理，不发起初始化。保留 UID 去重、实时优先、归档分页、不可用降级、Pruner 后的日志回查和项目隔离；不扫描旧空间。诊断改为移除实际运行空间名，不把平台空间、Pod 或凭据定位符泄露到结果中。

### 镜像凭据仅变更存放与同步

管理空间的 `plateau-registry` 是唯一受管原件。复用现有签发实现，由 `controller/cmd/main.go` 向现有协调器注入同一份按项目合并并发请求的原件获取逻辑；先直接读，缺失时在串行段内重读再签发。当前单副本部署切换时保证无双写者；不得把进程内互斥当作未来多副本分布式锁。现有原件完整时零签发调用。读取错误、异主对象不能触发重新签发。

CI 首次启用和 Env 首次创建均可独立取得原件，不要求已存在 Application。将 `.dockerconfigjson` 投影到 CI 和每个就绪环境，保留模板中的 `plateau-registry`、PaC 的 `git_auth_secret` 及 `plateau` 内的 cluster resolver Task。CI 的项目级镜像副本属于管理 Namespace，而非某一个 RepoConn；环境副本属于 Env。按稳定源身份校验后比较实际类型和数据，副本非空也要处理轮换，丢失只补副本。源变更按管理空间入队；本地副本监听，远端结合 Env 重调谐及有间隔的复查，不在管理集群 Watch 远端对象。原件无法取得时明确未就绪，不用空值覆盖已有副本。无须分拆账号或调整现有授权。

## 4. 环境与 GitOps 派生对象（R2、R3、R5）

### Env 与目标集群

保持 `Env.spec.location` 不可变。沿用 `Pool` 产品准入、本地 `https://kubernetes.default.svc` 和远端可移植 kubeconfig；管理资源不随目标地域移动。调谐一次使用同一已解析目标，凭据变更后重新核验。复用 `kube-system` UID 识别物理集群（`Pool.ClusterUID`），不能只凭 location 字符串或 URL 推断集群未变。

- 在 `EnvStatus` 保留 `targetNamespace`，新增内部 `targetClusterUID`、`targetNamespaceUID`。先记录目标集群身份再创建；创建并核对 `owner-uid=Env.UID` 后记录实际 Namespace UID，再下发凭据、宣告 Ready。若创建后状态写入中断，只允许从同一集群、同一 Env UID 的对象恢复首次绑定。暂时失联时保留已记录的身份，不被空状态抹掉。绑定后同名不同 UID 或地域换集群，报告冲突而非重绑。
- `Application` 仅使用当前代就绪、未删除且通过上述绑定检查的 Env。服务端展示可用 `ns.DevOpsCD.Name` 推导预期值，但推导值不能作为可部署证明。`status.targets` 继续输出实际 Argo 名称供 Console 外链，内部增加 `envUID`、`argoApplicationUID` 保存既有绑定；不扩展公开 Proto。失败时保留尚未清理的绑定和 UID，不以空切片抹掉删除线索。
- 删除先在 API 查状态及实时引用，Controller 再查当前引用与尚未完成清理的 Argo 目标。仍在使用、集群身份不符或地域离线均不得释放 Finalizer。撤出对应 AppProject 目的地后，在同一集群核对并条件删除目标空间，确认消失才结束。未曾绑定且未创建的 Env 无须伪造 UID；若创建结果不明，先查证。新绑定拒绝删除中的 Env。沿用显式删除环境会移除该空间内资源的产品语义。

### 消除多段拼接冲突

`controller/internal/controller/devops/unstructured_helpers.go` 中的 Argo Application 名称改为 `pdo-<可读部分>-<摘要>`。可读部分取 `<appID>-<envID>` 前 42 个 ASCII 字符并去尾部连字符。摘要为 16 位小写无填充 Base32：将原始 `(projectID, appID, envID)` 依次编码为 4 字节大端字节长度加 UTF-8 内容，取 SHA-256 前 10 字节编码。短名称也始终带摘要，总长不超过 63。身份不含显示名、版本、Git 路径或 UID。`api-v2/prod` 和 `api/v2-prod` 即使可读部分一样，摘要输入也不同。摘要不是所有权证明。

| 派生对象 | 归属及处理 |
| --- | --- |
| `argocd/Application` | 校验精确名称、受管标记、管理空间、应用与环境 ID、源 Application UID、Env UID 和已绑定的 Argo UID。先核实各目标再写入，不能因同名覆盖他人的 labels 或 spec。清理移除目标用上次绑定和当前归属，不以 `keepNames` 或列表标签单独授权。 |
| `argocd/AppProject` | 名称使用管理空间名，绑定管理空间 UID。由活动仓库及已核验 Env 汇总 `sourceRepos` 和 `(server, namespace)`，保留既有 OIDC 组和资源限制。读依赖出错不提交不完整快照；并发更新重新计算。单个应用删除不删除共享对象。 |
| `argocd` 仓库 Secret | 由管理空间和连接 ID 定位，绑定源 RepoConn UID。清理前读回核对，不能只按名称删除。 |
| `argocd` 集群 Secret | 按 location 定位，校验源 Secret 的完整键、UID、类型和地域。撤销、删除、改名时只清理当前来源的投影。源已不存在时重读确认无替代源，只处理带可验证来源和受管标记的投影；存在不同 UID 的同名源则报冲突。 |

跨空间 Argo 清理前先核对归属，再按用户原有删除策略保留工作负载或显式级联。移除目标默认不级联。更改 Argo Finalizer 后按新版本执行条件删除。若选择级联且目标集群或 Namespace 已替换，禁止引发对替代空间的级联。同步失败不以缺目标为由提前清理其他部署；重试须能从部分成功继续。保持 `unstructured` 访问，不增加 Argo SDK。

## 5. CloudRun 与配套设施（R4、R5）

服务、事件、Revision、诊断、凭据和日志使用统一的 `pcr` 名称，按地域客户端分别核对；通配列表按地域分组，沿用单地域不可达的降级。保留目录 UID、Knative 对象 UID、Revision UID 及日志中的物理集群 UID 检查。服务删除只清该服务，保留共享空间及其他服务。继续复用单表目录和只读日志查询，不建域名服务或新 CRD。

1. 服务端和 Console 同步禁用服务 ID 与非空标签中的 `--`，其余字符、最大长度、流量校验不变。由 CloudRun 用第 4 节的长度分帧方式编码 `(projectID, locationID)`，对 SHA-256 结果做无填充小写 Base32，取前 10 字符。它与项目码分开计算，不取 Namespace 子串。
2. `services` 从空库直接创建不可变、非空的 `route_code` 和 `(route_code, service_id)` 唯一索引，原三元组索引保留。仅 `CreateCatalog` 在新增记录时写入短码。不同服务共享地域短码，主名与预览以 `--` 区分，无需为每个流量标签建表。同一业务键沿用重复创建错误，跨身份争用同一地址返回 `409`，不覆盖、不随机换码。
3. 创建 Knative Service 时在顶层写 `plateau.dev/route-code` 注解，更新时保持不变且校验归属，不能由租户传入。`deploy/k8s/operators/base/knative-serving.yaml` 的 `tag-template` 使用 `{{.Tag}}--{{.Name}}`。公网模板按既有 `plateau.dev/service-uid` 判断是否为 CloudRun 管理的服务；受管分支只渲染 `{{.Name}}-{{index .Annotations "plateau.dev/route-code"}}.{{.Domain}}`，缺码不能发布，不从 Namespace 推导地址。独立的非受管服务继续使用其集群域名规则，不按短码是否存在选择分支。验证顶层注解透传 Route、实际 HTTPS 主入口和预览、内网 `cluster-local` 可见性。API 读取 Knative 实际状态，不由前端猜 URL。
4. 先核对目录与运行态身份再更新或删除。创建失败沿用运行态补偿后释放目录；删除及失败补偿时，必须能确认本实例的旧路由已退出才释放地址。集群不可达或仍在终止时保留记录供重试，不跨项目强占。使用同一 `*.run.<domain>` 通配证书，最长主段 41、预览段 58。`tag-template` 为集群级配置，切换前盘点非 Plateau 流量标签的影响，不能假设仅影响受管服务。见[上游依据](research/application-ingress.md)。
5. `deploy/k8s/otel/daemonset.yaml` 的采集范围由 `pcp-*` 改为 `pcr-*`，保留 `user-container`、可信集群 UID 和 Revision UID 过滤。CI 继续走 Tekton 和 Results，不导入 CloudRun 日志通道。Tilt 仅为直接依赖的两个后端及 Controller 增加 `internal/ns` 监听。控制器 Docker 构建需包含实际本仓依赖，不仅复制 `controller/`；沿用服务镜像的根上下文与 `.dockerignore` 排除规则。

## 6. 本地重置与失败处理（R6）

以空库和全新部署为唯一初始化路径。使用 `just dev-reset`（`justfile:197`），不提供增量迁移、过渡列、数据回填、旧名探测、补旧元数据、旧格式 URL 或历史查询分支。重置后的新资源走正常创建过程，失败则修正新实现，不通过旧版本读写新数据。

`Tiltfile:83` 至 `:89` 保留 Namespace、CRD 与本地根 CA 等对象；动态创建的工作负载并非都会被 Tilt 清除。仅在操作时核对实际影响，不为残留对象编写识别、接管或清扫逻辑。命令外资源若占用目标或仍在写入，报告具体冲突并单独处理，不自动扩大删除范围。详见[实施计划](implement.md)。
