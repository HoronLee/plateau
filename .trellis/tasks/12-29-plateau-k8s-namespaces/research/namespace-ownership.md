# 命名空间与交付资源：现状及已确认约束

对应 [需求与验收](../prd.md) R1–R3。以下是技术讨论的依据，区分已选约束、仓库现状与尚未评审的建议；不替代正式设计。

## 已确认的技术选择

- `plateau` 由部署清单管理（`deploy/k8s/apps/namespace.yaml:1`）；`plateau-*` 仅为平台组件预留。项目通用空间没有需要承载的资源，不增加对应规则，不为预建空间授予 ResourceManager 集群写权限。
- 原始 `project_id` 不可变（`app/resourcemanager/service/internal/data/schema/project.go:19`），允许自定义，默认为 UUIDv7（`app/resourcemanager/service/internal/service/errors.go:25`）。项目码 `H` 沿用 `infra/k8s/namespace.go:24` 的 SHA-256 前 10 字节、无填充小写 Base32，共 16 位；不取 slug、显示名或公网短码。先选目标集群再定位命名空间。同名空间可存在于不同集群；同一物理集群被多个地域指向时不能静默复用另一地域的工作负载空间。

| 声明 | 所在文件 | 产品 | 名称 |
| --- | --- | --- | --- |
| `ns.DevOps` | `internal/ns/devops.go` | `devops` | `pdo-H` |
| `ns.DevOpsCI` | `internal/ns/devops.go` | `devops` | `pdoi-H` |
| `ns.DevOpsCD` | `internal/ns/devops.go` | `devops` | `pdod-H-<env_id>` |
| `ns.CloudRun` | `internal/ns/cloudrun.go` | `cloudrun` | `pcr-H` |

四个前缀互异。环境 ID 是唯一变长部分，使用明文 ID 而非显示名，最长 `5 + 16 + 1 + 40 = 62` 字符（`proto/plateau/devops/v1/env.proto:175`、`app/devops/service/internal/biz/config.go:13`），非法值不截断。管理、CI、CD 均按 `devops` 做集群产品准入。

根 `internal/ns` 按产品分文件。`infra/k8s` 负责命名、归属校验、创建和删除，不依赖具体产品或 Knative。`k8s.ProjectNsRule` 只需项目 ID；`k8s.ScopedNsRule` 另需作用域 ID，供 CD 使用。具名结构体只填写 `Product` 和 `Prefix`，不用泛型、构造函数、Option 或运行时注册表。不在 `app/devops` 增设目录，CloudRun 的公网短码与 Knative 映射仍由该服务负责。

### 精简元数据

- 选定规则后计算精确名称，不反向解析名称来认领对象。`plateau.dev/` 下不新增 `purpose`、`project-hash` 或独立 CI 用途筛选标签。
- `managed-by=plateau`、`product` 为必填标签，CD 另用 `scope` 标识环境 ID。`product`、`scope` 不双写注解。完整 `project-id` 始终写注解，值允许时附同名查询标签；70 字符项目 ID 仍可通过注解匹配（`infra/k8s/namespace_test.go:145`）。查询标签不能代替归属注解。只实现新契约，不识别或修补旧空间。
- 地域工作负载用 `location` 注解；CD 另记录源 Env UID，绑定后保留目标 Namespace UID。写入和回收前检查预期名称、完整项目 ID、受管标记、产品及适用的作用域、地域和 UID。缺项或冲突时停止；归属已确认才能修复缺失的查询标签，保留第三方元数据。元数据不替代写权限控制。

## 仓库事实与技术风险

