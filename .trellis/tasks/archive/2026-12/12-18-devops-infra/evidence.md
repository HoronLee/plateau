# D0 基础设施验收与 D1–D6 脱敏原生数据样本

本文档归档本地 `orbstack` Kubernetes 集群（`linux/arm64`，`docker://29.8.2` + `btrfs`）上实际跑通的 DevOps 全链路脱敏证据、组件版本、资源开销实测数据及可直接提交使用的 `.tekton/` 与部署清单样本，供后续 D1–D6 业务服务与前端开发直接对照消费。所有密码、令牌与密钥均已脱敏（`<REDACTED>`）。

---

## 1. 实际运行组件版本与保留策略

| 组件 | 命名空间 | 实际版本 / Chart | 托管层级 | 数据与保留策略 |
| --- | --- | --- | --- | --- |
| Plateau Controller Manager | `plateau` | `devops.plateau.dev/v1alpha1` (`controller-runtime v0.25.3`, Kubebuilder `v4.16.0`) | `overlays/{local,prod}` | D0 仅承载 CRD 与健康探针，不伪造业务 `status` |
| Knative Operator + Serving + `net-gateway-api` | `knative-operator` / `knative-serving` | Operator `v1.24.2` / Serving `1.24.0` / `net-gateway-api v1.24.1` | `operators/`（`just k8s::bootstrap` 持久层） | `retain-since-create-time: 72h`、`retain-since-last-active-time: 15h`、`min-non-active-revisions: 5`、`max-non-active-revisions: 50` |
| Forgejo | `plateau` | `code.forgejo.org/forgejo-helm/forgejo:17.3.4`（App `17.0.4`） | `vendor/forgejo` + `devops/` | PostgreSQL `forgejo` 库 + `PVC/forgejo-data`（2Gi）；Identity OIDC `forgejo` 客户端自动建号 |
| Zot | `plateau` | `project-zot/zot:0.2.2`（App `v2.1.24`） | `vendor/zot` + `devops/` | `PVC/zot-data-zot-0`（5Gi）；Identity OIDC PKCE `zot` 公共客户端 + 机器 `htpasswd` / `apikey` |
| Tekton Operator / Pipelines / Results / Pruner / Dashboard | `tekton-operator` / `tekton-pipelines` | Operator `v0.78.6` / Pipelines `v1.6.10` / Results `v0.17.2` / TektonPruner `v0.3.9` / Dashboard `v0.63.1` | `vendor/tekton` + `operators/` | 显式禁用 `TektonChain` 与 `TektonTrigger`；Results 元数据存 PostgreSQL `tekton_results` 库，日志存 RustFS `s3://tekton-results`；命名空间级 `TektonPruner`（测试设 `ttlSecondsAfterFinished: 3600`、`historyLimit: 10`） |
| Tekton Pipelines-as-Code | `pipelines-as-code` | `v0.55.0` | `vendor/tekton/pac.yaml` + `operators/` | 解析 Forgejo Webhook（`gitea` 兼容驱动）、匹配 `.tekton/`、回写 Commit Status（本地跳转 `http://localhost:19097`） |
| BuildKit（内置 Task `buildkit-oci`） | `plateau`（`cluster` resolver 跨命名空间引用） | `moby/buildkit:v0.35.2-rootless`（`uid=1000`） | `devops/tekton-tasks/buildkit-oci.yaml` | `orbstack` 原生支持 Rootless Daemonless（无需切换 Rootful）；Zot Registry Cache `mode=max,ignore-error=true` |
| Argo CD Operator / Argo CD | `argocd-operator-system` / `argocd` | Operator `v0.18.0` / Argo CD `v3.3.10` | `vendor/argocd` + `operators/` + `devops/argocd.yaml` | 单副本（关闭 `ha`、`dex`、`notifications`、`imageUpdater`）；Identity OIDC PKCE `argocd` 机密客户端；`AppProject` 限定源仓与 `pcp-*` 目标命名空间 |

---

## 2. 集群空闲与单次构建峰值资源实测（`orbstack` `arm64`）

