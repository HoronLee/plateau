## 编码规范

- 永远不能因为单元测试需要而定义没必要的私有方法和变量

## 本地端口

- 本地应用端口统一落在 `20000–20999` 区间（避开 k3s / containerd `10010` 及 `10248–10259` 等系统占用端口），每个应用固定分配 10 个端口：`+0` HTTP、`+1` gRPC、`+2` Web，`+3～+9` 预留。平台核心服务从 `20000` 起由低到高顺排（Identity、Audit、Admin、ResourceManager、Console、CloudRun、DevOps，新增平台核心服务从 `20070` 起顺延）；外围/站点业务应用从 `20990` 起由高到低倒排（Blog 占用 `20990–20999`，后续同类应用从 `20980` 往前排），互不挤占顺延编号。
- 此约定用于本地监听和容器服务端口规划；共享中间件端口和生产公开网关端口不受影响。同一应用的宿主机单跑与本地端口转发不可同时占用相同端口。
- 本地全栈开发默认在 Kubernetes（OrbStack / 本地 k3s）中通过 Envoy Gateway（`:443` HTTPS，`:80` 自动 301 跳转，由 `cert-manager` 自签本地根 CA 签发通配证书）暴露 RFC 6761 回环域名 `https://id.plateau.localhost`、`https://admin.plateau.localhost`、`https://console.plateau.localhost`、`https://blog.plateau.localhost`、`https://api.plateau.localhost`、`https://s3.plateau.localhost`、`https://git.plateau.localhost`、`https://registry.plateau.localhost`、`https://argocd.plateau.localhost` 及租户容器数据面泛域名 `https://*.run.plateau.localhost`（免改 `/etc/hosts`），各应用自身监听端口仍保持 `20000–20999` 分配不变。Web 的 dev 与 preview/start 默认共用 Web 端口，不同时启动。改动公开入口时，同步对应 `*_PUBLIC_ORIGIN`、Web 端口和网关路由配置。

| 应用 | 端口段 | HTTP | gRPC | Web |
| --- | --- | --- | --- | --- |
| Identity（Plateau Account Center） | 20000–20009 | 20000 | 20001 | 20002 |
| Audit | 20010–20019 | 20010（内部运维） | 20011 | 20012（预留） |
| Admin | 20020–20029 | 20020 | 20021（预留） | 20022 |
| ResourceManager | 20030–20039 | 20030 | 20031 | 20032（预留） |
| Console（Plateau Cloud Console） | 20040–20049 | 20040（预留） | 20041（预留） | 20042 |
| CloudRun | 20050–20059 | 20050 | 20051 | 20052（预留） |
| DevOps | 20060–20069 | 20060 | 20061 | 20062（预留） |
| Blog（倒排，暂停维护） | 20990–20999 | 20990 | 20991 | 20992 |

## 目录结构

- `proto/` 公开源 Proto 定义（单一 BSR 模块 `buf.build/plateau/plateau`，公开 `.proto` 统一位于 `proto/plateau/{security,infra,location,lro,identity,admin,audit,blog,resourcemanager,cloudrun,devops}/**/v1`；通用 `crud`、安全注解/错误及通用中间件配置契约由 `buf.build/servora/servora` 提供；七个对外业务域 `identity`、`admin`、`audit`、`blog`、`resourcemanager`、`cloudrun`、`devops` 统一遵循 AIP-191 单包多 service `plateau.<domain>.v1` 与简洁资源文件名，不带 `_service` 后缀）
- `api/` 平台领域 Proto 生成产物（详见 [api/AGENTS.md](api/AGENTS.md)）
  - `gen/go/` 所有微服务的 Go Proto 生成输出目录
  - `gen/ts/` 所有微服务的 TypeScript Proto 生成输出目录
  - `gen/package.json` 管理共享 TS 包依赖与 exports
- `app/` 平台微服务，均在 `app/{ServiceName}/` 下（服务结构见 [app/AGENTS.md](app/AGENTS.md)；各服务私有运行时配置 Proto 位于自身 `app/{ServiceName}/service/internal/conf/`）
- `controller/` 平台自研 Kubernetes 控制器（共用仓库唯一根 `go.mod`，保留 Kubebuilder `PROJECT`、`api/devops/v1alpha1`、`internal/controller` 与 `cmd/main.go`，CRD 与 RBAC 清单直接生成至 `deploy/k8s/controller/`）
- `cmd/` 平台级命令工具
  - `protoc-gen-plateau-mcp/` 实验期 MCP 代码生成插件（直接复用 `github.com/Servora-Kit/servora/codegen/{optionmerge,ruleplan,plugintest}`）；与 `protoc-gen-servora-{authn,authz,audit,crud}` 等其余 protoc 插件统一在根 `go.mod` `tool` 声明，由 buf 模板经 `go tool` 调用
