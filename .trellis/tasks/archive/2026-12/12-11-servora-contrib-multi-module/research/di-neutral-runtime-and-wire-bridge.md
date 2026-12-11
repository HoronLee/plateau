# 去 Wire 后的 Servora 运行时组成、显式 Option 注入与下游桥接调研

## 1. 现状消费证据盘点

### 1.1 Servora 仓内对 `github.com/google/wire` 的实际依赖面

检索 `../servora` 全仓 298 个文件，唯一引用 `github.com/google/wire` 的位置是 `core/bootstrap/provider.go:1-12`：

```go
var ProviderSet = wire.NewSet(
	wire.FieldsOf(new(*Runtime), "Bootstrap", "Config", "Logger", "Metrics"),
	wire.FieldsOf(new(*corev1.Bootstrap), "Server", "Registry", "Data", "App", "Obs"),
)
```

其余包（`transport/`、`obs/`、`security/tls/`、`cmd/protoc-gen-*`）均为标准 Go 构造函数（`NewServer`、`NewDialer`、`New`），零 Wire 依赖。

### 1.2 Plateau 6 个微服务 `wire_gen.go` 与工具命令的真实展开路径

核查 `app/{identity,admin,resourcemanager}/service/cmd/server/wire_gen.go`、`app/identity/service/cmd/keygen/main.go:95-105` 及各服务 `cmd/server/config_test.go:74-110`：

1. **原 `ProviderSet` 展开后在业务图中实际被消费的对象**：
   - `runtime.Logger` (`*slog.Logger`)：被 `data`、`biz`、`server`、`kafka`、`audit` 消费；
   - `runtime.Metrics` (`*metrics.Metrics`)：被 `server.{NewHTTPServer,NewGRPCServer,NewMCPServer}` 与 `data.NewDialer` 消费；
   - `corev1Bootstrap.App` (`*App`)：被 `identity`（读取 `ExternalUrl` 拼装公开地址与 Cookie origin）、`admin`（`NewMCPServer`）、`blog` 消费；
   - `corev1Bootstrap.Obs` (`*Observability`)：与 `Metrics`、`Logger` 一起传给 `WithObservability(obs, metrics, logger)`；
   - `corev1Bootstrap.Server` → 拆为独立 `servora.transport.server.v1.Server` section，在 `main.go` 经 `Scan` 后作为 `wireApp` 显式入参；
   - `corev1Bootstrap.Data` → 拆为独立 `servora.infra.db.v1.Database` 与 `servora.transport.client.v1.Client` section，仅在需要的服务 `main.go` 中 `Scan` 后作为 `wireApp` 显式入参；
   - `corev1Bootstrap.Registry` → 原由各服务 `internal/server/server.go` 注册 `registry.NewRegistrar` / `registry.NewDiscovery`，再在 `main.go` 的 `newApp` 手动传入 `kratos.Registrar(reg)`。

2. **纯配置加载场景的历史痛点**：
   - `app/identity/service/cmd/keygen/main.go:96-103` 与 6 个服务的 `config_test.go:108` 仅需加载 YAML 并 `Scan` 配置段，不启动日志/追踪/指标/K8s 注册中心，此前被迫构造残缺的 `&bootstrap.Runtime{Config: cfg}` 传给 `bootstrap.Scan`。

## 2. `_ import` 全局注册表 vs 显式 `Option` 组合注入对比结论

评估了 Go 标准库 `database/sql` 式 `_ import` 全局 `init()` 注册表与显式 `bootstrap.Option` 注入两种方案后，**决定不采纳 `_ import`，统一采用显式 `Option` 组合注入**：

- **零全局可变状态**：无需进程级 `map` 注册表与互斥锁，单元测试无需定义任何测试专用的私有重置函数/变量（严格符合 `AGENTS.md` 规范）；
- **调用链显式可追踪**：`bootstrap.WithConfigSource(etcdcfg.Driver())` 与 `bootstrap.WithRegistry(k8sreg.Driver())` 直接出现在 `NewRuntime(...)` 调用处，IDE 跳转与 GitNexus 静态图分析完整不断裂，重构或复制启动入口时有编译期绑定保护；
- **精简根模块包结构**：无需在根模块保留空壳全局注册表包，仅在 `config` 与 `bootstrap` 中定义轻量 `Driver` 描述结构体与 `Option`；
- **完整保留防静默失败能力**：若 YAML 中配置了 `source.<name>` 或 `registry.<name>`，但调用 `config.Load` / `bootstrap.NewRuntime` 时未通过 `Option` 注入对应 `<name>` 驱动，加载器立即返回明确错误。

## 3. 去 Wire 后的分层代码组成设计

### 3.1 Servora 根模块 `config` 包（纯配置加载与扫描 + 显式远端配置源 Option）

- `config.Load(configPath string, opts ...Option) (kconfig.Config, error)`：
  - 支持 `WithEnvPrefix(prefix string)`、`WithRemoteSource(drivers ...SourceDriver)`、`WithSources(extra ...kconfig.Source)`；
  - 预加载本地文件 + 环境变量，检查是否存在顶层 `source` 段；若存在 `source.<name>`，从本次传入的 `drivers` 中匹配 `<name>`（未传入立即 Fail-Fast 报错），将 `tempCfg.Value("source." + name)` 交给驱动完成强类型 Proto `Scan + Apply()` 并构造远端 `kconfig.Source`；
  - 按 `[file..., remoteSource, env]` 构造最终 `kconfig.Config`，`Close()` 先停 watcher 再关远端 source。
