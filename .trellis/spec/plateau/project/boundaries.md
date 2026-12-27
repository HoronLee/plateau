# 项目与母框架职责分工

Plateau Framework 是单根 `go.mod` 的可复制项目模板，包含 Identity、Admin、Audit 与共享的身份约定。Servora 是不耦合业务身份的上游框架。项目独立构建，不依赖父级工作区；共用包名便于选择性同步公共改进，不要求同步分支部署或登录方案。

| 内容 | 权威归属 |
| --- | --- |
| 项目结构、`security` 下的 `Actor` 与身份策略、`transport`、实验期 Asynq、LRO 与 MCP | `plateau` |
| 公开业务与共享 Proto、MCP 注解、生成契约 `@plateau/api` | `api` |
| 前端工具包 `@horonlee/plateau-utils`（`./lro` 与 LRO 错误原因） | `web` |
| 微服务如何分层和组合消费 Servora / Plateau 能力 | `service` |
| 启动、依赖注入、传输、可观测性、CRUD、通用基础设施、通用 `protoc` 插件与 `@servora/proto-utils` | `servora` |
| 应用定位、领域模型、业务流程与前后端 | `<应用>/architecture.md`、`backend.md`、`frontend.md` |

## Servora 协同迭代

Plateau 开发和实战检验中发现 Servora 的缺陷、通用能力缺口，或实验期能力（如后续稳定且剥离 `Actor` 后的能力）达到成熟跨项目复用条件时，优先按“零业务身份模型污染、零主干 `go.mod` 重依赖污染”准则沉淀至 `../servora`，再由 Plateau 切换消费：

- 修改前读取 [Servora 对应层规范](../../servora/framework/index.md)；修复落在能力所属源码或生成器中，消费方按更新后的契约使用。
- 禁止通过业务侧重复实现框架逻辑、吞错、静默降级或跳过必要逻辑来掩盖框架问题。
- `Actor` 身份模型、领域规则、授权模型（`manifests/openfga/*.fga`）和仍在试验的组件留在 Plateau，不强行塞入 Servora。
- 为框架变更补充自包含 `testdata` 回归验证，同时在 `GOWORK=off` 下验证双仓独立构建、测试与生成一致性；仅有 `go.work` 联调通过不等同于独立门禁通过。

## 身份与业务

Identity 拥有主体 ID、凭据、账号中心会话与令牌签发。Admin 拥有自己的应用会话；其他应用也应明确会话所有者。业务只引用主体 ID，不复制凭据，不用可变的登录标识作主键。`Actor` 只表达已验证身份，不能用角色快照代替实时授权。

## 生成与消费

`@plateau/api` 承载可再生成业务 API 契约，`@servora/proto-utils` 提供通用 HTTP/SSE/WS、CRUD 与错误处理，`@horonlee/plateau-utils` 承载项目共享能力。凭据、登录跳转和业务文案归应用；生成目录不容纳手写运行时。CI 只校验本地契约与包，不发布上游产物。
