<p align="center">
  <img src="./docs/assets/logo.png" alt="Plateau" width="350" />
</p>

<h1 align="center">Plateau</h1>

<p align="center">
  企业级云平台
</p>

<p align="center">
  <a href="https://github.com/HoronLee/plateau/actions/workflows/ci.yml"><img src="https://github.com/HoronLee/plateau/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI" /></a>
  <a href="./go.mod"><img src="https://img.shields.io/badge/Go-1.27.3%2B-00ADD8?logo=go&logoColor=white" alt="Go 1.27.3+" /></a>
  <a href="./LICENSE"><img src="https://img.shields.io/github/license/HoronLee/plateau" alt="License" /></a>
  <a href="https://github.com/Servora-Kit/servora"><img src="https://img.shields.io/badge/Built%20with-Servora-2F6FEB" alt="Built with Servora" /></a>
</p>

Plateau 是基于 Kubernetes 与 [Servora](https://github.com/Servora-Kit/servora) 构建的开源企业级云平台，面向团队自部署与多租户云场景，在统一的身份、项目、关系授权与问责审计底座之上，提供云原生 **DevOps 研发与持续交付** 及 **CloudRun 无服务器容器** 两大核心产品能力。

---

## 核心产品与底座能力

### 1. 公共治理与多租户底座

- **统一身份与单点登录（Identity）**：内建 OIDC / OAuth 2.1 Provider、自然人注册登录、外部 IdP 联邦与 CAP 防护，严格隔离自然人（`human`）、租户项目级机器账号（`service_account`）与平台内部微服务身份（`service`），统一为云工作台、运营后台及内建 Forgejo、Zot、Argo CD 提供单点登录。
- **多租户资源目录与状态排除授权（ResourceManager + OpenFGA）**：提供个人空间与团队 `Organization`、`Project`、组织/项目 IAM 成员治理及项目级 `ServiceAccount` 多密钥轮换；基于 OpenFGA `but not` 差集关系在授权模型层直接编码组织冻结（`frozen`）与项目软删（`deleted`）状态，各云产品零跨服务同步回调即可完成鉴权拦截。
- **全平台问责审计与运营治理（Audit + Admin）**：认证与资源变更事件封装为携带 W3C Trace 的 CloudEvents，经 NATS JetStream 异步投递至 `audit.service` 批写入 ClickHouse；纯无状态 `admin.service` 提供全局用户、OAuth 客户端、身份源、租户冻结治理、审计调用链检索与实验期 `/mcp` 运维工具端点。
- **统一云工作台（Plateau Cloud Console）**：基于 React 19、TanStack Router / Query 与 Catppuccin Latte / Mocha 双主题设计系统构建，通过 Envoy Gateway 托管同源 OIDC 会话与受众令牌注入，按项目上下文无缝切换组织治理、DevOps 与 CloudRun。

### 2. DevOps 研发与持续交付

- **多平台 Git 连接与仓库准入（`RepoConn`）**：原生内建 Forgejo 代码托管，同时支持接入 GitHub、GitLab 及通用 HTTP(S) Git 仓库；受管 Git 凭据落盘于项目专属空间 `pdo-*` 的 Kubernetes `Secret`（写只读不回显），支持远端仓库发现与 Webhook 自动配置。
- **原生 Tekton CI、阶段 DAG 与双源步骤日志**：直接消费仓库 `.tekton/` 下的标准 Tekton Pipelines-as-Code 清单（提供内嵌起步模板渲染，不自造私有流水线语法），结合 Daemonless BuildKit 完成无特权守护进程构建；按不可变 `UID` 合并实时 Kubernetes `PipelineRun` / `TaskRun` 与 Tekton Results（PostgreSQL + RustFS S3）历史归档，在 Console 呈现阶段依赖拓扑（DAG）与实时流式 / 归档步骤日志，Forgejo 提交检查状态直跳 Console 执行详情。
- **Zot OCI 制品库与 `/v2/token` 动态换票**：内建 Zot 承载业务容器镜像与 BuildKit 跨次构建缓存；`registry.*/v2/token` 由 `devops.service` 实时联动 OpenFGA 项目权限签发短时 RS256 Bearer JWT（Zot 仅投影挂载公钥证书），控制器按项目自动签发并分发受管拉取/推送凭据 `Secret/plateau-registry`，制品页按不可变 `sha256` Digest 聚合标签、多架构与构建来源。
- **多集群自定义环境与 Argo CD GitOps 部署排障（`Env` + `Application`）**：自研控制器协同调谐管理空间（`pdo-*`）、CI 空间（`pdoi-*`）与环境工作负载空间（`pdod-*-<环境ID>`），自动将远端 Labeled Cluster Secret 与项目级 OIDC 权限组同步至 Argo CD `AppProject`；从「项目 → 环境」与「应用 → 部署」双入口统一查看部署状态、制品与访问地址，并直接对接 `argocd-server` 呈现受管资源层级树以及带 Shiki 双主题 YAML 高亮的 `日志 / 事件 / 清单` 三合一排障抽屉。

### 3. CloudRun 无服务器容器（PCR）

- **多地域 Knative 容器托管**：基于多集群热加载连接池直连各地域 Kubernetes 集群，在独立 `pcr-*` 租户空间编排 Knative Serving 服务，支持环境变量与受管 `Secret` 敏感配置托管、私有镜像仓凭据、探针及资源配额校验。
- **不可变版本切流与弹性扩缩**：每次配置变更生成不可变 `Revision`，支持按实例并发自动扩缩容（含空闲缩容至 0 与请求唤醒）、多版本百分比灰度切流及独立 `<tag>--<service>` 预览域名路由。
- **无状态部署诊断与节点级应用日志**：实时解析工作负载就绪状态、容器退出码、OOM 与镜像拉取异常并输出修复指引；工作负载节点通过独立 OTel Collector DaemonSet 采集容器标准输出并注入不可变工作负载 `UID` 写入 ClickHouse，配合进程内 `infra/logging` 与前端 `wterm` 双视图终端提供历史回看与实时流式追踪。

---

## 系统架构与服务端口

### 系统拓扑

```mermaid
flowchart TB
  subgraph Edge["边缘与数据面网关层 (Envoy Gateway · Gateway API)"]
    envoy["Envoy Gateway (:443 HTTPS · 控制面 OIDC / JWT · CloudRun 数据面 *.run)"]
  end

  subgraph Web["交互前端层"]
    identityWeb["Plateau Account Center (Next.js 16 · :20002)"]
    consoleWeb["Plateau Cloud Console (React 19 + TanStack · :20042)"]
    adminWeb["Platform Admin Web (Vue Vben · :20022)"]
  end

  subgraph Services["控制面微服务与自研控制器 (Servora K8s Discovery · 单根 go.mod)"]
    identity["identity.service (:20000 / :20001)"]
    audit["audit.service (:20010 / :20011)"]
    admin["admin.service (:20020 · Stateless)"]
    rm["resourcemanager.service (:20030 / :20031)"]
    cloudrun["cloudrun.service (:20050 / :20051)"]
    devops["devops.service (:20060 / :20061 · Stateless)"]
    ctrl["plateau-controller-manager (RepoConn / Env / Application CRD)"]
  end

  subgraph DevOpsPlane["DevOps 研发与持续交付组件 (Identity OIDC SSO)"]
    forgejo["Forgejo 代码托管 (git.plateau.localhost)"]
    pac["Tekton PaC + Pipelines + Pruner (pdoi-* Namespace)"]
    buildkit["Daemonless BuildKit (内置 buildkit-oci Task)"]
    results["Tekton Results (构建归档与日志 API)"]
    zot["Zot OCI 制品与缓存仓 (registry.plateau.localhost)"]
    argocd["Argo CD GitOps (argocd.plateau.localhost)"]
  end

  subgraph DevOpsWorkloads["DevOps 环境工作负载平面 (多地域 K8s · pdod-* Namespace)"]
    k8sApp["Kubernetes 标准工作负载 (Deployment / StatefulSet / Service / HTTPRoute)"]
  end

  subgraph CloudRunWorkloads["CloudRun 无服务器工作负载平面 (多地域 K8s · pcr-* Namespace)"]
    knative["Knative Serving 实例 (自动扩缩容 / 缩容至 0)"]
    otel["OTel Collector DaemonSet (deploy/k8s/otel · k8sattributes)"]
  end

  subgraph Infra["共享数据与事件底座"]
    pg[("PostgreSQL 18")]
    redis[("Redis 8.12 · Cache / Asynq")]
    fga["OpenFGA (ReBAC)"]
    nats["NATS JetStream (CloudEvents)"]
    ch[("ClickHouse")]
    s3[("RustFS S3 (对象存储 / CI 日志归档)")]
  end

  envoy -->|"id.plateau.localhost"| identity
  envoy -->|"id.plateau.localhost 页面"| identityWeb
  envoy -->|"console.plateau.localhost 页面"| consoleWeb
  envoy -->|"console.plateau.localhost 同源 /v1/* + SSE"| rm
  envoy -->|"console.plateau.localhost 同源 /v1/cloudrun + SSE"| cloudrun
  envoy -->|"console.plateau.localhost 同源 /v1/devops + SSE"| devops
  envoy -->|"api.plateau.localhost 统一云 API JWT"| rm
  envoy -->|"api.plateau.localhost 统一云 API JWT"| cloudrun
  envoy -->|"api.plateau.localhost 统一云 API JWT"| devops
  envoy -->|"registry.plateau.localhost/v2/token"| devops
  envoy -->|"registry.plateau.localhost"| zot
  envoy -->|"git.plateau.localhost"| forgejo
  envoy -->|"argocd.plateau.localhost"| argocd
  envoy -->|"*.run.plateau.localhost 租户容器流量"| knative
  envoy -->|"admin.plateau.localhost OIDC / 独立 /mcp"| admin
  envoy -->|"admin.plateau.localhost 页面"| adminWeb

  forgejo -->|"OIDC"| identity
  zot -->|"OIDC PKCE + RS256 公钥验签"| identity
  argocd -->|"OIDC PKCE (groups)"| identity
  forgejo -->|"Webhook · .tekton/"| pac
  pac --> buildkit
  buildkit -->|"OCI Digest + buildcache"| zot
  pac -.->|"Run 记录与 Step 日志"| results
  results --> pg
  results --> s3

  ctrl -->|"gRPC 托管 plateau-registry"| rm
  ctrl -->|"投影 Repository / AppProject / Application"| pac
  ctrl -->|"投影 ClusterSecret / AppProject / Application"| argocd
  devops -->|"OIDC Service JWT · 资源树 / 清单 / 事件 / 日志流"| argocd
  devops -->|"只读制品查询"| zot
  devops -->|"归档执行与日志回查"| results
  devops -->|"Git API / Webhook"| forgejo
  argocd -->|"AppProject 同步清单"| k8sApp
  k8sApp -->|"拉取业务镜像"| zot

  admin -->|"gRPC · Service JWT"| identity
  admin -->|"gRPC · Service JWT"| audit
  admin -->|"gRPC · Service JWT"| rm
  rm -->|"gRPC · Service JWT"| identity
  cloudrun -->|"client-go + Knative Typed Client"| knative
  knative -->|"拉取业务镜像"| zot
  knative -.->|"stdout / stderr"| otel

  identity --> pg
  identity --> redis
  identity --> fga
  identity --> nats
  rm --> pg
  rm --> fga
  rm --> nats
  cloudrun --> pg
  cloudrun --> fga
  cloudrun --> nats
  cloudrun -->|"infra/logging 只读查询"| ch
  devops --> fga
  devops --> nats
  otel -->|"otel_logs"| ch
  admin --> fga
  admin --> nats
  nats -->|"批消费"| audit
  audit --> ch
  audit --> fga
```

### 已交付服务与端口规划

本地监听端口统一落在 `20000–20999` 区间，每个应用固定分配 10 个端口（`+0` HTTP、`+1` gRPC、`+2` Web，`+3～+9` 预留）：平台核心服务从 `20000` 起由低到高顺排，外围示范应用从 `20990` 起由高到低倒排。

| 分层 | 应用 | 核心职责 | HTTP | gRPC | Web | 专题文档 |
| --- | --- | --- | --- | --- | --- | --- |
| **公共治理底座** | **Identity（Plateau Account Center）** | 统一自然人注册登录、外部 IdP 联邦、会话管理、CAP 防护、OIDC / OAuth 2.1 Provider（含受信任客户端按需 `groups` 映射）、服务与租户机器身份令牌签发 | `20000` | `20001` | `20002` | [`docs/identity.md`](./docs/identity.md) · [`app/identity/web/README.md`](./app/identity/web/README.md) |
| **公共治理底座** | **Audit** | 全平台 CloudEvents 审计事件批消费入库（ClickHouse）与调用链关联检索服务 | `20010`（运维） | `20011` | `20012`（预留） | — |
| **公共治理底座** | **Admin** | 纯无状态平台运营管理面（全局用户、OAuth 客户端、外部身份源、租户巡检与冻结治理、审计查询与 `/mcp` 工具端点） | `20020` | `20021`（预留） | `20022` | — |
| **云平台控制面** | **ResourceManager** | 多租户顶层资源目录（个人空间与团队 `Organization`、`Project` 生命周期、组织与项目 IAM 授权、项目级 `ServiceAccount` 与多密钥轮换） | `20030` | `20031` | `20032`（预留） | — |
| **云平台控制面** | **Console（Plateau Cloud Console）** | 面向租户的统一云工作台（声明式模块宿主、Catppuccin Latte / Mocha 双主题设计系统、网关同源 OIDC 登录、组织/项目切换、IAM、DevOps 与 CloudRun 控制台） | `20040`（预留） | `20041`（预留） | `20042` | [`app/console/web/DESIGN.md`](./app/console/web/DESIGN.md) |
| **核心云产品** | **CloudRun（PCR）** | 多地域无服务器容器控制面（Knative Serving 实时投影、受管 `Secret` 敏感变量与镜像凭据托管、不可变 `Revision` 百分比切流与预览 Tag、无状态部署故障诊断与 OTel / ClickHouse 应用日志双视图终端） | `20050` | `20051` | `20052`（预留） | — |
| **核心云产品** | **DevOps** | 纯无状态云原生 CI/CD 与制品控制面（多平台 `RepoConn` 接入、`.tekton/` 流水线发现与起步模板、实时/Tekton Results 双源 DAG 与步骤日志、Zot `/v2/token` OpenFGA 动态换票与 Digest 制品聚合、自定义多集群 `Env` 与 Argo CD 部署资源排障） | `20060` | `20061` | `20062`（预留） | — |
| **外围接入示范** | **Blog** | 独立业务站点示范应用（暂停功能维护，Kustomize 部署保留用于展示，`just dev` 默认跳过） | `20990` | `20991` | `20992` | 暂停维护 |

---

## 快速开始

### 前置环境

- **Go 1.27.3+**（以 [`go.mod`](./go.mod) 为准）
- **Docker 与本地 Kubernetes 集群**（推荐 macOS **OrbStack** Kubernetes，或关闭内置 Traefik 的本地 **k3s** `--disable=traefik`）
- **[mise](https://mise.jdx.dev/)**（建议启用 [`mise activate`](https://mise.jdx.dev/getting-started.html#activate-mise)；自动安装 [`mise.toml`](./mise.toml) 锁定的 `just`、`kubectl`、`helm`、`kubebuilder`、`controller-gen`、`setup-envtest`、`tilt`、`buf`、`fga`、`node`、`pnpm`、`golangci-lint`、`prek` 等工具）

### 1. 初始化工具链与依赖

```bash
git clone https://github.com/HoronLee/plateau.git
cd plateau

mise install
just init
```

### 2. 安装集群控制器并启动全栈开发环境

```bash
# 1. 新集群首次执行：从本地 deploy/k8s/vendor/ 与 operators/ 离线幂等安装 cert-manager、trust-manager、Envoy Gateway 及 Knative / Tekton / Argo CD 持久控制面
just k8s::bootstrap

# 2. 启动 Tilt 全栈开发环境（默认跳过暂停维护的 blog 与 meilisearch，传 -- --blog 可按需开启）
just dev
```

首次启动待集群内 `cert-manager` 签发完本地开发根 CA 后，在另一终端执行以下命令将其导入系统信任库，消除浏览器 HTTPS 证书提示：

```bash
just k8s::trust-ca
```

> 本地默认初始管理员由 `deploy/k8s/overlays/local/secrets.yaml` 声明式注入（账号 `admin@plateau.local`，初始密码 `Plateau@2026`，首次登录须按提示修改密码，不在日志输出明文密码）。停止开发负载（保留持久层 Operator、PVC 数据与本地根 CA）可执行 `just dev-down`；停止并清空持久化数据（保留本地根 CA）可执行 `just dev-reset`；彻底卸载整个 Kustomize Overlay 可执行 `just k8s::delete`。若需连接远端开发集群，可在仓库根目录创建未跟踪的 `tilt_config.json`（如 `{"allowed_context": "my-dev-cluster"}`），`Tiltfile` 会自动识别节点架构完成交叉编译。

### 本地访问入口

本地全栈默认经 Envoy Gateway（`:443` HTTPS，`:80` 自动 301 跳转）暴露 RFC 6761 `*.plateau.localhost` 回环域名（主流系统与浏览器原生解析至本地回环地址，无需修改 `/etc/hosts`；若开启系统代理，请将 `*.localhost` 加入 `NO_PROXY`）：

| 入口 | 默认地址 | 说明 |
| --- | --- | --- |
| **Plateau Account Center** | `https://id.plateau.localhost` | 统一登录、个人账号安全设置与 OIDC Provider 入口 |
| **Plateau Cloud Console** | `https://console.plateau.localhost` | 租户统一云工作台（网关托管 OIDC 登录，同源转发 `/v1/resourcemanager`、`/v1/cloudrun`、`/v1/devops` 与 `/userinfo`） |
| **PCP Cloud API** | `https://api.plateau.localhost` | 统一公开云控制面 API（网关边缘 JWT 验签，支持自然人令牌与项目 `ServiceAccount` 凭据调用） |
| **CloudRun 数据面** | `https://*.run.plateau.localhost` | `<服务ID>-<10位短码>` 为主入口，`<标签>--<服务ID>-<10位短码>` 为预览入口；短码按项目和地域生成，服务 ID 和标签不能包含 `--` |
| **Forgejo 代码托管** | `https://git.plateau.localhost` | 默认内建 Git 仓库（接入 Plateau Identity OIDC 自动建号与登录，提交与 PR 的 CI 检查状态直跳 `Plateau Cloud Console` 流水线执行与步骤日志页） |
| **Zot OCI 镜像仓库** | `https://registry.plateau.localhost` | 业务 OCI 制品与 BuildKit 构建缓存仓库（Web UI 接入 Identity OIDC PKCE 登录；`/v2/token` 由 `devops.service` 按 OpenFGA 项目权限动态签发 Bearer 令牌） |
| **Argo CD** | `https://argocd.plateau.localhost` | Kubernetes GitOps 持续交付控制台（接入 Plateau Identity OIDC PKCE 登录，按项目 `AppProject` 与 OIDC `groups` 隔离租户权限） |
| **Platform Admin** | `https://admin.plateau.localhost` | 平台运维管理后台（网关托管 OIDC 登录，`/mcp` 独立路由） |
| **Plateau Blog** | `https://blog.plateau.localhost` | 外围示范站点博客前台与创作工作台（Kustomize 部署默认包含；`just dev` 需传 `-- --blog` 开启） |
| **OpenAPI 文档** | `https://id.plateau.localhost/docs/` · `https://admin.plateau.localhost/docs/` · `https://api.plateau.localhost/docs/resourcemanager/` · `https://api.plateau.localhost/docs/cloudrun/` · `https://api.plateau.localhost/docs/devops/` | 各服务在线 Scalar 接口文档 |
| **Tilt Web UI** | `http://localhost:10350` | 全栈构建进度、服务拓扑与实时日志面板 |
| **Tekton Dashboard** | `http://localhost:19097` | 本地开发排障专用只读 CI 流水线面板（仅 Tilt 本地端口转发，不暴露公开网关路由） |
| **Mailpit** | `http://localhost:8025` | 本地开发邮件捕获箱（查收注册验证与找回密码邮件） |
| **OpenObserve** | `http://localhost:5080` | 本地平台内部运维 Traces / Logs / Metrics 面板（默认 `root@plateau.local` / `Plateau@2026`） |
| **RustFS Console** | `http://localhost:9001` | 内部共享 S3 兼容对象存储与 Tekton Results 构建日志归档管理台（网关域名 `https://s3.plateau.localhost`） |
| **OpenFGA Playground** | `https://play.fga.dev/sandbox/?fga_api_host=127.0.0.1:18080&fga_api_scheme=http` | 关系授权模型可视化调试（Tilt 自动转发 `:18080`） |

---

## Servora 工程实践亮点

Plateau 全栈构建于 [Servora](https://github.com/Servora-Kit/servora) 微服务生态之上，集中展示了多服务单仓（单一根 `go.mod`）的生产级工程规范：

1. **契约优先与全链路代码生成**：所有公开接口统一维护在单一具名 BSR 模块 [`proto/`](./proto)（`buf.build/plateau/plateau`，遵循 AIP-191 单包多服务规范），结合 `go.mod` `tool` 声明的 `protoc-gen-servora-{authn,authz,audit,crud,conf}`、`protoc-gen-go-errors`、`protoc-gen-redact` 与 `protoc-gen-typescript-http` 插件，在 `.proto` 中一次性声明接口认证、多段资源路径授权、异步审计与 AIP 标准 CRUD（支持 PostgreSQL / Ent、ClickHouse、Kubernetes CRD 与内存切片多后端同构过滤、排序、加密游标分页及 `FieldMask` 差量更新，详见 [`docs/crud.md`](./docs/crud.md)）；各服务私有配置隔离在自身 `internal/conf/`，不污染公开契约。
2. **Envoy Gateway 常数级安全策略与流式豁免**：全平台控制面维持常数级 `SecurityPolicy`（2 条控制台 `oidc` + 1 条云 API `jwt`），新增云产品服务仅追加路由前缀而不膨胀策略文件；全局 `BackendTrafficPolicy` 统一管理超时、限流与本地 `401` / `429` 标准 JSON 错误覆写，并通过具名路由规则对容器与流水线实时日志流（SSE）精确豁免请求总超时。
3. **多集群热加载连接池与分职责租户空间**：[`infra/k8s/`](./infra/k8s) 通过带能力标签的 Cluster Secret 热加载多地域 `*rest.Config` 与泛型 `ClientCache[T]`；[`internal/ns/`](./internal/ns) 统一声明 DevOps 管理（`pdo-*`）、CI 构建（`pdoi-*`）、CD 环境（`pdod-*-<环境ID>`）与 CloudRun（`pcr-*`）四类空间归属与防抢占校验，只读查询绝不触发空间创建；[`infra/location/`](./infra/location) 提供零 `google.protobuf.Any` 的 `plateau.location.v1` 共享地域处理器。
4. **两层异步任务（Asynq + LRO）与实验期声明式 MCP**：[`infra/asynq/`](./infra/asynq) 复用现有 Redis 提供命名空间隔离队列与周期 Cron 调度，[`infra/lro/`](./infra/lro) 基于 PostgreSQL `OperationMixin`、15 秒自愈补投与 Redis Pub/Sub 提供零 `Any` 强类型长任务状态机及 SSE 监听；[`cmd/protoc-gen-plateau-mcp/`](./cmd/protoc-gen-plateau-mcp) 与 [`transport/server/mcp/`](./transport/server/mcp) 编译期生成 Draft 2020-12 JSON Schema 并暴露无状态 Streamable HTTP `/mcp` 与 RFC 9728 元数据，联动 OAuth 2.1 权限过滤与工具调用审计（详见 [`docs/mcp.md`](./docs/mcp.md)）。
5. **本地与生产同构的 Kustomize 分层与秒级热更新**：[`deploy/k8s/`](./deploy/k8s) 离线固化 `cert-manager`、`trust-manager`、`Envoy Gateway`、Knative / Tekton / Argo CD 三套 Operator 以及 Forgejo、Zot 官方 Chart 清单；[`Tiltfile`](./Tiltfile) 通过宿主机增量交叉编译加容器内二进制同步实现约 1.5 秒热重启，配合 `prek` 钩子与 CI 强制执行 `CGO_ENABLED=0` 静态构建与生成产物零漂移（`just gen-check`）。

---

## 对外发布产物与仓库结构

外部或独立仓库的微服务可按版本引用以下官方发布产物接入同一工程规范：

| 产物 | 坐标 | 发布触发 | 核心内容 |
| --- | --- | --- | --- |
| **Go 平台公共模块** | `github.com/HoronLee/plateau` | Git tag `v*`（`release.yml`） | `cmd/protoc-gen-plateau-mcp`、`security`（云平台 `Actor` 安全运行时）、`infra/{asynq,k8s,location,logging,lro}`、`transport/{client/grpc,server/asynq,server/mcp}` 与 `api/gen/go/**`（支持 `CGO_ENABLED=0`） |
| **BSR Proto 模块** | `buf.build/plateau/plateau` | `main` 推送与 `v*` tag | `proto/plateau/{security,infra,location,lro,identity,admin,audit,blog,resourcemanager,cloudrun,devops}/**` 公开契约 |
| **前端平台工具包** | `@horonlee/plateau-utils` | Git tag `plateau-utils/v*` | 长耗时操作（`./lro`）SSE 进度监听与领域错误原因守卫（通用 HTTP/SSE/WebSocket 客户端与 AIP CRUD 由 `@servora/proto-utils` 提供） |

### 目录结构

```text
plateau/
├── proto/                      # 单一具名 BSR 公开源 Proto（buf.build/plateau/plateau）
├── api/                        # 公开契约生成产物（api/gen/{go,ts}，前端包 @plateau/api）
├── cmd/                        # 实验期 MCP 代码生成插件（protoc-gen-plateau-mcp，复用 servora/codegen）
├── security/                   # 云平台 Actor 安全运行时（actor、identity、authn、authz/openfga、audit、oidc、cap）
├── internal/                   # 平台内部共享包（internal/ns/ 租户命名空间规则与归属校验）
├── infra/                      # 云平台与孵化期基础设施（多集群 k8s、location 地域处理器、logging 只读日志查询、asynq 队列、lro 长耗时操作）
├── transport/                  # 传输层扩展（服务间 OIDC gRPC 拨号器、Asynq 消费/Cron 服务端、Streamable HTTP MCP）
├── web/packages/plateau-utils/ # 平台前端工具包（@horonlee/plateau-utils：./lro 与领域错误原因守卫）
├── controller/                 # 平台自研 Kubernetes 控制器（devops.plateau.dev/v1alpha1 RepoConn / Env / Application CRD 与 Manager，共用根 go.mod）
├── app/                        # 平台核心微服务、云控制台与示范业务应用
│   ├── identity/               # 统一身份与账号中心（Go service + Next.js web）
│   ├── audit/                  # 全平台问责审计服务（Go service）
│   ├── admin/                  # 纯无状态平台运维控制面（Go service + Vue Vben web）
│   ├── resourcemanager/        # 多租户组织、项目、IAM 与服务账号控制面（Go service）
│   ├── console/                # 租户统一云工作台（React 19 + TanStack Router/Query + shadcn/ui + Shiki + wterm web）
│   ├── cloudrun/               # 无服务器容器云产品控制面（Go service · Knative Serving 多集群编排）
│   ├── devops/                 # 云原生 CI/CD 与制品控制面（Go service · Tekton + Argo CD + Zot）
│   └── blog/                   # 外围示范博客应用（Go service + Nuxt web，暂停维护）
├── manifests/                  # OpenFGA 授权模型、元组与通用校验脚本
├── deploy/                     # 框架级多阶段 Dockerfile（docker/）与 Kustomize 清单（k8s/{vendor,operators,infra,otel,apps,controller,devops,gateway,overlays}）
├── just/                       # 共享 Just 构建、K8s、控制器与服务/前端任务编排
├── Tiltfile                    # Kubernetes 全栈开发编排与 Go 秒级热更新入口
└── docs/                       # 平台专项架构与开发文档
```

---

## 常用命令与文档导航

### 常用命令

| 命令 | 说明 |
| --- | --- |
| `just init` | 安装 mise 工具链、Git 钩子与全部工作区前后端依赖 |
| `just controller::version` / `just controller::create-api` | 查看控制器工具版本 / 在 `controller/` 原地通过 Kubebuilder 新增 API 类型与 `envtest` 测试并同步外部清单 |
| `just controller::generate` / `just controller::manifests` / `just controller::test` | 根据 `controller/` 中的 Go 类型生成 DeepCopy / 生成 `deploy/k8s/controller/` CRD 与 RBAC / 通过 `setup-envtest` 运行控制器测试 |
| `just k8s::bootstrap` / `just k8s::vendor` | 离线幂等安装 `cert-manager`、`trust-manager`、`Envoy Gateway` 及 Knative / Tekton / Argo CD 三套持久控制面 / 拉取更新上游控制器与官方 Chart 清单 |
| `just k8s::trust-ca` / `just k8s::validate` | 导入本地集群开发根 CA / 渲染校验 `operators/overlays/{local,prod}` 与 `overlays/{local,prod}` Kustomize 清单 |
| `just dev` / `just dev-down` / `just dev-reset` | 启动交互式 Tilt 全栈开发环境（默认跳过 `blog` 与 `meilisearch`，支持 `just dev -- --blog`）/ 停止负载并保留持久化数据与根 CA / 停止负载并清空持久化 PVC 数据（保留根 CA） |
| `just web::<name>::dev` | 单独启动指定前端本地热重载（`identity` / `admin` / `console` / `blog`） |
| `just gen` / `just conf` / `just gen-check` | 生成公开 Proto / 服务私有配置 / Ent / Wire / OpenAPI 产物并校验零漂移 |
| `just service::identity::keygen` / `just service::devops::keygen` | 幂等生成与校验 Identity OIDC 签名密钥或 DevOps Zot `/v2/token` 换票密钥对 |
| `just test` / `just lint` | 运行全仓 Go 竞态测试（`-race -count=1`）/ 执行 TS、Proto 与 Go 静态检查 |
| `just openfga-model-test` / `just openfga-model-apply` | 运行 OpenFGA 授权模型单元测试 / 推送模型至运行实例 |
| `just web::lint` / `just web::test` / `just web::build` | 统一执行全部前端静态检查、单元测试与生产构建 |

### 文档导航

- Kubernetes 与 Envoy Gateway 部署编排说明：[`deploy/k8s/README.md`](./deploy/k8s/README.md)
- 云控制台视觉与组件设计系统（Catppuccin Cloud Console）：[`app/console/web/DESIGN.md`](./app/console/web/DESIGN.md)
- 声明式 MCP 平台工具包与 `protoc-gen-plateau-mcp`：[`docs/mcp.md`](./docs/mcp.md)
- AIP 标准 CRUD 生态与 `protoc-gen-servora-crud`：[`docs/crud.md`](./docs/crud.md)
- Identity（Plateau Account Center）认证、授权、外部 IdP 与服务调用：[`docs/identity.md`](./docs/identity.md)
- Identity Web 本地开发与同源转发说明：[`app/identity/web/README.md`](./app/identity/web/README.md)

## 鸣谢

- 感谢 [Servora](https://github.com/Servora-Kit/servora) 与 [go-kratos](https://github.com/go-kratos/kratos) 提供核心微服务框架与传输能力支撑。
- 感谢 [Envoy Gateway](https://gateway.envoyproxy.io/)、[Knative](https://knative.dev/)、[Tekton](https://tekton.dev/)、[BuildKit](https://github.com/moby/buildkit)、[Argo CD](https://argo-cd.readthedocs.io/)、[Forgejo](https://forgejo.org/)、[Zot](https://zotregistry.dev/)、[Kubebuilder](https://book.kubebuilder.io/)、[cert-manager](https://cert-manager.io/)、[OpenFGA](https://openfga.dev/)、[Asynq](https://github.com/hibiken/asynq)、[Model Context Protocol Go SDK](https://github.com/modelcontextprotocol/go-sdk)、[TanStack](https://tanstack.com/)、[shadcn/ui](https://ui.shadcn.com/)、[Shiki](https://shiki.style/)、[wterm](https://wterm.dev/)、[Vue Vben Admin](https://github.com/vbenjs/vue-vben-admin)、[Next.js](https://nextjs.org/)、[ClickHouse](https://clickhouse.com/) 与开源社区的支持。

## 许可证

Apache License 2.0，详见 [`LICENSE`](./LICENSE)。
