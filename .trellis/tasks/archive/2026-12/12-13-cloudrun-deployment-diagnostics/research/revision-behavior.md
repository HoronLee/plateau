# PCR 部署诊断：Knative 实现核对

## 版本与来源

[平台客户端](../../../../go.mod#L90)使用 `knative.dev/serving v0.51.2`；[离线清单](../../../../deploy/k8s/vendor/knative-serving-core.yaml#L7634-L7640)标注 `1.24.1` 并用摘要固定代理镜像。下文按 `knative-v1.24.1` 核对控制器与代理的关键行为，另列 `v0.51.2` 对应实现供查阅。未核实任何正在运行的集群版本。产品对照见[三平台调研](platform-diagnostics.md)。

## 同一模板、重新部署与 Revision

- Plateau 的 `UpdateRuntime` 仅在 `TemplateUpdated` 时重建 `Spec.Template`，仅改流量时只写 `Spec.Traffic`（[平台代码](../../../../app/cloudrun/service/internal/data/service.go#L347-L359)）。[发布版 Service controller](https://github.com/knative/serving/blob/knative-v1.24.1/pkg/reconciler/service/service.go#L175-L245) 比较配置的有效内容，相等时复用现有 Configuration。路由中的跟随最新目标按 `LatestReadyRevisionName` 核对。不能依靠重复提交相同模板来保证生成新版本。
- Configuration controller 为当前 generation 查找已有 Revision；找不到才创建。未指定 `spec.template.metadata.name` 时，Revision 名为 `<configuration>-<generation 五位补零>`；已指定 name 时按该名字查找（[`configuration.go#L59-L96`](https://github.com/knative/serving/blob/v0.51.2/pkg/reconciler/configuration/configuration.go#L59-L96)、[`configuration.go#L277-L309`](https://github.com/knative/serving/blob/v0.51.2/pkg/reconciler/configuration/configuration.go#L277-L309)、[`resources/revision.go#L32-L54`](https://github.com/knative/serving/blob/v0.51.2/pkg/reconciler/configuration/resources/revision.go#L32-L54)）。本仓库的 `buildKnativeRevisionTemplate` 没有设置 Revision template name，只写受管 labels、autoscaling annotations 和容器规格（`app/cloudrun/service/internal/data/service_knative.go:122-164`）。所以当前 API 没有用同配置另起 Revision 的显式身份字段；具体产品契约不在本次调研中决定。
- Revision 的 `latestCreated` 与 `latestReady` 是不同状态：Configuration 会将当前 Revision 记为 `latestCreated`；只有找到 Ready Revision 才更新 `latestReady`（[`configuration.go#L93-L135`](https://github.com/knative/serving/blob/v0.51.2/pkg/reconciler/configuration/configuration.go#L93-L135)）。服务路由的 latest-configuration target 在校验/比较时解析为 `Configuration.Status.LatestReadyRevisionName`，而非最新创建名（[`service.go#L175-L199`](https://github.com/knative/serving/blob/v0.51.2/pkg/reconciler/service/service.go#L175-L199)）。因此新 Revision 未就绪时，旧 ready Revision 可继续作为 latest target；实际承接比例仍须看 Route/Service 的**观测流量状态**，不能仅凭 `latestCreated` 或一个 Revision 的失败条件推断。

## 镜像摘要：跳过、待解析、失败、固定 digest

- [发布版镜像解析器](https://github.com/knative/serving/blob/knative-v1.24.1/pkg/reconciler/revision/resolve.go#L79-L109)先构造拉取凭据；镜像已指定摘要时直接使用，标签指向的注册表在跳过清单中时可以返回空摘要，其他标签通过注册表解析。固定摘要只省去这次标签查询，节点拉取、启动与就绪检查仍可能失败。
- 异步解析未完成时，Revision 保持无 ContainerStatuses，`ResourcesAvailable=Unknown, Reason=ResolvingDigests`；resolver 失败时，当前代码将 `ContainerHealthy=False, Reason=ContainerMissing` 并返回错误（[`revision.go#L80-L137`](https://github.com/knative/serving/blob/v0.51.2/pkg/reconciler/revision/revision.go#L80-L137)、[`background.go#L242-L270`](https://github.com/knative/serving/blob/v0.51.2/pkg/reconciler/revision/background.go#L242-L270)）。registry 被配置为跳过时则可成功创建空 ImageDigest 状态；Deployment 只有在 digest 非空时才以它替换原始 image，因此空摘要并不等价于拉取失败（[`background.go#L173-L192`](https://github.com/knative/serving/blob/v0.51.2/pkg/reconciler/revision/background.go#L173-L192)、[`deploy.go#L245-L270`](https://github.com/knative/serving/blob/v0.51.2/pkg/reconciler/revision/resources/deploy.go#L245-L270)）。
- 仓库 vendored `config-deployment` 的 `registries-skipping-tag-resolving: "kind.local,ko.local,dev.local"` 和 `digest-resolution-timeout: "10s"` 位于 `_example` 文本块；同一块明确说明它不是实际生效配置（`deploy/k8s/vendor/knative-serving-core.yaml:7641-7662`）。它证明可配置项和示例值，**不证明线上集群启用了这些值**；实际 skip 集合和 timeout 需查运行集群的 `config-deployment`。

## Revision 条件、Pod 状态、事件和日志不是同一信号

- 上游 Revision 条件含 `Ready`、`ResourcesAvailable`、`ContainerHealthy` 和 `Active`；`IsReady` 要求 `ObservedGeneration == Generation` 且 `Ready=True`。`Active` 明确独立于 Ready condition set，因此 `Active=False` 可表示未承接流量/缩零，并不自动等于部署失败（[`revision_types.go#L105-L150`](https://github.com/knative/serving/blob/v0.51.2/pkg/apis/serving/v1/revision_types.go#L105-L150)、[`revision_lifecycle.go#L70-L84`](https://github.com/knative/serving/blob/v0.51.2/pkg/apis/serving/v1/revision_lifecycle.go#L70-L84)、[`revision_lifecycle.go#L172-L239`](https://github.com/knative/serving/blob/v0.51.2/pkg/apis/serving/v1/revision_lifecycle.go#L172-L239)）。仓库 `config-autoscaler` 开启 scale-to-zero（`deploy/k8s/knative/configmaps.yaml:49-56`）。
- [发布版 RevisionStatus](https://github.com/knative/serving/blob/knative-v1.24.1/pkg/apis/serving/v1/revision_types.go#L143-L166) 的 `ActualReplicas` 指**已就绪 Pod 数**，不是运行中的应用进程数；`DesiredReplicas` 指期望数。`0 / 1` 可能是应用已经运行但还没就绪。两个数都可能缺失；[当前投影](../../../../app/cloudrun/service/internal/data/revision.go#L516-L522)将缺失归零，[公开字段](../../../../proto/plateau/cloudrun/v1/revision.proto#L91-L92)也未表达是否缺失。界面仅改「未知」的展示仍无法从计数判断进程是否已启动。
- `Revision.Status.ContainerStatuses` 保存容器名与镜像摘要；[Pod 的容器状态](https://kubernetes.io/docs/concepts/workloads/pods/pod-lifecycle/#container-states)才包含等待、运行、终止、退出码和重启次数。
- [当前事件查询](../../../../app/cloudrun/service/internal/data/revision.go#L379-L444)收集存续 Service、Revision 和 Pod 的 UID，还允许按 Service 名称匹配。回收 Pod 后可能漏掉事件；仅按服务名称则无法排除同名重建前的历史。集群事件保留时间和版本存续时间互相独立。
- PCR 将[启动检查和存活检查](../../../../app/cloudrun/service/internal/data/service_knative.go#L138-L139)分别写入 `StartupProbe` 与 `LivenessProbe`。[Knative 的默认 TCP 就绪探测](https://github.com/knative/serving/blob/knative-v1.24.1/pkg/apis/serving/v1/revision_defaults.go#L134-L169)取决于用户容器的 `ReadinessProbe`，不能和 `StartupProbe` 混用。[代理构造逻辑](https://github.com/knative/serving/blob/knative-v1.24.1/pkg/reconciler/revision/resources/queue.go#L262-L295)区分用户探测端口和外层代理端口。[8012、8013](https://github.com/knative/serving/blob/knative-v1.24.1/pkg/networking/constants.go#L21-L35)分别是代理 HTTP/1 和 HTTP/2 后端端口。外层超时或 503 只能说明未就绪；[代理探测实现](https://github.com/knative/serving/blob/knative-v1.24.1/pkg/queue/readiness/probe.go#L88-L227)在快速探测持续失败时可将目标连接错误写至自己的 stderr。
- 当前 `WatchRevisionLogs` 明确请求 `Container: "user-container"`，不会读取 queue-proxy 日志（`app/cloudrun/service/internal/data/revision.go:246-252`；容器名定义见 `internal/biz/consts.go:8-11`）。因此它适合应用输出，但拿不到上项所述直接 probe 失败文本；Revision Conditions、Pod 容器状态、Kubernetes Events、user-container logs、queue-proxy stderr 应保持为不同证据来源。

## 设计验收：短命 Pod 的日志归属

OTel Collector Contrib `v0.166.0` 的 [`k8sattributesprocessor`](https://github.com/open-telemetry/opentelemetry-collector-contrib/blob/v0.166.0/processor/k8sattributesprocessor/README.md#L237-L241) 收到 Pod 删除事件后，默认只缓存其元数据 `120s`。补读时即使能[从节点日志路径解析 Pod UID](https://github.com/open-telemetry/opentelemetry-collector-contrib/blob/v0.166.0/pkg/stanza/docs/operators/container.md#L25-L40)，也可能已无法查询 Pod 的归属。

设计建议：平台观测到 Pod 时，依据可信集群身份和工作负载归属持久记录 `(cluster_id, pod_uid) → (project_id, service_uid, revision_uid)`，保留期覆盖允许补读的最长时间。日志正文中的身份字段不得覆盖该映射。映射缺失或冲突时隔离日志，待归属核实后再补入；不得按名称、IP 或当前最新版本猜配。

**验收场景**：项目 A 的短命 Pod 输出唯一标记后被删除，日志仍在待处理队列中。分别模拟采集器重启和积压超过 `120s`，期间重建同名服务，并在另一集群构造相同 Pod UID。映射尚未到达时，任何租户均无法检索或订阅该标记；可信映射补齐后，仅对原服务、原版本有权限的用户能查到。新服务、其他项目和其他集群均查不到；始终无法核实归属的日志不得向租户开放。

## 未做运行验证的部分

1. 在线上未读取 live `config-deployment`、Pod 状态、事件和两个容器日志；仓库静态 `_example` 不能确认实际 tag-skip 配置、自动扩缩容参数覆盖或事件 TTL。
2. 固定 tag 源码证明 probe 错误可写入 queue-proxy stderr，但不证明 CloudRun 当前 API/权限将其安全地提供给租户；当前 Watch API 只流 user-container。
3. 概念参考：[Serving API](https://knative.dev/docs/serving/reference/serving-api/)、[Configure probes](https://knative.dev/docs/serving/services/configure-probing/)、[Request flow](https://knative.dev/docs/serving/request-flow/)、[Debugging application issues](https://knative.dev/docs/serving/troubleshooting/debugging-application-issues/)。
