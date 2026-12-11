# 职责化独立子模块（`wire` / `infra` / `config` / `registry`）

OpenFGA、ClickHouse、Kafka、Redis、通用缓存以及 Ent/GORM 数据库与 CRUD 适配归 [Plateau infra](../../plateau/infra/index.md)。`../servora` 自身的可选治理后端与 DI 桥接按三层拓扑拆分为 12 个独立 `go.mod` 子模块（彻底取消 `contrib/`）：

| 拓扑层 | 模块路径 | 职责与核心约束 |
| --- | --- | --- |
| Layer 1 | `wire` | 仅含 `wire.FieldsOf(new(*bootstrap.Runtime), ...)` 投影，隔离 `github.com/google/wire` |
| Layer 1 | `infra/k8s` | `*k8sv1.Kubernetes` -> `kubernetes.Interface`（InCluster / Kubeconfig 回退） |
| Layer 1 | `infra/etcd` | `*etcdv1.Etcd` -> `*clientv3.Client`（含 `security/tls` 与超时装配） |
| Layer 1 | `infra/consul` | `*consulv1.Consul` -> `*api.Client`（含 Scheme/TLS/Token/Datacenter） |
| Layer 1 | `infra/nacos` | `*nacosv1.Nacos` -> `IConfigClient` / `INamingClient`（**仅限 `nacos-sdk-go/v2`**） |
| Layer 2 | `config/{etcd,consul,nacos}` | 暴露 `Name`、`Driver() config.SourceDriver`、`NewSource(cfg)` 与借用外部 client 的 `New(...)` |
| Layer 2 | `registry/{k8s,etcd,consul,nacos}` | 暴露 `Name`、`Driver() bootstrap.RegistryDriver`、`NewRegistrar`、`NewDiscovery` |

## 关键实现契约

1. **彻底消除 Nacos v1 SDK**：`infra/nacos`、`config/nacos`、`registry/nacos` 统一使用 `github.com/nacos-group/nacos-sdk-go/v2`；`config/nacos` 直接基于 v2 `IConfigClient` 实现 `Load`/`Watch`/`Close`（使用永不 `close` 的单槽合并缓冲 channel + `context.CancelFunc` + `sync.Once` `CancelListenConfig`，杜绝并发 `OnChange` 向已关闭 channel 发送引发 panic）。
2. **`registry/k8s` 生命周期**：同一个 `Driver().Build` 构造单个底层 `kuberegistry.Registry` 同时满足 `Registrar` 与 `Discovery`，返回 `ServiceID: ctx.Hostname` 并将 `Close: reg.Close` 交由 `Runtime.Close()` 停止 Informer 协程。
3. **连接所有权**：通过 `Driver()` / `NewSource(cfg)` 自建底层客户端的实例在 `Close()` 时负责释放底层客户端；通过 `New(externalClient, ...)` 借用外部客户端的实例在 `Close()` 时仅停止自身 watcher，不关闭外部客户端。
4. **多模块脚本同步**：新增或修改子模块依赖后运行 `GOWORK=off ./scripts/gomod.sh tidy` 与 `GOWORK=off ./scripts/gomod.sh verify-versions`。