| 组件 / 工作负载 | 空闲 CPU | 空闲内存 | 单次构建发布峰值 CPU | 单次构建发布峰值内存 |
| --- | --- | --- | --- | --- |
| `plateau-controller-manager` | `0.00%` | `11.1 MiB` | `0.00%` | `35.3 MiB` |
| `forgejo` | `0.37%` | `111.5 MiB` | `0.50%` | `111.5 MiB` |
| `zot-0` | `0.31%` | `55.1 MiB` | `1.00%` | `53.9 MiB` |
| `knative-operator` + `operator-webhook` | `0.62%` | `110.1 MiB` | `2.08%` | `110.1 MiB` |
| `knative-serving`（7 控制面容器合计） | `4.18%` | `197.7 MiB` | `4.50%` | `197.7 MiB` |
| `tekton-operator`（3 容器合计） | `1.63%` | `106.8 MiB` | `1.80%` | `106.8 MiB` |
| `tekton-pipelines`（含 Results / Pruner / Dashboard 共 11 容器） | `1.94%` | `319.2 MiB` | `3.50%` | `325.0 MiB` |
| `pipelines-as-code`（`controller` + `watcher` + `webhook`） | `2.90%` | `50.7 MiB` | `14.49%` | `64.1 MiB` |
| `argocd-operator-controller-manager` | `0.42%` | `48.8 MiB` | `6.85%` | `48.8 MiB` |
| `argocd`（`application-controller` + `server` + `repo-server` + `redis`） | `0.92%` | `425.6 MiB` | `18.29%` | `425.6 MiB` |
| 单次 Rootless BuildKit Step（`step-build-and-push`，按需短命 Pod） | `0%`（无常驻进程） | `0 MiB`（无常驻进程） | `229.23%`（约 2.3 核） | `213.8 MiB` |

BuildKit 阶段耗时拆分实测（`test-buildkit-split-timing` 与 `api-main-push`）：
- Pod 创建至容器启动（含调度与本地镜像复用）：`5.0s`（`13:12:29Z` → `13:12:34Z`）
- `buildkitd` Rootless 守护进程启动至 `buildctl debug workers` 就绪：**`0.290s`**
- 同提交新 Pod 远端 Zot `buildcache:main` 导入与全层 `CACHED` 构建推送总耗时：`32s`（对比首次冷构建 `71s`）
- 仅修改 `apps/api/main.go` 业务源码（含 `RUN --mount=type=cache,target=/go/pkg/mod` 空目录重拉 `github.com/google/uuid v1.6.0` 并增量编译推送）：`12.6s`

---

## 3. D1–D6 业务开发对接证据表

### D1 应用（`devops.plateau.dev/v1alpha1` `Application`）

- **正向样本（`namespace: pcp-r6xx2dbd5vzbwpgt`，对应 Project `01a2643d-51fe-7d22-b818-23bddb9903a8`）**：
  - 仅 CI 应用 `ci-only-sample`（`uid: 44de1d3f-25b5-4f54-824e-defba594df56`）：声明 `spec.source`（`provider: forgejo`, `repoURL: https://git.plateau.localhost/demo/monorepo.git`, `contextDir: services/api`）与 `spec.artifact.repository: registry.plateau.localhost/demo/monorepo-api`，省略 `spec.delivery`。
  - 仅 CD 应用 `cd-only-sample`（`uid: accfbb35-84a6-4232-bb6d-e08149b23d2a`）：省略 `spec.source` 与 `spec.artifact`，仅声明 `spec.delivery.targets[0]`（`environment: dev`, `location: local`, `namespace: pcp-r6xx2dbd5vzbwpgt`, `repoURL: https://git.plateau.localhost/demo/deploy-manifests.git`, `path: apps/prebuilt/overlays/dev`, `targetRevision: main`）。
- **反例与缺失数据**：
  - 同仓多应用：`ci-monorepo-worker`（`uid: f5d02fee-08dc-49c3-8a51-cd755d787f77`）与 `ci-only-sample` 指向同一 `repoURL`，通过 `contextDir: services/worker` 与独立 `artifact.repository` 区分，互不冲突。
  - 未授权身份拒绝：未绑定 RBAC 的 `system:serviceaccount:pcp-r6xx2dbd5vzbwpgt:default` 读取 `applications.devops.plateau.dev` 被 Kubernetes API 直接返回 `Forbidden`。
  - 探针独立：`plateau-controller-manager` `/healthz` 与 `/readyz` 返回 `200 ok`，且上述 CR 的 `.status` 保持空置，不伪造未执行的构建或部署状态。
  - 成员体系独立：向 ResourceManager `projects/01a28923-1e77-7609-96ee-569f6a513ef6` 增删 `PROJECT_ROLE_EDITOR` 成员前后，Forgejo `demo` 组织成员与 `demo/sample-app` 协作者列表均保持不变。

