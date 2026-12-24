# TODO - plateau

## 边缘网关与集群安全（Gateway & Network）

- [ ] **后期生产安全加固（不阻塞业务功能主线开发）**：在多租户容器工作负载正式对外开放前，补充 `NetworkPolicy` 保护控制面内部 HTTP/gRPC 与中间件端口，并对租户 Namespace 配置 Egress 私网段封禁（防 SSRF 横向访问集群内网）。

## 身份与访问管理（IAM）

- [ ] **保护平台托管的服务账号与密钥**：项目管理员目前可以从 Console 直接吊销 `DevOps Registry` 的最后一把密钥。集群中的 `plateau-registry` Secret 仍存在时，Controller 会误报凭据就绪，直到下次镜像推拉才暴露认证失败。
  - ResourceManager 记录不可由用户伪造的托管归属，不依赖显示名称或备注。限制通用 API 对托管账号、必需角色和密钥的直接修改或删除；保留可审计的紧急停用方式。
  - Console 标明管理服务和用途，托管凭据提供「重新生成凭据」而非直接签发或吊销。用户自管密钥吊销前二次确认，最后一把需明确提示换票将中断。
  - 验收：凭据被吊销但 Secret 仍存在时能识别失效；经授权恢复后，同一账号的新凭据自动分发且能实际换票访问镜像。明确停用的账号不得被自动恢复。

## 平台管理（Admin）

- [ ] 后续按业务合规需要，评估在 `resourcemanager` + `admin` 引入限 `super_admin` 的极端合规/应急操作能力。
  - 平台管理员日常保持不常态持有客户业务数据写权限（不在 OpenFGA 中将 `super_admin` 映射为客户组织 `owner` 或 `project#admin`）。
  - 未来如出现唯一 Owner 失联恢复、涉违规 Slug 强制重置或合规强制下架等极端需求，优先增加显式、强制填写理由并全量落审计的专用应急接口，或按需引入带时效与工单号的 Break-Glass 临时授权机制。

## 基础设施与开发者工具演进（Infra & Tooling）

- [x] 将重型 JVM `Kafka` 替换为轻量级云原生消息中间件 **NATS JetStream**（已完成 `servora/infra/nats`、`servora/transport/server/nats`、`plateau/security/audit/nats`、精简 `AuditEmitter` 配置、全 6 服务与 K8s/Tilt 清单迁移；母框架 `servora` 仍完整保留 Kafka 子模块）。
- [ ] 云产品 API 稳定后，基于 Proto 注解构建 `protoc-gen-plateau-cli` 代码生成插件（类似 `protoc-gen-plateau-mcp`），自动生成面向租户开发者的 `plateau` Go CLI。
- [ ] 当后续为 DevOps / OpenAPI 引入第三种服务端认证方式（如 PAT / API Key）或单端口需要混合凭据认证时，参考 `servora-admin/internal/security/authn/middleware.go` 将 `security/authn/{jwt,session}` 公共的 `ruleTable` 路由规则分发内核提取到 `security/authn/middleware.go`（当前仅 `jwt` 与 `session` 分服务独立使用，暂无需提前重构）。
