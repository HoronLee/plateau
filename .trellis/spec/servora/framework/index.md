# Servora framework

适用于修改 `../servora` 根模块（`config/`、`bootstrap/`、`codegen/`、`transport/`、`obs/`、`crud/`、`infra/cache/`、`security/{tls,loopback,authz}/`）以及 28 个独立 `go.mod` 子模块（`wire/`、`cmd/sva/`、`infra/{k8s,etcd,consul,nacos,entgo,gorm,redis,cache/redis,kafka,nats,openfga,clickhouse,meilisearch,s3}/`、`config/{etcd,consul,nacos}/`、`registry/{k8s,etcd,consul,nacos}/`、`security/{jwt,session,session/postgres}/`、`transport/server/{kafka,nats}/`）的框架运行时代码。

开发前按 [架构准入](architecture.md) 确认模块职责与依赖隔离。单一 capability 的工具留在该 capability，不创建 `util`、`helper`、`common`、`contrib` 或 `core` 聚合目录。

| 主题 | 读取时机 |
| --- | --- |
| [architecture](architecture.md) | 调整根模块纯度、零业务身份原则、DI 中立原则或子模块依赖层级 |
| [bootstrap](bootstrap.md) | `config.Load`/`Scan`、`bootstrap.NewRuntime`、显式驱动 Option、`wire` 桥接与 LIFO 关闭顺序 |
| [transport](transport.md) | HTTP/gRPC client/server、`DialClient[T]`、`transport/{errors,rules}` |
| [observability](observability.md) | 日志、trace、metric 运行时 |
| [crud](crud.md) | `crud`、`crud/mapper` 与 `infra/entgo/crud` 读写生命周期、FieldMask、AIP-160 过滤与游标分页 |
| [security](security.md) | `security/{loopback,authz}` 根模块子包与 `security/{jwt,session,session/postgres}` 子模块 |
| [providers](providers.md) | 28 个独立 `go.mod` 子模块职责、纯叶子模块、统一 `New`/`NewOptional` 构造契约与多模块拓扑脚本 |
| [tls](tls.md) | TLS Proto 到 `crypto/tls.Config` 的构造 |
| [kafka](kafka.md) | `infra/kafka` 客户端构造与 `transport/server/kafka` 批消费位点管理 |
| [nats](nats.md) | `infra/nats` JetStream 客户端构造与 `transport/server/nats` 批消费拉取服务端 |

按改动模块运行 `GOWORK=off just test` 或在对应模块下运行 `GOWORK=off go test -race ./...`；跨模块改动须运行 `GOWORK=off ./scripts/gomod.sh verify-versions`、`GOWORK=off just lint`、`GOWORK=off just build` 与 `GOWORK=off just test-all`。
