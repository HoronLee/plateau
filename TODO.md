# TODO - plateau

## 边缘网关与集群安全（Gateway & Network）

- [ ] 在 `deploy/k8s/gateway/` 补充全局 `BackendTrafficPolicy`（默认速率限制、连接超时，以及通过 `responseOverride` + `source: Local` 将 Envoy 本地拦截产生的纯文本 `401`/`429` 统一覆写为平台标准 JSON 错误体）。
- [ ] **后期生产安全加固（不阻塞业务功能主线开发）**：在多租户容器工作负载正式对外开放前，补充 `NetworkPolicy` 保护控制面内部 HTTP/gRPC 与中间件端口，并对租户 Namespace 配置 Egress 私网段封禁（防 SSRF 横向访问集群内网）。

## 平台管理（Admin）

- [ ] 后续按业务合规需要，评估在 `resourcemanager` + `admin` 引入限 `super_admin` 的极端合规/应急操作能力。
  - 平台管理员日常保持不常态持有客户业务数据写权限（不在 OpenFGA 中将 `super_admin` 映射为客户组织 `owner` 或 `project#admin`）。
  - 未来如出现唯一 Owner 失联恢复、涉违规 Slug 强制重置或合规强制下架等极端需求，优先增加显式、强制填写理由并全量落审计的专用应急接口，或按需引入带时效与工单号的 Break-Glass 临时授权机制。

## 基础设施与开发者工具演进（Infra & Tooling）

- [ ] 后续按资源占用评估将重型 JVM `Kafka` 替换为轻量级云原生消息中间件（如单 Go 二进制 ~20MB 的 **NATS JetStream**，复用现有 `security/audit.WithBackend` 与 `[]cloudevents.Event` 解耦层，或切换无 JVM 的 Kafka 协议兼容实现）。
- [ ] 云产品 API 稳定后，基于 Proto 注解构建 `protoc-gen-plateau-cli` 代码生成插件（类似 `protoc-gen-plateau-mcp`），自动生成面向租户开发者的 `plateau` Go CLI。
