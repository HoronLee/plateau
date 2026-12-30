# Plateau Kubernetes 命名空间重构：实施与验收计划

执行依据：[需求与验收](prd.md) · [技术设计](design.md)。以下是待执行项，不是运行结果。保持一个独立任务：DevOps、CloudRun 和部署适配共享同一个命名契约，不能把任一新写入者提前投到仍按旧规则工作的集群。与 D6、路线图和[后续权限事项](research/deferred.md)没有实施依赖。

## 0. 开工条件

- [ ] 最终规划获批后才激活 `.trellis/tasks/12-29-plateau-k8s-namespaces`。用户已允许对当前本地 Tilt 开发环境执行 `just dev-reset`。沿用仓库单一 Go 模块，不另建联调集群；重置前确认目标及停止自动热更新，防止实施过程中混跑。
- [ ] 按任务上下文加载 `implement.jsonl`、`check.jsonl` 引用的规范。现行规范描述 `pcp-*` 的部分是迁移来源，以已批准的 R1–R6 和设计作为新行为。权限、网关策略、新 `*.apps`、Git/OCI 权限不纳入改动。
- [ ] 确认 GitNexus 绑定 `plateau` 和最新提交。先对变更符号做 upstream impact，报告调用方、流程与风险；HIGH/CRITICAL 先告知。之前 `WorkloadNSName` 报过 CRITICAL，图中有误配、FTS 降级和空结果，必须用 gopls references 补足实际消费者。导出符号改动逐个核对引用及调用方测试，不按字符串全局重命名。

## 1. 按依赖实施

**顺序：A → B → C、D；A → E；B、C、D、E → F → 验收与切换。** C 和 D 共用 Controller 入口、凭据同步与测试文件，合并时由同一处维护注册、依赖和生成物。阶段只表示实施顺序，不单独上线。

### A. 共享命名及归属（R1、R3）

- [ ] 在 `infra/k8s/namespace.go` 定义两种具名规则、纯名称计算、已存在对象核对、按需创建、带前提的环境删除；复用 `Pool` 的地域准入和物理集群识别。`internal/ns/{devops,cloudrun}.go` 声明四条规则；前缀互异、作用域有无及最大长度由行为测试覆盖。
- [ ] 区分权威身份、查询标签、已有能力标签。只恢复缺失的可修复字段，不覆盖冲突身份或第三方字段。明确终止中、竞争创建、更新冲突、删除前对象被替换的处理。为后续跨空间派生对象提供一致的归属错误语义，不增加注册表或统一 UID 数据库。

### B. DevOps 管理面与控制器共用能力（R1–R3、R5）

- [ ] 同步迁移 `app/devops/service/internal/data/{k8s_common,repo_conn_repo,application_repo,env_repo,pipeline_repo}.go`。管理面只在需要创建实际资源时建 `pdo`；列表、查询、连接写入预检、展示目标名、删除均不创建空间。连接 ID、URL、Secret 同名冲突必须先于远端 Webhook 写入被识别。
- [ ] 在 `controller/api/devops/v1alpha1/{env,application}_types.go` 增加设计要求的内部 UID 绑定，移除环境空间固定 20 字符的描述。保留外部 Proto 接口、原 ETag、引用阻塞和删除策略。CRD/DeepCopy 由生成器维护。
- [ ] `controller/cmd/main.go` 统一注入连接池与现有签发逻辑。管理侧只维护一份 `plateau-registry` 原件，合并同项目并发请求并在签发前直读复核；原件有效时不再发起签发 RPC。独立 CI、无应用的首个 Env 和 App 并发进入，均不得各自轮换密钥。副本只同步原件，来源变化后更新，不能因副本缺失触发新签发。

### C. CI 启用、执行查询和日志（R2、R3、R5）

- [ ] `app/console/web/src/features/devops/components/{application-form,repo-conn-dialogs}.tsx` 传递建连用途，处理初值、重复打开、切换入口、编辑保留及显式勾选。设置页普通新建和部署新建默认关闭自动配置，源码位置保留现有可用选项；不新增 API 开关。`app/devops/service/internal/biz/repo_conn.go` 只响应显式 Hook 请求，保留手动密钥及 `SetupRepoWebhook`。
- [ ] `repoconn_controller.go`、`unstructured_helpers.go` 把 PaC 需求判定放在建 CI 空间之前。在 `pdoi` 内进行 URL 查重、Secret 投影、Repository 创建与清理；保留 `plateau_project_id` 和 `git_auth_secret`，验证副本键、引用关系和来源 UID。同步更新 Watches、输入清空和删除顺序；`generic`、纯部署和无引用的普通连接不创建 CI 空间。不要因源读取失败误删现有投影。
- [ ] `pipeline_run_repo.go`、`pipeline_run_detail.go`、`pipeline_run_logs.go`、`tekton_results.go` 及制品调用方按设计分离管理上下文和执行空间。核对活跃/归档合并、任务图、镜像摘要、SSE 及 Pruner 后回查。诊断脱敏覆盖实际新空间；不新建旧记录兼容查询。

