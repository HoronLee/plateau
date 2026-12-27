# 项目结构

Framework 是按项目复制、随后独立维护的模板。保留模块名与 Proto 包名便于选择性引入公共改进，不要求项目持续合并模板。预置三项服务不限定下游拆分方式。

| 责任 | 位置与约束 |
| --- | --- |
| 模块与构建 | 根 `go.mod` / `go.sum` 管理全部 Go 代码和 `tool`；`GOWORK=off`，不依赖上级工作区。`mise.toml` 固定命令行工具，根 `justfile` 聚合 [服务和 Web](../../../../just/AGENTS.md) 入口。 |
| 契约 | `proto/plateau/` 存放业务与共享契约，`api/gen/{go,ts}` 存放生成物。私有配置留在 `app/<name>/service/internal/conf/`。见 [生成规范](../../api/proto/generation.md)。 |
| 服务 | [app/](../../../../app/AGENTS.md) 下 Identity、Admin 各有 `service/` 与 `web/`，Audit 只有 `service/`。目录按应用划分，跨服务只使用公开契约。 |
| 前端 | 根 `pnpm-workspace.yaml` 管理 `api/gen`、Identity Web 和 `web/packages/plateau-utils/`；`app/admin/web` 保留 Vben 独立 workspace 和 lockfile。 |
| 共享能力 | `security/` 承载 Actor、凭据、认证、授权和审计；`infra/{asynq,lro}` 承载队列与长耗时操作；`transport/client/grpc`、`transport/server/{asynq,mcp}` 和 `cmd/protoc-gen-plateau-mcp/` 见 [职责分工](boundaries.md)。 |
| 运行与初始化 | `docker-compose.yaml` 管理开发依赖，`dekit.yaml` 管理宿主机进程。`deploy/docker/` 放构建模板，`deploy/compose/` 放部署与初始化配置。`manifests/` 放 [OpenFGA 声明与通用脚本](../../../../manifests/AGENTS.md)。 |

## 新增应用

先判断是否只需扩展已有服务。需单独部署时按 [sva-micro-layout](../../../../skills/sva-micro-layout/SKILL.md) 登记端口、Just、Buf、pnpm 和编排，按 [后端布局](../../service/backend/layout.md) 划分职责；配置使用本分支的[直连与启动约定](development.md)。同步 `.trellis/config.yaml` 和[规范索引](../../index.md)。
