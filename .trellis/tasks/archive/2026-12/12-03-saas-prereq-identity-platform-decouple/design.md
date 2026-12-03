# 子任务 1 技术设计：工程契约解耦、Identity 更名与 Platform 授权收敛

> 关联任务：`12-03-saas-prereq-identity-platform-decouple`（父任务 `12-03-saas-prereq-refactor`）

## 1. 总体架构与核心改动面

本子任务在 `0.x` 阶段做一次干净的破坏性底座整理，包含 4 条互相关联的技术主线：

1. **Proto 目录与 Buf v2 Workspace 隔离**：公开源 Proto 迁至仓库根 `proto/plateau/`；5 个服务私有 `conf` Proto 迁至各自 `app/<service>/service/internal/conf/` 作为无 `name` 本地私有模块；公开 BSR、TS 客户端、OpenAPI 与 `buf breaking` 彻底不再扫到私有配置。
2. **OpenAPI 生成链路解耦**：`just/service.just` 去掉对 `{{ SERVICE_NAME }}` 的硬编码，由各服务 `justfile` 显式声明 `OPENAPI_PROTO_PATHS`（支持零/一/多个路径），移除 `audit` 无用的 `openapi.yaml`。
3. **`iam -> identity` 全仓破坏性更名 + AIP-191 单包整合**：`app/iam` 迁为 `app/identity`（对外产品品牌 **Plateau Account Center**，域名 `id.plateau.localhost`，端口段保留 `10000–10009`）；原 6 个 `plateau.iam.*.v1` 子包合并为单个符合 AIP-191 的 `plateau.identity.v1`（`proto/plateau/identity/v1/` 下 6 个 `*_service.proto`）。
4. **OpenFGA 双顶层 `platform:default` 收敛**：删除旧的 `admin.fga`、`iam.fga`、`audit.fga`，收敛为 `platform.fga` + `blog.fga`；`platform:default` 同时清晰区分人类运营角色与平台核心内部 S2S 调用权，`blog` 通过 `platform:default` 挂接并与未来租户树完全隔离。

---

## 2. 详细技术方案

### 2.1 Proto 根路径与 Buf v2 Workspace（`buf.yaml` + 生成模板）

#### 目录映射

| 类型 | 变更前 | 变更后 |
| :--- | :--- | :--- |
| 公开领域与共享组件 Proto | `api/protos/plateau/...` | `proto/plateau/...` |
| 共享 Go / TS 生成产物 | `api/gen/go/`、`api/gen/ts/` | 保持 `api/gen/go/`、`api/gen/ts/` 不变（免牵连非相关包的 Go import） |
| `admin` 私有配置 | `api/protos/plateau/admin/conf/v1/config.proto` | `app/admin/service/internal/conf/admin.proto` |
| `audit` 私有配置 | `api/protos/plateau/audit/conf/v1/config.proto` | `app/audit/service/internal/conf/audit.proto` |
| `blog` 私有配置 | `api/protos/plateau/blog/conf/v1/blog.proto` | `app/blog/service/internal/conf/blog.proto` |
| `identity` 私有配置（原 `iam/conf` + `iam/oidc/conf`） | `api/protos/plateau/iam/conf/v1/config.proto` + `api/protos/plateau/iam/oidc/conf/v1/config.proto` | `app/identity/service/internal/conf/identity.proto` + `app/identity/service/internal/conf/identity_oidc.proto` |

#### 关键 Buf v2 约束处理

1. **避免多模块文件名冲突**：在同一个 Buf v2 Workspace 中，各模块相对根路径的文件名必须全局唯一，因此各服务私有配置按服务名命名（`admin.proto`、`audit.proto`、`blog.proto`、`identity.proto`、`identity_oidc.proto`），Proto package 分别声明为 `plateau.internal.<service>.conf`，而 `option go_package` 统一指向 `github.com/Servora-Kit/plateau/app/<service>/service/internal/conf;conf`（利用 Go `internal/` 机制在编译期阻止跨服务误引用）。
2. **`buf.yaml` 结构**：
   ```yaml
   version: v2

   modules:
     - path: proto
       name: buf.build/servora/plateau
     - path: app/admin/service/internal/conf
       lint:
         use:
           - STANDARD
         except:
           - PACKAGE_DIRECTORY_MATCH
           - PACKAGE_VERSION_SUFFIX
     - path: app/audit/service/internal/conf
       lint:
         use:
           - STANDARD
         except:
           - PACKAGE_DIRECTORY_MATCH
           - PACKAGE_VERSION_SUFFIX
     - path: app/blog/service/internal/conf
       lint:
         use:
           - STANDARD
         except:
           - PACKAGE_DIRECTORY_MATCH
           - PACKAGE_VERSION_SUFFIX
     - path: app/identity/service/internal/conf
       lint:
         use:
           - STANDARD
         except:
           - PACKAGE_DIRECTORY_MATCH
           - PACKAGE_VERSION_SUFFIX
   ```
   - 共享同一份 `buf.lock` 与 `deps`（`servora/servora`、`googleapis`、`protovalidate`）。
   - 根 `lint` / `breaking` 配置继续覆盖公开 `proto` 模块。
