# AGENTS.md - just/

<!-- Parent: ../AGENTS.md -->

## 目录定位

维护 Plateau 的模块化 Just 任务定义（由根 `../justfile` 统一挂载）：

- `settings.just`：全局 Just 选项（`set export`、`set dotenv-load`、Windows PowerShell shell 等）
- 根 `justfile`：`just dev` 编排 `docker-compose.yaml` 依赖与 `dekit.yaml` 宿主机进程，`just dev-ui` 附加界面，`just dev-down` 保留数据卷；交付直接使用 [生产 Compose 命令](../README.md#单机交付)。
- `services.just` / `service.just`（`mod service`）：Go 微服务注册表与通用生成、编译、运行、Lint 实现
- `webs.just`（`mod web`）：前端应用注册表与聚合构建、Lint、测试入口

## 开发规范

- 修改任意 `justfile` 或 `*.just` 后，执行 `just --fmt --check --unstable --justfile <path>` 校验格式（与 `prek.toml` 的 `just-fmt` 钩子保持一致）。
- 因 `settings.just` 开启了 `set export`，Just 顶层变量名避免与业务服务配置或测试环境变量重名。
- `GOWORK=off` 独立生成与构建。`just init` 不创建或覆盖 `.env`。OpenFGA 回写后让子进程重新加载目标环境文件；不要通过已加载开发变量的 Just 进程启动生产 Compose。
- 根 `just gen` 统一生成一次公开 API，再调用服务内部目标；新增服务或 Web 时同步注册表与开发、交付入口。
