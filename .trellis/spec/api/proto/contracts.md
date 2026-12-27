# 平台 API 契约

适用于平台源 Proto 和各业务服务 API。gRPC 与 HTTP 共用同一个领域 service，HTTP annotation 与 RPC 同处一份源定义，不维护两套独立 DTO 合同。

## 源码与资源

公开源在根 `proto/plateau/`。`identity`、`admin`、`audit` 遵循 AIP-191 单包多 service `plateau.<domain>.v1` 与简洁资源文件名（不带 `_service` 后缀），共享契约归 `security/` 和 `lro/`。公开 `go_package` 指向 `github.com/HoronLee/plateau/api/gen/go/plateau/.../v1`，不引入未公开的 `google.cloud.*` 专有 Proto。私有运行配置在 `app/<service>/service/internal/conf/`，包名 `plateau.internal.<service>.conf`，不进入共享 API 与 OpenAPI。见 [生成流程](generation.md)。

HTTP 路由与 OpenAPI 路径保持 `/v1/...`。同一 service 中带 `:` 自定义动词的 `GET` 路由须声明在同前缀通配 `GET` 之前，防止 `gorilla/mux` 的 `[^/]+` 先行吞噬后缀。

异步长耗时操作统一采用零 `google.protobuf.Any` 的 [`plateau.lro.v1.Operation`](../../../../proto/plateau/lro/v1/operation.proto)（支持 `projects/{project}/locations/{location}/operations/{operation}`、`projects/{project}/operations/{operation}`、`operations/{operation}` 三种资源名模式以及 `Get` / `List` / `Cancel` / SSE `Watch` 四种正交操作消息，不声明一元长轮询 `WaitOperation`），公共 LRO 错误原因由 [`LroErrorReason`](../../../../proto/plateau/lro/v1/errors.proto) 定义。

资源名由 Proto resource pattern 定义，不能与数据库 ID 或 URL 编码片段混用；租户与父子资源结构由领域决定，不推广业务实例。

## 查询与字段语义

- page_token 是不透明续页 token，不由前端拆解；filter/order_by 只承诺实现支持的确定性子集，不宣称完整查询语言。
- 列表扩展须明确声明；未计算的统计值与零值区分，删除可见性与分页语义一致。
- 可选字段及其设置状态、INPUT_ONLY、OUTPUT_ONLY、IMMUTABLE 与字段更新共同组成契约。update_mask 选择字段，省略与显式清除不可混淆。
- 并发控制、软删与恢复由业务实现，不由注解自动保证。
- 生成描述和字段常量、ResourcePlan、数据映射须保持同一语义；使用流程见 [service CRUD](../../service/backend/crud.md)，运行时内部契约见 [plateau CRUD](../../plateau/crud/index.md)。

## 错误与兼容性

领域失败使用所属 Proto error reason；共享错误使用 Servora 的 `servora.security.errors.v1.SecurityErrorReason`，见 [认证错误边界](../../plateau/security/authN.md)。不要将网络失败、认证失败和业务冲突压成单一成功响应字段。

`buf.yaml` 配置 STANDARD lint 和 FILE breaking，并对标准 CRUD 响应命名及复用请求类型作例外。`just breaking` 仅手动运行，使用 `BUF_BREAKING_AGAINST` 指定真实的兼容性基线。调整 Proto 应保留字段号与语义；破坏性变化需评估消费者、生成 diff 和迁移方式，不能靠改生成类型掩盖源契约变化。

检查入口：`just lint-proto`、`just fmt-proto-check`、`just api-ts-check`（按需手动执行 `just breaking`），生成变化还需受影响 Go 服务／前端检查。配置中有 breaking 规则不等于本次已执行 breaking 比较。

入口：[buf.yaml](../../../../buf.yaml)、[生成流程](generation.md)。
