# 顶层多租户底座 ResourceManager 设计与全仓 AIP-191 契约统一

> 父任务：`12-03-saas-prereq-refactor`（子任务 2；前置子任务 1 `12-03-saas-prereq-identity-platform-decouple` 已完成验收并归档）。

## Goal

在子任务 1 完成工程解耦、`identity` 更名与 `platform:default` 平台根的基础上，完成两项紧密衔接的底座建设：
1. **统一全仓对外业务 Proto 契约布局**：将 `identity`、`admin`、`audit`、`blog` 全部整理为 Google AIP-191 单包多 `service` + 简洁资源文件名（无 `_service` 后缀），消除历史分子包与新风格的并存割裂。
2. **落地顶层多租户资源目录 `resourcemanager`**：定义 `plateau.resourcemanager.v1` 契约、构建 OpenFGA `Organization -> Project` 多租户继承模型，并交付最小可用独立后端服务 `app/resourcemanager/service`（端口段 `10040–10049`，不含前端 UI），为后续 K8s/k3s 集群纳管、DevOps、SaaS 应用托管与虚拟机服务提供统一的租户容器与权限根基。

## Confirmed Facts

- 仓库处于 `0.x` 演进阶段，自动 `buf breaking` 拦截已关闭，允许一次性清理存量业务 Proto 包路径。
- 公开源 Proto 统一位于仓库根 `proto/plateau/`（单一 BSR 模块 `buf.build/servora/plateau`），服务私有运行配置位于各自 `app/<svc>/service/internal/conf/` 并生成至 `internal/conf/gen/`，`just/service.just` 通过 `OPENAPI_PROTO_PATHS` 按需生成 OpenAPI。
- 已核验 `proto/plateau/admin/*/v1/` 与 `proto/plateau/blog/*/v1/` 各自同域内零顶层符号（`service`/`message`/`enum`）及零枚举值命名冲突，可直接合并为单包 `plateau.admin.v1` 与 `plateau.blog.v1`；`protoc-gen-plateau-mcp` 按文件生成独立注册函数，兼容单包多文件。
- 平台共享认证包 `security/authn/jwt/claims.go` 已提供开箱即用的 `HumanClaims`（映射 `user:<id>`）与 `ServiceClaims`（映射 `service:<client_id>`）；OpenFGA 模型 `manifests/openfga/fga.mod` 当前包含 `platform.fga`（`platform:default`）与 `blog.fga`。
- 现有 `identity` `UserService` 为平台管理员级内部 gRPC（需要 `service_manage_users`），无面向业务服务的邮箱反查接口。
- 本地开发、Docker Compose 与单机 k3s 骨架均复用 Traefik（本地靠 Consul Catalog Tags 自动发现路由，k3s 开箱内置 Traefik Ingress）；Envoy Gateway 不提供 Consul Tag Provider，Standalone 模式仅支持本地 `file` Provider。

## Decisions

1. **全仓 AIP-191 单包 + 简洁文件名**：
   - `proto/plateau/identity/v1/{account,authn,idp,oauth_client,session,user}.proto`（去掉 `_service` 后缀，`plateau.identity.v1` 包路径不变）
   - `proto/plateau/admin/v1/{audit,auth,client,idp,user}.proto`（合并为 `plateau.admin.v1`）
   - `proto/plateau/audit/v1/event.proto`（合并为 `plateau.audit.v1`）
   - `proto/plateau/blog/v1/{attachment,auth,category,comment,link,page,post,profile,site,tag}.proto`（合并为 `plateau.blog.v1`）
   - `proto/plateau/resourcemanager/v1/{organization,project,membership}.proto`（新增 `plateau.resourcemanager.v1`）
