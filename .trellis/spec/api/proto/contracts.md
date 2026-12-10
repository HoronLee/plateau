# 平台 API 契约

适用于平台源 Proto 和各业务服务 API。gRPC 与 HTTP 共用同一个领域 service，HTTP annotation 与 RPC 同处一份源定义，不维护两套独立 DTO 合同。

## 源码与资源

公开源 Proto 集中位于仓库根 `proto/plateau/{security,crud,infra,location,lro,identity,admin,audit,blog,resourcemanager,cloudrun}/**/v1`（单一具名 BSR 模块 `buf.build/plateau/plateau`）：全部六个对外业务域（`identity`、`admin`、`audit`、`blog`、`resourcemanager`、`cloudrun`）统一遵循 AIP-191 单包多 service `plateau.<domain>.v1` 与简洁资源文件名（不带 `_service` 后缀），平台共享契约保持 `plateau.{security,crud,infra,location,lro}.*.v1`（及 `plateau.location.v1`、`plateau.lro.v1`）组织，学习借鉴并优化 GCP AIP 设计而不直接 import 或 vendor 未在 BSR 标准集发布的 `google.cloud.*` 专有 Proto；各服务私有运行时配置 `.proto` 归属各自 `app/<service>/service/internal/conf/`（无名私有 Buf 模块，package `plateau.internal.<service>.conf`，不进入公开 BSR、`api/gen/` 与 OpenAPI）。HTTP 路由与 OpenAPI 路径保持 `/v1/...`，同一 service 中带 `:` 自定义动词的 `GET` 路由（如 `GET /v1/.../{name=projects/*/revisions/*}:watchLogs`）须声明在同前缀通配 `GET /v1/.../{name=projects/*/revisions/*}` 之前，防止 `gorilla/mux` `[^/]+` 先行吞噬后缀。公开 Proto 的 `go_package` 指向 `github.com/HoronLee/plateau/api/gen/go/plateau/.../v1`，生成布局见 [generation](generation.md)。

异步长耗时操作统一采用零 `google.protobuf.Any` 的 [`plateau.lro.v1.Operation`](../../../../proto/plateau/lro/v1/operation.proto)（支持 `projects/{project}/locations/{location}/operations/{operation}`、`projects/{project}/operations/{operation}`、`operations/{operation}` 三种资源名模式以及 `Get` / `List` / `Cancel` / SSE `Watch` 四种正交操作消息，不声明一元长轮询 `WaitOperation`），公共 LRO 错误原因由 [`LroErrorReason`](../../../../proto/plateau/lro/v1/errors.proto) 定义。

资源名由 Proto resource pattern 定义，不能与数据库 ID 或 URL 编码片段混用；租户与父子资源结构由领域决定，不推广业务实例。

## 查询与字段语义

- page_token 是不透明续页 token，不由前端拆解；filter/order_by 只承诺实现支持的确定性子集，不宣称完整查询语言。
- 列表扩展须明确声明；未计算的统计值与零值区分，删除可见性与分页语义一致。
- 可选字段及其设置状态、INPUT_ONLY、OUTPUT_ONLY、IMMUTABLE 与字段更新共同组成契约。update_mask 选择字段，省略与显式清除不可混淆。
- 并发控制、软删与恢复由业务实现，不由注解自动保证。
- 生成描述和字段常量、ResourcePlan、数据映射须保持同一语义；使用流程见 [service CRUD](../../service/backend/crud.md)，运行时内部契约见 [plateau CRUD](../../plateau/crud/index.md)。

## 错误与兼容性

领域失败使用所属 Proto error reason；共享安全错误由 [SecurityErrorReason](../../../../proto/plateau/security/errors/v1/errors.proto) 声明。不要将网络失败、认证失败和业务冲突压成单一成功响应字段。

`buf.yaml` 配置 STANDARD lint 和 FILE breaking，并对标准 CRUD 响应命名及复用请求类型作例外。`0.x` 演进阶段在 `prek.toml`、`.github/workflows/ci.yml` 与 `.github/workflows/buf-ci.yml` 三处关闭自动 breaking 拦截，同时保留 `buf.yaml` 中的 `FILE` 规则供本地手动运行 `just breaking` 检查契约差异，待 `v1.0.0` 发布前恢复三处自动拦截。调整 Proto 应保留字段号与已有语义；删除或破坏兼容性需显式评估消费者、生成 diff 和迁移方式，不能靠改生成类型掩盖源契约变化。breaking 比较须使用任务确定的真实基线，不凭空选远端 ref。

检查入口：`just lint-proto`、`just fmt-proto-check`、`just api-ts-check`（按需手动执行 `just breaking`），生成变化还需受影响 Go 服务／前端检查。配置中有 breaking 规则不等于本次已执行 breaking 比较。

入口：[buf.yaml](../../../../buf.yaml)、[生成流程](generation.md)。
