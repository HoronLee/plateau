# ResourceManager 领域所有权与租户模型

- `app/resourcemanager/service`（服务名 `resourcemanager.service`）独占 PostgreSQL `resourcemanager` 库 4 张表（`organizations`、`projects`、`organization_members`、`project_members`），固定端口段 `20030–20039`（HTTP `:20030`、gRPC `:20031`、Web `:20032` 预留，本地网关域名 `https://rm.plateau.localhost`）。
- 公开契约遵循 AIP-191 单包多 service，位于 `proto/plateau/resourcemanager/v1/{organization,project,membership}.proto`（package `plateau.resourcemanager.v1`）；当前无服务私有配置 Proto（`just gen-conf` 自动跳过），所有组织固定挂接常量平台根 `platform:default`。资源名采用扁平顶层形态：`organizations/{organization}`、`projects/{project}`（携带不可变 `parent`）、`organizations/{organization}/members/{user}` 与 `projects/{project}/members/{user}`。
- 与 `identity` 保持双向零代码依赖与零运行时 RPC 依赖：仅经 JWKS 验签 Identity 签发的 Bearer JWT，成员直接按 `user_id` 引用；个人组织通过 `EnsurePersonalOrganization` 在 `resourcemanager` 侧懒初始化。
- 授权树位于 `manifests/openfga/resourcemanager.fga`，以 `platform:default` 与 `organization:<id>` 双顶层并行、与 `blog:default` 横向隔离；`Organization -> Project` 两层继承仅让 Org `owner`/`admin` 自动获得下属全部 Project 的 `admin`，普通 Org `member` 仅能访问显式授权的 Project；平台运营（`platform:default#operator`）仅获 `can_inspect`（元数据查看）与 `can_freeze`（冻结/解冻），绝不获得客户项目的业务权限（`can_view`/`can_edit`/`can_admin`）。