2. **交付形态与命名**：新建独立后端服务 `app/resourcemanager/service`（服务名 `resourcemanager.service`、独立数据库 `resourcemanager`、端口段 `10040–10049`：`10040` HTTP、`10041` gRPC、`10042` Web 预留），不含前端 UI。
3. **无状态认证模式**：`resourcemanager` 作为纯无状态 OAuth Resource Server，不自建浏览器 OIDC Cookie Session：
   - HTTP（`10040`）统一校验 `jwt.HumanClaims` Bearer Token（面向未来统一 Console BFF / 边缘认证代理 / CLI / API 客户端及平台运维带用户 Token 调用）；
   - gRPC（`10041`）统一校验 `jwt.ServiceClaims` Bearer Token（面向 `admin` 及未来云业务服务的元数据查询、状态校验与平台管控调用）。
4. **双顶层授权与两层租户树**：
   - OpenFGA 顶层保持 `platform:default` 与 `organization` 并行，客户侧采用 `Organization -> Project` 两层结构（不做嵌套 Folder），与 `blog:default` 完全隔离；
   - 预定义固定角色：`organization`（`owner`/`admin`/`member`）与 `project`（`admin`/`editor`/`viewer`）；Org `owner`/`admin` 自动继承下属全部 Project 的 `admin` 权限，普通 Org `member` 仅可访问显式授权的 Project；
   - 平台运营（`platform:default#operator`）通过独立关系获得元数据查看（`can_inspect`）与租户冻结/解冻（`can_freeze`）能力，但不获得客户项目的业务数据权限（`project#viewer`/`editor`/`admin`）。
5. **个人组织、成员与生命周期规则**：
   - 个人 Organization：每个用户通过幂等接口 `EnsurePersonalOrganization` 获得且仅获得 1 个个人 Organization；个人 Organization **不可删除、不可添加其他成员**，由 `resourcemanager` 侧懒创建，`identity` 保持零业务下游依赖；
   - 成员管理：MVP 直接按 `user_id` 管理组织成员与项目成员，`resourcemanager` 与 `identity` 保持双向零 RPC 依赖；团队组织至少保留 1 个 `owner`（禁止移除或降级最后一个 `owner`），仅 `owner` 可授予/降级/移除 `owner`；成为项目成员前必须先是所属组织的成员，移出组织成员时同步清理其在该组织下全部项目的成员关系；
   - 软删与冻结：Organization 与 Project 均支持 AIP-164 软删除（`Delete` + `Undelete`）；删除 Organization 时若其下存在未删除的 Project 直接拒绝；平台运营可执行 `FreezeOrganization` / `UnfreezeOrganization`，冻结后元数据可读、组织及其下所有 Project 与成员的写操作一律拒绝。
6. **网关策略**：维持现有 Traefik（本地 Consul 自动注册 + Compose + 单机 k3s Ingress），为 `resourcemanager` 按现有约定接入路由；Envoy Gateway 留待后续生产 K8s / Gateway API 专题再引入。

## Requirements

- **C2-R1（全仓 AIP-191 契约统一）**：将 `identity`、`admin`、`audit`、`blog` 公开 Proto 统一迁移至单包 + 简洁文件名布局，重新生成全部 Go/TS/OpenAPI 产物，并同步更新所有 Go 后端、Web 前端（`identity`/`admin`/`blog`）、测试与规范文档的引用。
- **C2-R2（ResourceManager Proto 契约）**：在 `proto/plateau/resourcemanager/v1/` 按 Google AIP 规范定义 `OrganizationService`、`ProjectService`、`MembershipService`（含 `google.api.resource`、`field_behavior`、`http`、错误处理及 `authn`/`authz`/`audit` 注解），跨领域仅通过规范资源名字符串与 `user_id` 引用。
- **C2-R3（OpenFGA 多租户模型与验证）**：在 `manifests/openfga/` 扩展 `platform.fga`（增加 `view_tenants`、`manage_tenants`、`service_read_resourcemanager`、`service_manage_tenants`），新增 `resourcemanager.fga`、`resourcemanager.fga.yaml` 并注册到 `fga.mod` 与 `tuples/platform-services.yaml`，覆盖角色继承、普通 Org 成员不越权看未授权项目、跨组织隔离、平台运营受控查看/冻结不越权改业务、以及与 `blog` 完全隔离。
- **C2-R4（ResourceManager 后端服务）**：新建 `app/resourcemanager/service`（遵循服务四层架构、`internal/conf/gen`、`corecrud.ResourcePlan`、`entcrud`/`crudmapper`、`SoftDeleteMixin`、审计事件发送与健康探针），完整实现：
  - Organization CRUD、AIP-164 软删/恢复、`EnsurePersonalOrganization` 并发安全幂等初始化、平台运营 `FreezeOrganization`/`UnfreezeOrganization`；
  - Project CRUD、AIP-164 软删/恢复、冻结组织拦截；
  - Organization/Project 成员管理（`owner` 保护、Org 成员前置校验、移出组织联动清理项目成员）与 PostgreSQL ↔ OpenFGA 幂等可靠同步；
  - HTTP（`jwt.HumanClaims` + 内嵌 OpenAPI）与 gRPC（`jwt.ServiceClaims`）双入口及单元/集成测试。
