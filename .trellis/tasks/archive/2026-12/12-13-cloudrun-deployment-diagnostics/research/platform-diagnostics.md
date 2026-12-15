# Railway、Google Cloud Run、Vercel：一次失败部署如何排查

对照 [PCR 原始 PRD](../prd.md) 的 R1 至 R5、AC1 至 AC5。依据三家官方手册、公开 API 与界面示例，未登录三家控制台做实测。下文的 PCR 建议是调研结论，不是已确认的需求。

## 先看真实故障：应用在 9898，配置写成了 9847

同一个进程可以在运行，但无法从平台指定的端口接收请求。三家产品的发布条件不同，不能把一家的状态词直接套到另一家。

| 产品 | 新版本怎样接到请求 | 出错后用户能看到什么 |
|---|---|---|
| Google Cloud Run | [默认部署健康检查](https://docs.cloud.google.com/run/docs/deploying#disable-health-check)会启动实例等待启动探测通过，失败版本不接流量。部署检查能显式关闭。未自定义启动探测时使用[默认 TCP 检查](https://docs.cloud.google.com/run/docs/configuring/healthchecks)。 | [排障示例](https://docs.cloud.google.com/run/docs/troubleshooting)给出版本、不能服务、预期 `PORT` 和等待超时，列出端口配置错误或启动过慢等可能原因。不声称已发现应用真正监听的另一个端口。 |
| Railway | 配置了 [Healthcheck](https://docs.railway.com/deployments/healthchecks) 才会等 HTTP 检查返回 2xx 再激活，超时标记失败；未配置时容器启动即可 [Active](https://docs.railway.com/deployments/reference)。检查不持续监控上线后的业务；挂载卷的服务另有停机限制。 | [Application Failed to Respond](https://docs.railway.com/networking/troubleshooting/application-failed-to-respond) 将入口 502 解释为代理联系不上应用，建议对照目标端口、应用监听地址、`PORT` 和负载。502 本身不能确定是端口错。 |
| Vercel | [Container Runtime](https://vercel.com/docs/functions/runtimes/container) 运行项目构建的 OCI 镜像，默认路由到 80，可由项目 `PORT` 覆盖。[Deployment Checks](https://vercel.com/docs/deployment-checks) 控制生产域名分配，与容器监听检查不同。 | [官方迁移说明](https://vercel.com/kb/guide/kubernetes-manifests-to-vercel-json)明确举例：目标端口与应用不一致时，看似部署完成仍可能不可达。平台管理实例生命周期，没有对应的 Kubernetes 探针配置表单。 |

PCR 已有默认就绪检查。`user-container` 的输出可能只有「已监听 9898」；拒绝连接 `9847` 的记录来自另一个容器 `queue-proxy`；Kubernetes 事件可能只有代理 `8012` 超时。**仅归档应用输出不能重建这次故障。** 上一就绪版本配置为 `9898` 只是对照，不能由此推断新版一定监听 `9898`。[本地记录](../prd.md#confirmed-facts) · [探针机制](https://knative.dev/docs/serving/services/configure-probing/) · [现有日志读取](../../../../app/cloudrun/service/internal/data/revision.go#L246-L254)

## 服务、版本、请求是三件事

| 场景 | Google Cloud Run | Railway | Vercel |
|---|---|---|---|
| 最新一次失败，上一版仍服务 | [Service API](https://docs.cloud.google.com/run/docs/reference/rest/v2/projects.locations.services) 分开给出最新创建版、最新就绪版、已观测分流与失败条件。调谐中字段可能暂时不匹配；失败后保留上次服务状态，初次创建则可为空。 | [部署列表](https://docs.railway.com/deployments/reference)逐次记录 `Deploying`、`Failed`、`Active`、`Crashed`。有健康检查时，新版通过后旧版才退出。 | [部署 API](https://vercel.com/docs/deployments) 的 `READY` 指构建已就绪；`ROLLING` 表示只承接部分生产流量，`PROMOTED` 才是全部。可以[先部署，后分配生产域名](https://vercel.com/docs/deployments/promoting-a-deployment)。 |
| 可用版本不止一个 | [允许 0% 带标签预览和多版本分流](https://docs.cloud.google.com/run/docs/managing/revisions)，[切流不是瞬间完成](https://docs.cloud.google.com/run/docs/rollouts-rollbacks-traffic-migration)。[v1 服务条件](https://docs.cloud.google.com/run/docs/reference/rest/v1/namespaces.services#ServiceStatus)区分配置就绪与路由就绪。 | [部署重叠期](https://docs.railway.com/deployments/reference)用于新旧交接。未在查阅的服务文档中发现与 PCR 相同的版本权重表，不能借此设计百分比语义。 | [Rolling Releases](https://vercel.com/docs/rolling-releases)把候选部署和当前生产部署分别展示，支持比较指标、推进或终止放量。 |
| 缩零与线上异常 | [按请求从零扩容](https://docs.cloud.google.com/run/docs/about-instance-autoscaling)，[系统日志](https://docs.cloud.google.com/run/docs/logging)记录实例启动原因。[启动、存活、就绪检查](https://docs.cloud.google.com/run/docs/configuring/healthchecks)各有职责。 | 可选 [Serverless](https://docs.railway.com/deployments/serverless) 按出站流量判断休眠，首个请求可唤醒。[崩溃重启](https://docs.railway.com/deployments/deployment-actions)另行处理。 | [容器函数](https://vercel.com/docs/functions/runtimes/container)按空闲时间缩容；运行期调用错误在[函数排障](https://vercel.com/docs/functions/troubleshooting)与请求日志中处理。 |

路由分配回答「新请求应送往哪个版本」，请求记录回答「请求是否成功」。旧版本占 100% 时可以说「主入口仍指向 00001（100%）」，不能据此承诺所有请求成功。若只有目标配置或过时的分配结果，应避免把它写成当前线上情况。[PCR 分流来源](../../../../app/cloudrun/service/internal/data/service_knative.go#L246-L263) · [已有 0% Tag 与分流测试](../../../../app/console/web/src/features/cloudrun/traffic.test.ts#L24-L48)

PCR 的实例列还有一层容易误读的含义：[Knative `actualReplicas`](https://github.com/knative/serving/blob/knative-v1.24.1/pkg/apis/serving/v1/revision_types.go#L161-L166)统计**已就绪**的 Pod。即使是已知的 `0 / 1`，应用也可能已经运行、只是未通过检查。建议列名用「就绪 / 期望」，把「应用已启动，正在等待就绪」作为独立说明。详见[本项目实现核对](revision-behavior.md)。

## 从故障摘要到具体日志

| 产品 | 第一入口与下一步 | 历史能查什么 |
|---|---|---|
| Railway | [部署面板实图](https://docs.railway.com/observability/logs-deploy-tab.png)：顶部保留服务、部署 ID、状态和网址；`Details`、`Build Logs`、`Deploy Logs`、`Network Logs` 分页。[项目 Observability](https://docs.railway.com/observability) 跨服务查，具体部署内只查该次日志。 | [应用输出、构建输出、边缘 HTTP 请求](https://docs.railway.com/observability/logs)分开存取，HTTP 记录限公共域名。日志按套餐保留，Free 3 天、Trial/Hobby 7 天、Pro 30 天、Enterprise 最多 90 天。[部署事件](https://docs.railway.com/observability/webhooks)另有通知。 |
| Google Cloud Run | 服务的 [Revision history](https://docs.cloud.google.com/run/docs/managing/revisions) 选版本，右侧查看镜像、内存、变量等。服务的 [Logs](https://docs.cloud.google.com/run/docs/logging) 看请求与容器日志，Logs Explorer 提供更完整过滤；版本状态本身也有 [conditions](https://docs.cloud.google.com/run/docs/reference/rest/v2/projects.locations.services.revisions)。 | Cloud Logging 分容器、请求和 `varlog/system` 系统日志。[`_Default` 日志桶](https://docs.cloud.google.com/logging/docs/store-log-entries)默认 30 天、可调整；[版本回收](https://docs.cloud.google.com/run/docs/managing/revisions)是另一套规则。 |
| Vercel | [构建排障](https://vercel.com/docs/deployments/troubleshoot-a-build)：列表显示失败，详情先给错误摘要，展开阶段看日志。若构建前校验已失败，[没有日志也直接指出错误字段](https://7nyt0uhk7sse4zvn.public.blob.vercel-storage.com/docs-assets/static/docs/concepts/deployments/build-error-no-logs-v2-light.png)。独立 [Logs](https://vercel.com/docs/logs/runtime) 按部署、环境、时间与状态码查运行请求。 | [构建日志](https://vercel.com/docs/deployments/logs)随部署查看，[部署保留](https://vercel.com/docs/deployment-retention)与[运行日志](https://vercel.com/docs/logs/runtime#limits)分开。运行日志 Hobby 1 小时、Pro 1 天、Enterprise 3 天，适用 Observability Plus 时 30 天。[容器输出](https://vercel.com/docs/functions/runtimes/container#observability)可能广播到同一实例的多条在途请求，不能以行数统计事故次数。 |

三家都有按部署或版本回看记录的入口，但没有统一的「所有故障摘要保留 30 天」承诺。日志保留期、部署对象寿命、诊断结果保留期不能混用。也没有证据表明三家都使用常驻跨页横幅、统一五态或独立终端页。这些是本项目的交互选择。

## 原稿八类问题逐项核对

| 现象 | 哪些信息足以指导下一步 | 不应推断 |
|---|---|---|
| 目标端口被拒 | 对照实际探测目标、当前配置及上一就绪版本。若自定义探针另用端口，明确指出探针端口。[Railway 端口指引](https://docs.railway.com/networking/troubleshooting/application-failed-to-respond) · [Vercel 容器排障](https://vercel.com/i/docker-works-locally-fails-in-production) | 一次拒绝不等于永久配置错误；代理端口不是待修改字段。 |
| 检查超时、HTTP 非健康响应 | 写清正在等哪项检查、目标路径或端口、已知返回码和是否仍在重试。[Cloud Run 排障](https://docs.cloud.google.com/run/docs/troubleshooting) · [Railway 健康检查](https://docs.railway.com/deployments/healthchecks) | 只有代理超时不能确定应用拒绝连接。 |
| 镜像拉取失败 | 分开说明镜像不存在、拒绝访问、暂时无法解析。[Cloud Run 条件原因](https://docs.cloud.google.com/run/docs/reference/rest/v2/Condition) · [Railway 私仓](https://docs.railway.com/builds/private-registries) | 进程未启动时不要求用户去查应用输出，不能默认归为密码错误。 |
| 配置、密钥或命令错误 | 已明确是哪个配置时直接定位。环境变量密钥可能在实例启动前读取失败。[Cloud Run 密钥](https://docs.cloud.google.com/run/docs/configuring/services/secrets) · [Vercel 无构建日志案例](https://vercel.com/docs/deployments/troubleshoot-a-build#build-logs-not-available) | 不显示密钥值，不因历史版本与最新变量不同就判缺失。 |
| 容器反复退出 | 区分部署失败、运行后崩溃和平台正常停止，给出已知退出原因、退出码、重启次数。[Railway 部署动作](https://docs.railway.com/deployments/deployment-actions) | 不能仅按一行 stderr 或一个副本退出推断服务中断。 |
| 内存不足 | 有内存超限终止记录时列出限制和排查入口。[Cloud Run 内存超限](https://docs.cloud.google.com/run/docs/troubleshooting#memory) · [Kubernetes 资源限制](https://kubernetes.io/docs/concepts/configuration/manage-resources-containers/) | 不能只看退出码 137 或把通用 503 当成内存不足。 |
| 实例调度失败 | 由[调度事件](https://kubernetes.io/docs/tasks/debug/debug-application/debug-running-pod/)说明资源不足或约束不满足；[Cloud Run](https://docs.cloud.google.com/run/docs/troubleshooting)另有无可用实例的求助路径。 | 不能把所有无实例情况都解释为调度失败。未查到三家承诺直接提供 Kubernetes 调度事件。 |
| 路由未就绪 | 区分容器已就绪、入口未生效和目标未分流。[Cloud Run 路由条件](https://docs.cloud.google.com/run/docs/reference/rest/v1/namespaces.services#ServiceStatus) · [Vercel 发布状态](https://vercel.com/docs/deployments) | 不把域名分配或路由问题写成容器启动失败。 |

## 修复、重试与回滚

- **Railway**：[Staged Changes](https://docs.railway.com/deployments/staged-changes) 展示待发布配置差异，网络改动有例外。[Redeploy](https://docs.railway.com/deployments/deployment-actions) 使用选中部署的代码及构建、部署配置；Rollback 恢复成功部署的镜像与自定义变量；Restart 是另一项操作。[镜像自动升级](https://docs.railway.com/deployments/image-auto-updates)是独立能力。
- **Google Cloud Run**：[修改服务配置创建不可变版本](https://docs.cloud.google.com/run/docs/managing/revisions)，[回滚通过分流完成](https://docs.cloud.google.com/run/docs/rollouts-rollbacks-traffic-migration)，不会重新跑部署健康检查。按标签部署时[在部署时解析摘要](https://docs.cloud.google.com/run/docs/deploying)，该版本使用确定的镜像。
- **Vercel**：[Redeploy](https://vercel.com/docs/deployments/managing-deployments#redeploy-a-project) 在已有部署菜单中触发，可选择构建缓存，适用于项目设置和环境变量变更。[Instant Rollback](https://vercel.com/docs/instant-rollback) 将生产域名指回既有部署，不重建，不应用新变量。不能把它等同于重新构建。

PCR 的[现有回滚](../../../../app/console/web/src/features/cloudrun/traffic.ts#L62-L67)只切流量，最接近 Google Cloud Run。原稿 AC1 的动作实际是改端口后部署，**不要求增加无变更重试或历史配置重放**。若将来引入重试，需区分「同标签」与「同镜像」：[Knative 新建 Revision 时通常解析标签](https://knative.dev/docs/serving/tag-resolution/)，注册表有[可跳过解析的配置](https://knative.dev/docs/serving/configuration/deployment/)。标签从 A 改指 B、首次解析没有摘要时，不能声称必然运行 A。三家资料没有一条共同规则可以代替 PCR 定义重试语义。

## 对原稿的建议，尚未写入需求

1. 采用 Cloud Run 的服务和版本模型。先呈现已确认的主入口指向，再说明最新部署受阻步骤。让「没有就绪版本」「旧版本仍在服」「版本已就绪但路由未生效」有不同表达。
2. 借鉴 Vercel 的摘要和阶段详情、Railway 的部署上下文。摘要指出版本、出错步骤、可查配置和修复动作；原始平台记录脱敏后折叠。保留选中版本进入日志或事件，避免同一段错误在多个区域重复出现。
3. 使用原稿 9898 → 9847 场景验收。明确拒绝时说明哪个端口连不上；只有检查超时则说超时，给可能原因。对比上一就绪版配置，不自动恢复旧配置。应用没启动、已回收或没有上次容器输出时，不把空终端当成原因说明。
4. 原稿 R3 列八类、AC4 标七类。端口和检查失败已有 AC1、AC2，另五类在 AC4，只有入口故障缺少独立验收。可补「版本已就绪但入口尚未生效」的反例，而不用改动就绪机制。
5. 最影响范围的差异是**事后排障的深度**。当前[终端](../../../../app/cloudrun/service/internal/data/revision.go#L180-L216)依赖存续实例，[事件](../../../../app/cloudrun/service/internal/data/revision.go#L379-L444)按当前对象查找。要在无人看守、Pod 已回收后解释故障，需在信息消失前取得必要的原因及归属；要在此之后回放完整应用输出，则需与[路线图中的历史日志专项](../../12-13-cloudrun-roadmap/prd.md#跨业务能力)重新划分范围。两者不是同一项承诺。