# 框架架构与多模块依赖纯度

根模块 `github.com/Servora-Kit/servora` 只承载零重型客户端 SDK、零业务身份耦合、DI 框架中立的通用运行时与插件开发能力（`api/go` 生成契约、`config`、`bootstrap`、`codegen`、`obs`、`transport`、`crud`、`crud/mapper`、`infra/cache`、`security/{tls,loopback,authz}`），以及位于 `cmd/` 的通用 `protoc` 代码生成插件，彻底取消 `core/` 与 `contrib/` 伞形目录，且 `security/` 根目录不平铺任何 `.go` 文件。

## 根模块依赖红线

1. **零重型第三方客户端 SDK**：根 `go.mod` 除 `crud` / `crud/mapper` 所需的 `go.einride.tech/aip` 与 `github.com/jinzhu/copier` 外，严禁直接或间接引入 `k8s.io/*`、`go.etcd.io/etcd/*`、`github.com/hashicorp/consul/*`、`github.com/nacos-group/*`、`entgo.io/*`、`gorm.io/*`、`redis/go-redis`、`hibiken/asynq`、`twmb/franz-go`、`nats-io/nats.go`、`openfga/go-sdk`、`ClickHouse/clickhouse-go`、`aws-sdk-go-v2`、`meilisearch-go`、`alexedwards/{argon2id,scs}`、`doyensec/safeurl`、`golang-jwt`、`MicahParks/keyfunc`、`zitadel/oidc`、`cloudevents`、`modelcontextprotocol/go-sdk` 或 `go.uber.org/zap`。所有第三方存储、消息队列、搜索引擎、外部授权客户端与密码学/会话驱动均须放入各自独立的 `go.mod` 子模块。
2. **零业务身份模型污染**：`../servora` 全仓严禁引入云平台 `Actor`（`human` / `service_account` / `service`）或任何业务领域 Proto（如 `plateau.*`）；测试文件统一使用仓内自包含 `testdata` 夹具。
3. **DI 框架中立**：根 `go.mod` 严禁引入 `github.com/google/wire`、`uber-go/fx`、`samber/do` 等第三方 DI 容器；`bootstrap.Runtime` 通过平铺导出结构体字段供任意手动装配或 DI 容器投影，Google Wire 专用 `ProviderSet` 隔离在独立子模块 `github.com/Servora-Kit/servora/wire`。
4. **显式 Option 驱动注入（零全局可变注册表）**：`config` 与 `bootstrap` 不使用 `import _ "..."` 隐式 `init()` 全局副作用注册表，而是通过 `config.WithRemoteSource(driver)` / `bootstrap.WithConfigSource(driver)` 与 `bootstrap.WithRegistry(driver)` 显式声明。

`transport` 负责连接、协议、跨服务错误映射、路由规则合并与 middleware 装配；`obs` 负责日志、追踪、指标；`crud` 负责后端中立的 AIP 资源读写预处理与投影；`infra/<backend>`、`config/<backend>`、`registry/<backend>`、`security/<tool>`、`transport/server/<broker>` 按职责划分为独立 `go.mod` 子模块。避免把业务 handler、领域身份模型、授权 scope 或页面状态提升到框架。
