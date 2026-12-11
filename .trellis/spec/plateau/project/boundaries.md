# 平台与母框架边界

Plateau 承载平台业务、主要参考应用和具体安全生态；Servora 是独立演进的母框架。规范归属按责任确定，不因两个仓库能在父级 `go.work` 中联调就合并职责。

| 内容 | 权威归属 |
| --- | --- |
| 平台总体结构、AIP CRUD 生态、AuthN/AuthZ/Audit、数据库/缓存/队列/OpenFGA `infra`、平台插件 | `plateau` |
| 平台源 Proto、注解声明、共享生成产物 | `api` |
| 平台前端工具包 `@horonlee/plateau-utils` | `web` |
| 微服务如何分层和使用 Servora / Plateau 能力 | `service` |
| 微内核启动、DI 中立 runtime + `servora/wire`、transport、observability、`infra`/`config`/`registry` 职责化子模块、通用插件与 `@servora/proto-utils` | `servora` |
| 应用定位、领域模型、业务流程与前后端 | `<应用>/architecture.md`、`backend.md`、`frontend.md` |

## Servora 协同迭代

Plateau 开发和 dogfood 中发现 Servora 的缺陷、通用能力缺口或可复用的优化需求时，先根据复现、调用契约和源码确认责任归属。确属框架职责的，优先在 `../servora` 中修复、补齐或优化，再由 Plateau 接入，避免同一问题在消费方形成长期补丁。

- 修改前读取 [Servora 对应层规范](../../servora/index.md)；修复落在能力所属源码或生成器中，消费方按更新后的契约使用。
- 禁止通过业务侧重复实现框架逻辑、吞错、静默降级或跳过必要逻辑来掩盖框架问题，也不能把绕过后的结果当作验证成功。
- 业务专属的领域规则、授权 scope 和数据编排仍由 Plateau 拥有；集成或配置使用错误在所属消费方修正，不因联调方便迁入 Servora。
- 暂时无法在 Servora 修复且确需临时适配时，向用户明确说明，并在任务记录或变更说明中记录问题依据、无法直接修复的原因、适配位置、影响及移除条件；框架修复接入后移除对应适配，不得作为无记录的永久分叉。
- 为框架修复补充能复现问题的回归验证，同时验证 Plateau 受影响的实际消费路径，记录测试或 dogfood 结果。涉及生成器时核对实际调用版本并重新生成，遵循 [生成入口与来源约定](../../api/proto/generation.md)；仅有 `go.work` 联调或 Servora 单侧测试通过，不代表 Plateau 接入已验证。

## 身份与业务

身份服务拥有稳定主体 ID、凭据、会话与签发；租户、成员关系和资源隔离归对应业务领域。业务只引用主体 ID，不复制凭据；可变登录标识不能充当主体 ID。

协议库不拥有产品生命周期；共享 Actor 只表达已验证身份，不用角色列表代替实时授权。管理入口不拥有被管理服务的数据与规则，跨产品入口聚合不改变领域所有权。

## 生成与消费

`@plateau/api` 承载可再生成契约，`@horonlee/plateau-utils` 承载手写 HTTP/流式 transport、AIP CRUD 前端辅助工具与平台公共错误原因枚举，`@servora/proto-utils` 提供微内核 `ApiError` 与传输类型。Cookie/token 持久化、登录跳转和业务文案属于应用；生成目录不容纳手写 runtime。框架内部与业务消费规范通过链接组合，不复制两套规则。

新增服务遵循共通规范，不把停止维护实现或独立参考仓库的现状推广为推荐架构。

检查：新规则是否有一处权威来源；当前实现是否与既定边界不同；差异是否被显式记录。不要通过规范整理悄悄修改产品范围。