- **共享规则。** 服务推导环境空间（`app/devops/service/internal/data/application_repo.go:393`），Controller 创建它（`controller/internal/controller/devops/env_controller.go:226`）。[Go 导入规则](https://pkg.go.dev/cmd/go#hdr-Internal_packages)限制了服务 `internal` 的可见性。两者最近公共父目录是仓库根，参见 [Go 多命令布局](https://go.dev/doc/modules/layout#multiple-commands)、cert-manager 的 [Controller](https://github.com/cert-manager/cert-manager/blob/v1.21.2/cmd/controller/app/controller.go#L29) 与 [Webhook](https://github.com/cert-manager/cert-manager/blob/v1.21.2/internal/webhook/webhook.go#L32)、[Envoy Gateway 内部资源命名](https://github.com/envoyproxy/gateway/blob/main/internal/infrastructure/kubernetes/proxy/resource.go#L46-L51)。
- **资源碰撞。** `controller/internal/controller/devops/unstructured_helpers.go:144` 拼接多段变长 ID；`controller/internal/controller/devops/app_controller.go:401` 对同名对象覆盖标签和部署配置。这里确认的是代码缺陷，没有集群事故证据。候选：Argo Application 使用可读前缀加完整 `(project_id, application_id, env_id)` 无歧义分字段编码的定长摘要，不依赖超长才触发的截断；写入或清理时另核对来源应用与环境的身份和 UID。其余派生对象按实际归属复核，不能假定均发生同类碰撞。
- **删除并发。** `infra/k8s/namespace.go:101` 校验归属，`infra/k8s/namespace.go:112` 按名称直接删除。已讨论使用已核验的 UID 与资源版本作为删除前提。跨命名空间、跨集群或以 Env 为 Namespace 的属主不能依赖无效的 [ownerReferences](https://kubernetes.io/docs/concepts/architecture/garbage-collection/)。
- **CI 空间与引用。** 当前 CI 与管理资源同处一处，活跃和归档查询共用该空间（`app/devops/service/internal/data/pipeline_run_repo.go:46`）。[PaC v0.55.0](https://github.com/tektoncd/pipelines-as-code/blob/v0.55.0/docs/content/docs/guides/repository-crd/_index.md) 要求 `Repository` 与 `PipelineRun` 同处一个空间。管理侧保留 `Application`、`Env`、`RepoConn` 和原始受管凭据，CI 侧承载 PaC `Repository`、Tekton 任务和必要引用。保持既有凭据更新、删除、仓库触发和新构建记录查询可用，不重设账号权限。
- **构建与运维。** CloudRun、DevOps 和 Controller 的增量编译依赖 `internal/ns/`（`Tiltfile:104`、`Tiltfile:145`）。控制器镜像按目录复制（`deploy/docker/controller.Dockerfile:21`），服务镜像复制根上下文（`deploy/docker/go-service.Dockerfile:24`）。旧名称还用于流水线诊断脱敏（`app/devops/service/internal/data/pipeline_run_detail.go:24`）、Env 状态的固定长度说明（`controller/api/devops/v1alpha1/env_types.go:54`）。

## R2、R5 的交互与生命周期核对

- **仓库级触发与仅部署。** D1 允许独立配置 Webhook，D2 在支持的平台上新建连接并提供令牌时默认配置（`.trellis/tasks/archive/2026-12/12-23-devops-app-repo-auth/prd.md:34`、`.trellis/tasks/archive/2026-12/12-24-devops-source-pipelines/prd.md:26`）。`controller/internal/controller/devops/repoconn_controller.go:247` 为非 `generic` 且有 Webhook 密钥或源码引用的连接调谐 PaC；不能直接改成仅判断源码引用。`app/console/web/src/features/devops/components/application-form.tsx:68` 区分源码和部署目标，但 `:512` 打开相同弹窗；`repo-conn-dialogs.tsx:103`、`:193` 及 `app/devops/service/internal/biz/repo_conn.go:126` 使新建部署仓也可能自动配好 Webhook。新默认行为以 R2 为准。
- **跨空间查询与投影。** `app/devops/service/internal/data/pipeline_run_repo.go:166` 在传入的空间读取连接。管理侧的应用与连接查询不能整体切到 CI，只有执行、日志与归档走 CI。`controller/internal/controller/devops/repoconn_controller.go:271`、`:310`、`:493` 的 URL 查重、写入与事件回查都依赖原来的同空间假设；拆分后还要校验跨空间派生对象的源 UID 与清理路径。
- **凭据副本与安全回收。** `controller/internal/controller/devops/registry_provisioner.go:133` 签发前清理既有受管密钥；`env_controller.go:269` 以目标副本非空作为成功条件。目标副本缺失不能各自重新签发，源凭据变化后要验证现有副本同步。`env_controller.go:151` 的删除流程会忽略地域缺失，无法连接目标时没有证据证明空间已回收。技术设计需区分目标确实不存在和无法核实，保留重试依据；不引入账号权限调整。

现行参考：`.trellis/spec/plateau/infra/k8s.md`、`.trellis/spec/devops/architecture.md`、`.trellis/spec/devops/backend.md`。其中 `pcp-*` 等条款描述重构前行为。
