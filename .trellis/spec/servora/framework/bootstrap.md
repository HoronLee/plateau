# 启动、配置扫描与生命周期

适用于根包 [`config/`](../../../../../servora/config) 与 [`bootstrap/`](../../../../../servora/bootstrap) 以及 Wire 桥接子模块 [`wire/`](../../../../../servora/wire)。应用使用显式链路 `bootstrap.NewRuntime → bootstrap.Scan → rt.Run(wireApp closure)`，CLI 工具（如 `keygen`）或配置单测直接使用 `config.Load → config.Scan`。

## 1. 核心签名与契约

- **`config` 包（`github.com/Servora-Kit/servora/config`）**
  - `type SourceDriver struct { Name string; Build func(kconfig.Value) (kconfig.Source, error) }`
  - `Load(confPath string, opts ...LoadOption) (kconfig.Config, error)`：支持单文件或目录本地源（第一阶段展开 `${ENV:default}`），再按 `WithRemoteSource(drivers...)` 激活匹配的 `source.<name>` 二阶段远端配置源并合并覆盖；返回的 `kconfig.Config` 在 `Close()` 时保证幂等，先停 Kratos watcher 再关闭实现 `io.Closer` 的远端 `Source`。
  - `SelectDriver(cfg kconfig.Config, section string) (name string, val kconfig.Value, ok bool, err error)`：检查顶层 `source` 或 `registry` 块（多于 1 个子块立即报错，返回 `cfg.Value(section + "." + name)` 保持 Kratos `protojson` 解码能力）。
  - `Scan(cfg kconfig.Config, targets ...any) error`：按顺序扫描 Proto 配置目标。读取 `servora.conf.v1.section`（若同时声明 `servora.conf.v1.section_key` 则优先使用显式键名，如 `Observability` -> `"obs"`；否则按消息短名转 `snake_case`）；缺段跳过且不填默认值，存在段解码后自动调用 `Apply() error`。
- **`bootstrap` 包（`github.com/Servora-Kit/servora/bootstrap`）**
  - 平铺 `Runtime` 结构体（零大包 `Bootstrap` 聚合消息）：
    ```go
    type Runtime struct {
        App       *bootstrapv1.App
        Obs       *obsv1.Observability
        Config    kconfig.Config
        Logger    *slog.Logger
        Metrics   *metrics.Metrics
        Registrar kregistry.Registrar // 未启用任何 registry 时为 nil
        Discovery kregistry.Discovery // 未启用任何 registry 时为 nil
    }
    ```
  - `NewRuntime(confPath string, opts ...Option) (*Runtime, error)`：支持 `Name`、`Version`、`WithConfigSource(drivers...)`、`WithRegistry(drivers...)`、`WithLoggerOption(...)`。固定初始化顺序：`config.Load -> Scan(App, Obs) -> logger.New -> tracing.New -> metrics.New -> registryBuild`；任一步失败立即逆序回滚已建资源。
  - `rt.NewApp(opts ...kratos.Option) *kratos.App`：注入 `serviceID`（当激活的 `RegistryDriver` 返回非空 `ServiceID` 如 `registry/k8s` 的 Pod `hostname` 时优先采用，否则使用 `<app.name>-<hostname>`）；当 `rt.Registrar != nil` 时自动附加 `kratos.Registrar(rt.Registrar)`。
  - `rt.Close(ctx context.Context) error`：幂等 LIFO 关闭（`registry -> metrics -> tracing -> logger -> config`）；`rt.Run` 保证业务 Wire cleanup 先于 `rt.Close` 执行。
- **`wire` 子模块（`github.com/Servora-Kit/servora/wire`）**
  - `var ProviderSet = wire.NewSet(wire.FieldsOf(new(*bootstrap.Runtime), "App", "Obs", "Config", "Logger", "Metrics", "Registrar", "Discovery"))`
  - 单测通过反射断言 `Runtime` 导出字段集合与 `ProviderSet` 一致，防止新增字段漏投影。

## 2. 校验与错误矩阵（Fail-Fast）

| 条件 | 行为 |
| --- | --- |
| YAML 配置了 `source.<name>`（且未显式 `enable: false`），但代码未传 `WithRemoteSource` / `WithConfigSource` 对应驱动 | **Fail-Fast**：立即返回明确错误提示补充对应 `Option` |
| YAML 配置了 `registry.<name>`（且未显式 `enable: false`），但代码未传 `WithRegistry` 对应驱动 | **Fail-Fast**：立即返回明确错误提示补充 `bootstrap.WithRegistry(<name>.Driver())` |
| YAML 同时配置多个启用的 `source.*` 或多个 `registry.*` 子块 | 立即返回多驱动冲突错误 |
| 代码传入了 `WithConfigSource` / `WithRegistry`，但 YAML 未配置对应段或 `enable: false` | 静默休眠，不初始化底层客户端，`Registrar`/`Discovery` 保持 `nil` |
| 任一 `Scan` 目标为 `nil` 接口、类型化 `nil` 指针或字段校验失败 | 返回带目标索引与配置段名的错误；`main.go` 须调用 `rt.Close` 释放已初始化的 `Runtime` |

## 3. 典型用例与反例

- **Good**：微服务在 `main.go` 显式传入 `bootstrap.WithRegistry(k8sreg.Driver())`，按需 `bootstrap.Scan(rt, serverCfg, dbCfg, ...)`，`newApp` 无需接收 `registry.Registrar` 参数。
- **Base**：纯本地 CLI（`cmd/keygen`）与 `config_test.go` 直接使用 `config.Load` + `config.Scan`，无需构造伪 `&bootstrap.Runtime{}`。
- **Bad**：在根模块引入 `google/wire` 或通过 `init()` 全局 map 隐式注册驱动；或在 `internal/server/server.go` 中重复声明 `registry.NewRegistrar`。

```go
// Wrong: 旧式大包 Bootstrap + 手动传 Registrar + 伪造 Runtime 测配置
func newApp(rt *bootstrap.Runtime, reg registry.Registrar, hs *http.Server) *kratos.App {
    return rt.NewApp(kratos.Server(hs), kratos.Registrar(reg))
}

// Correct: 显式驱动注入 + 按需 Scan + rt.NewApp 自动挂载非空 Registrar
rt, err := bootstrap.NewRuntime(flagconf, bootstrap.Name(Name), bootstrap.Version(Version), bootstrap.WithRegistry(k8sreg.Driver()))
// ...
func newApp(rt *bootstrap.Runtime, hs *http.Server) *kratos.App {
    return rt.NewApp(kratos.Server(hs))
}
```

## 4. 必跑验证

- `GOWORK=off go test -race -count=1 ./config/... ./bootstrap/...`（根模块）与 `(cd wire && GOWORK=off go test -race -count=1 ./...)`。