- `security/` 云平台安全运行时生态：`actor.go`、`identity.go`、`client_meta.go`、`password/`、`safehttp/`、`authn/<implementation>`、`authz/openfga`、`audit/`（含 `audit/nats/`）、`oidc/`、`cap/`；零业务身份耦合的底层令牌、会话、回环识别、目标解析与安全错误统一消费 `github.com/Servora-Kit/servora/security/*`
- `internal/ns/` 声明 DevOps 管理、CI、CD 环境和 CloudRun 的空间规则，后端与控制器统一使用；契约见 [Kubernetes 规范](.trellis/spec/plateau/infra/k8s.md)。
- `infra/` 云平台与孵化期基础设施：`k8s/`（基础客户端、Labeled Cluster Secret 多集群热加载连接池与租户命名空间生命周期）、`location/`（后端中立的零 `Any` `plateau.location.v1` 共享只读地域处理器）、`logging/`（业务无关的只读 ClickHouse `otel_logs` 进程内日志查询器）、`asynq/`（实验期命名空间任务入队客户端与双模编解码）、`lro/`（含 `lro/ent/` 17 列 `OperationMixin`、零 `Any` 强类型 LRO 状态机与 SSE 处理器）；通用数据库（`entgo`、`gorm`）、缓存、消息队列（`nats`）、对象存储、搜索引擎、OpenFGA 与 ClickHouse 适配统一按需引入 `github.com/Servora-Kit/servora/infra/*` 独立子模块
- `transport/` 平台传输扩展：`client/grpc/` 服务间 OIDC `client_credentials` 出站 gRPC 拨号器与客户端构造辅助（委托 `servora/transport/client/grpc.DialClient`），`server/asynq/` 实验期 Asynq 任务消费与周期调度服务端，`server/mcp/` 实验期无状态 Streamable HTTP MCP 服务端适配（详见 [`docs/mcp.md`](docs/mcp.md)）；跨服务下游错误映射、泛型路由规则合并及 `server/nats` 统一消费 `github.com/Servora-Kit/servora/transport/*`
- `web/packages/plateau-utils/` 平台前端工具包 `@horonlee/plateau-utils`（导出 `.` / `./lro`、`./error-reasons/*`，承载孵化期 LRO 等云平台前端共享能力；通用 HTTP/SSE/WebSocket 客户端与 AIP CRUD 统一消费 `@servora/proto-utils`，见 [plateau-utils 规范](.trellis/spec/web/plateau-utils/index.md)）
- `just/` 平台共享 Just settings、registry、`k8s`、`controller` 与 service/web 实现
- `manifests/` 平台授权模型与通用脚本（`openfga/`、`scripts/{openfga,ci}/`；K8s 中间件初始化脚本与本地内部 OTel Collector 配置归口于 `deploy/k8s/infra/configs/`，工作负载集群节点 OTel 采集编排归口于 `deploy/k8s/otel/`）
- `deploy/` 容器化构建与 Kubernetes 部署编排（`docker/` 框架级多阶段 Dockerfile，`k8s/` 原生 Kustomize 分层含 `vendor/`、`operators/`、`infra/`、`otel/`、`apps/`、`controller/`、`devops/`、`gateway/` 与 `overlays/{local,prod}/`）
- `docs/adr/` 架构决策记录
- `skills/` 可向 Servora 上游沉淀的通用工程与微服务架构 Agent Skills 单一事实源（`sva-micro-layout`、`sva-svc-layout`，通过相对软链接挂载至 `.agents/skills/`、`.claude/skills/`、`.omp/skills/`）
- `justfile` 项目级 Just 命令入口
- `Tiltfile` 本地与远程开发集群全栈编排入口（宿主机增量交叉编译 + 容器内秒级热更新，默认跳过暂停维护的 `blog` 与 `meilisearch`，可通过 `just dev -- --blog` 或未跟踪的 `tilt_config.json` `enable_blog: true` 按需开启）
- `mise.toml` 固定 CLI 工具版本（buf、gopls、golangci-lint、helm、just、fga、kubectl、kubebuilder、controller-gen、setup-envtest、tilt、prek、node、pnpm）；Go 版本以 `go.mod` 为准
- `prek.toml` 根 Git 钩子配置（`pre-commit` / `pre-push` / `commit-msg`）；`app/admin/web/prek.toml` 为 Vben 子项目钩子配置
- `pnpm-workspace.yaml` 统一纳管 `api/gen`、平台原生 Web 与 `web/packages/*`；`app/admin/web` 保留 Vben 独立 workspace 和 lockfile，并通过 `link:` 引用 `@plateau/api`、`@horonlee/plateau-utils`
- `pnpm-lock.yaml` Platform workspace 共享依赖锁文件
- `buf.yaml` Buf v2 多模块 Workspace：具名公开模块 `proto`（`buf.build/plateau/plateau`）与各服务无名私有配置模块 `app/*/service/internal/conf`、依赖以及 lint / breaking 规则（`0.x` 阶段关闭 `prek.toml`、`ci.yml`、`buf-ci.yml` 三处自动 breaking 拦截，保留 `FILE` 规则供手动执行 `just breaking`，待 `v1.0.0` 发布前恢复）
- `buf.go.gen.yaml` 项目级统一 Go 生成配置（仅针对公开 `proto` 模块）
- `buf.conf.gen.yaml` 服务私有配置 Proto 生成模板（`clean: true`，输出至各服务 `internal/conf/gen/`，启用 `protoc-gen-go`、`protoc-gen-validate`、`protoc-gen-redact`、`protoc-gen-servora-conf`，由 `just conf` / `just service::<name>::gen-conf` 驱动）
- `buf.typescript.gen.yaml` 项目级统一 TypeScript 生成配置（仅针对公开 `proto` 模块，输出 `@plateau/api` 的 `api/gen/ts` 及 `@horonlee/plateau-utils` 的 `web/packages/plateau-utils/src/gen`）
- `buf.openapi.gen.yaml` 仓库根级唯一 OpenAPI 生成模板（输出至各服务 `internal/assets/openapi.yaml`，由 `just/service.just` 按各服务显式声明的 `OPENAPI_PROTO_PATHS` 过滤调用；未声明时跳过，如纯内部服务 `audit`）
- `buf.es.gen.yaml` 已停用并全部注释，仅保留作 Protobuf-ES 配置参考
- `go.mod`、`go.sum` 统一管理平台根代码、`api/gen/go`、`controller` 与各服务 Go 后端的依赖
- 生产构建统一执行 `CGO_ENABLED=0` 门禁（三处一致：`just/service.just` `_build` 默认值、`prek.toml` `pre-push` `go-build-nocgo`、`.github/workflows/ci.yml` `go` 任务）；`just test` 保持默认 CGO 环境以支持 `-race` 与测试专用 `mattn/go-sqlite3`
- 跨仓源码联调（如与 Servora）可在本地共同父目录自建 `go.work` / `pnpm-workspace.yaml`，不提交到仓库；父级 pnpm workspace 需排除 `plateau/app/admin/web`。仓库门禁以 `GOWORK=off` 的独立检查为准，联调通过不等同于门禁通过
- `.mcp.json` 项目级 MCP 服务声明

