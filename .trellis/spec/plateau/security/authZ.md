# AuthZ：OpenFGA 授权语义

适用于平台具体授权能力与路由适配。连接配置归 [infra/openfga](../infra/openfga.md)，模型和业务 subject 映射由业务拥有；本层不兼任凭据验证或身份数据库。

## 具体能力

[Authorizer](../../../../security/authz/openfga/authz.go) 接收官方 SDK client 与 `SubjectMapper`，将有效、非匿名 Actor 映射为直接 subject，再组装 relation 和 object。平台标准主体（`user:<id>`、`service_account:<id>`、`service:<id>`）直接使用共享的 `DefaultSubject` 与 `NewDefault(client)`，无需在各应用重复包装。
- `Check` 返回是否允许；拒绝与 provider 故障分开表达。
- `BatchCheck` 用输入序号作为 correlation ID，按原输入顺序返回。数量、ID、allowed 或单项错误异常使整个调用失败，不能把缺结果默认为拒绝或允许。
- `ListAllowed` 调用 ListObjects，要求返回 object 前缀精确匹配资源类型，剥离后返回裸 ID；不把跨类型对象混入结果。
- `NewOperationFilter`（[filter.go](../../../../security/authz/openfga/filter.go)）面向 MCP `tools/list` 等批量能力发现：未配置规则或目标配置非法默认拒绝（`false`），`AUTHZ_MODE_NONE` 与合法动态目标（`resource_id_field`、`resource_name`）返回 `true`（留待调用期 `openfga.Server` 校验具体实例），静态 `resource_id` 按 `(action, resource_type, resource_id)` 去重执行一次 `BatchCheck`。
- mapper 输出必须是合法的直接 subject，禁止 wildcard/userset 代替执行主体。调用参数须满足当前 relation/type/object 校验，不用静默 trim 掩盖错误。

## 路由中间件

`security.WithRulesFuncs`（定义于 [security/rules.go](../../../../security/rules.go)）合并生成规则，后注册 provider 覆盖同名 operation。必须显式配置规则：
- `NONE` 跳过授权，不代表已经认证，也不为请求授予身份。
- `REQUIRED` 读取 AuthN 写入的可信 Actor，按 `target` 解析裸 ID 后调用 `authorizer.Check`：静态 `resource_id`、`resource_id_field`（标量字符串/整数）或 `resource_name`（经 `go.einride.tech/aip/resourcename` 匹配相对模板并提取目标 `variable` 段值；前导/尾随 `/`、模板失配或目标变量值为通配符 `"-"` 均直接返回 `400 INVALID_ARGUMENT` 且不触发 OpenFGA 调用，非目标变量段允许为 `"-"` 以支持 `projects/{project}/locations/-` 跨子集合父级鉴权）。
- 缺 transport、缺规则、未知 mode 都失败；缺身份为 Unauthenticated，明确拒绝为 PermissionDenied，参数错误为 InvalidArgument，已分类依赖故障为 Unavailable。

字段路径按 Proto 字段名遍历，不按 JSON 别名；中间节点必须是已存在的单值 message，不能走 repeated/map/真实 oneof；终点只接受支持的字符串或整数类型。optional 字段缺失与有效零值须按字段设置状态区分，不能直接字符串化任意字段。

## 应用职责

接收请求的服务入口／中间件承担 PEP（执行权限检查），OpenFGA 承担 PDP（计算允许或拒绝），拥有权限管理流程的应用承担 PAP（维护模型或关系）。身份认证、服务 token 与 subject 映射不能替代接收服务的资源权限检查；发起检查不意味着拥有策略计算引擎。模型与 tuple 的归属见 [模型运行边界](../infra/openfga.md)。

## 检查

重点覆盖授权前拒绝、静态/动态目标、嵌套 oneof、批量响应完整性、取消和 provider 错误分类。入口：`go test ./security/authz/...`。跨层改动同时核对 [annotations](../../api/proto/annotations.md) 与 [生成器](../codegen/cmd.md)。