3. **代码生成模板与 CLI 调用隔离**：
   - `just api-go`：`buf generate --template buf.go.gen.yaml --path proto`（只生成公开 `proto/` 至 `api/gen/go`）。
   - `just api-ts`：`buf generate --template buf.typescript.gen.yaml --path proto`（只生成公开 `proto/` 至 `api/gen/ts` 和 `web/packages/plateau-utils/src/gen`，彻底清除原 `*/conf/v1/index.ts` 泄漏）。
   - `just _gen-go-pb`（`gen-fresh` 用）：同步加 `--path proto`。
   - `just breaking`：加 `--path proto`，只对公开契约做破坏性检查。
   - **新增 `buf.conf.gen.yaml`**（`clean: false`，不删除 `.proto` 源文件）：
     - 仅启用 4 个配置所需插件：`protoc-gen-go`、`protoc-gen-validate`、`protoc-gen-redact`、`protoc-gen-servora-conf`；`out: .` + `opt: paths=source_relative`。
     - 在 `just/service.just` 中新增 `gen-conf` 目标（并纳入 `_gen`）：若 `{{ COMPONENT_DIR }}/internal/conf` 存在 `.proto`，执行：
       `buf generate --template buf.conf.gen.yaml --path "{{ SERVICE_MODULE }}/internal/conf" -o "{{ SERVICE_MODULE }}/internal/conf"`。
   - `justfile` 的 `gen-check` 与 `prek.toml` 的 `exclude` 同步加入 `app/*/service/internal/conf/*.pb.go`（及 `*.pb.*.go`）。
   - `.github/workflows/buf-ci.yml`：调整为显式只向 BSR 推送具名公开模块（`buf push --exclude-unnamed`，如使用 `bufbuild/buf-setup-action@v1` 直接执行 `buf lint` + `buf push --exclude-unnamed` 以避免 unnamed 模块推送报错）。
   - `.github/workflows/ci.yml`：`changes` job 的 `proto` 路径过滤将 `api/protos/**` 更新为 `proto/**`，同时保留 `**/*.proto` 覆盖各服务私有 `conf`。

---

### 2.2 `just/service.just` OpenAPI 解耦

- 在 `just/service.just` 中定义默认变量：`OPENAPI_PROTO_PATHS := ""`。
- `openapi` 目标逻辑：
  - 若 `OPENAPI_PROTO_PATHS` 为空：跳过生成并输出提示（例如 `audit` 仅有内部 `/healthz`/`/readyz`/`/metrics` 和 gRPC，不再生成无用 `openapi.yaml`，清理其历史 `app/audit/service/internal/assets/` 中未被引用的 `openapi.yaml`）。
  - 若非空：按空白拆分为多个 `--path <dir>` 参数传入 `buf generate --template buf.openapi.gen.yaml ... -o "{{ SERVICE_MODULE }}"`。
- 各服务 `justfile` 显式声明：
  - `app/identity/service/justfile`：`OPENAPI_PROTO_PATHS := "proto/plateau/identity/v1"`
  - `app/admin/service/justfile`：`OPENAPI_PROTO_PATHS := "proto/plateau/admin"`
  - `app/blog/service/justfile`：`OPENAPI_PROTO_PATHS := "proto/plateau/blog"`
  - `app/audit/service/justfile`：不声明（跳过 OpenAPI 生成）。

---

### 2.3 `plateau.identity.v1` 单包多 Service 整合与全仓更名

#### Proto 整合（AIP-191）

将原 6 个子包合并为单一版本包 `package plateau.identity.v1;`（`option go_package = "github.com/Servora-Kit/plateau/api/gen/go/plateau/identity/v1;identityv1";`）：

