# DevOps 基础设施实施与回退

本任务只实施 [DevOpsRoadMap 的 D0](../DevOpsRoadMap/prd.md#交付顺序)。按[验收表](prd.md#交付与验收)逐段交付。A 可独立完成，C 提供测试仓库和可拉取镜像，D 依赖 C，E 依赖 B、C 而不依赖 D，F 复核全链路。每次只加载当前阶段的文档和依赖，记录版本、复现步骤、验证结果与剩余问题，按[证据表](design.md#交给业务开发的证据)交给后续业务任务。

- [ ] 以固定版本的[上游默认配置](../PlateauRoadMap/prd.md#平台共用原则)为起点，首次部署前补齐必需的地址、身份、权限与产品约定。对照上游清单说明覆盖原因。统一记录可检查的原生 YAML 与执行标识，交接材料只能保留 Secret 引用。每段失败先停止本段变更，保护共享实例和数据。

## A 控制器工程

- [ ] 从仓库根目录执行以下准备命令。使用最后一行输出的独立目录取材。保留根 `go.mod`、`go.sum`，按需更新依赖，禁止在根仓库执行 `kubebuilder init` 或复制临时工程的模块文件。

```sh
mise install
just controller::version
just controller::scaffold
```

- [ ] 落地 `controller/api/devops/v1alpha1` 的 Application、List 和 Scheme，`controller/cmd` 的 Manager 与探针。按[应用模型](../DevOpsRoadMap/design.md#应用与资源归属)定义必要字段，删除示例 `Foo` 和空调谐器。增加 Manager 容器构建、`deploy/k8s/controller/` 的 CRD、RBAC、Kustomization、Deployment 和独立 Tilt 资源。复用现有 `just/controller.just`，无需新建第二套生成入口。
- [ ] 生成后再次生成比较摘要。执行下列检查。分别用只关联 CI、只关联 CD 的项目级 CR 检查作用域和读回结果，未填的可选配置应保持省略。确认管理进程就绪和非授权访问拒绝。出现问题仅停用本次新增部署，保留已有 CR 和数据。

```sh
just controller::generate
just controller::manifests
GOWORK=off GOMAXPROCS=4 GOMEMLIMIT=4GiB CGO_ENABLED=0 go build ./controller/...
kubectl kustomize deploy/k8s/controller >/dev/null
kubectl get crd applications.devops.plateau.dev -o jsonpath='{.spec.scope}'
```

## B Knative 接管

- [ ] 检查集群上下文，保存迁移前七组配置和两种 overlay 的渲染结果。生产仅渲染。记录现有服务 URL、UID、最新就绪版本、流量和受保护版本。按[回收规则](design.md#revision-回收策略)列出缩短创建阈值后新增的可回收版本，确认是否仍需要直接回滚至这些版本。不要导出 Secret。

```sh
kubectl config current-context
kubectl get services.serving.knative.dev -A -o custom-columns='NS:.metadata.namespace,NAME:.metadata.name,UID:.metadata.uid,URL:.status.url,READY:.status.latestReadyRevisionName,TRAFFIC:.status.traffic'
kubectl get gateway,httproute -A
kubectl -n knative-serving get deploy,cm
```

- [ ] 调整 [vendor 与 bootstrap](../../../just/k8s.just#L7-L46) 的 Unix、Windows 分支和 `deploy/k8s/vendor/`。保留 cert-manager、Envoy Gateway。锁定支持现有 Serving 与网关插件的 Knative Operator 发行版，保存上游原始清单，核对镜像来源。集群公共层同样为 D、E 提供独立的安装与等待步骤。
- [ ] 迁移 `deploy/k8s/knative/`、`overlays/local` 和 `overlays/prod`。把[生产域名补丁](../../../deploy/k8s/overlays/prod/kustomization.yaml#L169-L178)移到 CR 字段，移除仅供示例的重复清单。修正 [Tilt 保留逻辑](../../../Tiltfile#L83-L89)及[网关分组](../../../Tiltfile#L232-L275)，确保 `dev-down` 和业务层删除不会级联删除 Operator 实例。
- [ ] 在目标 CRD 已注册后，用 `kubectl apply --server-side --dry-run=server` 对渲染的实例 CR 做预检。预检只验证 CR 受理，不能代替 Operator 实际接管验证。先验证控制器就绪，再核对生成资源的实际归属、网关、PCR URL 与 UID。重跑 bootstrap 验证幂等。若发生冲突或服务回归，按[接管与回退约定](design.md#knative-迁移的约束)处置。
- [ ] 完成接管核对后，将 local 与 prod 共用的 `spec.config.gc.retain-since-create-time` 设为 `72h`。核对两个 overlay 渲染、实际开发集群中的 CR 和 Operator 生成的 `config-gc`，确认最近活跃时间 `15h`、最少 `5`、最多 `50` 不变。保留 ClickHouse TTL 与 PCR 七天查询配置。同步更新 `.trellis/spec/cloudrun/architecture.md` 的现用配置说明。回退仅恢复之前的 GC 配置，不能恢复已删除的版本。

```sh
just k8s::validate
just k8s::bootstrap
kubectl -n knative-serving wait --for=condition=Ready knativeserving/knative-serving --timeout=5m
kubectl -n knative-serving get deploy,cm
kubectl -n knative-serving get knativeserving knative-serving -o jsonpath='{.spec.config.gc}'
kubectl -n knative-serving get configmap config-gc -o jsonpath='{.data.retain-since-create-time}{" "}{.data.retain-since-last-active-time}{" "}{.data.min-non-active-revisions}{" "}{.data.max-non-active-revisions}{"\n"}'
```

## C 代码和制品仓库

- [ ] 在 `deploy/k8s/` 内分组件维护 Forgejo 与 Zot 清单，通过 overlays 和 Tilt 接入。更新[客户端登记](../../../app/identity/service/configs/oidc.yaml#L8)、`deploy/k8s/gateway/`、数据库初始化、Secret 引用和存储。按[身份约定](../DevOpsRoadMap/design.md#身份登录与授权)配置 Forgejo 自动建号和独立仓库权限。按授权打开两个原生 UI，不安装 Actions Runner。用已知的测试镜像完成首次受控推送，记录可供 E 单独使用的业务摘要。
- [ ] 使用现有账户验证 Forgejo 首次建号、再次登录及仓库读写。验证项目成员变化不改变 Git 成员。分别从开发机和集群内核对可达性与证书链。分开验证 Zot 的业务镜像仓和缓存仓权限，运行身份只可拉取业务镜像，其他项目不可读取私有缓存。验证重启后按摘要拉取。回退时还原入口和客户端配置，保留数据库和卷。

## D Tekton 与构建

- [ ] 启用 Tekton Operator，确认 `TektonConfig` 实际安装的 profile。配置 Pipelines、Results、PaC 和本地 Dashboard。接入 PostgreSQL 独立数据库和 RustFS 专用桶。先不要清理验证所需的 Run。
- [ ] [PaC 的 Forgejo 适配](https://pipelinesascode.com/docs/providers/forgejo/)目前标为技术预览。记录实际版本，按[事件分工](../DevOpsRoadMap/design.md#pr-检查与发行策略建议)准备可以直接提交的 `.tekton/` 原生示例和参数说明。用测试仓库验证 PR 新建、追加提交、主线推送、匹配与不匹配的 Tag 和状态回写，不执行真实发行。移除 PR 匹配后主线构建仍可运行。按 Git 投递、PaC 识别和运行授权记录结果，不为获得未匹配状态强行启用预览开关。
- [ ] 在同一测试仓库选择两个应用目录，验证只改其中一个目录的触发范围。运行包含并行任务和跳过步骤的样例，记录流水线定义路径、实际依赖关系、开始与结束时间、失败的 Task 和 Step。对同一提交重复触发，记录两个 PipelineRun UID 和子运行，供清理后对照。
- [ ] 在 Forgejo 测试仓库配置事件与 `.tekton/`，在当前 Tilt 集群验证 [Daemonless 构建](design.md#buildkit-运行方式)。优先 Rootless。若 `just dev` 节点缺少前提，记录缺失的能力并在 local overlay 选择 Rootful，验证生产渲染不继承该选项。记录实际 UID 与安全配置，确需特权时仅限本地受信构建 Step。普通 PR 无权选择该 Step 或读取推送凭据。两种模式均不挂载宿主运行时 socket。
- [ ] 按 [Zot 构建缓存](design.md#zot-构建缓存)验证内置 Task。选取尚未写入的应用路径，只提供正常构建参数。首次可信构建无需预建空仓库或填写缓存地址，检查业务镜像摘要和独立缓存清单。修改源码后验证同一缓存标签可更新。同项目的第二个应用应得到不同路径。验证普通 PR 无私有缓存读写权限。
- [ ] 用相同提交和构建参数在新 Pod 再构建一次，不挂上次的本地数据目录。确认 `--progress=plain` 有缓存导入记录，且至少一个原先真正执行的中间 `RUN` 显示 `CACHED`。再只改业务源码，确认变更步骤重跑、业务产物更新，不能以 `go mod download` 命中推断 Go 模块挂载目录已恢复。对使用离线安装的模板，验证空挂载目录下仍可完成安装。
- [ ] 分别验证缓存导出被拒绝和业务镜像推送被拒绝。前者保留警告并核实镜像摘要，后者必须失败。确认构建器随 Step 退出，失败不自动切换权限。记录构建 Pod 与 Zot 所在节点、工具镜像拉取、构建器就绪、远端缓存传输量与两次构建耗时，避免把 Pod 总启动时间当作 `buildkitd` 启动时间。
- [ ] 在未启用 BuildKit OTLP 的情况下，分别跑成功构建和故意失败的 Dockerfile 步骤。用安全的固定标记验证 `--progress=plain` 能从指定 TaskRun 的 Step 实时读到命令输出及错误，且构建失败的退出状态不被日志处理覆盖。检查两次运行的 Results 记录和 RustFS 日志，确认无凭据泄露。
- [ ] 仅对验收对象测试 Pruner。Run 和 Pod 清理后，按原 Run UID 与 Step 从 Results API 取回两次构建的相应标记，确认不会串到同名重跑。无需查询 ClickHouse 或接入新的 CI 采集器。
- [ ] 回退时先停测试 Webhook 与资源清理，保留 Results 库、桶和业务镜像。避免同时启用两种 Pruner。

```sh
kubectl get tektonconfigs.operator.tekton.dev
kubectl get pipelineruns.tekton.dev,taskruns.tekton.dev -A
```

## E Argo CD 与首个部署目标

- [ ] 以 Kustomize 安装固定发行的 Argo CD Operator，配置 `ArgoCD` 实例、访问域名、独立 OIDC 客户端及项目权限。验证普通开发者和项目管理员按授权打开原生界面，`AppProject` 限定仓库及部署目标，目标集群凭据不能写入 PCR 或平台控制面。仅在同一命名空间内靠资源名称区分应用不足以隔离写权限。
- [ ] 使用 C 中的镜像摘要直接修改部署清单，不触发源码 CI。确认 Argo CD 能独立发现差异，按当前手动或自动策略同步。仅推送不同摘要的镜像且不改部署清单时，验证线上目标仍为原摘要。用已有项目测试 Knative Service 和普通 Deployment，检查 `AppProject` 对非法源仓库及目标的拒绝。回退时先暂停测试应用自动同步，通过 Git 撤销变更，避免删除带级联清理的实例或其他应用。

```sh
kubectl get argocds.argoproj.io -A
kubectl get applications.argoproj.io -A -o custom-columns='APP:.metadata.name,SYNC:.status.sync.status,HEALTH:.status.health.status,COMMIT:.status.sync.revision'
```

## F 端到端复核

- [ ] 在现有 Tilt 环境用 D 的业务镜像 Digest 更新部署 Git，按团队流程评审、合并，并依现有策略同步。按[交接表](design.md#交给业务开发的证据)从源码追到实际 HTTP 响应，反向核对同一版本。保留可复现的脱敏记录，不能以最后一次成功构建代替线上版本。
- [ ] 在测试应用用错误端口演练新版本未就绪、旧版本仍在线。分别记录同步结果、健康、最新创建与就绪版本、实际流量和请求结果，再经 Git 回退复验。确认现有 PCR 未被接管，集群内预览未额外公开。只使用 Git 与原生工具，不要求 Console 发起发布或回滚。
- [ ] 交接一份可在自有测试仓库重放的 `.tekton/` 示例及配套部署清单，附所需凭据引用、触发条件和实际观测到的字段。逐项对照 D1–D6，明确上游未提供或已过期的数据。不要将事件缺失解释为匹配失败，也不把其他同名运行的状态作为补充。
- [ ] 更新 `deploy/k8s/README.md`、项目工具说明和直接受影响的 Trellis 规范，列明组件版本、初始化与回退方法。运行 `just k8s::validate`，检查新增持久层和原有两种业务 overlay 的渲染。对现有开发会话先检查停启影响，在允许停启的窗口验证重启后资源保留；不执行 `dev-reset`、删除 CRD 或清空 PVC。
