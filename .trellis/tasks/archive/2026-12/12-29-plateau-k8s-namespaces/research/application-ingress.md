# CloudRun 入口与日志的命名空间依赖

对应 [需求与验收](../prd.md) R4–R5。只记录命名空间重构直接影响的访问和日志行为。

## 已确认的技术选择

- CloudRun 的项目与地域短码采用 10 位小写 Base32，与命名空间的 16 位项目码分离。预览分隔符为 `--`，按最长输入计算首段 `15 + 2 + 30 + 1 + 10 = 58`。

## 现状与风险

- 当前网关用 `plateau.dev/workload-namespace=true` 同时放行外网和 Knative 内网路由（`deploy/k8s/gateway/gateway.yaml:77`、`deploy/k8s/gateway/gateway.yaml:127`）。`plateau.dev/managed-by=plateau` 另用于本地 CA 分发（`deploy/k8s/overlays/local/tls.yaml:97`）。信任分发、资源归属、允许挂载路由是三种不同用途。当前生产模板见 `deploy/k8s/overlays/prod/kustomization.yaml:76`、`deploy/k8s/overlays/prod/certificate.yaml:28`。
- 现有 CloudRun 模板嵌入命名空间（`deploy/k8s/operators/base/knative-serving.yaml:23`），按 `app/cloudrun/service/internal/biz/consts.go:22` 上限直接拼接的预览首段可达 69 字符。63 字符限制针对每个 DNS 标签，并非 Namespace 必须为 20 字符。[Knative Serving 1.24](https://github.com/knative/serving/blob/knative-v1.24.0/pkg/reconciler/route/domains/domains.go#L101-L141) 支持模板读取 Route 注解，生成后校验完整域名；内网路由使用默认模板。
- 现有标签禁止 `---`，服务 ID 仍允许（`app/cloudrun/service/internal/biz/service_spec.go:18`、`app/cloudrun/service/internal/biz/service_spec.go:551`）。服务 `blue---api` 与 `api` 的 `blue` 预览会重名。[Knative 还使用标签模板生成内部 Service 名](https://github.com/knative/serving/blob/knative-v1.24.0/pkg/reconciler/route/resources/service.go#L96-L104)。若仅改成单连字符，`blue-api` 与 `blue` + `api`、`blue-v2` + `api` 与 `blue` + `v2-api` 分别重名；增加后缀长度不能消除拼接歧义。
- CloudRun 日志采集仍匹配 `pcp-*`（`deploy/k8s/otel/daemonset.yaml:45`）。命名变化还涉及日志连续性，不能以 DevOps 的 Tekton 日志取代 CloudRun 的运行日志。

## 待设计验证

验证全新初始化后的 CloudRun 网关、CA 分发、日志采集和短码冲突处理。只支持新地址格式，不保留旧 ID 或域名转换逻辑。不能将现有工作负载标签无差别复制到所有新空间。不扩展网关监听器，不设计新的路由授权机制。

现行参考：`.trellis/spec/cloudrun/architecture.md`、`.trellis/spec/cloudrun/backend.md`。