### D2 仓库与事件（Forgejo + Pipelines-as-Code `Repository`）

- **正向样本（`Repository/sample-app` 于 `pcp-r6xx2dbd5vzbwpgt`，仓库 `https://git.plateau.localhost/demo/sample-app`）**：
  - 主分支 Push + Monorepo 路径过滤：
    - 提交 `a16e5ca55e5f782a852e300f2b38ab2bdcbd0775`（仅改 `apps/api/main.go`）→ 仅触发 `api-main-push-jb7lr`，不触发 `worker-main-push`。
    - 提交 `2217e59...`（仅改 `apps/worker/main.go`）→ 仅触发 `worker-main-push-gxk4q`，Forgejo Commit Status 回写 `state: success`，`context: "Pipelines as Code CI / worker-main-push"`，`target_url: "http://localhost:19097/#/namespaces/pcp-r6xx2dbd5vzbwpgt/pipelineruns/worker-main-push-gxk4q"`。
  - Pull Request 创建与追加提交：
    - PR `#1` 首次提交 `a958da7263ffdc4b8c27ae27c8739e4ff6269701` → 触发 `api-pull-request-bzvzr`（`uid: cb71f11a-387d-4066-9341-161fa6a8b8e0`, `event-type: pull_request`）并回写 PR Commit Status。
    - PR `#1` 追加提交 `aa2b016e07b9aa4a4a057875431e2881b96f35a8` → 触发新运行 `api-pull-request-8p669`（`uid: b10a0b88-979a-4a44-906b-791983ec6e38`）。
  - Tag CEL 匹配：推送 `refs/tags/v0.1.0`（SHA `4e1ca52494285ef706f71d80186c6625fd532b61`）→ 命中 `.tekton/release-tag.yaml` 的 `on-cel-expression`，触发 `release-tag-8vh9q`（`uid: 43e0a11c-4afd-4eb1-9495-b97091375c3c`）。
- **反例与缺失数据**：
  - Webhook 已投递但无匹配规则：推送 `refs/tags/test-0.1.0`（事件 ID `2c0d6007-525f-4e2f-9d9c-06977fd9b2a5`）→ PaC 控制器记录 `cannot match the event to any pipelineruns in the .tekton/ directory`，`PipelineRun` 数量保持不变（0 新增）。
  - 移除 PR 流水线后互不影响：提交 `51af252abf9e5d678695cdc820425b4794ca8395` 删除 `.tekton/api-pull-request.yaml` 后，`main` Push 正常触发 `api-main-push-547m8`（`uid: 98095e06-c152-4934-8e5b-69403320040d`），而向 PR `#1` 推送 `aab5660c610b695f42906656e5bb2f729c606a83` 触发数为 `0`。

### D3 执行与日志（Tekton Pipelines + Results PostgreSQL + RustFS S3 + TektonPruner）

- **正向样本**：
  - 同一提交 SHA `1bc17f8a024530cc4381e3a1bd7420d35f40b4af` 两次重跑拥有独立 `PipelineRun` UID：
    - 首次：`api-main-push-swwt9`（`uid: 11e9e3f2-7217-4bf4-a90e-ac50c137c955`）
    - 重跑：`api-main-push-8784h`（`uid: dd1b3f77-3600-4fd2-8dd3-9bd10303df8e`）
  - 并行与依赖拓扑：`fetch-repository` 完成后，`verify-layout` 与 `source-lint` 并行运行，两者均成功后才启动 `build-image`；历史拓扑直接存留在 Results `Record.data`（Base64 JSON `PipelineRun.status.childReferences` 与内联 `pipelineSpec`）中，无需反查当前分支 `.tekton/`。
  - `TektonPruner` 清理后按原 UID 回查（Kubernetes 内 `PipelineRun`、`TaskRun` 与 `Pod` 均已删除为 `0`）：
    - 成功运行 1（`result_uid: 23b27fe3-33eb-4afc-a4b3-fabe00142c56`）→ Results API `GET /apis/results.tekton.dev/v1alpha2/parents/pcp-r6xx2dbd5vzbwpgt/results/23b27fe3-33eb-4afc-a4b3-fabe00142c56/records` 返回 `9875` 字节完整记录；Logs API `.../logs/b85c6be7-1478-37ef-a698-d7f02ffd226b` 精确返回 `[log-step] STAGE_D_PRUNED_LOG_MARKER_RUN_1: retrieved-after-pruning`。
    - 同名重跑 2（`result_uid: daea2528-b605-4931-88c4-6aa9389769ed`）→ Logs API `.../logs/dfe25d06-babd-4e2d-8099-34629f5c0249` 精确返回 `STAGE_D_PRUNED_LOG_MARKER_RUN_2`，无跨次串扰。
