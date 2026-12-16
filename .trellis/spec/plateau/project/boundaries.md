# 平台与母框架职责分工

Plateau 承载单一根 `go.mod` 的云平台业务、云平台 `Actor` 安全运行时、多集群/多区域控制面能力及实验孵化组件（`Asynq`、`LRO`、`MCP`）；Servora 是零业务身份耦合、29 模块职责化拆分的通用微服务与大单体母框架。规范归属按责任确定，不因两个仓库能在父级 `go.work` 中联调就混淆职责。

| 内容 | 权威归属 |
| --- | --- |
| 云平台总体结构、`Actor` 安全运行时（`authn`/`authz/openfga`/`audit`/`oidc`/`cap`/`password`/`safehttp`/`client_meta`）、多集群 `k8s` / `location`、实验期 `Asynq`、`LRO` 与 `MCP` | `plateau` |
| 云平台业务与留守组件源 Proto、MCP 注解、共享生成产物 `@plateau/api` | `api` |
| 云平台与孵化期前端工具包 `@horonlee/plateau-utils`（`./lro` 与 LRO 错误原因） | `web` |
| 微服务如何分层和组合消费 Servora / Plateau 能力 | `service` |
| 启动运行时、`servora/wire`、`transport`（含 `errors`/`rules`/`server/{kafka,nats}`）、`obs`、AIP `crud`（Go + TS + `entgo/crud`）、28 个职责化 `wire`/`cmd/sva`/`infra`/`config`/`registry`/`security`/`transport` 独立子模块、8 款通用 `protoc` 插件与 `@servora/proto-utils`（`client` + `crud` + `transport` + `errors`） | `servora` |
| 应用定位、领域模型、业务流程与前后端 | `<应用>/architecture.md`、`backend.md`、`frontend.md` |

## Servora 协同迭代与渐进回沉

Plateau 开发和实战检验中发现 Servora 的缺陷、通用能力缺口，或实验期能力（如后续稳定且剥离 `Actor` 后的能力）达到成熟跨项目复用条件时，优先按“零业务身份模型污染、零主干 `go.mod` 重依赖污染”准则沉淀至 `../servora`，再由 Plateau 切换消费：

- 修改前读取 [Servora 对应层规范](../../servora/framework/index.md)；修复落在能力所属源码或生成器中，消费方按更新后的契约使用。
- 禁止通过业务侧重复实现框架逻辑、吞错、静默降级或跳过必要逻辑来掩盖框架问题。
- 云平台专属的 `Actor` 身份模型、领域规则、授权模型（`manifests/openfga/*.fga`）、多集群租户调度及尚在实验迭代期的组件留在 Plateau，不强行塞入 Servora。
- 为框架变更补充自包含 `testdata` 回归验证，同时在 `GOWORK=off` 下验证双仓独立构建、测试与生成一致性；仅有 `go.work` 联调通过不等同于独立门禁通过。

## 身份与业务

身份服务拥有稳定主体 ID、凭据、会话与签发；租户、成员关系和资源隔离归对应业务领域。业务只引用主体 ID，不复制凭据；可变登录标识不能充当主体 ID。共享 `Actor` 只表达已验证身份，不用角色列表代替实时授权。

## 生成与消费

`@plateau/api` 承载可再生成业务 API 契约，`@servora/proto-utils` 提供通用 HTTP/SSE/WS 客户端、AIP CRUD 前端辅助工具、`ApiError`/`classifyApiError` 与通用错误原因守卫，`@horonlee/plateau-utils` 承载云平台专属与孵化期前端能力（如 `./lro`）。Cookie/token 持久化、登录跳转和业务文案属于各应用；生成目录不容纳手写 runtime。
