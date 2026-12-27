# AGENTS.md - manifests/

<!-- Parent: ../AGENTS.md -->

`manifests/` 管理跨环境复用的 OpenFGA 模型、平台服务元组和辅助脚本。数据库初始化与代理路由归 [deploy/compose](../deploy/compose/)。

## 调整授权

1. 改 `openfga/platform.fga` 的关系时，同时核对 `openfga/fga.mod`、`*.fga.yaml`、Proto 注解和调用方的权限码。`platform:default` 上的人类角色与 `[service]` 权限分开；客户端注册不是授权。运行 `just openfga-model-validate`、`just openfga-model-test`。
2. `scripts/openfga/openfga.sh` 的 `init` / `apply` 只管理 Store 与模型。开发使用根 `.env` 的 `FGA_API_URL`、`FGA_STORE_ID`、`FGA_MODEL_ID`；在后续步骤重新加载回写的值。CI 的 `scripts/ci/setup-integration-env.sh` 使用单独的测试 Store 与临时文件，不修改开发环境。
3. `openfga/tuples/platform-services.yaml` 只声明静态服务关系，如 `service:admin` 对 Identity 与 Audit 的调用权。开发使用 `just openfga-tuple-sync` 幂等同步，或用 `just openfga-setup` 串联初始化与同步。用户 UUID 不进静态元组，首位管理员由 [Admin](../.trellis/spec/admin/backend.md) 协调。

改交付脚本时，确认 [生产 Compose](../deploy/compose/docker-compose.prod.yaml) 能独立初始化且重启复用已持久化的 ID。不要将开发凭据、测试授权或本机路径带入镜像。
