# 实施计划：K8s-Native 编排、Envoy Gateway 接入与 Admin 无状态化

## Ordered Implementation Checklist

1. **Step 1 — `admin` 无状态化与全服务 `configs/` 拍平 + K8s 服务发现切换**
   - 将 `proto/plateau/admin/v1/auth.proto` 替换为 `proto/plateau/admin/v1/access.proto`（`AccessService.GetAccess` `GET /v1/admin/access`，标记 `AUTHZ_MODE_NONE`）；运行 `buf generate` 与 `just service::admin::openapi` 更新 Go/TS/OpenAPI 产物。
   - 重构 `app/admin/service/`：
     - 删除 `internal/data/ent/`、`internal/data/schema/`、`internal/data/generate.go`；
     - `AccessUsecase` / `AccessService` 改由 `IdentityUserRepo.GetUser` + `SeedInitializer.Ensure` + `Permissions` 实现纯无状态 `GetAccess`（缺失 `access_admin` 返回 403）；
     - `internal/server/http.go` 移除 `scs.SessionManager` 与 `httpsession.NewFilter`，切换为 `jwt.ServerFor[jwt.HumanClaims]`（复用 `oidcCfg.GetClientId()` 校验 `aud = "admin"`，与 `/mcp` 独立 `aud` 隔离）；重新生成 `wire_gen.go` 并更新 `app/admin/service/**` 单测与集成测试。
   - 适配 `app/admin/web/`：对接 `access.GetAccess`，更新登出（跳转 `/oauth2/logout`）、`401` 重登与 `403` 无权限交互及 Vitest 单测。
   - 拍平 5 个 Go 服务配置目录：将 `app/{identity,audit,admin,blog,resourcemanager}/service/configs/{local,docker}/` 合并为单一 `app/<svc>/service/configs/`，统一启用 `registry.kubernetes.enable: true` + `discovery:///<svc>.service`；更新 `identity/service/configs/oidc.yaml` 中 `admin` 的 `redirect_uris`（`/oauth2/callback`）、`post_logout_redirect_uris`、`offline_access` scope 与 `refresh_token` grant，并更新各服务 `cmd/server/config_test.go`。

2. **Step 2 — 清理旧资产并建设通用 `deploy/k8s/`、`Tiltfile` 与 `just/k8s.just`**
   - 删除 `docker-compose.yaml`、`docker-compose.override.yaml`、`deploy/compose/`、`deploy/k3s/`、`manifests/traefik/`、`manifests/scripts/tls/`、`process-compose.yaml`、各服务 `.air.toml`，清理 `.mcp.json`、`mise.toml`、`manifests/scripts/postgres/create-databases.sh`（去掉 `admin` 库）、`.gitignore`（加入 `.tiltbuild/` 与 `tilt_config.json`）及 `deploy/docker/go-service.Dockerfile`。
   - 新建 `deploy/k8s/{vendor,infra,apps,gateway,overlays/{local,prod}}`（不含任何个人机器名）：
     - `vendor/`：下载固化 `cert-manager.yaml`（`v1.21.3`）与 `envoy-gateway.yaml`（`v1.10.0`），并在 `prek.toml` `exclude` 与 `.gitattributes`（`linguist-vendored`）登记豁免；
     - `infra/`：开发/单节点中间件清单与初始化 Job；
     - `apps/`：`namespace.yaml`、`rbac.yaml`（`kuberegistry` Pod 权限）、`configmap-env.yaml`、`secret-env.example.yaml`、`openfga-setup-job.yaml` 及 5 Go + 3 Web 工作负载；
     - `gateway/`：`GatewayClass`、`Gateway`、各子域 `HTTPRoute`（合并 `admin-app-route` 与独立 `admin-mcp-route`）、`admin-oidc-client-secret`（`"client-secret"` 键）、`admin-oidc-policy`（含 `backendRefs`、`forwardAccessToken`、`refreshToken`、`denyRedirect`）与 `rm-jwt-policy`；
     - `overlays/local`（`*.plateau.localhost` + 自签 CA `Issuer`）与 `overlays/prod`（标准 K8s 集群外部域名补丁与 `ClusterIssuer` 示例）。
   - 新建 `just/k8s.just`（含 `just k8s::vendor` 拉取更新与 `just k8s::bootstrap` 直接 `--server-side -f deploy/k8s/vendor/*.yaml` 本地安装，挂载至根 `justfile` `mod k8s`）与根 `Tiltfile`（`local_resource` + `docker_build_with_restart` + 分组 `labels`），清理 `justfile` 与 `just/service.just` 中的旧命令。

3. **Step 3 — CI 迁移、文档/规范同步与全量门禁验证**
   - 更新 `.github/workflows/ci.yml`：替换 `docker compose` 集成测试环境为 GitHub Actions 原生容器服务，新增 `just k8s::validate` 步骤。
   - 更新 `.env.example`、`AGENTS.md`、`app/AGENTS.md`、`manifests/AGENTS.md`、`just/AGENTS.md`、`README.md`、`TODO.md` 及 `.trellis/spec/**`。
   - 执行代码复用巡检与全套质量门禁。

## Validation Commands

```bash
buf lint && buf format -d --exit-code
just openfga-model-test
GOWORK=off just gen-check
GOWORK=off CGO_ENABLED=0 go build ./...
GOWORK=off just lint-go
GOWORK=off just test
just api-ts-check
just web::lint
just web::test
just web::build
just k8s::validate
prek run --all-files --stage pre-commit --skip app/admin/web/ --show-diff-on-failure
```

## Risky Files & Rollback Points

- `proto/plateau/admin/v1/auth.proto` & `app/admin/{service,web}`：涉及 `Logout` RPC 移除与 HTTP 会话切 JWT，需同时更新 Go 服务端集成测试与 `app/admin/web` Vitest 用例。
- `deploy/k8s/gateway/security-policies.yaml` & `app/identity/service/configs/oidc.yaml`：需严格保持 `client-secret` Secret 键名、`BASIC_AUTH`、`offline_access`/`refresh_token` 及单一 `admin-app-route` Cookie 作用域一致。
- `app/*/service/configs/` 拍平：需同步更新 `deploy/docker/go-service.Dockerfile`、`just/service.just` 与各服务 `config_test.go`。

## Pre-Start Follow-Up Checks

- [x] `prd.md` 已完成收敛且无阻塞未决项
- [x] `design.md` 与 `implement.md` 已补齐 Tilt、Kustomize Overlays、控制器版本与 Envoy Gateway `v1.10.0` 完整细节
- [x] `implement.jsonl` 与 `check.jsonl` 已填入真实规范条目
- [ ] 用户明确批准更新后的设计细节后执行 `task.py start 12-04-k8s-native-envoy-gateway`
