# 启动与装配

`cmd/server/main.go` 只处理 flag、`bootstrap.NewRuntime`（显式注入 `bootstrap.WithRegistry(k8sreg.Driver())` 等服务实际启用的治理驱动）、配置扫描（按需 `bootstrap.Scan(rt, serverCfg, [dbCfg], [clientCfg], ...)`）和 `rt.Run(wireApp closure)`；环境配置位置见 [布局](layout.md)。

- `newApp` 直接调用 `rt.NewApp(kratos.Server(...), ...)`；当 `rt.Registrar` 非空时由 `rt.NewApp` 自动挂载 `kratos.Registrar`，不在 `newApp` 或 `internal/server/server.go` 中手动传递或重复构造 `Registrar`/`Discovery`。
- `wire.go` 按依赖方向组合 `svrwire.ProviderSet`（`github.com/Servora-Kit/servora/wire`）、`data.ProviderSet`、`biz.ProviderSet`、`service.ProviderSet`、`server.ProviderSet` 和 `newApp`。手写装配变化后运行 `just wire` 刷新 `wire_gen.go`，禁止手改 `wire_gen.go`。
- 纯 CLI 工具（如 `cmd/keygen`）与 `cmd/server/config_test.go` 直接使用 `config.Load` + `config.Scan`，不构造伪 `&bootstrap.Runtime{}`。
- Provider 构造失败尽早返回并释放已获取资源；拥有连接的 provider 返回 cleanup，交给 `Runtime.Run` 的 cleanup 链（先于 `Runtime.Close` 执行）。应用预检与初始化属于应用模块，不混入公共 bootstrap。
