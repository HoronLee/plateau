# PCP 公网接入调研：裸金属接入云负载均衡与 PCR 域名路由

2026-12-16 核对官方资料与仓库清单。本文是选型调研，未开通云 LB 或实测跨机房链路。公网入口是 PCR 与 PCE 的配套能力，不新增独立 CDN 产品。［[PCP 路线图](../prd.md) · [平台网关约定](../design.md) · [PCR 设计](../../12-13-cloudrun-roadmap/design.md)］

## 1. 先看机房能提供什么地址

自建机房或托管裸金属可以用云厂商的负载均衡器（LB）。购买前要分开问两件事：**客户端能否从公网访问 LB？LB 能否把请求送到机房并收到响应？** 前者看公网监听，后者看后端类型、路由和回程。公网 LB 完全可以只接受私网后端。

| 已有条件 | 候选路径 | 对 Plateau 的影响 |
| --- | --- | --- |
| 机房提供可达的公网 VIP 或托管四层 LB | 泛域名指向机房入口，TCP 443 转给 Envoy | 默认优先评估。少一次跨云转发；向机房确认入口冗余、地址漂移或路由宣告、带宽与故障切换。只有一台服务器的公网 IP 时仍是单点。 |
| 机房与云 VPC 已有私网互联 | 云公网 NLB → 专线或受支持的 VPN → 机房入口私网 IP 和端口 → Envoy | 选普通 TCP 监听以透传 TLS，复用现有证书和 HTTPRoute。云侧注册稳定的入口节点或 VIP，不逐个注册租户 Pod。 |
| 裸金属只有可从公网访问的 HTTPS 地址 | 支持公网源站的外部应用 LB → 机房 HTTPS 入口 | 例如 Google Cloud Internet NEG。云端先终止客户端 TLS；核实回源的 Host、SNI、证书验证与源站访问限制。不能直接套用私网 IP 服务器组方案。 |
| 只有内网地址，既无可达公网入口也无云侧互联 | 先建立网络可达性 | 买 LB、配 DNS 或声明 Kubernetes `LoadBalancer` 都不能代替这条链路。 |