- **C2-R5（工程与部署集成）**：将 `resourcemanager` 接入 `buf.yaml`、`just/services.just`、`docker-compose.yaml`、`process-compose.yaml`、`.env.example`（及本地 `.env`）、`deploy/{compose,k3s}`、`manifests/scripts/ci/setup-integration-env.sh`、根目录与服务 `AGENTS.md` 及 `.trellis/spec/`（含新增 `.trellis/spec/resourcemanager/`）。

## Acceptance Criteria

- [ ] **C2-AC1（Proto 与生成一致性）**：`identity`/`admin`/`audit`/`blog`/`resourcemanager` 五个对外业务域全部采用单包 + 简洁文件名；`GOWORK=off just gen-check`、`just lint-proto`、`just fmt-proto-check`、`just api-ts-check` 全部通过。
- [ ] **C2-AC2（OpenFGA 模型测试）**：`just openfga-model-test` 全部通过，明确验证 Org/Project 角色继承、普通 Org 成员跨项目隔离、跨组织隔离、平台运营 `can_inspect`/`can_freeze` 与客户业务权限 `can_view`/`can_edit`/`can_admin` 分离，以及与 `blog` 互不越权。
- [ ] **C2-AC3（ResourceManager 业务与安全行为）**：单元测试与 SQLite/OpenFGA 集成测试覆盖个人 Org 幂等初始化与删/加人保护、团队 Org/Project 软删保护、冻结后写操作全拦截、最后一个 `owner` 保护、非 Org 成员不可直接入 Project、移出 Org 成员级联清理项目成员与 OpenFGA 元组、HTTP `HumanClaims` 与 gRPC `ServiceClaims` 鉴权隔离。
- [ ] **C2-AC4（全仓门禁绿灯）**：`GOWORK=off CGO_ENABLED=0 go build ./...`、`GOWORK=off just lint-go`、`GOWORK=off just test`、`just web::lint`、`just web::test`、`just web::build` 与 `prek run --all-files --stage pre-commit --skip app/admin/web/` 全部通过。
- [ ] **C2-AC5（零循环依赖）**：`app/identity` 与 `app/resourcemanager` 保持双向零代码依赖与零运行时 RPC 依赖。

## Out of Scope

- 自定义 Role（Custom IAM Role）元模型与 `Team` 成员组 CRUD。
- 面向 SaaS 客户/运营的前端控制台页面（`app/resourcemanager/web` 或 Console Web）与邮件邀请审批流。
- 将本地开发、Compose 或单机 k3s 网关从 Traefik 替换为 Envoy Gateway。
- 统一 SaaS Console BFF / 边缘 Cookie↔JWT 代理服务（留待后续 Console Web 阶段）。
- `quota`、`billing` 及下游云业务域（`cluster`、`compute`/`vm`、`devops`、`workload`）。
