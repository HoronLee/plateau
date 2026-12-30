# 后续事项：凭据授权与通用应用入口

本文件保留已讨论的产品方向与调研证据，不是命名空间重构的实施清单或验收条件；两项后续方向已登记至 [DevOpsRoadMap](../../../../DevOpsRoadMap/prd.md#后续优先级与待决事项) 待办，不提前创建独立执行任务或修改现有权限。编号沿用原 PRD 以便追溯。

## 原 R7：CI/CD 凭据与权限

- PR 检查只读所需源码；受信 CI 发布可拉取和推送本项目镜像，默认不可删除。回写指定 Git 仓库与清理指定镜像分别显式授权，不给普通构建。允许用户显式提供额外业务凭据。
- 常规 CD 同步只读部署仓库、管理目标环境内的受管资源；运行环境只获得拉取获准镜像的能力，不继承 Git 凭据或镜像写删权限。仅使用 CD 的项目也能部署私有镜像。受管账号不应获得项目管理、其他产品或未授权项目的能力。
- 当前分开存放 Secret 不会缩小权限。环境会复制项目镜像凭据（`controller/internal/controller/devops/env_controller.go:279`），受管账号获项目 Editor（`controller/internal/controller/devops/registry_provisioner.go:218`）。`manifests/openfga/devops.fga:5` 只有查看与管理；`manifests/openfga/resourcemanager.fga:23` 的 Editor 还通过 `can_edit` 继承 CloudRun 管理权（`manifests/openfga/cloudrun.fga:6`）。`app/devops/service/internal/biz/oci_token.go:385` 对 `push` 和 `delete` 使用同一检查。命名空间重构不会消除这些风险。
- 后续评估 OCI 拉取、推送和删除的独立授权，覆盖显式动作与 `*` 请求、指定仓库范围、受管身份授权与撤销、旧高权限身份失效、跨项目拒绝、项目软删及组织冻结。保留原成员的业务授权。参考 [OpenFGA 角色与权限](https://openfga.dev/docs/modeling/roles-and-permissions)。
- `app/devops/service/internal/assets/tekton/pr-check.yaml.tmpl:40` 与 `main-push.yaml.tmpl:50` 对发布凭据的挂载不同，仍需验证任务实际能获得哪些凭据。[PaC v0.55.0 的 Forgejo 集成](https://github.com/tektoncd/pipelines-as-code/blob/v0.55.0/docs/content/docs/providers/forgejo.md)用 Repository Write 回报提交状态，[私有仓库克隆凭据](https://github.com/tektoncd/pipelines-as-code/blob/v0.55.0/docs/content/docs/advanced/private-repositories.md)可能复用该令牌。Git 权限由 Git 提供方控制。[Argo CD 自动化](https://argo-cd.readthedocs.io/en/stable/user-guide/ci_automation/)区分提交与同步；[Image Updater](https://argocd-image-updater.readthedocs.io/en/stable/basics/update-methods/) 的 Git 回写是可选发布动作。

## 原 R5：通用应用 HTTPS 入口与域名准入

- 已选方向：平台集群复用 `plateau-gateway`，通过 `apps-https` 和 `*.apps.<domain>` 证书为部署的应用提供入口（本地 `*.apps.plateau.localhost`），不用于平台管理页面。未来应用商店安装的实例满足同样的隔离要求即可复用。与 CloudRun 外部域名、Knative 内网入口分开；外接集群使用自身路由设施。
- 开发者在 Git 内显式提交标准 `HTTPRoute`，地址为 `<自选入口名>-<10位环境短码>.apps.<domain>`，短码按项目和环境确定，同一环境可复用短码，不同环境可复用入口名。未声明路由的应用不经此入口公开。不为此预建路由控制器或域名分配服务。
- 新入口应与域名归属保护一起交付。管理及 CI 不能挂载应用入口，CD 不得使用 CloudRun 或 Knative 内网入口。检验合法 HTTPS 访问、跨环境抢占、通配、缺失主机名、短码碰撞和已有路由变更。仅验证短码或分开监听器不足以证明归属。
- Argo CD `AppProject` 未禁止 `HTTPRoute`（`controller/internal/controller/devops/unstructured_helpers.go:445`）。[Gateway API 跨命名空间挂载](https://gateway-api.sigs.k8s.io/guides/user-guides/multiple-ns/)仅约束哪些空间可挂载，不分配域名。参考[主机名归属风险](https://gateway-api.sigs.k8s.io/docs/concepts/security/#avoiding-hostnamedomain-hijacking)。
