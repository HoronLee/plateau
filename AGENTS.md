# Plateau Framework

这是单机交付模板。先读 [README](README.md) 了解开发与交付入口，按改动范围从 [规范索引](.trellis/spec/index.md) 选主题。历史任务、主线部署和上游示例不定义本分支的运行方式。

- 从本仓根目录工作，Go 命令设 `GOWORK=off`；不修改父级工作区。所有 Go 服务共享根 `go.mod`，生产代码保持 `CGO_ENABLED=0` 可编译。不要为单测引入不必要的私有方法或变量。
- 新增应用、调整端口或 Just 编排时读 [sva-micro-layout](skills/sva-micro-layout/SKILL.md)；修改服务分层、Wire 或原生 HTTP 端点时读 [sva-svc-layout](skills/sva-svc-layout/SKILL.md)。服务端点以本分支的[开发约定](.trellis/spec/plateau/project/development.md)为准。

## 本地端口

每个应用分配 `20000–20999` 中连续 10 个端口：`+0` HTTP、`+1` gRPC、`+2` Web，其余预留。核心应用从 `20030` 起顺排，独立站点从 `20990` 起倒排，不重排已有编号。Web dev 与 preview 共用端口。

| 应用 | 端口段 | HTTP | gRPC | Web |
| --- | --- | --- | --- | --- |
| Identity（Plateau Account Center） | 20000–20009 | 20000 | 20001 | 20002 |
| Audit | 20010–20019 | 20010（内部运维） | 20011 | 20012（预留） |
| Admin | 20020–20029 | 20020 | 20021（预留） | 20022 |

Caddy 本地开发仅绑定 `127.0.0.1:80` 提供 HTTP，生产使用 80/443 和 HTTPS。切换工作树前停止原环境；冲突时报告占用者，不杀其他进程或自动换端口。变更入口同步 Caddy、公开 origin、OIDC 回调和 MCP resource；内部地址不得替代 issuer。

## 目录结构

- [app/](app/AGENTS.md)：Identity、Admin、Audit；跨服务仅使用公开契约。浏览器由各自 Go 服务维护会话，Caddy 不认证。改登录或授权时读 [Identity](.trellis/spec/identity/index.md) 与 [Admin](.trellis/spec/admin/backend.md)。
- `proto/plateau/` 是公开源，[api/gen/](api/AGENTS.md) 是生成输出；私有配置放 `app/<name>/service/internal/conf/`。改源后生成，不手改 Go/TS、OpenAPI、Ent 或 Wire 产物。
- `security/` 保留 Actor、认证、授权和审计；`infra/` 提供 Asynq、LRO；`transport/` 提供 gRPC 拨号、Asynq 和 [MCP](docs/mcp.md) 服务端。`cmd/protoc-gen-plateau-mcp/` 通过根 `go.mod` 的 `tool` 声明调用。
- 根 pnpm workspace 管理 `api/gen`、Identity Web 和 `web/packages/plateau-utils/`；`app/admin/web` 使用独立 workspace、锁文件及 `link:` 依赖。
- [Just](just/AGENTS.md) 统一注册构建入口；[manifests](manifests/AGENTS.md) 管理 OpenFGA 模型、元组与脚本。开发使用 `docker-compose.yaml` + `dekit.yaml`，交付使用 `deploy/compose/docker-compose.prod.yaml`。两套环境文件、密钥与数据卷隔离，均不提交。

## 命令

```bash
export GOWORK=off
just init                           # 安装工具和依赖，首次开发另行手动复制 .env.example 到 .env
just dev                            # 后台启动，等待初始化和就绪
just dev-ui                         # 附加现有进程
dekit ls --json
dekit why admin --json
dekit logs admin -n 30 --json
dekit restart admin --wait --wait-timeout 90s
just dev-down                       # 保留卷
```

按改动选择检查：公开契约 `just api`，完整生成 `just gen`，干净候选版本 `just gen-check`；`just lint`、`just fmt-proto-check`、`just openfga-model-test`、`just web::lint`、`just web::test`、`just web::build` 和受影响 Go 包单测。CI 只验证，不向上游 BSR 或 npm 发布。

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
