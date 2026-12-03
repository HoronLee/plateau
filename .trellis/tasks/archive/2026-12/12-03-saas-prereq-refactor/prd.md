# SaaS 化前置重构工作

## Goal

完成 Plateau 面向纯多租户 SaaS 云平台（基于 K8s/k3s 的 DevOps + SaaS + 虚拟机平台，同时持续作为 Servora 框架的高强度实战 dogfood 场景）演进的前置架构重构，为后续拆解云平台业务微服务打好稳定底座。

## Confirmed Facts

- 仓库处于 `0.x` 演进阶段，`buf breaking` 自动拦截已关闭（`AGENTS.md`、`buf.yaml`）；重构前已在 `HEAD`（`b8dcdd64`）创建本地里程碑标签 `v0.2.0`。
- 公开源 Proto 集中于单一 BSR 模块 `api/protos`（`buf.build/servora/plateau`，见 `api/AGENTS.md`）；Go 服务端已支持单进程注册多个 Proto package/service（见 `app/iam/service/internal/server/grpc.go:30-34`、`http.go:52-59`），规则插件按完整 gRPC operation 索引规则（见 `cmd/protoc-gen-plateau-authn/main.go:80-102`）。
- 现存 3 处 `app/<name>` 与 `api/protos/plateau/<name>` 的工具链/约定级 1:1 绑定：
  1. `just/service.just:48-49` 的 `openapi` 目标固定按 `--path "api/protos/plateau/{{ SERVICE_NAME }}"` 过滤；
  2. `app/AGENTS.md:84` 将 5 个服务私有配置 Proto（`admin/conf/v1/config.proto`、`audit/conf/v1/config.proto`、`blog/conf/v1/blog.proto`、`iam/conf/v1/config.proto`、`iam/oidc/conf/v1/config.proto`）置于公开 BSR 模块 `api/protos/plateau/` 下；
  3. 边缘网关在各服务 `configs/local/bootstrap.yaml` 中按独立服务子域名整包拦截 `/v1/`。
- 现有 OpenFGA 模型（`manifests/openfga/{iam,admin,audit,blog}.fga` 与 `manifests/openfga/tuples/platform-services.yaml`）由散落的全局单例 `iam:global`、`admin:global`、`audit:global` 和 `blog:default` 组成，尚无统一平台根与多租户资源树。

## Key Decisions

1. **纯 SaaS 多租户方向**：直接按多租户 SaaS 云平台架构建模，不额外维护“企业单租户特化分支”。
2. **领域与进程 M:N 解耦**：公开源 Proto 根路径简化为 `proto/plateau/`（生成产物 `api/gen/` 保持不变），按产品/资源领域组织（遵循 Google AIP-191 同域单包多 `service`），以 Proto `service`（单个 `UnimplementedXxxServiceServer`）作为物理微服务认领实现的最小原子单位；服务私有 `conf/` 迁至各自 `app/<service>/service/internal/conf/`（平台共享 `infra`/`security` 配置保留于公共模块）。
3. **身份中心纯净且更名为 `identity`**：身份服务继续只管理全局主体、凭据、认证会话、外部联邦与机器身份签发，不在身份库建模租户、团队与业务角色；将技术域 `iam` 更名为 `identity`（Proto `plateau.identity.*`、域名 `id.plateau.localhost`，产品/UI 品牌称 **Plateau Account Center**，保持 `10000–10009` 端口段不变）。
4. **双顶层模型 + 全量 OpenFGA 授权**：授权判定与继承全部走 OpenFGA；顶层由平台运营根 `platform`（单实例 `platform:default`）与 SaaS 租户根 `organization` 并行组成，平台运维与租户资源按需显式关联、隔离越权风险。
5. **两层租户资源树与极简固定角色**：SaaS 客户侧采用 `Organization -> Project` 两层结构，个人空间统一抽象为个人 Organization（由 `resourcemanager` 侧懒创建/幂等初始化，保持 `identity` 零业务下游依赖）；顶层租户领域命名为 `resourcemanager`（`plateau.resourcemanager.v1`），MVP 采用极简固定预定义角色（`platform`：`super_admin`/`operator` + 内部 `service`；`organization`：`owner`/`admin`/`member`；`project`：`admin`/`editor`/`viewer`），自定义 Role 与 `Team` 留待后续增量扩展。
6. **`blog` 保留与定位**：保留 `blog` 作为平台自带的小型官方 CMS，在 OpenFGA 中直接挂接在 `platform:default` 下，与 SaaS 租户树完全隔离。
7. **`0.x` 干净破坏性迁移**：不保留旧 `IAM_*` 环境变量别名、旧 Proto 兼容包装或线上零停机数据迁移脚本，本地环境允许通过 `just compose-reset` 与 `just openfga-setup` 重建。

