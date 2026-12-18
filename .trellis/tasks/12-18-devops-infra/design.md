# 基础设施设计

[D0 验收目标](prd.md) · [实施与回退](implement.md) · [DevOps 业务技术设计](../DevOpsRoadMap/design.md) · [平台架构](../PlateauRoadMap/design.md)

## 管理关系

Kustomize 维护 Operator 安装清单和配置 CR，Operator 负责其子资源。平台继续提供证书、Envoy Gateway、DNS 和现有中间件。Kubernetes 中的 Operator 安装成功和被管理的组件可用分别检查。镜像文件大小不能用于估算常驻内存，联调时记录三个 Operator、受管控制面和并发构建 Pod 的实际资源用量。

| 管理者 | 声明或输入 | 负责的结果 |
| --- | --- | --- |
| Plateau 管理进程 | `devops.plateau.dev/v1alpha1` 的 `Application` | 首期提供类型、Scheme、Manager、健康与就绪探针及部署清单。后续 DevOps 业务任务负责跨系统调谐 |
| Knative Operator | `operator.knative.dev/v1beta1` 的 `KnativeServing` | Serving 核心、Gateway API 适配层及相关配置 |
| Argo CD Operator | `argoproj.io` 的 `ArgoCD` | 一套 Argo CD 控制面，可对接多个集群。采用上游 [Kustomize 手工安装方式](https://argocd-operator.readthedocs.io/en/latest/install/manual/)，无需额外安装 OLM |
| Argo CD 的 Application Controller | `argoproj.io/v1alpha1` 的 `Application` | 按 `AppProject` 的授权，将 Git 期望配置同步到一个目标集群和命名空间 |
| Tekton Operator | `TektonConfig` 及配套 CR | 按选定发行版安装 Pipelines、Results、Pruner 和本地 Dashboard。PaC 单独安装并接收 Git 事件 |

## 控制器工程

沿用[控制器工程约定](../DevOpsRoadMap/design.md#控制器工程与清单生成)和 Kubebuilder 多组布局。根模块依赖与现有 `k8s.io/*` 版本对齐，控制器镜像单独构建。通过真实引用验证 Namespaced Application 的 CI-only 和 CD-only 配置能够分别读写。API 类型不保留示例字段，不复制事件匹配规则、运行日志或完整 Git 清单。Manager 就绪只说明进程可用，不写入虚假的发布结果。D1 再开发业务调谐，不在 D0 提交空 Reconciler。

## 安装与迁移

[现有启动流程](../../../just/k8s.just#L36-L46)先安装 cert-manager 和 Envoy Gateway。保留这一步，随后安装固定版本的 Operator、注册 CRD、等待 Webhook 和 Controller 就绪，再应用实例 CR。Keep 策略与清单分层须同时覆盖 `just dev-down` 和 [Kustomize 删除入口](../../../just/k8s.just#L53-L54)。建议把 Operator、实例 CR 和承载它们的 Namespace 放入独立的持久层，由 bootstrap 应用。开发者日常停启只处理业务层。新层纳入 `just k8s::validate` 的 local 和 prod 渲染校验。

### Knative 迁移的约束

1. 核对当前 `knative-v1.24.1` 的兼容 Operator 和内置 Serving 发行清单，检查 `net-gateway-api` 确实受支持。以当前版本和现有 `knative-serving` 命名空间为起点，管理方式切换与版本升级分开。固定版本及离线清单来源，记录启动时仍需访问的镜像仓库。
2. 将 [network、domain、gateway、autoscaler、defaults、gc、observability](../../../deploy/k8s/knative/configmaps.yaml#L1-L95) 移到 `KnativeServing.spec.config`。启用 [Gateway API 插件](https://knative.dev/blog/articles/gateway-api-ingress-with-knative-operator/)，保持两套 Gateway 引用、TLS 终止位置、域名模板和遥测地址。先核对接管结果，再单独应用下述 GC 变更。
3. 接管前保存现有受管对象的版本、字段归属、服务 UID、流量和路由。对比试应用结果，禁止通过删除命名空间、CRD、旧资源集或强制覆盖所有字段解决冲突。遇到不能原位接管的资源，保留原有写入者和业务流量，记录具体冲突再制定迁移步骤。完成接管后从原 vendor、bootstrap、overlay 和 Tilt 中移除重复写入路径。
4. [删除 KnativeServing 会触发卸载](https://knative.dev/docs/install/uninstall/)。回退以保留实例和回写已验证的配置为主。控制权需要回迁时，先暂停该 Operator 的调谐，核对所有者与字段管理关系后恢复旧配置，确认无双写。不要清理 CRD、数据卷或修改既有 PCR 应用归属。

### Revision 回收策略

此前 [CloudRun 日志优化](../archive/2026-12/12-15-cloudrun-log-optimize-components/design.md#L115-L119) 将创建阈值从 `48h` 调到 `168h`，与应用日志留存时间对齐。现在 local 和 prod 统一改为 `72h`。迁移前以[现用 ConfigMap](../../../deploy/k8s/knative/configmaps.yaml#L76-L79)为准，避免照搬[生产示例](../../../deploy/k8s/overlays/prod/knative-serving.example.yaml#L41-L44)的 `48h`。目标 `KnativeServing` 片段如下。

```yaml
spec:
  config:
    gc:
      retain-since-create-time: "72h"
      retain-since-last-active-time: "15h"
      min-non-active-revisions: "5"
      max-non-active-revisions: "50"
```

按仓库固定的 [Serving v1.24.1 GC 逻辑](https://github.com/knative/serving/blob/knative-v1.24.1/pkg/reconciler/gc/gc.go#L49-L170)，最新就绪版本、显式保留的版本以及未标记为 `Reserve` 的版本不参与这轮筛选。每个 Configuration 按时间回收非活跃版本时，创建时间和最近活跃时间两个条件都需满足，且至少留 5 个。时间筛选后若仍超过 50 个，最久未活跃的超额版本可能在三天内被回收。最近活跃时间依据路由状态变化判定，不能用最后一次 HTTP 请求时间代替。

缩短阈值后，已有的非活跃版本可能在下次 GC 即被回收。依赖这些版本的直接回滚和 PCR 日志回查会受影响。ClickHouse 的 `168h` TTL 和 PCR 的 `log_retention_days` 维持原值，均不改变 Tekton Results 的留存。调回旧阈值只能调整后续回收，无法还原已删除的 Revision 和 UID。

## Git、镜像与构建工具

- **Forgejo**。内建 Git 与 CI 分别选型。Kustomize 部署 Forgejo、PVC、数据库初始化和幂等 OIDC 登录源，遵循[独立客户端、自动建号和仓库权限约定](../DevOpsRoadMap/design.md#forgejo-统一登录)。Git 服务提供 HTTPS 和 Web。事件直接交给 PaC，Argo CD 持有部署仓库只读凭据。无需安装 Forgejo Runner，不自动启用第二条构建链。
- **Zot**。完整发行版独立部署，首期单副本和持久卷，启用 Web UI、TLS 和项目路径访问策略。使用独立于平台构建仓的地址。分别验证浏览器、构建 Pod、Knative 镜像解析器和节点容器运行时的 DNS 与 CA 信任。浏览器能解析 `*.localhost` 不足以证明集群内部可拉取镜像。保留仓库主机名与证书一致性。
- **BuildKit**。构建输入为指定提交、上下文和 Dockerfile，输出为 Zot 镜像摘要与构建步骤日志。执行方式见下节。
- **Tekton**。按[组件取舍](../DevOpsRoadMap/design.md#tekton-组件取舍)和[归档约定](../DevOpsRoadMap/design.md#results-历史与存储)安装。确认 PostgreSQL 归档与 RustFS S3 输出能独立读取，再启用事件驱动清理。Dashboard 只提供 Tilt 本机端口转发。D0 使用原生资源与 API；D3 使用 Results 官方 Go gRPC 客户端实现产品查询。

### BuildKit 运行方式

**默认 Daemonless**。在现有 Tilt 管理的 Linux 节点上运行 Tekton 构建任务。[官方脚本](https://github.com/moby/buildkit/blob/master/examples/buildctl-daemonless/buildctl-daemonless.sh)按次启动 `buildkitd`，经本地 Unix socket 提交构建，结束后停止进程。是否复用缓存取决于数据目录和缓存导入配置。

**权限选择**。默认使用固定版本的 Rootless 镜像。`just dev` 的本地 Kubernetes 节点若缺少可用的用户命名空间或所需挂载能力，允许在 local overlay 显式选择同版本的 Rootful 镜像，仍按次启动。选择依据是节点能力，普通编译、拉取或推送失败要保留原始错误，不触发提权重试。生产和不受信的 PR 不继承本地例外。

Rootful 指守护进程以 root 身份运行，`privileged` 是额外的容器权限。[上游 Rootful 容器示例](https://github.com/moby/buildkit/blob/master/docs/images-readme.md#daemonless)使用特权模式。若本地构建确需该权限，仅用于可信的本地构建 Step，使用平台管理的任务定义，避免将权限交给任意仓库提交或整个 Namespace。保留宿主运行时 socket 禁用要求。

**容器镜像构建缓存**。`buildkitd` 会在自己的数据目录中保存构建步骤的结果、快照和元数据。未覆盖 `root` 时，[Linux 默认目录](https://github.com/moby/buildkit/blob/master/util/appdefaults/appdefaults_unix.go)为 Rootful 的 `/var/lib/buildkit`，Rootless 则用 `$XDG_DATA_HOME/buildkit` 或 `$HOME/.local/share/buildkit`。[官方 Rootless 镜像](https://github.com/moby/buildkit/blob/master/Dockerfile)通常为 `/home/user/.local/share/buildkit`。这些路径位于构建容器内。

**跨构建复用**。容器内数据目录使用临时存储或 Pod 专属 [`emptyDir`](https://kubernetes.io/docs/concepts/storage/volumes/#emptydir)。平台内置的受信镜像构建默认使用下述 Zot 缓存，各次构建不共享可写的 BuildKit 数据目录。

**常驻备选**。如启动延迟、热缓存或开发调试确有需求，在同一集群用 [Deployment + ClusterIP Service](https://github.com/moby/buildkit/tree/master/examples/kubernetes) 运行 Rootless `buildkitd`。Tekton Step 中仍由 `buildctl` 提交构建和输出进度。TCP 端点启用双向 TLS，按信任范围隔离客户端、缓存和工作目录。只给受信任务访问。Pod 重建后仍要保留缓存时再配置持久卷、容量和 GC。

**macOS**。官方[原生客户端](https://github.com/moby/buildkit#macos-setup)可在 Mac 上运行，Linux 镜像的 `buildkitd` 放在现有本地 Kubernetes 的 Linux 节点。常规流程通过 Tekton 发起，无需宿主机另起构建服务。常驻方案可经仅监听回环地址的端口转发和 mTLS 调试。Mac 手动运行 `buildctl` 的输出留在本地终端，只有作为 Tekton Step 执行的任务才会进入其执行历史。

**隔离检查**。按 [Rootless 官方说明](https://github.com/moby/buildkit/blob/master/docs/rootless.md)验证 Linux 用户命名空间、snapshotter、seccomp 和 AppArmor。`runAsNonRoot` 只约束容器进程。两种模式都不挂载宿主容器运行时 socket，不提供生产凭据或不受限的推送权限。`--oci-worker-no-process-sandbox` 会削弱构建进程与守护进程的隔离，互不信任的项目不能因此共用同一 daemon。

**构建输出**。执行 `buildctl-daemonless.sh build --progress=plain` 或常驻模式下的 `buildctl build --progress=plain`，让标准输出和标准错误进入同一 Tekton Step。按 [DevOps 日志约定](../DevOpsRoadMap/design.md#buildkit-遥测)回看失败命令、编译错误和推送结果。初期不接 BuildKit OTel 追踪，也不扩展 `infra/logging` 采集 CI 输出。

### Zot 构建缓存

**自动派生**。内置受信构建 Task 根据已授权的镜像仓库，按 `<registry>/<project>/buildcache/<application>:main` 计算稳定引用。`project`、`application` 取适合 OCI 路径的稳定标识，分别用于项目授权和区分构建内容。`:main` 是可信主线共用的缓存标签。重复构建沿用同一引用，开发者无需填写 `CACHE_REF`。前置阶段只用 Task 即可验收，后续 DevOps 服务传递应用上下文和凭据引用。

**首次写入**。例如 `registry.plateau.localhost/ecommerce/order-service` 对应 `registry.plateau.localhost/ecommerce/buildcache/order-service:main`。这是 Plateau 的命名约定。[Zot 在首次上传时初始化仓库](https://github.com/project-zot/zot/blob/main/pkg/storage/imagestore/imagestore.go#L1454-L1465)，前提是已有路径授权。创建 Project 或 Application 时无需预建空仓库，也无需为每次提交分配新仓库。Zot 的[路径策略](https://zotregistry.dev/v2.1.24/articles/authn-authz/)可按项目覆盖缓存路径。可信构建需要 `read`、`create` 和更新该标签的 `update` 权限，业务发布标签可独立采用[不可变策略](https://zotregistry.dev/v2.1.24/articles/immutable-tags/)。

**模板参数**。保留原有 `--output`。BuildKit 的[远程缓存](https://docs.docker.com/build/cache/backends/registry/)需要显式指定导入和导出位置，平台内置的多阶段镜像模板集中提供如下设置，用户自有 Task 保持原样。

```text
--import-cache type=registry,ref=${CACHE_REF}
--export-cache type=registry,ref=${CACHE_REF},mode=max,ignore-error=true
```

- [BuildKit](https://github.com/moby/buildkit#registry-push-image-and-cache-separately) 默认导出模式为 `min`。多阶段模板显式用 `mode=max` 才能复用独立编译阶段的中间结果。只需最终镜像层的模板可省略 `mode`。中间层可能含源码，限制缓存读写身份，构建密钥使用 secret mount。运行身份仅拉取应用镜像，普通 PR 不领取私有缓存凭据。
- 首次构建[找不到缓存引用时仍可继续](https://docs.docker.com/build/cache/backends/registry/)。`ignore-error=true` 只容忍缓存导出失败，保留警告。编译或业务镜像推送失败仍应失败。部署只消费业务镜像摘要。若并发构建写同一引用，后一次写入会[覆盖缓存清单](https://docs.docker.com/build/cache/backends/#multiple-caches)，影响后续命中率。首期仅让可信主分支更新共享引用，确有其他独立构建目标时按目标区分引用。
- [Dockerfile 缓存挂载](https://docs.docker.com/reference/dockerfile/#run---mounttypecache)由 BuildKit 管理。相同构建器存储中，相同 `id`（默认取 `target`）的兼容挂载可在不同 `RUN` 之间复用，直至被回收。同一 Pod 中的 Tekton Step 可能使用各自的容器文件系统。同 Pod 只共享显式挂载的卷，两个独立构建器也需复用相同的数据目录才能顺序使用其中的挂载缓存。常规 Registry 导出不包含挂载目录的内容。以 [Go 镜像](../../../deploy/docker/go-service.Dockerfile#L20-L31)为例，新 Pod 命中 `go mod download` 所在步骤后，修改源码引发重新编译时仍可能下载依赖。构建应能在挂载目录为空时成功。
- 若后续要用 PVC 复用整个数据目录，按独占的构建器分配。按应用串行构建时可一应用一卷，并行时每个独立构建器使用各自的目录。[`buildkitd.lock`](https://github.com/moby/buildkit/blob/master/cmd/buildkitd/main.go) 会阻止两个进程同时打开同一个 `root`。[ReadWriteOnce](https://kubernetes.io/docs/concepts/storage/persistent-volumes/#access-modes) 仍允许同节点多个 Pod 挂载。项目级卷按应用分目录也需要处理并发、容量与访问隔离，首期不引入。
- 构建 Pod 与 Zot 未必同节点，同节点也要经 Registry 传输缓存清单和所需的内容，涉及 TLS、压缩与磁盘 I/O。跨节点还占用集群网络。记录实际节点和传输量，再评估收益。Daemonless 启动耗时从启动 `buildkitd` 到 `buildctl debug workers` 首次成功单独计算，将 Pod 调度、拉取工具镜像、下载依赖和缓存导入导出分别记录。

## 交付与网络

GitOps 的直接目标是 Kubernetes API。首个 HTTP 场景使用 `serving.knative.dev/v1` 的 `Service`。Argo CD 负责同步，Knative 负责版本、路由和扩缩容。普通 Deployment 也可直接同步。SSH 登录主机或调用云厂商 CLI 属于流水线执行步骤，使用具有相应网络与凭据的 Task。即使 Argo CD 同步一个运行这些命令的 Job，远端调用仍由 Job 执行。

本地用现有项目内获准的预览工作负载验证。`cluster-local` 服务由集群内部客户端访问，局域网浏览器另需可达的私网网关或受控代理以及对应 DNS、证书。面向互联网时使用[共享公网入口](../PlateauRoadMap/research/public-internet.md)，如公网 LB 将 TCP 443 转给 Envoy，配套域名与 TLS。固定出口 IP 用于应用主动访问外部服务的源地址白名单。生产也可只提供私网访问。

## 交给业务开发的证据

将[后续页面所需的原生数据](../DevOpsRoadMap/design.md#跨组件版本追踪)落实为可重放的样例，而非先造查询服务。每份样本记录组件版本、场景、复现步骤、实际资源标识、状态来源及保留期限。只保留脱敏片段、命令与链接，不提交原始 Secret、完整 Webhook 请求或凭据。

| 对应后续任务 | D0 应提供的输入 | 反例或缺失数据 |
| --- | --- | --- |
| D1 应用 | 仅 CI、仅 CD 两份 CR 的读回结果，项目、命名空间与实际资源引用 | 同仓多应用、未授权项目拒绝、Manager 探针与应用状态互相独立 |
| D2 仓库与事件 | 同一仓库的事件类型、完整 SHA、流水线文件路径、PaC 匹配或拒绝证据、Git 检查回写 | 无匹配与无投递证据分开记录；只在实际得到授权等待或校验错误时标注原因 |
| D3 执行与日志 | 同提交重跑的不同 Run UID、实际任务依赖和执行状态、TaskRun UID、Step 与实时输出；清理后对应的 Results 记录与日志 | 失败步骤、按条件跳过和无法取得日志各自保留状态；不以当前仓库 YAML 还原旧执行 |
| D4 制品 | 受信构建输出、Zot 业务镜像摘要、独立缓存引用 | 同一标签指向新摘要时，旧运行仍关联其原摘要。记录未产出镜像的失败构建 |
| D5 环境与部署 | 部署配置仓库、路径、提交、目标集群、Namespace、Argo CD 应用、操作、同步及健康状态 | 单独导入的镜像没有本地 CI 记录；普通 Deployment 无 Knative 流量字段 |
| D6 追踪 | 从上面样本取一组完成的交付，核对实际服务 UID、Revision、流量和 HTTP 响应 | 新版本未就绪时旧版本仍有响应；Git 回退后按恢复后的实际版本核对，不要求复用历史 Revision 名 |