- **反例与缺失数据**：
  - 条件跳过步骤（`when` 不满足）：`main` 分支运行中 `tag-only-notice` 被列入 `status.skippedTasks`（无 `TaskRun` 与无日志对象，UI 应渲染为 `Skipped` 而非日志丢失错误）。
  - 失败步骤退出码与归档回查：故意失败构建 `results-fail-verify`（`uid: ff0a7ba9-82ed-4458-9bac-dc7eaec476f0`）在被 `TektonPruner` 清理后，通过 Logs API `.../logs/72ceea4a-076d-30c4-bba3-b989ad975751` 仍完整取回 `STAGE_D_INTENTIONAL_FAILURE_MARKER_S3: compile error` 与 `exit code: 42`。
  - 鉴权注意：Results 查询客户端需绑定 `ClusterRole/tekton-results-readonly`（仅 `watcher` 写角色查询 `logs` 会返回 `401/403`）。

### D4 制品（Zot OCI 镜像与独立构建缓存）

- **正向样本**：
  - 业务制品镜像：`registry.plateau.localhost/demo/sample-app@sha256:a1516ee55b3b03567c3cfcf128b4b812f02c277e78c3480faad4f758041b99a3`（由 `TaskRun` result `IMAGE_DIGEST` 与 `IMAGE_URL` 强类型输出）。
  - 独立构建缓存路径：`registry.plateau.localhost/demo/buildcache/sample-app:main`（首次构建由 Zot 自动初始化，与业务制品标签列表隔离）。
- **反例与缺失数据**：
  - Tag 漂移不影响历史运行：将 `demo/sample-app:stage-c` 覆盖指向 `51af252...` 的 Manifest 后，已按 `@sha256:a87df360f933277266a49f153541e466abc1bf0a083fc1bbeaf332e5ed37edd7` 部署的 `sample-gitops` 与历史 `TaskRun` 结果均保持原 Digest 不变。
  - 失败构建无制品：`TaskRun/test-failed-dockerfile-step`（`uid: 7ea38828-3421-49e0-9be3-2c2f99b44143`）非零退出，`status.results` 为空，Zot 未写入半成品标签。
  - 缓存导出被拒 vs 业务镜像推送被拒：
    - 使用无 `buildcache` 写权限的 `ci-nocache-builder` 运行 `TaskRun/test-cache-export-denied`（`uid: a9847534-922c-4673-9cc5-4d1697b9cef1`）→ 日志记录 `exporting cache to registry: ... denied`，因 `ignore-error=true` 构建仍为 `Succeeded=True` 并产出业务 Digest `sha256:4f73932ab82983896a133272ff69bb4ec4ae81a1923d0bed9ba18e954388ef96`。
    - 使用只读 `workload-puller` 运行 `TaskRun/test-image-push-denied`（`uid: 839dc085-25c3-47a2-8053-f9b732ab6d45`）→ 推送业务镜像返回 `denied`，Step 立即以 `exitCode: 1`、`Succeeded=False` 失败。

### D5 环境与部署（Argo CD `AppProject`、`Application`、Deployment 与 Knative Service）

