# 基础设施设计

[D0 验收目标](prd.md) · [实施与回退](implement.md) · [本地集群与 Operator 核查](research/local-cluster-and-operators.md) · [DevOps 业务技术设计](../DevOpsRoadMap/design.md) · [平台架构](../PlateauRoadMap/design.md)

## 管理关系与版本选型

Kustomize 维护 Operator 安装清单、控制面实例 CR 与共享服务，各 Operator 负责其子资源。平台继续提供证书、Envoy Gateway、DNS 和现有中间件。Operator 就绪与受管控制面可用分别检查。本地 `orbstack` 节点实测总内存约 7.82 GiB（`8195968Ki`），所有控制面在 `overlays/local` 均保持单副本并关闭非必需扩展，每阶段记录三个 Operator、受管控制面与并发构建 Pod 的实测资源用量。

| 组件 / 管理者 | 固定版本 | 命名空间 | 声明或输入 | 外部 / 内部入口与职责 |
| --- | --- | --- | --- | --- |
| Plateau Controller Manager | `controller-runtime v0.25.3` | `plateau` | `devops.plateau.dev/v1alpha1` 的 `Application` | D0 交付 API 类型、Scheme、Manager、`:8081` 健康/就绪探针及部署清单；D1 再开发跨系统业务调谐 |
| Knative Operator | `knative-v1.24.2` | `knative-operator` / `knative-serving` | `operator.knative.dev/v1beta1` 的 `KnativeServing`（`spec.version: "1.24"`） | 托管内置 `1.24.0` Serving 核心与 `ingress/1.24/gateway-api` 网络适配层，沿用平台内外 Gateway |
| Forgejo | `17.0.4`（官方 Chart `17.3.4`） | `plateau` | 官方 `forgejo-helm` 预渲染 `vendor/forgejo.yaml` + `forgejo-data` PVC + PostgreSQL `forgejo` 库 | `https://git.plateau.localhost`（内部 `http://forgejo-http.plateau.svc.cluster.local:3000`），由 Chart 内置 `configure-gitea` 幂等配置独立 `forgejo` OIDC 客户端，不装 Runner |
| Zot | `v2.1.24`（官方 Chart `0.2.2`） | `plateau` | 官方 `project-zot/zot` 预渲染 `vendor/zot.yaml`（StatefulSet + `zot-data` PVC + `/secret/htpasswd` + 路径级 `accessControl`） | `https://registry.plateau.localhost`（内部 `http://zot.plateau.svc.cluster.local:5000`），开启 Web UI，隔离业务制品与构建缓存 |
| Tekton Operator | `v0.78.6` | `tekton-operator` / `tekton-pipelines` | `operator.tekton.dev/v1alpha1` 的 `TektonConfig`（`name: config`） | 管理 Pipelines、Results（PostgreSQL `tekton_results` 库 + RustFS `tekton-results` 桶）、事件驱动 `TektonPruner` 及开发环境只读 `TektonDashboard`（仅本机 `127.0.0.1:19097` 端口转发） |
| Tekton Pipelines-as-Code | `v0.55.0` | `pipelines-as-code` | 上游 `release.k8s.yaml` + 项目命名空间 `Repository` CR | 集群内 `http://pipelines-as-code-controller.pipelines-as-code.svc.cluster.local:8080` 接收 Forgejo Webhook、匹配 `.tekton/` 并回写检查状态 |
| BuildKit | `v0.35.2` | 项目工作负载命名空间 | 受信 Tekton Task + `moby/buildkit:v0.35.2-rootless`（本地备选同版本 Rootful） | 按次运行 `buildctl-daemonless.sh build --progress=plain`，推送业务镜像与 Zot 远程构建缓存 |
| Argo CD Operator | `v0.18.0`（内置 Argo CD `v3.3.0`） | `argocd-operator-system` / `argocd` | `argoproj.io/v1beta1` 的 `ArgoCD`、`argoproj.io/v1alpha1` 的 `AppProject` 与 `Application` | `https://argocd.plateau.localhost`（经 `ReferenceGrant` 转发至 `argocd` 命名空间），独立 `argocd` OIDC 客户端登录，按 `AppProject` 同步目标集群工作负载 |

