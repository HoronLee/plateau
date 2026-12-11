# Servora framework

适用于修改 `../servora` 根模块（`config/`、`bootstrap/`、`transport/`、`obs/`、`security/tls/`）以及 12 个独立 `go.mod` 子模块（`wire/`、`infra/{k8s,etcd,consul,nacos}/`、`config/{etcd,consul,nacos}/`、`registry/{k8s,etcd,consul,nacos}/`）的框架运行时代码。

开发前按 [架构准入](architecture.md) 确认模块职责与依赖隔离。单一 capability 的工具留在该 capability，不创建 `util`、`helper`、`common`、`contrib` 或 `core` 聚合目录。

| 主题 | 读取时机 |
| --- | --- |
| [architecture](architecture.md) | 调整根模块纯度、DI 中立原则或子模块依赖层级 |
| [bootstrap](bootstrap.md) | `config.Load`/`Scan`、`bootstrap.NewRuntime`、显式驱动 Option、`wire` 桥接与 LIFO 关闭顺序 |
| [transport](transport.md) | HTTP/gRPC client/server、endpoint 或 middleware |
| [observability](observability.md) | 日志、trace、metric 运行时 |
| [providers](providers.md) | 12 个独立子模块职责、Nacos v2 约束与多模块拓扑脚本 |
| [tls](tls.md) | TLS Proto 到 `crypto/tls.Config` 的构造 |

按改动模块运行 `GOWORK=off just test` 或在对应模块下运行 `GOWORK=off go test -race ./...`；跨模块改动须运行 `GOWORK=off just lint` 与 `GOWORK=off just build`。
