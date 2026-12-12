# AuthZ：OpenFGA 授权语义

适用于云平台 OpenFGA 授权能力与路由适配。SDK 客户端构造归 `servora/infra/openfga`，平台授权模型归 [OpenFGA 模型规范](../infra/openfga.md)，引擎无关的 `AuthzRule` 目标裸 ID 提取与静态操作预分类归 [Servora `security/authz`](../../servora/framework/security.md)。

## 具体能力

[Authorizer](../../../../security/authz/openfga/authz.go) 接收官方 SDK client 与 `SubjectMapper`，将有效、非匿名 `Actor` 映射为直接 subject，再组装 relation 和 object。平台标准主体（`user:<id>`、`service_account:<id>`、`service:<id>`）直接使用共享的 `DefaultSubject` 与 `NewDefault(client)`，无需在各应用重复包装。
- `Check` 返回是否允许；拒绝与 provider 故障分开表达。
- `BatchCheck` 用输入序号作为 correlation ID，按原输入顺序返回；数量、ID、allowed 或单项错误异常使整个调用失败。
- `ListAllowed` 调用 `ListObjects`，要求返回 object 前缀精确匹配资源类型，剥离后返回裸 ID。
- `NewOperationFilter`（[filter.go](../../../../security/authz/openfga/filter.go)）面向 MCP `tools/list` 等批量能力发现：先委托 `servora/security/authz.ClassifyStaticOperations` 完成未声明拒绝、`AUTHZ_MODE_NONE` / 动态目标放行与静态 `resource_id` 去重，再按每批 50 项分块调用 `Authorizer.BatchCheck`。
- mapper 输出必须是合法的直接 subject，禁止 wildcard/userset 代替执行主体。

## 路由中间件

通过 `servora/transport/rules.WithFuncs` 合并由 `protoc-gen-servora-authz` 生成的 `AuthzRules`：
- `NONE` 跳过授权，并不表明已经认证，也不为请求授予身份。
- `REQUIRED` 读取 AuthN 写入的可信 `Actor`，委托 `servora/security/authz.ResolveTargetResourceID(rule, request)` 解析目标裸 ID 后调用 `authorizer.Check`；命中 `servoraauthz.ErrInvalidTarget`（如字段缺失、模板失配或目标变量为通配符 `"-"`）直接返回 `400 INVALID_ARGUMENT` 且不触发 OpenFGA 调用。
- 缺 context、缺 transport、缺规则、未知 mode 都失败；缺身份为 `UNAUTHENTICATED`，明确拒绝为 `PERMISSION_DENIED`，参数错误为 `INVALID_ARGUMENT`，已分类依赖故障为 `UNAVAILABLE`。

## 应用职责

接收请求的服务入口／中间件承担 PEP（执行权限检查），OpenFGA 承担 PDP（计算允许或拒绝），拥有权限管理流程的应用承担 PAP（维护模型或关系）。身份认证、服务 token 与 subject 映射不能替代接收服务的资源权限检查；发起检查不等同于拥有策略计算引擎。

## 检查

入口：`GOWORK=off go test -race ./security/authz/...`。跨层改动同时核对 [Servora Proto 注解](../../servora/proto/annotations.md) 与 [Servora 插件](../../servora/cmd/plugins.md)。