| 新文件（`proto/plateau/identity/v1/`） | Service | 传输与路径 | OpenFGA 鉴权目标 |
| :--- | :--- | :--- | :--- |
| `account_service.proto` | `AccountService` | HTTP `/v1/identity/account/...` | `AUTHZ_MODE_NONE`（自助账号） |
| `authn_service.proto` | `AuthnService` | HTTP `/v1/identity/authn/...` | `AUTHZ_MODE_NONE`（公开/会话登录流） |
| `session_service.proto` | `SessionService` | HTTP `/v1/identity/sessions/current:logout` | `AUTHZ_MODE_NONE`（当前会话） |
| `user_service.proto` | `UserService` | gRPC-only，`identity.plateau.dev/User` | `platform:default` (`service_manage_users` / `service_expunge_users`) |
| `oauth_client_service.proto` | `OAuthClientService` | gRPC-only，`identity.plateau.dev/OAuthClient` | `platform:default` (`service_manage_clients`) |
| `idp_service.proto` | `IdentityProviderService` | gRPC-only，`identity.plateau.dev/IdentityProvider` | `platform:default` (`service_manage_idps`) |

说明：
- 同包内 6 个文件的 `service`、ErrorReason 枚举、Resource/Request/Response 消息命名已核实互不冲突。
- `protoc-gen-plateau-{authn,authz,audit}` 按完整 operation（`/plateau.identity.v1.<Service>/<Method>`）索引规则，`grpc.go` 与 `http.go` 均传入 `identityv1.AuthnRules` / `AuthzRules` / `AuditRules` 即可精确匹配各自注册的 service。
- `protoc-gen-openapi` 只为带 `google.api.http` 注解的 RPC 生成文档，因此 3 个内部 gRPC-only service 不会泄露到 `openapi.yaml`。
- `identity` 私有配置中 `message IAM` 更名为 `message Identity`（对应 YAML section `iam:` -> `identity:`），`message OIDC` 保持 `oidc:` section 不变。

#### 全仓命名对齐表

| 维度 | 变更前 | 变更后 |
| :--- | :--- | :--- |
| 应用目录与规范目录 | `app/iam/`、`.trellis/spec/iam/` | `app/identity/`、`.trellis/spec/identity/`（同步 `.trellis/config.yaml`） |
| 服务名与前端包名 | `iam.service`、`@plateau/iam-web` | `identity.service`、`@plateau/identity-web` |
| Just 模块与命令 | `just service::iam::*`、`just web::iam::*` | `just service::identity::*`、`just web::identity::*` |
| 本地端口段 | `10000–10009`（HTTP 10000 / gRPC 10001 / Web 10002） | **保持 `10000–10009` 不变** |
| 本地开发域名 | `iam.plateau.localhost` | `id.plateau.localhost` |
| HTTP API 前缀 & 外部 IdP 回调 | `/v1/iam/...` | `/v1/identity/...` |
| 环境变量前缀 | `IAM_*`（含 `IAM_PUBLIC_ORIGIN`、`IAM_DATABASE_*`、`IAM_GRPC_ENDPOINT`、`IAM_TRAEFIK_HOST`、`IAM_WEB_UPSTREAM`、`IAM_TEST_*` 等） | `IDENTITY_*`（全量切换，不留旧别名） |
| 本地 Postgres 库与用户 | `iam` / `iam` / `iam` | `identity` / `identity` / `identity` |
| 前端与文档产品品牌 | IAM / Plateau IAM | **Plateau Account Center** |
| `docs/iam.md` | `docs/iam.md` | 更新并更名为 `docs/identity.md`（同步引用） |

受影响的周边配置与部署文件：
- `process-compose.yaml`、`docker-compose.yaml`、`docker-compose.override.yaml`、`.env.example`
- `manifests/traefik/routes.yaml`、`manifests/scripts/postgres/create-databases.sh`、`manifests/scripts/ci/setup-integration-env.sh`、`manifests/scripts/tls/local-tls.{sh,ps1}`
- `deploy/compose/*`、`deploy/k3s/base/*`、`deploy/k3s/overlays/*`、`deploy/docker/*`
- `app/admin/{service,web}`、`app/audit/service`、`app/blog/{service,web}`、`security/`、`infra/`、`cmd/`、`crud/`、`internal/` 中的 `iam` 导入与测试夹具
- `pnpm-lock.yaml`（因 `@plateau/iam-web` -> `@plateau/identity-web` 同步更新）

