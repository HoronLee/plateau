# DevOps 基础设施实施与回退

本任务仅实施 [DevOpsRoadMap 的 D0](../DevOpsRoadMap/prd.md#交付顺序)。依据 [验收表](prd.md#交付与验收)、[基础设施设计](design.md) 与 [本地集群核查](research/local-cluster-and-operators.md) 按 A → B → C → D / E → F 分阶段推进（A 独立完成；B 迁移保护现有 Knative；C 提供内建 Git 与 OCI 仓库；D 依赖 C；E 依赖 B、C 且可独立于 D 验收；F 验收全链路与故障回退）。

## 全局执行约束

- **资源与编译门禁**：所有 Go 编译、测试与生成命令显式附加 `GOMAXPROCS=4 GOMEMLIMIT=4GiB`（独立门禁加 `GOWORK=off`，生产构建加 `CGO_ENABLED=0`）；直接运行 `golangci-lint` 时附加 `--concurrency=2`。保持单一根 `go.mod`，严禁在 `controller/` 下创建子模块或直接对仓库根目录执行 `kubebuilder init`。
- **集群与数据安全**：全部工作负载通过项目 Kustomize、`just k8s::*` 与 `Tiltfile` 在当前 `orbstack` 集群编排，禁止另起独立 Docker 容器、process-compose 或新测试集群。严禁执行 `just dev-reset`、清理现有 PVC 或删除 Knative CRD。
- **GitNexus 规范**：修改仓库已有 Go/TS 函数、类型或方法前先运行 `impact` 上游影响分析，提交前运行 `detect_changes` 图谱变更检查。
- **阶段记录要求**：每阶段结束时记录实际镜像版本、节点内存变化（`kubectl top nodes` / `pods` 或 `docker stats --no-stream`）、关键资源 UID/SHA/Digest 及脱敏命令输出（Secret 仅记录名称与键名），按 [证据表](design.md#交给业务开发的证据) 留存交付样本。

---

## A 控制器工程

### 目标文件
- `mise.toml`、`just/controller.just`（固定 `kubebuilder`、`controller-gen`、`setup-envtest`，支持 `controller/` 原地初始化与增量生成）
- `go.mod`、`go.sum`（引入 `sigs.k8s.io/controller-runtime v0.25.3`，与 `k8s.io/client-go v0.37.3` 对齐）
- `controller/PROJECT`、`controller/hack/boilerplate.go.txt`
- `controller/api/devops/v1alpha1/{groupversion_info.go,application_types.go,application_types_test.go}`
- `controller/api/devops/v1alpha1/zz_generated.deepcopy.go`（`just controller::generate` 生成）
- `controller/cmd/main.go`
- `deploy/docker/controller.Dockerfile`
- `deploy/k8s/controller/crd/bases/devops.plateau.dev_applications.yaml`（`just controller::manifests` 生成）
- `deploy/k8s/controller/rbac/{role.yaml,service_account.yaml,role_binding.yaml}`
- `deploy/k8s/controller/{manager.yaml,kustomization.yaml}`
- `deploy/k8s/overlays/{local,prod}/kustomization.yaml`、`Tiltfile`

### 实施步骤
1. [x] 通过 `just controller::init` 与 `just controller::create-api devops Application v1alpha1 --resource=true --controller=false --namespaced=true` 在 `controller/` 原地生成 Kubebuilder 标准骨架（自动清理独立子模块冗余文件，保留 `PROJECT`、`hack/boilerplate.go.txt` 与 `cmd/main.go` 注入锚点）：
   ```sh
   mise install
   just controller::version
   just controller::init
   just controller::create-api devops Application v1alpha1 --resource=true --controller=false --namespaced=true
   ```
2. [x] 在根模块完善 `controller/api/devops/v1alpha1`：按 [应用模型](../DevOpsRoadMap/design.md#应用与资源归属) 定义 Namespaced `Application`、`ApplicationSpec`（可选的 `source`、`build`、`artifact`、`delivery.targets[]`）、`ApplicationStatus`（`observedGeneration`、`conditions` 及各段只读摘要引用）与 `ApplicationList`，移除示例 `Foo` 字段，不添加 `prEnabled`、完整流水线规则或运行日志字段。
3. [x] 保留原生 `controller/cmd/main.go`：注册 `clientgoscheme` 与 `devopsv1alpha1` Scheme，启动 `controller-runtime` Manager，监听 `:8081` 提供 `/healthz` 与 `/readyz` 探针，不注册空 Reconciler，不伪造 `Application.status`。执行 `GOWORK=off GOMAXPROCS=4 GOMEMLIMIT=4GiB go mod tidy`。
4. [x] 运行 `just controller::generate` 与 `just controller::manifests` 连续两次，校验生成产物 SHA-256 完全一致。编写 `deploy/docker/controller.Dockerfile`（`CGO_ENABLED=0`，UID `10001:10001`）与 `deploy/k8s/controller/`（ServiceAccount `plateau-controller-manager`、最小 RBAC、单副本 Deployment），接入 `overlays/{local,prod}`（local 放开热同步所需文件系统权限）与 `Tiltfile`（`controller-compile` + `docker_build_with_restart`）。

### 验证命令与完成标准
```sh
just controller::generate
just controller::manifests
shasum -a 256 controller/api/devops/v1alpha1/zz_generated.deepcopy.go deploy/k8s/controller/crd/bases/devops.plateau.dev_applications.yaml
GOWORK=off GOMAXPROCS=4 GOMEMLIMIT=4GiB CGO_ENABLED=0 go build ./controller/...
GOWORK=off GOMAXPROCS=4 GOMEMLIMIT=4GiB go test ./controller/...
kubectl kustomize deploy/k8s/controller >/dev/null
just k8s::validate
```
- **集群验证**：注册 CRD 并启动 `plateau-controller-manager` 后，`kubectl get crd applications.devops.plateau.dev -o jsonpath='{.spec.scope}'` 输出 `Namespaced`；Manager Pod `1/1 Ready`；在现有租户命名空间 `pcp-r6xx2dbd5vzbwpgt` 中分别应用并读回一份 CI-only 与一份 CD-only `Application` CR（验证省略字段未被填充伪默认值，`status` 未被写入虚假就绪），验证非授权 ServiceAccount 访问被 RBAC 拒绝，测试完毕清理两份验证样例或保留脱敏读回记录。
- **回退措施**：从 `overlays/{local,prod}` 与 `Tiltfile` 移除 `controller` 引用并缩停 `deployment/plateau-controller-manager`，保留 CRD 与已有数据。

---

## B Knative 接管

### 目标文件
- `just/k8s.just`（更新 `vendor`、`bootstrap`、`validate`）
- `deploy/k8s/vendor/knative-operator.yaml`（`knative-v1.24.2`，移除已被替代的 `knative-serving-{crds,core}.yaml` 与 `knative-net-gateway-api.yaml`）
- `deploy/k8s/operators/base/{kustomization.yaml,knative-serving.yaml}`
- `deploy/k8s/operators/overlays/{local,prod}/kustomization.yaml`
- `deploy/k8s/overlays/{local,prod}/kustomization.yaml`（移除 `../../knative` 及 `config-domain` ConfigMap 补丁，删除过时的 `deploy/k8s/knative/` 与 `deploy/k8s/overlays/prod/knative-serving.example.yaml`）
- `Tiltfile`（从 `gateway_objects` 与 `keep_knative_cm` 移除 7 个 `config-*` ConfigMap）
- `.trellis/spec/cloudrun/architecture.md`（同步现用 Operator 管理方式与 `72h` GC 说明）

### 实施步骤
1. [x] **迁移前快照备份（不含 Secret）**：记录当前 `orbstack` 集群中 `pcp-r6xx2dbd5vzbwpgt/podinfo` 的 UID、URL、流量比例、6 个 Revision 状态，以及 `knative-serving` 下全部 Deployment 与 7 个自定义 ConfigMap 内容：
   ```sh
   kubectl config current-context
   kubectl get ksvc,rev,route -n pcp-r6xx2dbd5vzbwpgt -o wide
   kubectl get gateway,httproute -A
   kubectl -n knative-serving get deploy,cm -o wide
   ```
2. [x] **离线固化 Knative Operator 并建立持久控制面层**：
   - 在 `just/k8s.just` 固定 `KNATIVE_OPERATOR_VERSION="knative-v1.24.2"`，下载 `operator.yaml` 至 `deploy/k8s/vendor/knative-operator.yaml`。
   - 新建 `deploy/k8s/operators/base/knative-serving.yaml`：`apiVersion: operator.knative.dev/v1beta1`、`kind: KnativeServing`、`name: knative-serving`、`namespace: knative-serving`，**`spec.version: "1.24"`**（匹配 Operator 内置 `kodata/knative-serving/1.24.0` 与 `ingress/1.24/gateway-api` 离线清单），启用 `spec.ingress.gateway-api.enabled: true`，将原 7 组 ConfigMap 配置迁入 `spec.config`（首次接管先保持 `gc.retain-since-create-time: "168h"` 以隔离管理权切换与策略变更；local 在 `operators/overlays/local` 配置 `run.plateau.localhost: ""` 并通过 `spec.controller-custom-certs` 挂载本地根 CA 以信任集群内 `registry.plateau.localhost`；prod 在 `operators/overlays/prod` 覆盖为 `run.example.com: ""`）。
   - 同时在 `deploy/k8s/operators/overlays/local` 加入 `kube-system/coredns-custom` ConfigMap（将 `(.+)\.plateau\.localhost` 重写至 `envoy-plateau-gateway.envoy-gateway-system.svc.cluster.local` 并开启 `answer auto`）。
3. [x] **清理双写入口并执行原位接管**：
   - 从业务 `overlays/{local,prod}` 和 `Tiltfile` 移除原 `knative` ConfigMap 管理，确保 `just dev-down` 和 `just k8s::delete` 不触碰 `knative-operator`、`knative-serving` 命名空间及 `KnativeServing` CR。
   - 移除集群现有 `knative-serving` 下 7 个 `config-*` ConfigMap 上的 `app.kubernetes.io/managed-by-`（`tilt`）标签避免归属冲突；先应用 `knative-operator.yaml` 等待 `deployment/knative-operator` 就绪，执行 `kubectl apply --server-side --dry-run=server` 预检通过后应用 `operators/overlays/local`。
4. [x] **验证接管无损后切换 `72h` GC**：
   - 核实 `KnativeServing` 达到 `Ready=True`、`podinfo` UID 与 URL 未变、缩零唤醒与内外网关访问正常，重复运行 `just k8s::bootstrap` 验证幂等。
   - 将 `deploy/k8s/operators/base/knative-serving.yaml` 的 `spec.config.gc.retain-since-create-time` 更新为 `"72h"`（其余 `15h`、`5`、`50` 不变），重新应用并核实 `config-gc` 已由 Operator 同步为 `72h`，且 `podinfo` 的 2 个活跃版本与 4 个非活跃版本（`< 5`）全部完好。同步更新 `.trellis/spec/cloudrun/architecture.md`。

### 验证命令与完成标准
```sh
just k8s::validate
just k8s::bootstrap
kubectl -n knative-operator wait --for=condition=Available deployment/knative-operator --timeout=2m
kubectl -n knative-serving wait --for=condition=Ready knativeserving/knative-serving --timeout=5m
kubectl -n knative-serving get knativeserving knative-serving -o jsonpath='{.status.version}{" "}{.spec.config.gc}{"\n"}'
kubectl -n knative-serving get configmap config-gc -o jsonpath='{.data.retain-since-create-time}{" "}{.data.retain-since-last-active-time}{" "}{.data.min-non-active-revisions}{" "}{.data.max-non-active-revisions}{"\n"}'
kubectl get ksvc podinfo -n pcp-r6xx2dbd5vzbwpgt -o custom-columns='UID:.metadata.uid,URL:.status.url,READY:.status.latestReadyRevisionName,TRAFFIC:.status.traffic'
```
- **完成标准**：`local` 与 `prod` 的控制面持久层与业务层均通过 Kustomize 渲染校验；`podinfo` 服务 UID `2ceb680a-76cc-42bc-859c-22b55f73faef`、URL、流量与缩零唤醒保持正常；`config-gc` 输出 `72h 15h 5 50`；`just dev-down` 不会删除 `KnativeServing`。
- **回退措施**：严禁直接删除 `KnativeServing` CR（会触发卸载）。若接管冲突，先将 `kubectl -n knative-operator scale deploy/knative-operator --replicas=0` 暂停调谐，恢复备份的 ConfigMap 并排查字段冲突；若仅回退 GC 阈值，将 `retain-since-create-time` 改回 `"168h"` 重新应用即可。

---

## C 代码和制品仓库

### 目标文件
- `mise.toml`、`just/k8s.just`（固定 `helm = "4.3.3"`，在 `just k8s::vendor` 离线预渲染官方 Forgejo 与 Zot Helm Chart）
- `deploy/k8s/infra/postgres.yaml`（`POSTGRES_SERVICE_DATABASES` 追加 `forgejo,tekton_results`）
- `app/identity/service/configs/oidc.yaml`、`deploy/k8s/apps/configmap-env.yaml`、`deploy/k8s/overlays/local/secrets.yaml`、`deploy/k8s/overlays/prod/kustomization.yaml`（登记独立机密客户端 `forgejo` 与 `argocd`）
- `deploy/k8s/devops/{kustomization.yaml,forgejo-values.yaml,zot-values.yaml}`、`deploy/k8s/vendor/{forgejo,zot}/{install.yaml,kustomization.yaml}`
- `deploy/k8s/gateway/{httproutes.yaml,traffic-policy.yaml}`（新增 `git-route` 指向 `forgejo-http:3000`、`registry-route` 指向 `zot:5000`，并配置 30s 超时豁免）
- `deploy/k8s/overlays/{local,prod}/kustomization.yaml`、`Tiltfile`

### 实施步骤
1. [x] **数据库与 Identity 客户端登记**：
   - 在 `postgres-provision` 中追加 `forgejo,tekton_results` 数据库，重跑幂等建库 Job（不清理 `postgres-data` PVC）。
   - 在 Identity `oidc.yaml` 独立登记 `forgejo`（回调 `https://git.plateau.localhost/user/oauth2/plateau/callback`）与 `argocd`（回调 `https://argocd.plateau.localhost/auth/callback`）两个 `authorization_code` 客户端，范围仅限 `openid profile email`，密钥与 Admin、Console 物理隔离，同步 `overlays/prod` 域名覆盖补丁。
2. [x] **基于官方 Helm Chart 部署 Forgejo `17.0.4`**：
   - 编写最小 `deploy/k8s/devops/forgejo-values.yaml`，由 `just k8s::vendor` 调用官方 `oci://code.forgejo.org/forgejo-helm/forgejo`（`17.3.4`，`image.tag: "17.0.4"`，`image.rootless: true`）离线预渲染至 `deploy/k8s/vendor/forgejo/install.yaml`。
   - 显式开启 `gitea.config.oauth2_client.ENABLE_AUTO_REGISTRATION = true`，配置 `gitea.config.webhook.ALLOWED_HOST_LIST = pipelines-as-code-controller.pipelines-as-code.svc.cluster.local,*.plateau.localhost`，在 `overlays/local` 为 `Deployment/forgejo`（含 initContainers）挂载 `plateau-local-root-ca` 并设置 `SSL_CERT_DIR=/etc/ssl/certs:/etc/plateau-ca` 以信任 `https://id.plateau.localhost`。
   - 直接复用官方 Chart 内置 `configure-gitea` initContainer（`gitea.admin.existingSecret`、`passwordMode: initialOnlyNoReset` 与 `gitea.oauth`），确保重启与重跑幂等维护 `plateau` OIDC 登录源，不重置已有账户。
3. [x] **基于官方 Helm Chart 部署 Zot `v2.1.24`**：
   - 编写最小 `deploy/k8s/devops/zot-values.yaml`，由 `just k8s::vendor` 调用官方 `project-zot/zot`（`0.2.2`，`appVersion: v2.1.24`）离线预渲染至 `deploy/k8s/vendor/zot/install.yaml`（原生 `StatefulSet/zot` + `zot-data` PVC + `/livez`、`/readyz` 探针）：启用 `ui`、`search`、`compat: ["docker2s2"]`、`/secret/htpasswd`（`externalSecrets` 挂载 `zot-htpasswd` bcrypt Secret）和 `accessControl`。
   - 按测试项目路径（如 `demo/**` 与 `demo/buildcache/**`）划分账号策略：管理员全局权限、`ci-builder` 对该项目制品与 `buildcache` 拥有 `read,create,update`、`ci-nocache-builder` 仅对业务制品拥有 `read,create,update`、`workload-puller` 仅对该项目业务制品拥有 `read`、`other-project` 仅对 `other/**` 拥有权限。
4. [x] **网关路由与 Tilt 编排**：
   - 在 `httproutes.yaml` 增加 `git-route`（`git.plateau.localhost` -> `forgejo-http:3000`）与 `registry-route`（`registry.plateau.localhost` -> `zot:5000`），在 `traffic-policy.yaml` 为两者豁免全局 30s 请求超时；在 `Tiltfile` 注册资源并将新增 PVC 纳入 `down-policy: keep`。

### 验证命令与完成标准
```sh
just k8s::validate
curl -fsS https://git.plateau.localhost/api/healthz
curl -fsS https://registry.plateau.localhost/v2/ -i
```
- **完成标准**：
  1. 宿主机与集群内 Pod（测试 `CoreDNS` `coredns-custom` 解析 + 本地根 CA）均可 HTTPS 访问 `git.plateau.localhost` 与 `registry.plateau.localhost`。
  2. 使用现有 Identity 账户首次 OIDC 登录 Forgejo 自动建号，退出后再次登录复用同一账号；修改 Plateau 项目成员不会改动 Forgejo 组织/仓库成员。
  3. 验证 Zot 原生 UI 登录、`ci-builder` 推送一份已知测试业务镜像并记录不可变 Digest（供阶段 E 独立使用）；验证 `workload-puller` 可拉取该 Digest 但推送返回 `403`、`other-project` 读取 `demo/buildcache/**` 返回 `403`、匿名访问 `/v2/_catalog` 返回 `401`；重启 Forgejo 与 Zot Pod 后提交与镜像摘要完整保留；节点 `dockerd` 能使用 `imagePullSecrets` 拉取该业务镜像。
- **回退措施**：从 `httproutes.yaml`、`oidc.yaml` 与业务 `overlays` 撤销新增路由和部署，保留 `forgejo-data`、`zot-data` PVC 与 `forgejo` 数据库。

---

## D Tekton 与构建

### 目标文件
- `just/k8s.just`、`deploy/k8s/vendor/tekton/{operator.yaml,pac.yaml}`（固定 `v0.78.6` 与 `v0.55.0`）
- `deploy/k8s/infra/rustfs.yaml`（新增幂等 `rustfs-provision` Job 创建 `tekton-results` 桶）
- `deploy/k8s/operators/base/tekton-config.yaml`
- `deploy/k8s/operators/overlays/{local,prod}/`（local `profile: all` + 只读 Dashboard + `db_sslmode: disable` + PaC 本地根 CA 挂载；prod `profile: basic`）
- `deploy/k8s/devops/tekton-tasks/buildkit-oci.yaml`（平台内置受信多阶段镜像构建 Task）

### 实施步骤
1. [x] **安装 Tekton Operator `v0.78.6`、Results 与只读 Dashboard**：
   - 离线固化 `vendor/tekton/operator.yaml`（`v0.78.6`）与 `vendor/tekton/pac.yaml`（`v0.55.0`），接入 `just k8s::vendor` 与 `just k8s::bootstrap`。
   - 运行 `rustfs-provision` Job 在 `rustfs:9000` 幂等创建 `tekton-results` S3 桶；在 `tekton-pipelines` 命名空间提供 `tekton-results-postgres`（`POSTGRES_USER`/`POSTGRES_PASSWORD`）与 `tekton-results-s3`（`S3_BUCKET_NAME=tekton-results`、`S3_ENDPOINT=http://rustfs.plateau.svc.cluster.local:9000`、`S3_HOSTNAME_IMMUTABLE="true"`、`S3_REGION=us-east-1`、`S3_ACCESS_KEY_ID`、`S3_SECRET_ACCESS_KEY`）。
   - 应用 `TektonConfig/config`：local 设 `profile: all`、`dashboard.readonly: true`（仅本机 `127.0.0.1:19097 -> svc/tekton-dashboard:9097` 转发，不建 `HTTPRoute`），prod 设 `profile: basic`；统一设 `chain.disabled: true`、`trigger.disabled: true`、`pruner.disabled: true`；在 `result` 段配置外部 PostgreSQL `tekton_results` 库与 `logs_api: true`、`logs_type: S3`，**在 `result.options.deployments` 中为 `tekton-results-watcher` 显式补齐 `-logs_api=true` 参数、为 `tekton-results-api` 注入 `AWS_REQUEST_CHECKSUM_CALCULATION=when_required`**；首次验收前保持 `tektonpruner.disabled: true`。
2. [x] **部署 PaC `v0.55.0` 并验证 Forgejo 事件流**：
   - 在 `pipelines-as-code` 命名空间部署 `vendor/tekton/pac.yaml`，在 `operators/overlays/local` 为 `pipelines-as-code-controller` 与 `pipelines-as-code-watcher` 挂载 `plateau-local-root-ca`，配置 `trusted-provider-hostnames: git.plateau.localhost` 与 `tekton-dashboard-url: http://localhost:19097`。
   - 在租户工作负载命名空间（`pcp-r6xx2dbd5vzbwpgt`）创建 Forgejo 测试仓对应的 PaC `Repository` CR 与 Webhook（指向 `http://pipelines-as-code-controller.pipelines-as-code.svc.cluster.local:8080`）。
   - 在同一 Forgejo 测试仓准备两个子应用目录与原生 `.tekton/` YAML，逐项验证并记录：PR 新建、PR 追加提交、`main` 推送、匹配与不匹配 Tag、按子目录路径过滤、并行任务与条件跳过步骤、同提交重跑产生不同 PipelineRun UID，以及 Forgejo Commit Status 回写；移除 PR 流水线后确认主线推送仍正常触发。
3. [x] **内置受信 BuildKit `v0.35.2` 构建与 Zot 缓存验收**：
   - 编写内置受信构建 Task：默认使用 `moby/buildkit:v0.35.2-rootless`（`seccompProfile.type: Unconfined`，挂载 `/home/user/.local/share/buildkit` 为 `emptyDir`，挂载 `buildkitd.toml` 信任本地根 CA，严禁挂载宿主运行时 Socket），自动按 `<registry>/<project>/buildcache/<application>:main` 派生 `CACHE_REF`，执行：
     ```text
     buildctl-daemonless.sh build --progress=plain \
       --import-cache type=registry,ref=${CACHE_REF} \
       --export-cache type=registry,ref=${CACHE_REF},mode=max,ignore-error=true \
       ...
     ```
   - 在当前 `orbstack` 节点实测 Rootless 构建一次成功（无需切换 Rootful；`overlays/local` 与 `overlays/prod` 统一保持 `moby/buildkit:v0.35.2-rootless`，普通 PR 无权使用推送凭据）。
   - 依次验收：① 新应用路径首次构建自动建仓并产出业务 Digest 与 `buildcache:main`；② 同提交在新 Pod 空挂载目录下重跑命中中间 `RUN` 阶段 `CACHED`；③ 仅改业务源码时增量重编且含 `RUN --mount=type=cache` 的 Dockerfile 在空挂载目录下仍成功完成；④ 缓存导出权限被拒仅告警且构建成功，业务镜像推送权限被拒直接失败退出；⑤ 分别记录镜像拉取、`buildkitd` 启动（`0.290s`）、缓存传输与构建耗时。
4. [x] **实时/归档日志与 TektonPruner 清理回查**：
   - 分别执行一次含固定安全标记的成功构建与故意失败的 Dockerfile `RUN` 步骤，验证运行中从 TaskRun Pod Step 实时读取输出与退出码，完成后确认 PostgreSQL `tekton_results` 记录与 RustFS `tekton-results` 桶对象已落盘且无凭据泄露。
   - 开启 `TektonConfig.spec.tektonpruner.disabled: false`（`enforcedConfigLevel: namespace`），触发测试命名空间内已完成 PipelineRun/TaskRun 与 Pod 清理后，按原 PipelineRun/TaskRun UID 从 Results REST API 与 Logs API 准确取回成功与失败构建的步骤输出，确认同名重跑互不串扰。

### 验证命令与完成标准
```sh
just k8s::validate
kubectl get tektonconfigs.operator.tekton.dev,tektonpipelines.operator.tekton.dev,tektonresults.operator.tekton.dev,tektonpruners.operator.tekton.dev
kubectl -n tekton-pipelines get deploy
kubectl -n pipelines-as-code get deploy
kubectl get repositories.pipelinesascode.tekton.dev,pipelineruns.tekton.dev,taskruns.tekton.dev -n pcp-r6xx2dbd5vzbwpgt
```
- **完成标准**：`TektonChain` 与 `TektonTrigger` 未被安装；Watcher 容器参数含 `-logs_api=true`；PaC 事件匹配、BuildKit 缓存五项场景、实时与清理后 Results/RustFS 日志回查全部通过并留存脱敏证据。
- **回退措施**：停用测试仓 Webhook 并将 `tektonpruner.disabled` 设回 `true`，保留 `tekton_results` 库、`tekton-results` 桶及业务镜像；绝不同时开启 `pruner` 与 `tektonpruner`。

---

## E Argo CD 与首个部署目标

### 目标文件
- `just/k8s.just`、`deploy/k8s/vendor/argocd/operator.yaml`（`v0.18.0`，内置 Argo CD `v3.3.0`）
- `deploy/k8s/operators/base/argocd-operator-patch.yaml`（注入 `ARGOCD_CLUSTER_CONFIG_NAMESPACES=argocd`）
- `deploy/k8s/devops/argocd.yaml`（`argocd` 命名空间、`ArgoCD` `v1beta1` 实例、`AppProject`、`ReferenceGrant`）
- `deploy/k8s/gateway/{httproutes.yaml,traffic-policy.yaml}`（新增 `argocd-route` 并豁免流式连接 30s 超时）

### 实施步骤
1. [x] **安装 Argo CD Operator `v0.18.0` 与单套控制面**：
   - 离线固化 `argocd-operator.yaml`（`quay.io/argoprojlabs/argocd-operator:v0.18.0`，剔除无证书的 `v1alpha1` CRD conversion webhook），在持久层为 `argocd-operator-controller-manager` 注入 `ARGOCD_CLUSTER_CONFIG_NAMESPACES=argocd` 并由 `just k8s::bootstrap` 应用。
   - 在 `deploy/k8s/devops/argocd.yaml` 部署 `argocd` 命名空间下的 `ArgoCD`（`argoproj.io/v1beta1`，实际运行 `v3.3.10`）：单副本，关闭 `ha`、`dex`、`notifications`、`imageUpdater`；设 `server.insecure: true`，配置 `ReferenceGrant` 放行 `plateau/argocd-route` 至 `argocd` Service，并在 `traffic-policy.yaml` 豁免 `argocd-route` 的 30s 流式超时。
   - 配置 `spec.oidcConfig` 对接 Identity `argocd` 客户端（开启 `enablePKCEAuthentication: true`，local 注入 `SSL_CERT_DIR`），配置 `spec.repo.systemCATrust`（local 注入 `GIT_CONFIG_GLOBAL` 映射集群内 Forgejo Service），并在 `spec.rbac`（`scopes: "[sub, email]"`）中按角色显式声明 `applications` 与 v3.0+ 必需的 `logs, get` 权限。
2. [x] **验证 `AppProject` 隔离与无 CI 独立部署**：
   - 为测试项目配置 `AppProject`：仅允许指定 Forgejo 部署配置仓库、仅允许同步至受管工作负载命名空间 `pcp-r6xx2dbd5vzbwpgt`，禁止写入 `plateau`、`knative-*`、`argocd*`、`tekton-*` 等控制面命名空间，验证越权源仓与越权目标均被拒绝。
   - 不运行源码 CI，直接在 Forgejo 部署配置仓引用阶段 C 已推送的测试镜像 Digest，分别同步一个普通 `Deployment` 和一个全新的 GitOps `serving.knative.dev/v1` `Service`（与既有 PCR `podinfo` 名称隔离）；验证 Argo CD 内置 Knative 健康检查、只推送新镜像不改 Git 时线上保持原 Digest，以及 Argo CD 不会接管或改动 PCR `podinfo`。

### 验证命令与完成标准
```sh
just k8s::validate
kubectl -n argocd-operator-system wait --for=condition=Available deployment/argocd-operator-controller-manager --timeout=2m
kubectl get argocds.argoproj.io -n argocd
kubectl get appprojects.argoproj.io,applications.argoproj.io -n argocd -o wide
```
- **完成标准**：`https://argocd.plateau.localhost` 通过 Identity OIDC 登录并按 RBAC 查看应用与日志；Deployment 与 Knative Service 均达到 `Synced` + `Healthy` 且 HTTP 访问正常；越权仓库/目标被 `AppProject` 拒绝；PCR `podinfo` 完全不受影响。
- **回退措施**：关闭测试 `Application` 自动同步并通过 Git 撤销测试部署变更，避免执行带级联清理的 `ArgoCD` 实例删除。

---

## F 端到端复核

### 目标文件
- 测试仓库可重放的 `.tekton/` 原生流水线示例与部署配置清单记录
- `.trellis/tasks/12-18-devops-infra/evidence.md` 验收证据记录（对应 [证据表](design.md#交给业务开发的证据) 与 [脱敏样本归档](evidence.md)）
- `deploy/k8s/README.md`、`AGENTS.md`（必要工具/命令说明）、`.trellis/spec/plateau/project/{development.md,structure.md}`

### 实施步骤
1. [x] **正向全链路首发追踪**：
   - 在 Forgejo 源码仓提交一次业务变更 → PaC 匹配触发 Tekton PipelineRun → BuildKit 命中缓存构建并向 Zot 推送新镜像 Digest → 在部署 Git 仓提交该不可变 Digest → Argo CD 同步至 `pcp-r6xx2dbd5vzbwpgt` 的 GitOps Knative Service → 通过 `https://*.run.plateau.localhost` 与集群内 `cluster-local`（按配置）验证实际 HTTP 响应、缩零与唤醒。
   - 完整记录并双向核对：源码完整 Commit SHA ↔ PipelineRun UID ↔ TaskRun UID / Step ↔ Zot 镜像 Digest ↔ 部署仓 Commit SHA ↔ Argo CD Sync Operation ↔ Knative Service UID / LatestCreatedRevision / LatestReadyRevision / Traffic 100% ↔ 实际 HTTP 响应标识。
2. [x] **失败发布在线保护与 Git 回退演练**：
   - 在部署配置仓提交错误监听端口（如容器监听 `8080` 但配置 `containerPort: 9999`）并同步：核实 Argo CD 显示 `Synced` 但 `Health` 进入 `Progressing` → `Degraded`，Knative `latestCreatedRevisionName` 失败（`ProgressDeadlineExceeded`）而 `latestReadyRevisionName` 与 100% 流量继续停留在旧版本，期间 HTTP 请求持续返回旧版本正常响应。
   - 通过 `git revert` 回退部署配置提交并同步，核实服务恢复 `Healthy` 且流量与期望版本重新一致；核实既有 PCR `podinfo` 的 UID、2 个活跃版本流量与 PCR 日志查询完好。
3. [x] **停启保留复验与文档规范同步**：
   - 对照 D1–D6 证据表完成全部正反例样本核对，在 [`evidence.md`](evidence.md) 交付可直接提交使用的 `.tekton/` 原生 YAML 与部署清单样本，标注集群空闲及单次构建发布峰值的实测 CPU/内存数据。
   - 更新 `deploy/k8s/README.md` 与受影响的 `.trellis/spec/` 文档，说明新增组件版本、持久层 `bootstrap`、日常 `dev`/`dev-down` 与回退操作。
   - 在确认当前开发会话允许停启的窗口，验证一次 `just dev-down` 与重新 `just dev` 后所有 Operator 控制面、PVC 数据、Forgejo 提交、Zot 镜像、Results 归档和业务服务完整保留；运行最终全套独立校验。

### 最终门禁校验命令
```sh
just k8s::validate
just controller::generate
just controller::manifests
GOWORK=off GOMAXPROCS=4 GOMEMLIMIT=4GiB CGO_ENABLED=0 go build ./...
GOWORK=off GOMAXPROCS=4 GOMEMLIMIT=4GiB go test ./controller/...
node .gitnexus/run.cjs detect-changes --scope all --repo .
python3 ./.trellis/scripts/task.py validate 12-18-devops-infra
```
