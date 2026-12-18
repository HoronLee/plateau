# 本地集群实测与三套 Operator 兼容性核查

2026-12-18 基于本地 `orbstack` 集群只读检查与上游官方发布清单、源码核对整理。本文仅记录可复验的技术事实与配置约束，作为 [设计文档](../design.md) 与 [实施清单](../implement.md) 的依据。

## 1. 本地集群与宿主机实测状态

| 检查项 | 实测结果 | 对 D0 实施的直接约束 |
| --- | --- | --- |
| 集群与节点 | Context `orbstack`，单节点 `v1.36.5+orb1`（Linux `7.2.12-orbstack` `arm64`），10 CPU / `8195968Ki`（约 7.82 GiB）内存 / 75 GiB 临时存储 / 110 Pods 上限 | 内存总量约 7.82 GiB，已驻留的 `cert-manager`、`envoy-gateway` 与 `knative-serving` Memory Limits 合计 `5664Mi`（Requests `806Mi`）。本地所有新增控制面均须保持单副本并关闭非必需扩展，每阶段记录实测内存用量 |
| 容器运行时 | `docker://29.8.2`（底层 `btrfs`，`userxattr: false`；安全选项启用内置 `seccomp` 与 `cgroupns`，未启用 AppArmor；代理环境变量含 `NO_PROXY=localhost,127.0.0.1,...`） | Rootless BuildKit Pod 无需配置 AppArmor 注解，需显式声明 `seccompProfile.type: Unconfined` 并在节点实测嵌套用户命名空间与 `btrfs` 挂载；不满足时仅在 `overlays/local` 显式切换 Rootful |
| 宿主机端口 | macOS `ControlCenter`（AirPlay）监听 `*:5000`；OrbStack API Server 监听 `*:26443`；当前 Tilt 未运行（`:10350`、`:80`、`:443` 空闲） | Zot 不绑定宿主机 `:5000`，统一经 Envoy Gateway `:443` 暴露 `https://registry.plateau.localhost` |
| 本地根 CA 与证书 | `plateau` 命名空间已保留 `plateau-local-root-ca`、`plateau-wildcard-tls`（`*.plateau.localhost`）与 `plateau-run-wildcard-tls`（`*.run.plateau.localhost`）；macOS `System.keychain` 已信任 `Plateau Local Development Root CA` | 宿主机浏览器与 OrbStack `dockerd` 已信任本地根 CA；集群内各组件 Pod（Forgejo、PaC、BuildKit、Argo CD、Knative `controller`）仍须显式挂载 `plateau-local-root-ca` 的 `ca.crt` |
| 集群内 `.localhost` DNS | `kube-system/coredns`（`1.10.1`）已挂载可选 ConfigMap `coredns-custom`（`import /etc/coredns/custom/*.override`），但集群当前未创建 `coredns-custom` | Pod 内直接请求 `*.plateau.localhost` 若回退上游解析到 `127.0.0.1` 会命中自身回环。需在本地持久层创建 `kube-system/coredns-custom`，将 `(.+)\.plateau\.localhost` 重写至 `envoy-plateau-gateway.envoy-gateway-system.svc.cluster.local` 并开启 `answer auto` |
| 存储与已有数据 | 默认 StorageClass `local-path`（`WaitForFirstConsumer`）；`plateau` 下 6 个 PVC（`postgres-data`、`redis-data`、`nats-data`、`clickhouse-data`、`openobserve-data`、`rustfs-data`）均为 `Bound` | 严禁清理现有 PVC。Forgejo 与 Tekton Results 复用 `postgres` 实例（在 `POSTGRES_SERVICE_DATABASES` 追加 `forgejo,tekton_results`），Results 日志复用 `rustfs`（幂等预建 `tekton-results` 桶），Forgejo 与 Zot 各自新增独立 PVC |
| 现有 PCR 工作负载 | 命名空间 `pcp-r6xx2dbd5vzbwpgt` 下存在 Knative Service `podinfo`（UID `2ceb680a-76cc-42bc-859c-22b55f73faef`，URL `https://podinfo-pcp-r6xx2dbd5vzbwpgt.run.plateau.localhost`），含 2 个活跃版本（`00001`、`00006` 各 50% 流量）和 4 个非活跃 `reserve` 版本（`00002`～`00005`） | 因 `min-non-active-revisions` 为 `5`，现有非活跃版本数 `4 < 5`，将 `retain-since-create-time` 从 `168h` 缩短为 `72h` 后，现有 6 个版本均不会被立即回收 |

## 2. 固定版本与上游清单核实