## Child Task Map

本父任务拆分为 2 个顺序推进、各自可独立验证与归档的子任务（父任务本身不作为编码实施目标，负责源需求、跨子任务验收与最终集成复核）：

| 顺序 | 子任务目录 | 负责范围 | 依赖关系 |
| :--- | :--- | :--- | :--- |
| 1 | `12-03-saas-prereq-identity-platform-decouple` | 工程契约解耦（私有 `conf/` 迁出、OpenAPI 多/零路径支持） + `iam -> identity` 全仓破坏性更名 + OpenFGA `platform:default` 收敛 + `admin`/`audit`/`blog` 适配 | 无前置子任务 |
| 2 | `12-03-saas-prereq-resourcemanager` | 顶层多租户底座 `resourcemanager` 的详细设计与落地（`Organization`/`Project`/`Membership` Proto 契约、OpenFGA 多租户模型、最小可用后端服务与个人 Org 懒创建） | 必须在子任务 1 完成并验证后启动 |

## Requirements

- **P-R1（工程与契约解耦）**：公开 BSR 模块迁至 `proto/` 且不再包含服务私有启动配置 `conf/`；各服务构建脚本与 OpenAPI 生成链路不再假设 `app/<name>` 与公开 Proto 路径 1:1 对应。
- **P-R2（身份中心更名与纯净性）**：全仓完成 `iam -> identity` 破坏性切换（目录、Proto、生成代码、配置、路由、环境变量、本地数据库与文档规范一致），对外展示品牌统一为 Plateau Account Center，且身份域保持零租户/零业务角色建模。
- **P-R3（OpenFGA 双顶层平台根收敛）**：建立统一 `platform` 顶层模型（`platform:default`）承载平台运营角色、平台内部系统服务权限以及平台官方 `blog` 站点权限，清理散落的旧全局单例模型。
- **P-R4（多租户资源树底座）**：基于 `Organization -> Project` 模型落地 `resourcemanager` 领域契约、OpenFGA 继承模型及最小可用后端服务，支持个人 Organization 懒创建/幂等初始化、组织与项目生命周期管理以及成员变更到 OpenFGA 的元组同步。
- **P-R5（规范与校验一致）**：所有涉及的 `AGENTS.md`、`.trellis/spec/`、Buf/Just/Compose/K3s/process-compose 配置同步更新并通过仓库全量静态检查与测试。

## Cross-Child Acceptance Criteria

- [ ] **P-AC1**：子任务 1 与子任务 2 均独立完成规划、实现、质量检查并归档。
- [ ] **P-AC2**：公开 `proto/plateau/` 仅包含领域 API 与平台共享组件，不含任何服务私有 `conf/`，且全仓无残留 `iam` 或 `api/protos` 旧命名引用（除归档历史记录与里程碑 `v0.2.0`）。
- [ ] **P-AC3**：OpenFGA 模型校验与测试（`just openfga-model-test`）覆盖完整双顶层（`platform:default` + `organization` + `project` + `blog` 隔离），平台运营权限与租户成员权限互不越权。
- [ ] **P-AC4**：全仓质量门禁通过：`just gen-check`、`just lint`、`just fmt-proto-check`、`just test`、`just web::lint`、`just web::test`、`just web::build` 与 `CGO_ENABLED=0` 构建全部绿灯。
- [ ] **P-AC5**：`identity` 保持对 `resourcemanager` 的零代码与零运行时依赖，新用户可在 `resourcemanager` 侧通过幂等初始化获得个人 Organization 并在其下创建/授权 Project。

## Out of Scope

- 下游云平台业务能力域（`cluster` 集群纳管、`compute`/`vm` 虚拟机、`devops` 流水线、`workload` 应用托管、`quota` 配额、`billing` 计费）的设计与实现。
- 动态自定义 Role（Custom IAM Role）元模型与 `Team` 成员组 CRUD（留待后续增量扩展）。
- 面向 SaaS 客户控制台的完整前端 UI 页面与复杂邮件邀请审批流。
- `iam -> identity` 的旧版兼容别名、双写逻辑或线上零停机数据迁移脚本。
