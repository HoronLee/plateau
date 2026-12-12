# `@servora/proto-utils`

`@servora/proto-utils` 开启 `"sideEffects": false`，仅包含轻量运行依赖 `ofetch` 与 `@microsoft/fetch-event-source`。源码按职责清晰拆分，便于下游阅读与定位：

- `src/index.ts`：包根入口（聚合重导出 `./client`）。
- `src/transport.ts`：零第三方依赖的生成代码运行时契约层（`ClientTransport`、`ServerStream`、`DuplexStream`、`TransportMeta`、RFC 3986 `encodePathSegment` / `encodeMultiSegmentPath`）。
- `src/errors/`：错误模型与分类层：
  - `api-error.ts`：`ApiError`、`ApiErrorKind`（`http` / `network` / `timeout` / `cancelled`）；
  - `kratos.ts`：`KratosErrorBody`、`parseKratosErrorBody`、`parseKratosError`、`isKratosReason`；
  - `classify.ts`：`classifyApiError`（支持跨独立 workspace / 跨 Realm 结构化实例识别，聚合传输错误、Kratos 响应体与通用 `CrudErrorReason` / `SecurityErrorReason` 类型守卫）；
  - `index.ts`：统一导出错误层全部符号。
- `src/client/`：通信客户端实现层：
  - `http.ts`：`HttpClient` + `createHttpClient`（`ofetch` 一元请求、超时与 GET 自动重试）；
  - `stream.ts`：浏览器流式公共基础（`StreamClient` 连接配置视图、`StreamCallbacks` 异步事件/错误观察者队列、`resolveBrowserURL`、`streamApiError`），供 `sse.ts` 与 `websocket.ts` 共用；
  - `sse.ts`：单向服务端推送流 `createServerStream`（基于 `fetch-event-source` 的 `text/event-stream` 与指数退避重连，见 [SSE](sse.md)）；
  - `websocket.ts`：双向全双工流 `createDuplexStream`（基于原生 `WebSocket` 的 JSON 数据帧、`\u001eend`/`\u001eerror:` 控制帧与建连前缓冲，见 [WebSocket](websocket.md)）；
  - `index.ts`：`createTransport`（组装 `unary` + `serverStream` + `duplexStream` 实现 `ClientTransport`）与公开符号重导出。
- `src/crud/`：AIP CRUD 辅助层：
  - `resource-name.ts`：`ResourceNameError`（供 `protoc-gen-servora-crud` 生成的 `*.crud.ts` 导入）；
  - `field-mask.ts`：`FieldCollection`、`makeUpdateMask`、`buildUpdatePatch`（基于 `*UpdateFields` 的表单差量对比与 `clearableFields` 清空掩码，对齐后端 `entcrud.ClearHelper`）；
  - `filter.ts`：AIP-160 过滤构建（`buildFilter`、`enumFilterValue`、`filterPrefix` / `filterSuffix` / `filterContains`）；
  - `order-by.ts`：AIP-132 排序构建（`buildOrderBy`）；
  - `pagination.ts`：单向 `Pager` 与双向游标分页状态机 `CursorPaginationState`、`parseTotalSize`；
  - `index.ts`：统一导出 CRUD 辅助层全部符号。
- `src/gen/`：Buf 自动生成的框架 Proto 类型与 `*.errors.ts` 守卫（禁止手改）。

公开七项子路径导出：`.`、`./client`、`./transport`、`./errors`、`./crud`、`./proto/*`、`./error-reasons/*`。修改源码后运行 `just web-check`、`just web-typecheck`、`just web-test` 与 `pnpm --dir web/packages/proto-utils pack --dry-run`。
