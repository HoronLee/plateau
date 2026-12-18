# Plateau Cloud Run（PCR）产品路线图

[PCP 总路线图](../PlateauRoadMap/prd.md) · [PCR 技术设计](design.md) · [Knative 与 Cloud Run 调研](research/knative-cloudrun.md) · [平台公网与域名路由](../PlateauRoadMap/research/public-internet.md)

PCR 在项目和地域下托管容器。按运行方式划分三个子业务：接收请求的 **Service**、执行完即退出的 **Job**、持续处理后台任务的 **WorkerPool**。优先完善 Service，其他子业务独立排期。

## Service：请求驱动的服务

已支持从镜像部署到 HTTPS 地址、按请求自动扩缩容和缩零、按版本固定配置与受管凭据、百分比分流、Tag 预览和回滚；已交付服务可用性与最新部署结果分离展示、按版本无状态故障诊断与修复跳转、中文诊断事件摘要，以及基于 OTel Collector（`deploy/k8s/otel/`）、ClickHouse 与 `infra/logging` 的保留期应用日志历史回查和双视图实时追踪（即使实例缩零或 Pod 被回收仍可按版本回看）。

### 待办：自定义域名

- [ ] 支持域名所有权验证与唯一认领、DNS 指向检查、HTTPS 证书签发与续期、路由挂载和解绑。沿用服务的访问范围，绑定域名不能把内部服务意外公开。

候选方案见 [Knative DomainMapping](https://knative.dev/docs/serving/services/custom-domains/) 和[现有网关兼容性调研](research/knative-cloudrun.md#5-控制台job-与自定义域名)。平台验证用户对域名的控制权后，可用 `ClusterDomainClaim` 将单个域名委派给项目 Namespace，再用 `DomainMapping` 指向该 Namespace 的 Knative Service。选型前需实测 Envoy Gateway 的 Host 改写、后端类型与 TLS 证书挂载，并拦截指向内部服务的公网映射。

## Job：一次性与定时作业

- [ ] 保存可复用的作业模板，支持手动触发和定时调度。每次运行生成独立的 `Execution`，无需监听 HTTP 端口或分配服务网址。
- [ ] 支持并行度、超时、失败重试和取消。按执行记录查看任务进度、退出结果及可用日志，底层工作负载回收后仍可查询执行历史。

## WorkerPool：常驻工作池

- [ ] 面向队列消费者和后台处理进程，支持部署、更新、调整实例数和停止，无需 HTTP 入口。运行状态以进程和实例健康为准，不套用 Service 的入站端口检查或请求分流。

## 代码仓库 CI 与镜像构建

- [ ] **从代码仓库持续构建与部署**：接入代码仓触发 CI 构建并推送容器镜像，展示构建进度、构建日志与结果，构建产物可供 Service、Job 与 WorkerPool 部署或执行（应用与运行日志复用现有 OTel Collector、ClickHouse 与 `infra/logging` 底座按需接入）。

参考：[Cloud Run 部署故障排查](https://docs.cloud.google.com/run/docs/troubleshooting) · [Cloud Run 日志分类](https://docs.cloud.google.com/run/docs/logging) · [Knative 就绪检查](https://knative.dev/docs/serving/services/configure-probing/)
