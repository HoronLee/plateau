# `@horonlee/plateau-utils` 架构与导出契约

`@horonlee/plateau-utils` 位于 [`web/packages/plateau-utils/`](../../../../web/packages/plateau-utils/)，开启 `"sideEffects": false`，通过 `tsc -p tsconfig.build.json` 构建 `dist/` 并在 `prepare` 钩子自动编译，公开五项子路径导出：`.` 与 `./client`（HTTP/SSE/WebSocket 传输客户端）、`./crud`（无状态资源名错误、FieldMask、AIP filter/order 与 pager 辅助工具）、`./lro`（`isTerminalOperation`、`operationErrorToApiError`、`watchOperation` 三个正交 LRO 辅助函数）、`./error-reasons/*`（由 `buf.typescript.gen.yaml` 按 `types` 过滤生成的 `plateau/crud/v1`、`plateau/lro/v1` 与 `plateau/security/errors/v1` 错误枚举及类型守卫）。它不定义业务服务接口、页面状态或业务错误文案。

## 生成 API 的接入

应用以 `createHttpClient` 建立 client，再通过 `createTransport` 创建 transport 并注入生成客户端。装配由应用集中管理，避免页面各自创建不一致的 transport。

`createTransport` 为 unary 调用设置 `Accept: application/json`；对所有非安全方法（非 `GET`/`HEAD`，含无请求体的 `POST`/`DELETE`）始终设置 `Content-Type: application/json`，并将同一 `AbortSignal` 传给 HTTP、SSE 和 WebSocket。

`./client` 同时导出无 UI 文案的 `classifyApiError(error)`，统一聚合 `ApiError` 传输分类（支持跨独立 workspace / 跨 Realm 的结构化实例识别）、`parseKratosErrorBody` 解析以及 `CrudErrorReason` / `SecurityErrorReason` / `LroErrorReason` 类型守卫，应用层只需叠加自身领域的 `*.errors` 守卫与本地化提示文案。

`./lro` 仅导出 3 个正交运行时函数：`isTerminalOperation(op)`（判定 `SUCCEEDED` / `FAILED` / `CANCELLED`）、`operationErrorToApiError(error, context?)`（将 `OperationError` 还原为与 `classifyApiError` 兼容的 `ApiError`）与 `watchOperation(openStream, request, options?)`（消费生成客户端的 `ServerStream<Operation>` 并在到达终态或 `AbortSignal` 取消时自动 `close()`）。

`./crud` 除基础 `makeUpdateMask`、`buildFilter`、`buildOrderBy`、`Pager` 外，还提供：
- `buildUpdatePatch(fields, initial, current, { clearableFields })`：基于生成的 `*UpdateFields` 对比初始快照与当前表单（支持数组与普通对象深比较），仅输出发生变更的最小 payload 与有序 `updateMask`；位于 `clearableFields` 中的空字符串 / `null` 保留在 `updateMask` 中并从请求体省略，与后端 `entcrud.ClearHelper` 语义精准对齐。
- `enumFilterValue<T>(value)`：编译期受 Proto 枚举联合类型约束的过滤值助手。
- `CursorPaginationState` 双向游标分页状态机（`createCursorPagination`、`currentCursorToken`、`hasPrevCursorPage`、`hasNextCursorPage`、`applyCursorPage`、`nextCursorPage`、`prevCursorPage`、`resetCursorPagination`）与 `parseTotalSize`，内置末页删空自动回退上一页能力。

选择共享 client 前确认应用的运行时、代理和既有 adapter；生成 API 和错误 sidecar 的来源规则见 [API 生成规范](../../api/proto/generation.md)，应用不手写同名契约。
