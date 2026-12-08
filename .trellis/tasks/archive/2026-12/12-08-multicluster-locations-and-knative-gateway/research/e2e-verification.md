# 任务 2.4 本地 Kubernetes 集群全链路 E2E 验收记录

- **验收日期**：2026-12-08
- **目标集群上下文**：`orbstack`（Kubernetes Server `v1.36.5+orb1`）
- **实测组件版本矩阵**：
  - `cert-manager`：`v1.21.3`（离线清单 `deploy/k8s/vendor/cert-manager.yaml`）
  - `Envoy Gateway`：`v1.10.0`（离线清单 `deploy/k8s/vendor/envoy-gateway.yaml`，内置 Gateway API CRD bundle `v1.6.1`，含 `ReferenceGrant v1beta1`）
  - `Knative Serving`：`knative-v1.24.1`（离线清单 `knative-serving-crds.yaml`、`knative-serving-core.yaml`）
  - `knative-extensions/net-gateway-api`：`knative-v1.24.1`（离线清单 `knative-net-gateway-api.yaml`）

## 实测项与结果

1. **控制器、证书、常数级网关与流式策略就绪**：
   - `Certificate/plateau-local-root-ca`、`plateau-wildcard-tls`、`plateau-run-wildcard-tls` 全部 `Ready=True`。
   - `EnvoyProxy` 固定名称代理 `Service` 在 `envoy-gateway-system` 精确生成：`envoy-plateau-gateway`（`LoadBalancer`, `192.168.139.2`）与 `envoy-plateau-internal`（`ClusterIP`）。
   - `Gateway/plateau-gateway` 的 `http`、`https`、`run-https` 三个 Listener 及 `Gateway/plateau-internal-gateway` 全部 `Programmed=True`、`ResolvedRefs=True`。
   - `BackendTrafficPolicy/plateau-streaming-traffic-policy` 在 `HTTPRoute/admin-mcp-route` 上 `Accepted=True`。
2. **跨 Namespace Label Selector 放行与反例拦截**：
   - 未携带 `plateau.dev/workload-namespace: "true"` 标签的普通 Namespace（`pcp-unlabeled-negtest`）内创建指向 `plateau/plateau-gateway` 的 `HTTPRoute`，网关拒绝挂载：`Accepted=False`、`Reason=NotAllowedByListeners`。
3. **Knative Service 多版本、`0%` Tag 预览域名与真实根 CA HTTPS 校验**：
   - 携带 `plateau.dev/workload-namespace: "true"` 标签的租户 Namespace（`pcp-e2esmoketest0001`）内 `ksvc/smoke` 正常 `Ready=True`，`net-gateway-api` 生成的外部 `HTTPRoute` 自动携带 `timeouts.request: 0s`。
   - 使用 `plateau-local-root-ca` 校验完整 TLS 证书链与 SNI：
     - 主域名 `https://smoke-pcp-e2esmoketest0001.run.plateau.localhost/` -> `200 OK`（命中 `100%` 权重 `smoke-v1`）；
     - 预览域名 `https://canary---smoke-pcp-e2esmoketest0001.run.plateau.localhost/` -> `200 OK`（命中 `0%` 权重 `smoke-v2`）。
4. **外部明文 HTTP 强制 301 重定向**：
   - 请求 `http://smoke-pcp-e2esmoketest0001.run.plateau.localhost/hello`（`:80`）返回 `301 Moved Permanently`，`Location: https://smoke-pcp-e2esmoketest0001.run.plateau.localhost/hello`。
5. **超过 30 秒的数据面流式响应豁免**：
   - 请求 `https://smoke-pcp-e2esmoketest0001.run.plateau.localhost/stream` 连续逐秒推送 35 帧 SSE 数据，总耗时 `35.1s` 完整返回 `200 OK`（`ticks=35`），未被 Envoy 默认 `15s` 或控制面 `30s` 超时截断。
6. **`cluster-local` 集群内私有服务隔离**：
   - 携带 `networking.knative.dev/visibility: cluster-local` 的 `ksvc/internal-only` `Ready=True`，状态地址为 `http://internal-only.pcp-e2esmoketest0001.svc.cluster.local`。
   - 外部公网 HTTPS 请求 `internal-only-pcp-e2esmoketest0001.run.plateau.localhost` 返回 `404`；集群内 Pod 访问上述 `.svc.cluster.local` 地址经内部 `ClusterIP` 网关返回 `200 OK`（`internal:internal-only-v1`）。
7. **临时资源清理**：
   - 临时测试 Namespace `pcp-e2esmoketest0001`、`pcp-unlabeled-negtest` 及测试网关运行态对象已全部清理。
