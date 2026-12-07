# AGENTS.md - manifests/

<!-- Parent: ../AGENTS.md -->
<!-- Generated: 2026-03-15 | Updated: 2026-12-05 -->

## 目录定位

`manifests/` 保存仓库内跨环境复用的 OpenFGA 声明式授权模型、静态服务元组及配套 CLI/CI 脚本（Kubernetes 工作负载、Envoy Gateway 路由以及数据库/Kafka/OTel 初始化配置统一收拢于 [`../deploy/k8s/`](../deploy/k8s)）。

## 当前结构

```text
manifests/
├── openfga/                          # OpenFGA 模块化授权模型与静态服务元组
│   ├── fga.mod                       # 组合各领域模块的部署入口
│   ├── *.fga                         # 各领域授权模块（platform.fga / blog.fga / resourcemanager.fga）
│   ├── *.fga.yaml                    # 引用 fga.mod 的声明式模型测试
│   └── tuples/
│       └── platform-services.yaml    # 平台服务间静态授权关系元组（如 service:admin）
└── scripts/
    ├── openfga/
    │   ├── openfga.sh                # Unix OpenFGA store / model / sync-tuples 脚本
    │   └── openfga.ps1               # Windows PowerShell 等价实现
    └── ci/                           # CI 集成测试环境准备脚本
```

## WHERE TO LOOK

| 任务 | 位置 | 说明 |
|------|------|------|
| Kubernetes 清单与网关路由 | `../deploy/k8s/` | `just k8s::bootstrap` / `just k8s::validate` / `just k8s::apply` |
| 中间件初始化与 OTel 配置 | `../deploy/k8s/infra/configs/` | `create-databases.sh`、`create-topics.sh`、`otel-collector.yaml` |
| 本地与集群开发编排 | `../Tiltfile` | `just dev` / `just dev-down` / `just dev-reset` |
| OpenFGA 模型与单测 | `openfga/*.fga`、`openfga/*.fga.yaml` | `just openfga-model-test` / `just openfga-model-apply` |
| OpenFGA 平台服务元组 | `openfga/tuples/platform-services.yaml` | `just openfga-tuple-sync`（集群内由 `openfga-setup` Job 自动执行） |
| OpenFGA 管理脚本 | `scripts/openfga/openfga.{sh,ps1}` | 支持 `init`、`apply`、`sync-tuples` 三种子命令 |

## 关键约定

1. **OpenFGA 三层分离**：
   - `init` / `apply` 仅管理 Store 与授权模型（写入目标环境文件的 `FGA_STORE_ID` / `FGA_MODEL_ID`），不自动写元组，确保集成测试临时 Store 零预设元组隔离。
   - `tuples/platform-services.yaml` 仅声明不含动态用户 UUID 与个人敏感信息的平台级服务关系（如 `service:admin` 对 `platform:default` 的内部调用权含 `service_read_resourcemanager` / `service_manage_tenants`，以及 `platform:default` 与 `blog:default` 的挂接），通过 `just openfga-tuple-sync` 幂等同步（`--on-duplicate ignore`）。
2. **边缘网关与内部端点隔离**：
   - 公网路由与边缘认证策略统一由 `../deploy/k8s/gateway/`（Gateway API `HTTPRoute` + Envoy Gateway `SecurityPolicy`）声明；严禁向公网暴露内部服务 `audit-service` 或各服务的 `/metrics`、`/healthz`、`/readyz`。

## 常用命令

```bash
just k8s::bootstrap
just k8s::validate
just dev
just dev-down
just dev-reset
just openfga-model-validate
just openfga-model-test
just openfga-init
just openfga-model-apply
just openfga-tuple-sync
just openfga-setup
```
