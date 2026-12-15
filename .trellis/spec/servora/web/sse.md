# SSE 服务端流

`createServerStream` 在 [`../servora/web/packages/proto-utils/src/client/sse.ts`](../../../../../servora/web/packages/proto-utils/src/client/sse.ts) 中实现，供生成 transport 的 `serverStream` 调用。它只能在浏览器运行：创建时检查 `window` 与 `document`，并在 `pagehide`、显式 `close()` 或传入 signal 取消时释放连接。

## 协议、重连与状态通知

- 建连固定使用 GET、client 的 credentials 和 `text/event-stream` Accept；成功响应必须带该 Content-Type 且有 body。
- 仅接收空事件、`message` 或无 event 名的 JSON 数据帧。
- 收到 `event: error` 帧时，通过 `parseKratosErrorBody` 解析为结构化 `ApiError`（`kind: "http"`）：状态码属于 `408`、`429`、`500`、`502`、`503`、`504` 时视为暂时性故障触发 `onStateChange?.("disconnected")` 并按退避策略自动重连；`401`、`403`、`404` 等非暂时性错误或无法解析的错误帧立即终止流并触发 `onError`。
- `SSEOptions` 支持：
  - `reconnectOnClose?: boolean`：默认 `false`（保持 LRO 等有限流在服务端正常 EOF 时触发 `onStateChange?.("complete")` 结束）；持续追踪流（如 `follow=true` 日志流）设为 `true` 时，在未主动取消且未发生终态错误的前提下遇到服务端重启等干净 EOF 会触发 `onStateChange?.("disconnected")` 并自动重连。
  - `onStateChange?: (state: SSEConnectionState) => void`：统一汇报 `"connected"` | `"disconnected"` | `"complete"` 连接生命周期，调用方严禁通过包裹 `TransformStream` 劫持 `fetch` 推断流状态。
- 服务端 `retry` 值受 30 秒上限约束，否则采用抖动指数退避。

调用方必须保留 `onEvent` 返回的取消函数，并在页面、订阅或 route 生命周期结束时调用 `close()` 或取消 signal；不得让流继续写入已离开的页面。
