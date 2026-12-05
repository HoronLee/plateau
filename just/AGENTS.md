# AGENTS.md - just/

<!-- Parent: ../AGENTS.md -->
<!-- Generated: 2026-08-03 | Updated: 2026-12-05 -->

## 目录定位

维护 Plateau 的模块化 Just 任务定义（由根 `../justfile` 统一挂载）：

- `settings.just`：全局 Just 选项（`set export`、`set dotenv-load`、Windows PowerShell shell 等）
- `k8s.just`（`mod k8s`）：上游 `cert-manager` 与 `Envoy Gateway` 清单固化下载（`vendor`）、集群控制器本地离线安装（`bootstrap`）、Kustomize overlay 渲染校验与应用（`validate` / `apply` / `delete`）以及本地开发根 CA 信任导入（`trust-ca`）
- `services.just` / `service.just`（`mod service`）：Go 微服务注册表与通用生成、编译、运行、Lint 实现
- `webs.just`（`mod web`）：前端应用注册表与聚合构建、Lint、测试入口

## 开发规范

- 修改任意 `justfile` 或 `*.just` 后，执行 `just --fmt --check --unstable --justfile <path>` 校验格式（与 `prek.toml` 的 `just-fmt` 钩子保持一致）。
- 因 `settings.just` 开启了 `set export`，Just 顶层变量名避免与业务服务配置或测试环境变量重名。