---

### 2.4 OpenFGA 双顶层平台根模型（`platform.fga` + `blog.fga`）

#### 模型文件结构

`manifests/openfga/fga.mod` 精简为 2 个模块（删除 `admin.fga`、`iam.fga`、`audit.fga` 及旧测试文件）：

```yaml
schema: '1.2'
contents:
  - platform.fga
  - blog.fga
```

**`manifests/openfga/platform.fga`**：

```dsl
module platform

type user

type service

type platform
  relations
    # 人类平台运营角色
    define super_admin: [user]
    define operator: [user] or super_admin

    # 人类运营能力（用于 Admin BFF 与平台运维控制台）
    define access_admin: operator
    define manage_users: operator
    define expunge_users: super_admin
    define manage_clients: super_admin
    define manage_idps: super_admin
    define read_audit: operator

    # 平台核心内部 S2S 通道白名单（仅允许内部服务主体，人类与服务互不冒充）
    define service_manage_users: [service]
    define service_expunge_users: [service]
    define service_manage_clients: [service]
    define service_manage_idps: [service]
    define service_read_audit: [service]
```

**`manifests/openfga/blog.fga`**（仅更新顶层 `blog` 类型挂接方式，子资源不变）：

```dsl
module blog

type blog
  relations
    define platform: [platform]
    define admin: [user] or operator from platform
    define author: [user] or admin
...
```

**`manifests/openfga/tuples/platform-services.yaml`**：

```yaml
- user: service:admin
  relation: service_manage_users
  object: platform:default
- user: service:admin
  relation: service_expunge_users
  object: platform:default
- user: service:admin
  relation: service_manage_clients
  object: platform:default
- user: service:admin
  relation: service_manage_idps
  object: platform:default
- user: service:admin
  relation: service_read_audit
  object: platform:default
- user: platform:default
  relation: platform
  object: blog:default
```

#### 上游 Proto 注解与服务适配

1. **`proto/plateau/identity/v1/{user,oauth_client,idp}_service.proto`**：
   - `resource_type: "platform"`, `resource_id: "default"`
   - `action`: `service_manage_users` / `service_expunge_users` / `service_manage_clients` / `service_manage_idps`
2. **`proto/plateau/audit/event/v1/event.proto`**：
   - `resource_type: "platform"`, `resource_id: "default"`, `action: "service_read_audit"`
3. **`proto/plateau/admin/*/v1/*.proto`**：
   - `resource_type: "platform"`, `resource_id: "default"`
   - `admin/auth`: `action: "access_admin"`
   - `admin/user`: `action: "manage_users"`（`ExpungeUser`: `action: "expunge_users"`）
   - `admin/client`: `action: "manage_clients"`
   - `admin/idp`: `action: "manage_idps"`
   - `admin/audit`: `action: "read_audit"`
4. **`app/admin/service/internal/biz/auth.go` & `auth_seed.go` & `app/admin/service/internal/data/`**：
   - `PlatformResourceType = "platform"`、`PlatformResourceID = "default"`、`RelationSuperAdmin = "super_admin"`、`PermAccessAdmin = "access_admin"`。
   - `SeedInitializer` 幂等写入 `user:<id> super_admin platform:default`。
   - 核对并同步 `app/admin/web` 对 `permissions` 数组中权限码（`access` -> `access_admin`）的消费。

---

## 3. 架构取舍与后续演进说明

- **为什么选择单一 `platform.fga` 收敛平台核心 S2S**：当前只有 `identity` 和 `audit` 属于平台核心底座内部 gRPC；未来真正的 SaaS 业务微服务（`resourcemanager`、`cluster`、`compute` 等）将面向 `organization`/`project` 的 `user` 与项目级 `service_account` 鉴权，不再往 `platform` 里堆 `service_*` 关系。
- **为什么暂不做 OBO（RFC 8693 Token Exchange）**：当前 `admin` BFF 已在入口做人类权限校验并记录操作人审计，再用 Service JWT 调内部 gRPC 足够轻量；未来出现多层网关/CLI/跨服务代理委派需求时，可在 `app/identity` 增量扩展 RFC 8693 `token-exchange`。
- **回滚点**：重构前已在 `b8dcdd64` 打好本地里程碑标签 `v0.2.0`，且实施按 4 个逻辑阶段分批推进与验证，任一阶段失败均可清晰回退。