## 命令

```bash
just init              # mise install + prek install + 前后端依赖安装
just k8s::bootstrap    # 从 deploy/k8s/vendor/ 与 operators/ 离线幂等安装 cert-manager、trust-manager、Envoy Gateway 及 Knative / Tekton / Argo CD 三套 Operator 控制面
just k8s::vendor       # 拉取上游控制器与官方 Helm Chart 清单更新 deploy/k8s/vendor/
just k8s::validate     # 渲染校验 deploy/k8s/{operators/,}overlays/{local,prod} Kustomize 清单
just k8s::trust-ca     # 将集群签发的本地开发根 CA 导入系统信任库
just k8s::apply        # 应用指定 Kustomize overlay（默认 local，生产传 prod）
just k8s::delete       # 卸载指定 Kustomize overlay
just dev               # tilt up 启动全栈开发环境（默认跳过 blog 与 meilisearch；传 -- --blog 按需开启）
just dev-down          # tilt down 停止全部运行态负载（保留持久层 Operator、PVC 数据与本地根 CA；开了 blog 时传 -- --blog）
just dev-reset         # tilt down -- --purge-data 停止全部负载并清空持久化 PVC 数据（保留本地根 CA）
just controller::generate
just controller::manifests
just controller::test  # 通过 setup-envtest 运行控制器 envtest 测试套件
just gen
just conf              # 生成各服务 internal/conf 私有配置代码
just gen-check         # GOWORK=off 下校验生成产物无漂移
just wire
just test              # go test -race -count=1 ./...
just lint
just fmt-proto-check
just breaking          # 手动对比 BUF_BREAKING_AGAINST（默认 .git#ref=origin/main；0.x 关闭自动拦截，v1.0.0 恢复）
just api-ts-check
just service::identity::keygen
just service::devops::keygen
just openfga-model-validate
just openfga-model-test
just openfga-model-apply
just openfga-tuple-sync
just openfga-setup     # openfga-init + openfga-tuple-sync
just web::identity::dev
just web::admin::dev
just web::console::dev
just web::build
just web::lint
just web::test
```

`api/gen`、平台原生 Web 与 `web/packages/*` 共用根 pnpm workspace 和 lockfile；Vben Admin 在 `app/admin/web` 中独立安装依赖。新增平台服务参考 `app/identity`、`app/admin` 与 [app/AGENTS.md](app/AGENTS.md)。

