# DevOps 基础设施与控制器准备

[DevOpsRoadMap · D0](../DevOpsRoadMap/prd.md#交付顺序) · [平台共用架构](../PlateauRoadMap/design.md) · [组件设计](design.md) · [分阶段实施与回退](implement.md) · [本地集群与版本核查](research/local-cluster-and-operators.md)

## 目标

这是 DevOps 路线的 D0。平台维护者在现有 Tilt 集群跑通源码提交、镜像构建、GitOps 发布和内网预览，交付可复现的原生配置及[脱敏证据](design.md#交给业务开发的证据)。A–F 是本任务内部检查点，后续 D1–D6 再分别开发应用调谐、业务 API 和 Console。

## 起点与约束

- [mise](../../../mise.toml#L1-L3) 已固定 Kubebuilder 和 controller-gen，[Just](../../../just/controller.just) 已提供版本、隔离脚手架和生成命令。已有验证使用临时目录，正式 `controller/` 工程仍需落地。全仓复用[根 Go 模块](../../../go.mod#L1-L3)。
- 当前 [bootstrap](../../../just/k8s.just#L36-L46) 直接安装 Knative Serving 和网络层。接管时保护现有 PCR 服务、在用版本、域名、流量、诊断和日志。非活跃版本按[三天回收策略](design.md#revision-回收策略)处理，保留本地数据及证书。
- 使用现有项目和工作负载集群。开发环境通过 Tilt 启动，生产提供可渲染的 Kustomize 配置。运维组件与业务构建产物的镜像来源独立，平台可从空业务仓库启动。

## 交付与验收

| 阶段 | 交付能力 | 可观察结果 |
| --- | --- | --- |
| A | 初始化平台控制器工程 | 默认路径能生成 Application 的 Go 类型辅助代码、CRD 与 RBAC，重复执行内容一致。单模块可编译，Manager 在集群中就绪，项目命名空间内的资源可读写。 |
| B | Knative Operator 接管 Serving 和 Gateway API 网络适配层 | 原有服务 UID、URL、在用版本和流量保持一致。local、prod 的 Revision 创建阈值均为 `72h`，其他 GC 字段与七天应用日志留存不变。内外路由仍可用，缩零后能唤醒，日常停启不会卸载 Serving。 |
| C | Forgejo 和 Zot 可供团队使用 | Identity 首次登录 Forgejo 自动建号，再次登录复用。项目成员变化不修改 Git 权限。两个原生 UI 按权限访问。只读身份不能推送，其他项目不能读私有缓存。重启后仍能取回提交和镜像摘要。 |
| D | Tekton Operator、PaC 和 Daemonless BuildKit 提供 CI | 验证原生 YAML 的 PR、分支、路径、Tag 匹配和状态回写，记录未触发、失败、并行和重跑。受信构建首次无缓存可用，随后跨 Pod 命中 Zot 缓存。优先 Rootless，Rootful 只限本地显式授权。关闭追踪仍可读实时输出，清理后按 Run UID 与 Step 回查 Results。Dashboard 仅供本机调试。 |
| E | Argo CD Operator 提供独立 CD | 无需 PaC 或 CI 重跑即可通过部署仓库发布外部镜像。验证 `AppProject` 限制和按权访问，分别对照 Knative Service、Deployment 的同步与就绪状态。无权接管 PCR 资源。 |
| F | 用真实交付样本验收 | 从完整提交 SHA 追到 Run UID、业务镜像 Digest、部署提交、Argo CD 同步操作与实际版本，并能按同一组标识反查。演练新版本失败、旧版本仍在线、通过 Git 回退后恢复。无需公网 IP 或 LB。 |

## 范围以外

不开发 DevOps 微服务、Console 页面、Application 跨系统业务调谐或生产发布按钮。无需 Runner、第二种流水线语法、模板市场或编辑器。生产仅渲染验证，不操作真实生产集群。SSH 或云厂商 CLI 发布、Chains、商业计费、K3s 安装器与团队项目管理另行规划。CloudRun 暂停功能开发，保留现有 PCR API，只处理本次 Knative 接管所需的兼容验证。
