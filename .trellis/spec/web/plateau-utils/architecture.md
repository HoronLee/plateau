# `@horonlee/plateau-utils` 架构与导出契约

`@horonlee/plateau-utils` 位于 [`web/packages/plateau-utils/`](../../../../web/packages/plateau-utils/)，开启 `"sideEffects": false`，仅依赖 `@servora/proto-utils`，通过 `tsc -p tsconfig.build.json` 构建 `dist/` 并在 `prepare` 钩子自动编译，公开三项子路径导出：
- `.` 与 `./lro`：`isTerminalOperation`、`operationErrorToApiError`、`watchOperation` 三个正交强类型 LRO 辅助函数；
- `./error-reasons/*`：由 `buf.typescript.gen.yaml` 按 `types` 过滤生成的 `plateau/lro/v1/errors`（`LroErrorReason` 枚举与 `isLroErrorReason` 类型守卫）。

通用 HTTP/SSE/WebSocket 客户端（`@servora/proto-utils/client`）、AIP CRUD 辅助工具（`@servora/proto-utils/crud`）以及 `CrudErrorReason` / `SecurityErrorReason` 均由 [`@servora/proto-utils`](../../servora/web/proto-utils.md) 提供，严禁在 `@horonlee/plateau-utils` 重复导出。

## `./lro` 运行时契约

`./lro` 仅导出 3 个正交运行时函数：
1. `isTerminalOperation(op)`：判定 `OperationState` 是否已到达终态（`SUCCEEDED` / `FAILED` / `CANCELLED`）。
2. `operationErrorToApiError(error, context?)`：将 LRO 终态载荷中的 `OperationError` 还原为与 `@servora/proto-utils/client` `classifyApiError` 无缝兼容的 `ApiError` 实例。
3. `watchOperation(openStream, request, options?)`：消费生成客户端的 `ServerStream<Operation>`，逐帧推送进度并在到达终态或外部 `AbortSignal` 取消时自动调用 `close()` 释放 SSE 连接。

生成 API 和错误 sidecar 的来源规则见 [API 生成规范](../../api/proto/generation.md)，应用不手写同名契约。