<!-- TRELLIS:START -->
# Trellis Instructions

These instructions are for AI assistants working in this project.

This project is managed by Trellis. The working knowledge you need lives under `.trellis/`:

- `.trellis/workflow.md` — development phases, when to create tasks, skill routing
- `.trellis/spec/` — package- and layer-scoped coding guidelines (read before writing code in a given layer)
- `.trellis/workspace/` — per-developer journals and session traces
- `.trellis/tasks/` — active and archived tasks (PRDs, research, jsonl context)

If a Trellis command is available on your platform (e.g. `/trellis:finish-work`, `/trellis:continue`), prefer it over manual steps. Not every platform exposes every command.

If you're using Codex or another agent-capable tool, additional project-scoped helpers may live in:
- `.agents/skills/` — reusable Trellis skills
- `.codex/agents/` — optional custom subagents

Managed by Trellis. Edits outside this block are preserved; edits inside may be overwritten by a future `trellis update`.

<!-- TRELLIS:END -->

<!-- gitnexus:start -->
# GitNexus — Code Intelligence

This project is indexed by GitNexus as **plateau** (27625 symbols, 63558 relationships, 332 execution flows).

> Index stale? Run `node .gitnexus/run.cjs analyze --index-only` from the project root — it auto-selects an available runner. No `.gitnexus/run.cjs` yet? Bootstrap with `npx`, `bunx`, or `pnpm dlx` — e.g. `bunx gitnexus@latest analyze` (npm 11 npx crash; #1939).

## Always Do

- **MUST run impact before editing.** Use `impact({target: "symbolName", direction: "upstream"})` or `node .gitnexus/run.cjs impact "symbolName" --direction upstream --repo .`; report callers, processes, and risk. Never substitute grep for graph analysis.
- **MUST analyze graph changes before committing.** Use `detect_changes({scope: "all"})` (MCP) or `node .gitnexus/run.cjs detect-changes --scope all --repo .` (CLI fallback). `partial: true` or `truncated: true` is not a clean check — a zero means unseen, not unaffected; re-run it. For regression review: `detect_changes({scope: "compare", base_ref: "main"})` or `node .gitnexus/run.cjs detect-changes --scope compare --base-ref "main" --repo .`.
- MUST warn on HIGH/CRITICAL `risk` pre-edit; never use `riskSharedAxes` to waive a HIGH/CRITICAL `risk` warning. Compare File/symbol: MCP File omits axes; Graph-RAG expands File.
- **MUST treat `risk: UNKNOWN` as unresolved, not as low.** An empty caller set is not evidence the symbol is unused — it can also mean the callers are not resolvable by the index (plain-object property access, dynamic dispatch, cross-language calls). `impact` pairs `UNKNOWN` with a `riskNote` saying so. Confirm with a text search before treating the symbol as safe to change or delete; do not proceed on the strength of a zero.
- **MUST use `query({search_query: "concept"})` for concepts/flows, `context({name: "symbolName"})` for a named symbol, or `impact` for blast radius, on read-only callers, dependencies, imports, or execution flow.** Graph first; text search only for empty/`UNKNOWN`/literals.
- For security review, `explain({target: "fileOrSymbol"})` lists taint findings (source→sink flows; needs `analyze --pdg`).

## Never Do

- NEVER edit a function, class, or method before MCP/CLI impact analysis.
- NEVER ignore HIGH or CRITICAL risk warnings from impact analysis, and never read `UNKNOWN` as an all-clear — it means the walk could not answer, which is the one verdict that requires confirming by other means.
- NEVER rename symbols with find-and-replace — use `rename` which understands the call graph.
- NEVER commit before MCP/CLI graph change analysis.

## Resources

| Resource | Use for |
| --- | --- |
| `gitnexus://repo/plateau/context` | Codebase overview, check index freshness |
| `gitnexus://repo/plateau/clusters` | All functional areas |
| `gitnexus://repo/plateau/processes` | All execution flows |
| `gitnexus://repo/plateau/process/{name}` | Step-by-step execution trace |

## CLI

| Task | Read this skill file |
| --- | --- |
| Understand architecture / "How does X work?" | `.claude/skills/gitnexus-exploring/SKILL.md` |
| Blast radius / "What breaks if I change X?" | `.claude/skills/gitnexus-impact-analysis/SKILL.md` |
| Trace bugs / "Why is X failing?" | `.claude/skills/gitnexus-debugging/SKILL.md` |
| Rename / extract / split / refactor | `.claude/skills/gitnexus-refactoring/SKILL.md` |
| Tools, resources, schema reference | `.claude/skills/gitnexus-guide/SKILL.md` |
| Index, status, clean, wiki CLI commands | `.claude/skills/gitnexus-cli/SKILL.md` |

<!-- gitnexus:end -->