### D. 环境、Argo CD 与回收（R2、R3、R5）

- [ ] `env_controller.go` 在首次创建前绑定物理集群，确保目标空间后持久化 UID，再同步镜像凭据及 Ready。目标暂不可达、地域失效、凭据更新、同域换集群和重试时不得丢失绑定。删除时重查引用、在途 Argo 目标与实际空间归属，确认回收完成后再移除 Finalizer。
- [ ] `app_controller.go`、`unstructured_helpers.go` 使用完整身份分段派生名称；获取、创建、更新、移除目标、默认保留工作负载、显式级联都要先核对来源及绑定 UID。跨对象操作出现部分成功时保留恢复线索。项目共享 `AppProject` 只汇总合法仓库和就绪目标，保留既有角色策略；不把未知目标回退到管理空间。
- [ ] `repoconn_controller.go` 和 `cluster_secret_controller.go` 同步保护 Argo 仓库、集群 Secret 及受管派生对象。发生同名冲突、删除后重建、旧事件迟到时不覆盖、不误删。API 和 Console 继续依据实际 `status.targets` 展示外链，预测的目标名称不用于判定 Ready。

### E. CloudRun 及现有域名（R3–R5）

- [ ] 迁移 `app/cloudrun/service/internal/data` 的服务、版本、事件、日志、诊断和凭据路径，按真实目标使用 `pcr`，保留目录与运行态 UID 核对、逐地域降级和私密值保护。校验列表和日志等只读请求无创建副作用。
- [ ] `services` 从空库直接建成最终字段与唯一索引，不加过渡默认值、补列脚本或启动时探测。创建失败仅补偿自己的资源，删除无法确认时保留目录。测试首次建库、正常重启、并发占用和同名异主，不依赖随机发生的短码重复。
- [ ] `service_spec.go` 与 Console 的 `service-model.ts`、`form-model.ts`、`traffic.ts` 一致禁止 `--`。`service_knative.go` 在 Service 顶层写入短码，更新、切流与可见性切换不丢失。`deploy/k8s/operators/base/knative-serving.yaml` 更新两个模板，保留地域域名配置、内网可见性及非受管 Service 的可用行为。以 Knative 实际返回的地址验收，不以前端构造的文本代替。

### F. 集成与一次性切换准备（R1–R6）

- [ ] 迁完所有调用方后移除旧命名入口、回退和失效注释；同步直接受影响的测试夹具和断言，不保留兼容别名。`deploy/k8s/otel/daemonset.yaml` 使用 `pcr-*`；检查采集配置、现有 Gateway 选择器、`trust-manager` 的本地 CA、Tekton 模板及控制器已有 RBAC 仍满足运行需求。保留 PaC 所需的 PipelineRun `create` 权限，不扩权。
- [ ] 调整 `Tiltfile` 对三处编译目标的监听，`deploy/docker/controller.Dockerfile` 补全本仓源码可见范围。检查生成的 CRD 与 Ent 文件，不手改生成物。按实际变更使用以下生成入口：

```sh
just controller::generate
just controller::manifests
GOWORK=off just service::cloudrun::gen-ent
```

## 2. 验证计划

以下命令在实施完成、所有源文件及生成物就绪后执行。记录每项结果和未覆盖情形；不能把仅编译、模拟客户端通过或跳过的环境用例当作真实联调。

```sh
export GOWORK=off GOMAXPROCS=4 GOMEMLIMIT=4GiB
go test -race -count=1 ./infra/k8s ./internal/ns
go test -race -count=1 ./app/devops/service/internal/{biz,data,service}
go test -race -count=1 ./app/cloudrun/service/internal/{biz,data,server,service}
just controller::test
CGO_ENABLED=0 go build ./controller/cmd ./app/devops/service/cmd/server ./app/cloudrun/service/cmd/server
golangci-lint run --concurrency=2 ./infra/k8s ./internal/ns ./controller/... ./app/devops/service/internal/{biz,data,service} ./app/cloudrun/service/internal/{biz,data,service,server}
just k8s::validate
pnpm --filter @plateau/console-web exec node --experimental-strip-types --test src/features/devops/model.test.ts src/features/cloudrun/{form-model,traffic,service-model}.test.ts
just web::console::lint
just web::console::build
docker build --target builder -f deploy/docker/controller.Dockerfile .
```