云 LB 后端可使用能路由到的节点 IP + 网关 Service 的 NodePort，或机房已提供的可达 VIP 和服务端口。不要默认云侧能访问 `ClusterIP`，也不要把节点的 `443` 当成天然存在的监听端口。裸金属集群需要实际的 LB 实现或外部配置；使用 [MetalLB](https://metallb.io/concepts/) 也需要可用地址池和上游网络配合。［[Kubernetes Service 类型](https://kubernetes.io/docs/concepts/services-networking/service/)］

### 厂商核对

| 产品 | 外部机房接入条件 |
| --- | --- |
| 阿里云 [NLB](https://help.aliyun.com/zh/slb/network-load-balancer/use-cases/add-servers-in-data-centers-to-an-nlb-instance) / [ALB](https://help.aliyun.com/zh/slb/application-load-balancer/specify-an-on-premises-server-as-a-backend-server-of-alb) | 官方 IDC 方案使用物理专线、VBR 和云企业网 CEN 转发路由器连通 VPC。该方案的 IP 后端只接受私网地址。NLB 还要求使用系统路由表。换成 ALB 不会自动获得公网 IP 回源能力。 |
| AWS [NLB](https://docs.aws.amazon.com/elasticloadbalancing/latest/network/load-balancer-target-groups.html) / [ALB](https://docs.aws.amazon.com/elasticloadbalancing/latest/application/load-balancer-target-groups.html) | `ip` 目标组可以注册经 Direct Connect 或 Site-to-Site VPN 连通的本地资源，地址必须符合目标组允许的网段，不能注册公网可路由 IP。 |
| Google Cloud 外部应用 LB | [Internet NEG](https://docs.cloud.google.com/load-balancing/docs/negs/internet-neg-concepts) 可用公网 IP 或可公开解析的域名标识外部源站；全球型和区域型在探活、端点数及证书验证上有差异。[Hybrid NEG](https://docs.cloud.google.com/load-balancing/docs/https/setting-up-ext-global-https-hybrid) 则通过 Cloud VPN、Cloud Interconnect 等方式访问私网后端。 |

## 2. CLB、ALB、NLB 应该怎么选

以阿里云为例，经典型是产品代际，应用型和网络型主要按转发层次区分。选型看实际监听器，不按缩写推断功能。腾讯云的 CLB 指 Cloud Load Balancer，产品中还区分普通与传统型实例。［[阿里云 SLB](https://help.aliyun.com/zh/slb/product-overview/slb-overview) · [传统型监听](https://help.aliyun.com/zh/slb/classic-load-balancer/user-guide/listener-overview/) · [腾讯云实例类型](https://cloud.tencent.com/document/product/214/8847)］

| 类型 | 转发依据 | 适合的职责 |
| --- | --- | --- |
| 经典/传统型 CLB | 可同时提供四层 TCP/UDP 和七层 HTTP/HTTPS 监听 | 已有实例可按协议、后端类型和配额评估复用；并非介于四层与七层之间的协议层。 |
| 网络型 NLB | 按连接或流分发 TCP/UDP。普通 TCP 不解析 HTTP；部分产品另有 TLS 卸载监听 | 让 Envoy 自己解密 HTTPS、识别租户域名；也可为非 HTTP 服务提供独立端口。 |
| 应用型 ALB | 解析 HTTP 请求，按 Host、路径、请求头等匹配规则 | 希望在云端做 HTTP 分流、重写或接入 Web 防护时考虑。HTTPS 请求要在云端解密才能按路径转发。 |

**对现有 PCR 的建议**：若已具备私网互联且需要云入口，优先用 TCP 443 透传到共享 Envoy，80 按现有规则跳转。若选 ALB，先决定哪一层管理客户端证书，避免两边各维护一遍租户域名表。当前 Envoy 的 80 端口会跳转 HTTPS，外层终止 TLS 后直接回源到该监听器可能反复重定向。PCE 的原生 TCP/UDP 服务不能靠 HTTP Host 分流，需另行分配端口或地址。［[Gateway 监听与重定向](../../../../deploy/k8s/gateway/gateway.yaml) · [阿里云转发规则](https://help.aliyun.com/zh/slb/application-load-balancer/manage-forwarding-rules-for-a-listener)］

## 3. PCR 从一个 URL 到一个容器

以公开服务 `blog` 为例，假设 Namespace 为 `pcp-a8f3`，地域域名为 `hk-1.run.example.com`。访问 `https://blog-pcp-a8f3.hk-1.run.example.com/articles` 时：

1. **DNS 找入口。** 平台预先将 `*.hk-1.run.example.com` 用 A/AAAA 指向稳定入口地址，或 CNAME 指向 LB 提供的域名。每次部署不用逐条写 DNS。不存在的服务也可能解析成功，但没有可用路由。集群内部 CoreDNS 的服务发现和公网权威 DNS 是两套机制。［[Knative 域名配置](https://knative.dev/docs/serving/using-a-custom-domain/) · [集群 DNS](https://kubernetes.io/docs/concepts/services-networking/dns-pod-service/)］
2. **TLS 选证书，HTTP 选服务。** 四层透传时，Envoy 通过 TLS SNI 选择证书，解密后按 HTTP `Host` 或 `:authority` 匹配路由。平台控制面和租户使用独立 Listener、证书及路由挂载权限；内部服务使用 `plateau-internal-gateway`。［[Gateway API](https://kubernetes.io/docs/concepts/services-networking/gateway/) · [平台 Gateway](../../../../deploy/k8s/gateway/gateway.yaml#L30-L93)］
3. **Knative 维护版本路由。** PCR 创建 Knative Service，Knative 根据 `{{.Name}}-{{.Namespace}}.{{.Domain}}` 生成地址。Route 经 Knative Ingress 和 `net-gateway-api` 落为 HTTPRoute；Envoy 按配置选版本。PCR 从 `knSvc.Status.URL` 读取 `Service.uri`，无需逐请求访问 PCR API。［[配置](../../../../deploy/k8s/knative/configmaps.yaml#L9-L44) · [创建服务](../../../../app/cloudrun/service/internal/data/service_knative.go#L40-L82) · [回读 URL](../../../../app/cloudrun/service/internal/data/service_knative.go#L269-L271)］
4. **后端随扩缩容变化。** CNI 提供 Pod 网络，Kubernetes Service 和 EndpointSlice 表达稳定服务与动态后端的关系。Knative 缩零时可经 Activator 等待新实例就绪，容量充足时可直达 Revision Pod 的 Queue Proxy。Service 不是每个包都必须经过的独立代理进程。滚动发布和缩零都无需改公网 DNS。［[Knative 请求流](https://knative.dev/docs/serving/request-flow/) · [PCR 工程调研](../../12-13-cloudrun-roadmap/research/knative-cloudrun.md)］

### 本地、生产与自定义域名

- **本地**：支持 `.localhost` 特殊解析的浏览器将 `*.run.plateau.localhost` 指向回环地址，再由本地环境暴露的端口进入 Envoy。该行为不能验证生产公网 DNS。［[本地部署](../../../../deploy/k8s/README.md) · [RFC 6761 §6.3](https://www.rfc-editor.org/rfc/rfc6761#section-6.3)］
- **生产**：[Overlay](../../../../deploy/k8s/overlays/prod/kustomization.yaml#L46-L57) 与 [Certificate](../../../../deploy/k8s/overlays/prod/certificate.yaml#L18-L32) 使用 `*.run.example.com` 示例。证书 DNS-01 的 TXT 记录验证签发权限，不负责创建业务解析。证书通配符只覆盖一层；多地域若采用 `<region>.run.<domain>`，需同步配置各地域的 DNS、Listener、证书和 Knative 域后缀。同一地域有多个独立集群时，还需区分集群后缀或由共享入口按服务归属路由，不能将多个不具备相同路由的集群简单轮询。［[DNS-01](https://cert-manager.io/docs/configuration/acme/dns01/) · [证书通配符规则](https://www.rfc-editor.org/rfc/rfc9525#section-6.3)］
- **用户域名（规划）**：CNAME 不改写浏览器的 SNI 和 Host。`www.customer.example` 指向平台后还需验证所有权与唯一认领、核对 DNS、配置对应证书和可接收该域名的监听与路由，解绑时撤销。不能通过别名公开内部服务。平台管理网关和证书，PCR 负责服务绑定语义；[DomainMapping](https://knative.dev/docs/serving/services/custom-domains/) 是候选，不能假设现有通配 Listener 会接收任意域名。［[PCR 待办](../../12-13-cloudrun-roadmap/prd.md) · [Railway 验证流程](https://docs.railway.com/networking/domains/working-with-domains)］
- **租户隔离（建议）**：对外开放任意租户网页前，评估将应用托管域与登录、控制台分到不同可注册域，减少父域 Cookie 和同站点信任风险。独立证书不能替代浏览器站点隔离。［[站点与源](https://web.dev/articles/same-site-same-origin)］

## 4. 区域入口与全球入口的区别

| 参考平台 | 公开的请求路径 | 可以借鉴的点 |
| --- | --- | --- |
| [Azure Container Apps](https://learn.microsoft.com/en-us/azure/container-apps/ingress-environment-configuration) | 环境级入口代理负责 TLS、应用路由与版本流量分配，支持[自定义环境域后缀](https://learn.microsoft.com/en-us/azure/container-apps/environment-custom-dns-suffix) | 与按集群或地域共享入口的方案接近。 |
| [Google Cloud Run](https://docs.cloud.google.com/run/docs/securing/security) | `run.app` 请求进入 Google Front End，再通过加密链路送到服务所在区域，由 HTTP 代理分配实例 | 入口位置与实例位置可以不同。 |
| [Railway](https://docs.railway.com/networking/edge-networking) | Anycast 地址经 BGP 选路到网络上接近的 POP，边缘代理查路由后转发至部署区域 | Anycast 选入口，不负责判断应用在哪个集群。 |

PCP 可先按地域指向对应入口。仅在需要跨地域迁移时保持默认域名不变、统一跨区调度等情况下，再评估托管全球入口。上述参考不推断厂商内部使用 Knative，也不要求自建全球网络。

## 5. 选型前要实测的事项

- **可达性与可用性**：确认 VPC 与机房网段不冲突、路由双向可达、健康检查能命中预期端口。探活网关而非某个可能缩零的租户服务。验证摘除一台入口节点后的新连接；两台网关共用一条专线仍有链路单点。
- **协议与观测**：用两个有效 Host、一个未绑定 Host 验证共用 IP 下的证书和路由；确认长连接超时、回源 Host/SNI、真实客户端 IP。四层转发不保证保留源 IP，例如[阿里云 NLB 的 IP 类型服务器组](https://help.aliyun.com/zh/slb/network-load-balancer/use-cases/obtain-client-ip-addresses)需要两端配合 Proxy Protocol v2 才能传递客户端地址。
- **成本**：按同等流量比较机房直入与跨云回源的往返延迟、LB 处理费、公网带宽、专线或 VPN、跨地域及机房流量费，不只比较 LB 实例单价。
- **出站另算**：上述入口地址供用户访问服务。容器主动调用第三方时，对方看到的是实际出站路径上的源地址；需要固定白名单 IP 时另行配置 SNAT 或 NAT 网关。［[Cloud Run 固定出口 IP](https://docs.cloud.google.com/run/docs/configuring/static-outbound-ip)］