## 控制器工程

沿用[控制器工程约定](../DevOpsRoadMap/design.md#控制器工程与清单生成)和 Kubebuilder 多组布局。根模块 `k8s.io/{api,apimachinery,client-go} v0.37.3` 对齐引入 `sigs.k8s.io/controller-runtime v0.25.3`，控制器镜像通过独立的 `deploy/docker/controller.Dockerfile`（`CGO_ENABLED=0`，非 root UID `10001`）构建，并在 `Tiltfile` 中配置宿主机增量交叉编译与热重启。

通过真实引用验证 Namespaced `Application` 的 CI-only 和 CD-only 配置能够分别读写，未填的可选块保持省略。API 类型删除脚手架示例字段，不重复保存 PaC 事件规则、运行日志或完整部署清单。Manager 就绪探针仅反映进程自身健康，D0 不提交空 Reconciler，不伪造 `status`。

## 安装分层、网络与本地证书信任

### 持久控制面层与业务层分离

1. **`deploy/k8s/vendor/` 与 `just k8s::vendor` / `bootstrap`**：离线固化官方发布清单 `cert-manager.yaml`、`envoy-gateway.yaml`、`knative-operator.yaml`、`tekton/{operator.yaml,pac.yaml}`、由官方 Helm Chart 预渲染的 `forgejo/` 与 `zot/`，以及经官方 Kustomize 预渲染的 `argocd/operator.yaml`（移除无证书的 `v1alpha1` conversion webhook，统一使用 `v1beta1` `ArgoCD`）。
2. **`deploy/k8s/operators/`（持久实例配置层）**：维护 `KnativeServing`、`TektonConfig`、Argo CD Operator 的 `ARGOCD_CLUSTER_CONFIG_NAMESPACES=argocd` 补丁，以及 `overlays/local` 专用的 `kube-system/coredns-custom` 与本地 CA 信任挂载。由 `just k8s::bootstrap` 在 Operator Webhook 和 Controller 就绪后按序应用，**不纳入** `deploy/k8s/overlays/{local,prod}` 业务聚合层，从而确保日常 `just dev-down`、`tilt down` 与 `just k8s::delete` 绝不会删除 `KnativeServing` 或 `TektonConfig` 触发控制面卸载。`just k8s::validate` 同时渲染校验 `operators/overlays/{local,prod}` 与业务 `overlays/{local,prod}`。
3. **`deploy/k8s/devops/`（共享研发设施编排层）**：维护 Forgejo 与 Zot 的最小官方 Helm `values`（`forgejo-values.yaml`、`zot-values.yaml`）、引用 `../vendor/{forgejo,zot}.yaml` 及 Argo CD `ArgoCD` / `AppProject` CR 实例，纳入业务 `overlays/{local,prod}` 与 `Tiltfile`。所有新增 PVC 与 `ArgoCD`、`AppProject` CR 在 `Tiltfile` 中标注 `tilt.dev/down-policy: keep`。

### 集群内 `.plateau.localhost` 解析、CA 信任与网关超时

1. **集群内 CoreDNS 解析**：宿主机浏览器可将 `*.plateau.localhost` 解析至本机回环，但集群内 Pod 解析到 `127.0.0.1` 会命中自身容器回环。本地集群的 `kube-system/coredns` 已原生挂载可选的 `coredns-custom` ConfigMap（`import /etc/coredns/custom/*.override`）。在 `operators/overlays/local` 中提供 `coredns-custom`：
   ```text
   rewrite stop {
       name regex (.+)\.plateau\.localhost envoy-plateau-gateway.envoy-gateway-system.svc.cluster.local
       answer auto
   }
   ```
   使集群内所有 Pod 访问 `id`、`git`、`registry`、`argocd.plateau.localhost` 时均解析至 `envoy-plateau-gateway` ClusterIP，同时保持原始 Host 与 TLS SNI。
2. **多端根 CA 信任**：macOS `System.keychain` 已导入 `Plateau Local Development Root CA`（OrbStack 自动同步至节点 `dockerd`，满足 kubelet 拉取 `registry.plateau.localhost` 业务镜像的证书校验）。集群内 Pod 需显式信任 `plateau-local-root-ca` 的 `ca.crt`：
   - Forgejo 与 PaC Controller：挂载 CA 并设置 `SSL_CERT_FILE`（或追加信任卷），确保 Forgejo 访问 Identity OIDC Discovery、PaC 访问 Forgejo HTTPS API 均通过证书校验；
   - Knative Serving `controller`：在本地环境挂载 CA，保证部署阶段将 `registry.plateau.localhost` 镜像 Tag 解析为不可变 Digest 时信任网关证书；
   - Argo CD：通过 `ArgoCD.spec.repo.systemCATrust` 为 `repo-server` 注入 CA，并在 `spec.oidcConfig.rootCA` 中声明同一 CA 供 `argocd-server` 校验 Identity；
   - BuildKit：在受信构建 Task 中通过 `buildkitd.toml` 为 `[registry."registry.plateau.localhost"]` 指定 `ca=["/etc/buildkit/certs/ca.crt"]`。
3. **网关长传输超时豁免**：[`deploy/k8s/gateway/traffic-policy.yaml`](../../../deploy/k8s/gateway/traffic-policy.yaml#L18-L23) 对 `plateau-gateway` 的 `https` 监听器设有 `30s` 默认请求超时。新增的 `registry-route`（OCI 大层与缓存上传）、`git-route`（Git packfile 传输）和 `argocd-route`（`/api/v1/stream/` SSE 事件与日志流）须纳入 `BackendTrafficPolicy` 超时豁免，避免大制品推送返回 `504` 或流式连接中断。

### Knative 迁移的约束

1. **版本匹配**：[源码核查](research/local-cluster-and-operators.md#2-固定版本与上游清单核实)确认 `knative/operator` `knative-v1.24.2` 镜像内置 `kodata/knative-serving/` 仅含 `1.24.0` 目录（`ingress/1.24/gateway-api` 同理）。`KnativeServing.spec.version` 统一设为 `"1.24"`，由 Operator 按 `MajorMinor` 自动选用内置的 `1.24.0` 核心与 Gateway API 清单，避免填写 `"1.24.1"` 导致找不到离线目录报错。
2. **配置收敛与双写清理**：将 [network、domain、gateway、autoscaler、defaults、gc、observability](../../../deploy/k8s/knative/configmaps.yaml#L1-L95) 完整迁入 `KnativeServing.spec.config`，启用 `spec.ingress.gateway-api.enabled: true`，保持两套 Gateway 引用、TLS 终止位置、域名模板和遥测地址。接管前先从 `deploy/k8s/overlays/{local,prod}`、`Tiltfile` 移除旧 `deploy/k8s/knative` ConfigMap 资源及示例文件 `knative-serving.example.yaml`，并移除集群内 7 个 `config-*` ConfigMap 上的 `app.kubernetes.io/managed-by: tilt` 标签，先以原 `168h` GC 完成控制权原位接管验证，再单独变更为 `72h`。
3. **无损保护与回退**：接管前保存现有 PCR 服务 `pcp-r6xx2dbd5vzbwpgt/podinfo` 的 UID（`2ceb680a-76cc-42bc-859c-22b55f73faef`）、URL、2 个活跃版本流量（`00001` 与 `00006` 各 50%）及 4 个非活跃版本列表。禁止删除命名空间、CRD 或强制重建工作负载。[删除 KnativeServing 会触发卸载](https://knative.dev/docs/install/uninstall/)；若接管出现异常，先将 `knative-operator` 缩至 0 副本暂停调谐、核对字段归属后再处置，绝不直接删除 `KnativeServing` CR。

### Revision 回收策略

迁移接管稳定后，local 和 prod 统一将 `retain-since-create-time` 从 `168h` 改为 `72h`：

```yaml
spec:
  config:
    gc:
      retain-since-create-time: "72h"
      retain-since-last-active-time: "15h"
      min-non-active-revisions: "5"
      max-non-active-revisions: "50"
```

按 Knative Serving `1.24` GC 规则，活跃版本不参与回收；非活跃 `reserve` 版本需同时超过创建时间 `72h` 与最后活跃时间 `15h`，且总数超出 `min-non-active-revisions: 5` 时才会按时间回收（超 `50` 个时回收最久未活跃版本）。当前本地集群 `podinfo` 仅有 4 个非活跃版本（`< 5`），切换 `72h` 后现有版本均不会被立即删除。后续超出保留门槛的旧非活跃版本被回收后，基于该版本的直接回滚和 PCR 日志回查将不再可用；ClickHouse `168h` TTL 与 PCR `CLOUDRUN_LOG_RETENTION_DAYS=7` 保持不变。

## Git、镜像、构建与 GitOps 组件

- **Forgejo（`17.0.4`，官方 Chart `oci://code.forgejo.org/forgejo-helm/forgejo:17.3.4`）**：默认 `image.rootless: true`（`code.forgejo.org/forgejo/forgejo:17.0.4-rootless`），复用 `plateau/postgres`（新增 `forgejo` 库），挂载独立 `forgejo-data` PVC。在 Identity 注册独立机密客户端 `forgejo`（回调 `https://git.plateau.localhost/user/oauth2/plateau/callback`），开启 `[oauth2_client] ENABLE_AUTO_REGISTRATION = true`，直接复用官方 Chart 内置 `configure-gitea` initContainer（`gitea.admin.existingSecret` + `gitea.oauth`）幂等配置管理员与 `plateau` OIDC 登录源，无需手写初始化 Job。`[webhook] ALLOWED_HOST_LIST` 显式放行 `pipelines-as-code-controller.pipelines-as-code.svc.cluster.local,*.plateau.localhost`。不部署 Forgejo Runner。
- **Zot（`v2.1.24`，官方 Chart `project-zot/zot:0.2.2`）**：由官方 Chart 预渲染为单副本 `StatefulSet/zot` + `zot-data` PVC + 原生 `/livez`、`/readyz` 探针，启用内置 UI 与搜索扩展。采用 `/secret/htpasswd`（`externalSecrets` 挂载 `zot-htpasswd` bcrypt Secret）与 `accessControl`（默认空策略拒绝匿名 `/v2/_catalog` 与跨项目访问），按 `<project>/**` 与 `<project>/buildcache/**` 分别绑定平台管理员、项目 CI 推送身份（`read,create,update`）、工作负载只读拉取身份（仅业务制品 `read`）及其他项目测试身份，与平台控制面构建镜像源物理隔离。
- **Tekton（Operator `v0.78.6` + PaC `v0.55.0`）**：
  - `TektonConfig` 在 local 设 `profile: all` 与 `dashboard.readonly: true`（Dashboard 仅通过本机 `127.0.0.1:19097` 转发调试），在 prod 设 `profile: basic`（不部署 Dashboard）；两端统一显式设 `chain.disabled: true`、`trigger.disabled: true`、`pruner.disabled: true`。
  - `TektonConfig.spec.result` 启用外部 PostgreSQL（`tekton_results` 库，local `db_sslmode: disable`）与原生 S3 日志（`logs_api: true`、`logs_type: S3`、`logs_path: logs`），通过 `secret_name: tekton-results-s3` 注入 `S3_BUCKET_NAME=tekton-results`、`S3_ENDPOINT=http://rustfs.plateau.svc.cluster.local:9000`、`S3_HOSTNAME_IMMUTABLE="true"`、`S3_REGION=us-east-1` 及访问密钥，由 `rustfs-provision` Job 幂等预建 `tekton-results` 桶。因 Operator `v0.78.6` 未自动向 Watcher 注入日志开关，须在 `result.options.deployments.tekton-results-watcher` 中显式为 `watcher` 容器补充 `-logs_api=true` 参数。
  - 待 Results 记录与 RustFS S3 日志回查验证通过后，再将 `TektonConfig.spec.tektonpruner.disabled` 设为 `false`（`enforcedConfigLevel: namespace`），验证 Run 与 Pod 清理后的历史回查。
- **Argo CD（Operator `v0.18.0` / Argo CD `v3.3.0`）**：
  - Operator 部署于 `argocd-operator-system`，注入 `ARGOCD_CLUSTER_CONFIG_NAMESPACES=argocd`；单套 `ArgoCD`（`argoproj.io/v1beta1`）部署于 `argocd` 命名空间，保持单副本，关闭 `ha`、`dex`、`notifications`、`imageUpdater`。
  - `spec.server.insecure: true`，由 Envoy Gateway 在 `https://argocd.plateau.localhost` 终止 TLS 后经 `argocd` 命名空间的 `ReferenceGrant` 转发 HTTP。在 Identity 注册独立机密客户端 `argocd`（回调 `https://argocd.plateau.localhost/auth/callback`），配置 `spec.oidcConfig` 与包含 `logs, get` 权限（Argo CD v3.0+ 强制要求）的 `spec.rbac.policy`。
  - 直接复用 Argo CD `v3.3.0` 内置的 `serving.knative.dev/Service` 健康检查 Lua，通过 `AppProject` 限定源仓库与目标受管命名空间（`pcp-*`），禁止向平台控制面命名空间同步或覆盖既有 PCR 受管资源。

### BuildKit 运行方式

- **默认 Daemonless 与权限选择**：在受信 Tekton Task Step 内运行 `moby/buildkit:v0.35.2-rootless` 的 `buildctl-daemonless.sh build --progress=plain`，挂载 Pod 专属 `emptyDir` 至 `/home/user/.local/share/buildkit`，声明 `seccompProfile.type: Unconfined`（OrbStack 未启用 AppArmor，无需附加 AppArmor 注解）。若本地 `docker://29.8.2` + `btrfs` 节点实测缺失嵌套用户命名空间挂载能力，仅在 `overlays/local` 显式切换同版本 `moby/buildkit:v0.35.2` Rootful 受信任务（生产清单不继承该覆盖），禁止挂载宿主 Docker/containerd Socket，禁止构建失败时自动提权重试，普通 PR 任务不绑定推送凭据与特权 Step。
- **构建输出与耗时拆分**：`--progress=plain` 标准输出与标准错误直接进入 Tekton Step，实时通过 Pod 日志读取，完成后经 Results Watcher 归档至 RustFS，初期不开启 BuildKit OTLP 追踪，也不扩展 `infra/logging`。联调时将 Pod 调度、工具镜像拉取、`buildkitd` 就绪（至 `buildctl debug workers` 成功）、依赖下载及远端缓存导入导出分别计时。

### Zot 构建缓存

- **路径派生与权限**：内置受信构建 Task 按 `<registry>/<project>/buildcache/<application>:main` 自动派生 `CACHE_REF`（例如 `registry.plateau.localhost/demo/buildcache/sample-app:main`），首次授权写入时由 Zot 自动初始化仓库，无需预建空仓或分配构建 PVC。可信主线构建持有 `read,create,update` 权限，运行身份仅可 `read` 业务制品仓，普通 PR 不分配私有缓存凭据。
- **缓存参数与挂载目录验证**：
  ```text
  --import-cache type=registry,ref=${CACHE_REF}
  --export-cache type=registry,ref=${CACHE_REF},mode=max,ignore-error=true
  ```
  多阶段构建使用 `mode=max` 保留编译中间层；`ignore-error=true` 仅容忍缓存导出失败并保留警告，业务镜像推送失败必须令 Step 非零退出。由于常规 Registry Cache 不包含 `RUN --mount=type=cache` 挂载目录（如 [`go-service.Dockerfile`](../../../deploy/docker/go-service.Dockerfile#L20-L31) 的 `/go/pkg/mod` 与 [`vite-web.Dockerfile`](../../../deploy/docker/vite-web.Dockerfile#L32-L40) 的 `/pnpm/store` 离线安装），须在全新 Pod 空挂载目录下实测同提交缓存命中及仅修改业务源码后的增量重编行为。

## 交付与网络

首个 HTTP 交付目标为 `serving.knative.dev/v1` 的 `Service`，同时独立验证普通 `apps/v1` `Deployment`。Argo CD 负责按 `AppProject` 同步 Git 清单，Knative 负责 Revision、路由与缩零唤醒；同一工作负载期望配置只允许由单一来源（Argo CD 或 PCR）管理。`cluster-local` 服务由集群内部访问，公开预览经 `*.run.plateau.localhost` 访问，无需公网 IP 或外部负载均衡器。

## 交给业务开发的证据

将[后续 D1–D6 所需的原生数据](../DevOpsRoadMap/design.md#跨组件版本追踪)整理为可重放的脱敏样本（存放于任务交付记录与测试仓库示例中），记录组件版本、复现命令、真实资源 UID/SHA/Digest、状态字段来源与保留期限，严禁提交原始 Secret 或明文 Token。

| 对应后续任务 | D0 应提供的输入 | 反例或缺失数据 |
| --- | --- | --- |
| D1 应用 | 仅 CI、仅 CD 两份 `Application` CR 的读回结果，项目命名空间与实际资源引用 | 同仓多应用、未授权项目拒绝、Manager 探针与应用状态互相独立 |
| D2 仓库与事件 | 同一仓库的事件类型、完整 SHA、`.tekton/` 路径、PaC 匹配或跳过记录、Forgejo 检查回写 | 无匹配规则与 Webhook 未投递分开记录；仅在上游返回明确证据时标注待授权或语法错误 |
| D3 执行与日志 | 同提交重跑的不同 PipelineRun UID、任务依赖与状态、TaskRun UID、Step 实时输出；Pruner 清理后的 Results 记录与 RustFS S3 日志 | 失败步骤、条件跳过步骤与日志缺失各自保留状态；不从当前分支 YAML 倒推历史拓扑 |
| D4 制品 | 受信构建产出的 Zot 业务镜像 Digest、独立 `buildcache` 清单摘要 | 移动 Tag 后历史运行仍关联原 Digest；失败构建无制品；缓存导出被拒仅告警而业务推送被拒直接失败 |
| D5 环境与部署 | 部署仓库 URL、路径、提交 SHA、目标集群与 Namespace、Argo CD `Application`、同步操作、Sync 与 Health 状态 | 仅使用外部/已有镜像直接部署（无本地 CI 记录）；普通 Deployment 无 Knative 流量字段；`AppProject` 拒绝越权源仓与目标命名空间 |
| D6 追踪 | 串联同一交付的源码 SHA → PipelineRun UID → TaskRun UID → 镜像 Digest → 部署提交 → Argo CD 操作 → 服务 UID / Revision / 流量百分比 → HTTP 响应，并反向核查 | 错误端口新版本 `ProgressDeadlineExceeded` 时旧版本继续承载 100% 流量；通过 Git 回退恢复后核对新实际版本，且既有 PCR `podinfo` 未被接管或破坏 |