Controller 现有 `controllers_test.go` 使用 fake client；对删除的 UID/RV 前提和终止等待，补真实 API Server 条件写入用例，不能仅断言调用了 Delete。`just controller::test` 负责配置 envtest 资源；没有 namespace controller 的环境需在测试中明确模拟消失的步骤。按实际涉及的新增测试文件补充 Console 定向命令。

| 验收 | 必测输入与可观察结果 |
| --- | --- |
| R1 | 初次 Get/List、空项目、项目改显示名、70 字符原始 ID、并发首次写。只读不写，名称稳定，完整 ID 不丢，创建竞争后只复用同主对象。 |
| R2 | 普通/纯部署建连、有 Token 但未勾选、手动 Hook、无应用的独立 Hook、仅源码引用、同连接双用、`generic`、移除单个与最后一个引用。只在需要时初始化 CI；同一连接单份投影，清理不牵连其他应用。两个应用共享环境服务发现，本地和已接入远端分别验证；在用 Env 删除被拒。 |
| R3 | `api-v2/prod` 对 `api/v2-prod`，不同项目同名，长度 40 的环境 ID，反向更新与逐一删除。异主、缺失标记、标签丢失、第三方元数据、已经终止、来源或目标重建、删除竞争、集群失联及恢复。冲突对象的 UID、spec 与元数据不被改写；级联和保留行为分开断言。 |
| R4 | 1/30 字符服务 ID、1/15 字符标签及超限值；`blue-api` 与 `blue` + `api` 可共存，`--` 和 `---` 被拒。验证 41/58 字符上限、跨项目和地域、强制相同短码、缺码不发布、非受管服务和内网服务。实际 HTTPS 请求与证书、预览路由及状态对应。 |
| R5 | 零重复签发、轮换、清空、投影丢失恢复；仓库真实事件只触发一次，私有镜像推拉成功；详情与制品正确；活跃与归档同 UID 合并、Results 临时失败、SSE 转归档、诊断脱敏、日志留存查询及 CA 分发可用。不同空间和地域没有串读。 |
| R6 | 对授权的本地环境执行重置，按全新安装流程启动。验证空库建表、新项目首次构建、部署、日志查询、正常重启与重复调谐；不依赖历史数据、兼容入口或手工补字段。 |

## 3. 本地重置与联调

1. **实施时确认目标。** 核对当前 Kubernetes context、集群身份和 `tilt_config.json` 生效的 overlay 确为本地开发环境。停止现有 Tilt 自动部署，避免中途热更新。不在远端或生产环境运行重置。
2. **重置。** 在新版本首次启动前执行已授权的 `just dev-reset`，即 `tilt down -- --purge-data`。该命令会解除 Tilt 管理 PVC 的保留策略，卷内数据可能不可恢复。核实实际结果；Namespace、CRD、本地根 CA 可能保留，不能把命令成功视为整个集群已清空。不附带删除命名空间、移除 Finalizer 或操作外部仓库。若命令范围外的残留资源阻碍验收，列出具体对象和影响，另行确认处置。
3. **全新验证。** 更新持久层编排与工作负载所需清单后按仓库流程 `just dev`。通过正常的初始化和创建入口准备验收数据，不导入旧数据库、旧 UID 或受管凭据。用 Console 检查三个建连入口、环境名、Argo 外链、执行日志和 CloudRun 服务预览。记录上表各项结果。
4. **失败处理。** 停止出错的部署，保留诊断信息并修正新实现。重置后的 PVC 数据不承诺可恢复；不通过旧版本降级读写、不加临时兼容逻辑。

## 4. 交付检查

- [ ] 输出 R1–R6 的验证结果，区分代码检查、本地重置和实际联调，列明命令外残留以及未验证的场景。
- [ ] 验收后更新受影响的 `.trellis/spec/plateau/infra/k8s.md`、DevOps、CloudRun、Console 规范与现有部署说明，按约定只向相关路线图回写必要引用，不启动 D6 或权限任务。提交前按仓库要求运行 GitNexus `detect_changes`，不得把不完整图结果当成无影响。