| 组件 | 选定正式版本 | 官方来源 / 镜像 | 关键兼容性核实结论 |
| --- | --- | --- | --- |
| `controller-runtime` | `v0.25.3` | `sigs.k8s.io/controller-runtime` | Kubebuilder `v4.16.0` 默认绑定 `v0.25.x` 分支，与根 `go.mod` 现有 `k8s.io/{api,apimachinery,client-go} v0.37.3` 对齐 |
| Knative Operator | `knative-v1.24.2` | `https://github.com/knative/operator/releases/download/knative-v1.24.2/operator.yaml`（命名空间 `knative-operator`） | 源码 `cmd/operator/kodata/knative-serving/` 仅内置 `1.24.0` 目录（`ingress/1.24/gateway-api` 同理），无 `1.24.1` 目录；`KnativeServing.spec.version` 填 `"1.24"` 即可按 `MajorMinor` 匹配内置 `1.24.0` 离线清单（填 `"1.24.1"` 且不配外部 `spec.manifests` 会触发 `target version not available` 错误） |
| Forgejo | `17.0.4` | `codeberg.org/forgejo/forgejo:17.0.4` | 原生 CLI 支持 `forgejo admin auth list` 与 `forgejo admin auth add-oauth --provider openidConnect`；`[webhook] ALLOWED_HOST_LIST` 必须显式放行集群内 PaC Service 与 `*.plateau.localhost`，否则默认 SSRF 规则会拦截 Webhook |
| Zot | `v2.1.24` | `ghcr.io/project-zot/zot:v2.1.24` | 完整发行版内置 Web UI 与路径级 `accessControl`；`v2.1.24` 对浏览器请求不再弹原生 Basic Auth 弹窗，支持 Web 会话登录，Docker/BuildKit/kubelet 继续走标准 Basic Auth 质询；`htpasswd` 仅接受 bcrypt（`-B`）且支持 Secret 热更新 |
| Tekton Operator | `v0.78.6` | `https://github.com/tektoncd/operator/releases/download/v0.78.6/release.yaml`（默认目标命名空间 `tekton-pipelines`） | 源码 `kubernetes/tektonconfig/extension.go` 在 `profile` 为 `lite` 或 `basic` 时会主动删除 `TektonDashboard`；local 需用 `profile: all` 配合 `dashboard.readonly: true`，prod 用 `profile: basic`，两端均显式设 `chain.disabled: true`、`trigger.disabled: true`、`pruner.disabled: true` |
| Tekton Results（随 Operator） | 随 `v0.78.6` 内置 | `TektonConfig.spec.result` | 源码 `tektonresult_types.go` 支持 `is_external_db`、`db_host`、`db_port`、`db_name`、`db_sslmode`、`db_secret_name`、`logs_api`、`logs_type: S3`、`secret_name`；Results `s3.go` 已固定 `UsePathStyle = true`，当指定 `S3_ENDPOINT` 时校验 `region == S3_REGION`。**注意**：`tektonresult/transform.go` 仅更新 API 配置，未自动修改 `tekton-results-watcher` 启动参数，而上游 `watcher.yaml` 默认未开启 `-logs_api=true`，必须通过 `result.options.deployments.tekton-results-watcher` 显式补齐 `-logs_api=true` |
| Pipelines-as-Code | `v0.55.0` | `https://github.com/tektoncd/pipelines-as-code/releases/download/v0.55.0/release.k8s.yaml`（命名空间 `pipelines-as-code`） | 官方 Kubernetes 独立清单；`Repository` 支持 `git_provider.type: forgejo`（与 `gitea` 共用适配器）；Controller 需挂载本地根 CA 以访问 `https://git.plateau.localhost` API 回写检查状态 |
| BuildKit | `v0.35.2` | `moby/buildkit:v0.35.2-rootless`（备选 `moby/buildkit:v0.35.2`） | 使用官方 `buildctl-daemonless.sh build --progress=plain`；通过挂载 `buildkitd.toml` 为 `registry.plateau.localhost` 配置根 CA 证书 |
| Argo CD Operator | `v0.18.0` | `https://github.com/argoproj-labs/argocd-operator` `v0.18.0`（`quay.io/argoprojlabs/argocd-operator:v0.18.0`，内置 Argo CD `v3.3.0`） | 上游仓库在 `v0.18.0`（2026-05-29）后标记为 dormant 并转向 `redhat-developer/gitops-operator`，`v0.18.0` 原生支持标准 K8s Kustomize 部署、Argo CD `v3.3.0` 及 `spec.repo.systemCATrust`。手工安装须剔除无证书的 `v1alpha1` CRD conversion webhook（统一用 `argoproj.io/v1beta1` `ArgoCD`），并为 Operator 注入 `ARGOCD_CLUSTER_CONFIG_NAMESPACES=argocd` 以允许跨命名空间同步；Argo CD `v3.3.0` 已内置 `serving.knative.dev/Service` 健康检查 Lua，且 v3.0+ 要求 RBAC 显式声明 `logs, get` 权限 |

## 3. 网关与资源生命周期保护核实

1. **Envoy Gateway 30s 默认超时影响**：现有 [`deploy/k8s/gateway/traffic-policy.yaml`](../../../../deploy/k8s/gateway/traffic-policy.yaml#L18-L23) 对 `plateau-gateway` 的 `https` 监听器配置了 `requestTimeout: 30s`。新增的 `registry-route`（OCI 大镜像层与构建缓存推拉）、`git-route`（Git packfile 传输）和 `argocd-route`（`/api/v1/stream/` SSE 事件流与日志流）须配置 `BackendTrafficPolicy` 豁免 30s 总超时，避免大层上传返回 `504` 或界面流式连接周期性断开。
2. **Knative 现有对象字段归属与分层保护**：
   - `knative-serving` 现有 Deployment 由 `kubectl apply --server-side`（`manager: kubectl`）创建，7 个 `config-*` ConfigMap 同时存在 `manager: kubectl` 与 Tilt 客户端 `Update`（含 `app.kubernetes.io/managed-by: tilt`、`tilt.dev/down-policy: keep` 标签/注解）。
   - 接管时须先从 `deploy/k8s/overlays/{local,prod}` 和 `Tiltfile` 移除直接管理 `deploy/k8s/knative/configmaps.yaml` 的路径，并清理 7 个 ConfigMap 上的 `app.kubernetes.io/managed-by: tilt` 标签，避免 Tilt 与 Knative Operator 双写或卸载冲突。
   - 三套 Operator、其实例 CR（`KnativeServing`、`TektonConfig`）及 PaC 统一归入独立于业务 `overlays/{local,prod}` 的集群控制面持久层（由 `just k8s::bootstrap` 幂等应用），确保执行 `just dev-down` 或 `just k8s::delete` 时不会删除 Operator 实例 CR 触发级联卸载。