- `config.Scan(cfg kconfig.Config, targets ...any) error`：
  - 承接原 `core/bootstrap/scan.go` 的 `section` 描述符判定、蛇形段名推导、缺段跳过与 `ConfApplier.Apply()` 调用。
  - CLI 工具（如 `keygen`）与 `config_test.go` 直接使用 `config.Load` + `config.Scan`，无需构造 `bootstrap.Runtime`。

### 3.2 Servora 根模块 `bootstrap` 包（100% DI 中立、扁平化 `Runtime`）

- 删除 `provider.go`，根 `go.mod` 移除 `github.com/google/wire`。
- `Runtime` 去掉原 `rt.Bootstrap.Xxx` 双层嵌套，直接展平导出 7 个互不相同类型的字段：
  - `App *bootstrapv1.App`
  - `Obs *obsv1.Observability`
  - `Config kconfig.Config`
  - `Logger *slog.Logger`
  - `Metrics *metrics.Metrics`
  - `Registrar kregistry.Registrar`（未配置或 `enable: false` 时为 `nil`）
  - `Discovery kregistry.Discovery`（未配置或 `enable: false` 时为 `nil`）
- `bootstrap.WithConfigSource(drivers ...config.SourceDriver)` 与 `bootstrap.WithRegistry(drivers ...RegistryDriver)`：按需显式挂载远端配置源驱动与注册/发现驱动；解决现有 `core/registry/kubernetes.go:23` 调用 `reg.Start()` 后缺少停止回收以及 `core/bootstrap/bootstrap.go:99` 硬编码判断 `kubernetes.enable` 的两处缺陷。
- `bootstrap.Scan(rt *Runtime, targets ...any) error`：薄封装 `config.Scan(rt.Config, targets...)`。
- `rt.NewApp(opts ...kratos.Option) *kratos.App`：默认注入 `ID`/`Name`/`Version`/`Metadata`，当 `r.Registrar != nil` 时自动前置注入 `kratos.Registrar(r.Registrar)`；业务 `main.go` 的 `newApp` 无需再声明 `reg registry.Registrar` 参数。
- `rt.Close(ctx)` 严格按 LIFO 顺序释放：`registry -> metrics -> tracing -> logger -> config`。

### 3.3 官方可选 `wire/` 独立子模块与下游消费方式

1. **Servora 官方可选 Wire 桥接子模块（`../servora/wire/go.mod`，`module github.com/Servora-Kit/servora/wire`）**：
   - 作为独立子 `go.mod` 置于 Servora 根目录 `wire/` 下，**仅依赖根模块 `github.com/Servora-Kit/servora`（`replace => ..`）与 `github.com/google/wire`**，严禁引入任何 `infra/*`、`config/*`、`registry/*` 子模块依赖；
   - 根模块 `github.com/Servora-Kit/servora` 保持 100% 零 `google/wire` 依赖；
   - 导出 `ProviderSet`（下游按惯例以 `svrwire "github.com/Servora-Kit/servora/wire"` 导入，与 `svrhttp`/`svrgrpc`/`svrtls` 别名风格一致）：
     ```go
     package wire

     import (
         "github.com/Servora-Kit/servora/bootstrap"
         "github.com/google/wire"
     )

     // ProviderSet 将 *bootstrap.Runtime 的核心公开字段展开注入到 Google Wire 依赖图中。
     var ProviderSet = wire.NewSet(
         wire.FieldsOf(new(*bootstrap.Runtime), "App", "Obs", "Config", "Logger", "Metrics", "Registrar", "Discovery"),
     )
     ```
   - 配套 `wire/runtime_test.go` 通过反射校验 `FieldsOf` 声明的 7 个字段名在 `bootstrap.Runtime` 中全部真实存在，防止后续演进 `Runtime` 字段时字符串字面量静默失配。
2. **非 Wire 项目（`adk-go` Agent / CLI / 手写组装服务）**：
   仅依赖根模块 `github.com/Servora-Kit/servora`，直接调用 `bootstrap.NewRuntime` 与 `bootstrap.Scan`，从 `rt.Logger`、`rt.Metrics`、`rt.App`、`rt.Discovery` 取字段传参，零 `google/wire` 依赖与代码生成步骤。
3. **使用 Wire 的项目（`plateau` 与未来大单体）**：
   无需在各业务仓重复编写 `internal/runtimewire` 样板包，直接引入 `github.com/Servora-Kit/servora/wire`：
   - `cmd/server/main.go`：向 `bootstrap.NewRuntime` 传入 `bootstrap.WithRegistry(k8sreg.Driver())`，按需 `bootstrap.Scan(rt, serverCfg, dbCfg, clientCfg, ...)`；
   - `cmd/server/wire.go`：引用 `svrwire.ProviderSet`；
   - `internal/server/server.go`：移除原 `registry.NewRegistrar` / `registry.NewDiscovery`。
