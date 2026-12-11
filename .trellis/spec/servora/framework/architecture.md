# 框架架构与多模块依赖纯度

根模块 `github.com/Servora-Kit/servora` 只承载零重型 SDK、DI 框架中立的通用运行时基础能力（`api/go` 生成配置契约、`config`、`bootstrap`、`obs`、`transport`、`security/tls`），彻底取消 `core/` 与 `contrib/` 伞形目录。

## 根模块依赖红线

1. **零重型第三方客户端**：根 `go.mod` 严禁直接或间接引入 `k8s.io/*`、`go.etcd.io/etcd/*`、`github.com/hashicorp/consul/*`、`github.com/nacos-group/*`、`github.com/alibabacloud-go/*`、`github.com/aliyun/*` 或任何数据库/ORM 驱动。
2. **DI 框架中立**：根 `go.mod` 严禁引入 `github.com/google/wire`、`uber-go/fx`、`samber/do` 等第三方 DI 容器；`bootstrap.Runtime` 通过平铺导出结构体字段供任意手动装配或 DI 容器投影，Google Wire 专用 `ProviderSet` 隔离在独立子模块 `github.com/Servora-Kit/servora/wire`。
3. **显式 Option 驱动注入（零全局可变注册表）**：`config` 与 `bootstrap` 不使用 `import _ "..."` 隐式 `init()` 全局副作用注册表，而是通过 `config.WithRemoteSource(driver)` / `bootstrap.WithConfigSource(driver)` 与 `bootstrap.WithRegistry(driver)` 显式声明。

`transport` 负责连接、协议与 middleware 装配；`obs` 负责日志、追踪、指标；`infra/<backend>`、`config/<backend>`、`registry/<backend>` 按职责划分为独立 `go.mod` 子模块；TLS 配置由 `security/tls` 统一构造。避免把业务 handler、领域规则、授权 scope 或页面状态提升到框架。
