# Implementation Plan: ResourceManager 多租户底座与全仓 AIP-191 契约统一

## Ordered Execution Checklist

### Phase 1: 全仓存量业务 Proto AIP-191 整理（`identity`/`admin`/`audit`/`blog`）
- [ ] 重命名 `proto/plateau/identity/v1/*_service.proto` 去掉 `_service` 后缀（6 文件）
- [ ] 合并 `proto/plateau/audit/event/v1/event.proto` -> `proto/plateau/audit/v1/event.proto`（package `plateau.audit.v1`）
- [ ] 合并 `proto/plateau/admin/*/v1/*.proto` -> `proto/plateau/admin/v1/{audit,auth,client,idp,user}.proto`（package `plateau.admin.v1`）
- [ ] 合并 `proto/plateau/blog/*/v1/*.proto` -> `proto/plateau/blog/v1/{attachment,auth,category,comment,link,page,post,profile,site,tag}.proto`（package `plateau.blog.v1`）
- [ ] 同步更新 `app/{admin,blog}/service/justfile` 的 `OPENAPI_PROTO_PATHS`，删除旧目录并运行 `GOWORK=off just api`
- [ ] 同步适配全部 Go 后端与共享包导入及硬编码 operation 路径：`app/{admin,audit,blog,identity}/service/**`、`cmd/protoc-gen-plateau-mcp/main_test.go`、`crud/`、`infra/entgo/crud/`、`security/`
- [ ] 同步适配全部 Web 前端导入：`app/identity/web/**`、`app/admin/web/**`、`app/blog/web/**`
- [ ] 阶段验证：`GOWORK=off just wire && GOWORK=off just openapi && GOWORK=off CGO_ENABLED=0 go build ./... && GOWORK=off just test && just api-ts-check && just web::lint && just web::test && just web::build`

### Phase 2: `resourcemanager` Proto 契约与 OpenFGA 多租户模型
- [ ] 新增 `proto/plateau/resourcemanager/v1/{organization,project,membership}.proto`
- [ ] 更新 `manifests/openfga/platform.fga`、`platform.fga.yaml`、`fga.mod`、`tuples/platform-services.yaml`
- [ ] 新增 `manifests/openfga/resourcemanager.fga` 与 `manifests/openfga/resourcemanager.fga.yaml`（完整覆盖继承、隔离、冻结、与 `blog` 隔离）
- [ ] 运行 `GOWORK=off just api && GOWORK=off just lint-proto && GOWORK=off just fmt-proto-check && just openfga-model-test && just api-ts-check`

### Phase 3: `app/resourcemanager/service` 后端服务实现
- [ ] 搭建服务骨架：`.air.toml`、`justfile`、`internal/conf/resourcemanager.proto`、`internal/assets/assets.go`、`configs/{local,docker}/*.yaml`、`cmd/server/{main.go,wire.go}`
- [ ] 在 `buf.yaml` 与 `just/services.just` 注册 `resourcemanager`，生成私有配置 `just service::resourcemanager::gen-conf` 与 OpenAPI `just service::resourcemanager::openapi`
- [ ] 编写 Ent Schema（`organization`、`project`、`organization_member`、`project_member`）并运行 `just service::resourcemanager::gen-ent`
- [ ] 实现 `internal/data`（`data.go`、`authz.go`、`organization.go`、`project.go`、`membership.go`）
- [ ] 实现 `internal/biz`（`biz.go`、`organization.go`、`project.go`、`membership.go`）及核心规则单测
- [ ] 实现 `internal/service`（`service.go`、`organization.go`、`project.go`、`membership.go`）与 `internal/server`（`server.go`、`http.go`、`grpc.go`）
- [ ] 运行 `just service::resourcemanager::wire`
- [ ] 编写端到端 HTTP（`HumanClaims`）与 gRPC（`ServiceClaims`）集成测试（SQLite + 模拟 OpenFGA Server），覆盖全部 AC 场景

### Phase 4: 部署编排、规范文档与跨文件代码巡检
- [ ] 更新 `docker-compose.yaml`、`process-compose.yaml`、`.env.example`（及同步本地 `.env` 的 `POSTGRES_SERVICE_DATABASES` 与 `RESOURCEMANAGER_DATABASE_SOURCE`）、`manifests/scripts/ci/setup-integration-env.sh`
- [ ] 更新 `deploy/compose/{docker-compose.prod.yaml,.env.prod.example}`、`deploy/k3s/base/{resourcemanager-service.yaml,configs/resourcemanager-bootstrap.yaml,configmap-env.yaml,secret-env.example.yaml,ingress.yaml,kustomization.yaml}`、`deploy/k3s/overlays/single-node/kustomization.yaml`
- [ ] 新增 `.trellis/spec/resourcemanager/{index,architecture,backend}.md`，更新 `.trellis/config.yaml`、`AGENTS.md`、`api/AGENTS.md`、`app/AGENTS.md`、`manifests/AGENTS.md`、`README.md`、`CONTEXT.md` 及受影响的 `.trellis/spec/**`（统一网关提案已记录在 `TODO.md`）
- [ ] 主动巡检新增与修改代码：合并跨文件可复用私有辅助函数、清理过度防御判空、确保无测试专用私有成员

### Phase 5: 全量质量门禁验证
- [ ] `GOWORK=off just lint-proto`
- [ ] `GOWORK=off just fmt-proto-check`
- [ ] `just openfga-model-test`
- [ ] `just api-ts-check`
- [ ] `GOWORK=off CGO_ENABLED=0 go build ./...`
- [ ] `GOWORK=off just lint-go`
- [ ] `GOWORK=off just test`
- [ ] `just web::lint`、`just web::test`、`just web::build`
- [ ] `prek run --all-files --stage pre-commit --skip app/admin/web/ --show-diff-on-failure`
- [ ] GitNexus `detect_changes({scope: "all", repo: "plateau"})`
- [ ] 提交后执行 `GOWORK=off just gen-check` 确认零漂移

## Risky Files & Rollback Points
- **高改动面区域**：`admin`/`blog` 单包合并影响 Go 后端与 `app/admin/web`、`app/blog/web` 全部导入，且 MCP tool operation 路径会随包名变化，须在 Phase 1 结束后立即通过全仓编译、单测和前端构建再进入 Phase 2。
- **OpenFGA 模型变更**：`manifests/openfga/platform.fga` 与 `resourcemanager.fga` 变更后须先通过 `just openfga-model-test`，避免破坏现有 `platform`/`blog` 测试夹具。
- **隔离点**：每完成一个阶段均可独立验证，本地未提交的 `codebook.toml` 保持不触碰。