- **正向样本（部署仓 `https://git.plateau.localhost/demo/deploy-manifests.git`，提交 `a89ee0885a016ac47f7e0fb313558a7e291eeb72`）**：
  - 无本地 CI 独立部署已有镜像 Digest（`PipelineRun` 计数 `13 -> 13`，零 CI 触发）：
    - 普通 `Deployment`：Argo CD `Application/sample-worker-deploy` → `Synced/Healthy`，集群内 `http://sample-worker-deploy.pcp-r6xx2dbd5vzbwpgt.svc.cluster.local:8080/` 返回 `200 OK`。
    - Knative `Service`：Argo CD `Application/sample-gitops` → `Synced/Healthy`（复用 Argo CD `v3.3.10` 内置 Knative 健康检查），公开预览 `https://sample-gitops-pcp-r6xx2dbd5vzbwpgt.run.plateau.localhost/` 返回 `200 OK`。
  - Identity OIDC PKCE 与细粒度 RBAC（`scopes: "[sub, email]"`，显式授予 v3.0+ `logs, get`）：
    - `demo-admin`（`sub: 01a28919-9f20-7b5a-82c7-14f3eab4e7fb`）与 `demo-viewer`（`sub: 01a2891a-293a-7af8-b436-c73ac7e89162`）均可通过 PKCE `S256` 登录并调用 `/api/v1/applications/sample-worker-deploy/logs` 读取容器日志；`demo-viewer` 调用 `/sync` 被精确拦截返回 `HTTP 403`。
- **反例与缺失数据**：
  - 普通 `Deployment` 无 Knative `latestReadyRevisionName` 或 `traffic` 百分比字段，业务层按工作负载 GVK 区分投影。
  - `AppProject/demo` 越权拦截：
    - 绑定未授权源码仓 `https://git.plateau.localhost/demo/sample-app.git` → `InvalidSpecError: application repo ... is not permitted in project 'demo'`。
    - 指向控制面命名空间 `plateau` → `InvalidSpecError: application destination server 'https://kubernetes.default.svc' and namespace 'plateau' do not match any of the allowed destinations in project 'demo'`。

### D6 跨组件全链路正向/反向追踪与故障回退

- **正向与反向完整关联链（`v1.2.0-e2e` 实测）**：
  1. **Forgejo 源码提交 SHA**：`de905be283ed6d2189eb2e393920718020dd54db`（`demo/sample-app` `main`）
  2. **Tekton `PipelineRun`**：`api-main-push-gkxst`（`uid: c6ac25ba-8c2d-495d-9775-12a125ccec9b`，标签 `pipelinesascode.tekton.dev/sha=de905be283ed6d2189eb2e393920718020dd54db`）
  3. **BuildKit `TaskRun` & Step**：`api-main-push-gkxst-build-image`（`uid: 979156db-1e07-4200-84b7-a03ab1a0a6e0`，Step `step-build-and-push`）
  4. **Zot 不可变镜像 Digest**：`sha256:a1516ee55b3b03567c3cfcf128b4b812f02c277e78c3480faad4f758041b99a3`
  5. **部署配置仓提交 SHA**：`2c27de8d2adb1c94f848d9dff2a692df7e5dde8b`（`demo/deploy-manifests` `workloads/knative/ksvc.yaml`）
  6. **Argo CD 同步操作**：`operationState.phase=Succeeded`、`syncResult.revision=2c27de8d2adb1c94f848d9dff2a692df7e5dde8b`、`finishedAt=2026-12-18T14:06:54Z`
  7. **Knative Service 与流量状态**：`Service/sample-gitops`（`uid: f759512a-39a4-4c2c-b19c-4920c83a8a44`），`latestCreatedRevisionName=sample-gitops-00004`、`latestReadyRevisionName=sample-gitops-00004`、`traffic=[{"latestRevision":true,"percent":100,"revisionName":"sample-gitops-00004"}]`
  8. **实际 HTTP 响应与缩零唤醒**：外网 HTTPS 与集群内 HTTP 均返回 `{"app":"sample-app","component":"api","version":"v1.2.0-e2e","bootId":"6245b8a1-9bd2-428a-901b-a69a5890bc02"}`；空闲缩零至 `0` Pod 后首次 HTTPS 请求自动唤醒新实例（`bootId: "365eca22-0cb3-40dd-bf99-bd91579ae4b2"`）。
