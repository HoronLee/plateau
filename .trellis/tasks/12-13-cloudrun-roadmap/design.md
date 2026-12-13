# Plateau Cloud Run（PCR）技术设计

[PCR 产品路线图](prd.md) · [PCP 架构约定](../12-04-cloud-platform-roadmap/design.md) · [Knative 与 Cloud Run 调研](research/knative-cloudrun.md)

## 工作负载与运行时

`plateau.cloudrun.v1` 按工作负载的生命周期划分资源。只有 `Service` 需要根据入站请求唤醒实例、路由到就绪版本，因此只为它引入 Knative Serving。

| 资源 | 运行时选择 | 判断运行结果的依据 |
| --- | --- | --- |
| Service | Knative Serving | Revision 是否就绪、路由实际指向哪些版本。空闲缩零仍可按请求唤醒。 |
| Job（规划） | Kubernetes `batch/v1` 的 `Job` 与 `CronJob` | 每次执行生成独立的 `Execution`，按任务完成情况和退出结果判断。执行历史存入 PostgreSQL，供底层作业回收后查询。 |
| WorkerPool（规划） | 常驻工作负载 | 按进程健康与实例数判断，无需 HTTP 监听端口、请求分流或按请求唤醒。 |

## Service 编排与状态

PCR 通过[平台地域与集群连接池](../12-04-cloud-platform-roadmap/design.md#5-多集群地域与声明式调谐)选择集群和项目的受管 Namespace。`knative.dev/serving` 客户端只在 `app/cloudrun/service/internal/` 内使用，不放入共享 `infra/`。包括 `admin` 在内的其他服务通过 PCR 公开的 gRPC 或 HTTP API 访问资源，不直接读写 Knative CR。

PostgreSQL 保存服务目录和乐观锁元数据。部署与切流直接更新 Knative Service，返回资源的 `generation`、`observed_generation`、`reconciling` 和 `conditions`，不另建 LRO。最新部署结果与实际在服流量分别读取：新版本未就绪时，旧版本仍可能承接请求。

集群只安装 Knative Serving 和 `net-gateway-api`，复用平台的 Envoy Gateway。开发环境从 `deploy/k8s/vendor/` 离线安装，生产规划由 Knative Operator 托管。不引入 Knative Eventing、集群侧 Functions、`kn` CLI 封装或额外网关。

## 服务入口与访问

- **路由**：`net-gateway-api` 为服务生成 `HTTPRoute`。`external-gateways` 使用 `plateau-gateway` 的 `run-https` 监听器；`local-gateways` 使用 `plateau-internal-gateway` 承接 `cluster-local` 流量。网关与 TLS 证书遵循[平台入口约定](../12-04-cloud-platform-roadmap/design.md#1-南北向网关拓扑控制面策略收敛与租户数据面隔离)。
- **域名**：默认域为 `run.<domain>`，本地为 `run.plateau.localhost`，多地域可采用 `<region>.run.<domain>`。`domain-template` 为 `{{.Name}}-{{.Namespace}}.{{.Domain}}`，`tag-template` 为 `{{.Tag}}---{{.Name}}`。服务和预览地址都只增加一级域名，可共用该域的通配符证书。
- **身份**：管理 API 沿用平台鉴权。访问租户容器时不额外要求平台 OIDC 调用身份（如 `run.invoker`），应用自行处理业务鉴权。租户容器默认设置 `automountServiceAccountToken: false`。

## 扩缩容与诊断

- **实例与指标**：通过 Knative KPA 注解控制自动扩缩容与缩零。`config-observability` 将 Knative 控制面指标和 `queue-proxy` 请求指标通过 OTLP 导出到 `otel-collector`。具体参数见[集群配置](../../../deploy/k8s/knative/configmaps.yaml)。
- **实时日志**：通过 Kubernetes `Pods().GetLogs` 流式读取存续 Pod 中 `user-container` 的标准输出和错误输出。`scale-to-zero-pod-retention-period` 仅短暂保留最后一个 Pod，不能提供回收后的历史日志。诊断事件来自 Kubernetes Events。
- **部署诊断（规划）**：结合版本条件、容器状态、探针目标和事件判断受阻步骤。仅有 `queue-proxy` 的 `8012` 超时，不能判定用户端口填错；有证据表明配置的容器端口拒绝连接时，才提示核对监听端口。诊断不依赖未来的集中日志平台，验收场景见[产品路线图](prd.md#近期部署状态与故障诊断)。

## 镜像构建（规划）

三类工作负载共用镜像构建能力。控制面通过 Go SDK 驱动独立隔离的 [BuildKit](https://github.com/moby/buildkit) 工作负载，在远端 `buildkitd` 执行构建指令。复用平台对象存储、Asynq 和 LRO，实施时评估 Rootless 模式。

已实现的服务职责、存储与接口约束见 [CloudRun 架构规范](../../spec/cloudrun/architecture.md)和[后端规范](../../spec/cloudrun/backend.md)。