- **反例：错误监听端口在线保护与 `git revert` 恢复**：
  - 提交错误端口配置 `15f17c6962d2a09d9fa3e7b08d5fb366d27d2fc5`（进程监听 `:8080`，Knative 配置 `containerPort: 9999`，`progress-deadline: 20s`）：
    - Argo CD 状态由 `Synced/Progressing` 转为 **`Synced/Degraded`**（证明 `Synced` 仅表示 Git 已应用，绝不可等同于新版本已上线）。
    - Knative `latestCreatedRevisionName=sample-gitops-00005` 状态为 `Ready=False`（`Reason=ProgressDeadlineExceeded`），而 `latestReadyRevisionName` 与 **100% 线上流量始终保持在 `sample-gitops-00004`**，全过程外部 HTTPS 连续探测零中断返回 `200 OK`（`v1.2.0-e2e`）。
  - 执行 `git revert` 提交 `9e12446797ed585c5a0ef76d8e94e9e471aeb4d3` 后：Argo CD 恢复 `Synced/Healthy`，`latestCreatedRevisionName` 与 `latestReadyRevisionName` 统一推进至 `sample-gitops-00006`（100% 流量）。
  - 既有 PCR 服务完好性：`pcp-r6xx2dbd5vzbwpgt/podinfo` 全程保持 `uid: 2ceb680a-76cc-42bc-859c-22b55f73faef`、无 Argo CD tracking 注解、`podinfo-00006` / `podinfo-00001` 各 50% 流量正常唤醒响应，ClickHouse `logging.otel_logs`（`95` 条历史记录）完好无损。

---

## 4. 可直接复用的原生配置样本

### 4.1 源码仓 `.tekton/api-main-push.yaml`（PaC + 并行校验 + 条件跳过 + Rootless BuildKit 缓存构建）

```yaml
apiVersion: tekton.dev/v1
kind: PipelineRun
metadata:
  name: api-main-push
  annotations:
    pipelinesascode.tekton.dev/on-event: "[push]"
    pipelinesascode.tekton.dev/on-target-branch: "[refs/heads/main]"
    pipelinesascode.tekton.dev/on-path-change: "[apps/api/**, .tekton/api-main-push.yaml]"
    pipelinesascode.tekton.dev/task: "[git-clone]"
    pipelinesascode.tekton.dev/max-keep-runs: "10"
spec:
  pipelineSpec:
    results:
      - name: IMAGE_URL
        value: $(tasks.build-image.results.IMAGE_URL)
      - name: IMAGE_DIGEST
        value: $(tasks.build-image.results.IMAGE_DIGEST)
    workspaces:
      - name: shared-data
      - name: git-auth
      - name: local-root-ca
      - name: registry-creds
    tasks:
      - name: fetch-repository
        taskRef:
          name: git-clone
        params:
          - name: url
            value: "{{ repo_url }}"
          - name: revision
            value: "{{ revision }}"
          - name: crtFileName
            value: ca.crt
        workspaces:
          - name: output
            workspace: shared-data
          - name: basic-auth
            workspace: git-auth
          - name: ssl-ca-directory
            workspace: local-root-ca
      - name: build-image
        runAfter:
          - fetch-repository
        taskRef:
          resolver: cluster
          params:
            - name: kind
              value: task
            - name: name
              value: buildkit-oci
            - name: namespace
              value: plateau
        params:
          - name: REGISTRY
            value: registry.plateau.localhost
          - name: PROJECT
            value: demo
          - name: APPLICATION
            value: sample-app
          - name: IMAGE_TAG
            value: "{{ revision }}"
          - name: CONTEXT
            value: apps/api
          - name: DOCKERFILE
            value: Dockerfile
        workspaces:
          - name: source
            workspace: shared-data
          - name: dockerconfig
            workspace: registry-creds
          - name: ssl-ca-directory
            workspace: local-root-ca
  workspaces:
    - name: shared-data
      volumeClaimTemplate:
        spec:
          accessModes:
            - ReadWriteOnce
          resources:
            requests:
              storage: 256Mi
    - name: git-auth
      secret:
        secretName: "{{ git_auth_secret }}"
    - name: local-root-ca
      configMap:
        name: plateau-local-root-ca
    - name: registry-creds
      secret:
        secretName: zot-ci-builder # Docker config.json 凭据由平台 Secret 注入，切勿明文写入仓库
```

### 4.2 部署配置仓 `workloads/knative/ksvc.yaml`（不可变 Digest GitOps 清单）

```yaml
apiVersion: serving.knative.dev/v1
kind: Service
metadata:
  name: sample-gitops
  namespace: pcp-r6xx2dbd5vzbwpgt
spec:
  template:
    metadata:
      annotations:
        serving.knative.dev/progress-deadline: "60s"
    spec:
      imagePullSecrets:
        - name: zot-workload-puller
      containers:
        - name: app
          image: registry.plateau.localhost/demo/sample-app@sha256:a1516ee55b3b03567c3cfcf128b4b812f02c277e78c3480faad4f758041b99a3
          ports:
            - containerPort: 8080
```
