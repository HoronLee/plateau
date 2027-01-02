# Journal - HoronLee (Part 1)

> AI development session journal
> Started: 2026-09-13

---


## Session 1: 建立项目规范并完成 0 号任务收尾
<!-- trellis-session: v=2 fp=e81746b51adece27 -->

**Date**: 2026-09-13
**Task**: 建立项目规范并完成 0 号任务收尾
**Package**: plateau
**Branch**: `main`

### Summary

完成 OpenSpec 到 Trellis 的项目规范建设、业务 spec 目录扁平化、工作提交及任务归档；开发者和 AI 共用同一套规范。

### Main Changes

- 形成 11 个 package、80 份规范；落实服务 layout/layers、biz/data 写法、CRUD 使用以及平台与母框架边界。
- 六个业务 package 的 21 份 Markdown 直接放在包根；更新配置说明、全部引用及本地包根索引发现。
- 核对 69 份历史规范的 467 条 Requirement、974 个 Scenario，明确静态存在、过时与未验收边界。
- 0 号任务已归档至 .trellis/tasks/archive/2026-09/00-bootstrap-guidelines，归档相对链接与 JSONL 已复核；会话绑定已解除。
- 保留无关 .gitignore 与 .mcp.json 的暂存状态；未推送，未改业务源码、生成物、联调配置及历史 OpenSpec。

### Git Commits

| Hash | Message |
|------|---------|
| `e5161916894940cae9d213f0d3f76f01d9a4d115` | chore(trellis): 初始化工作流并建立项目开发规范 |

### Testing

- [OK] 8 项 Python 发现回归、脚本语法检查和 just --fmt --check 通过。
- [OK] 归档前后 100 份 Markdown、5077 个本地链接均有效；80 份规范均有主题索引。
- [OK] implement/check 各六条清单有效，归档后两角色各完整读取九份文档、82416 bytes，无缺失或截断；不等同于原生 hook 事件验收。
- [OK] 此前定向 go test ./security/... ./infra/... ./cmd/... 通过；未运行完整产品 lint 或真实业务端到端验证。
- [OK] 工作及归档提交前 git diff --check 与 git diff --cached --check 通过。

### Status

[OK] **Completed**

### Next Steps

- 后续 Trellis 更新时复核 packages_context.py 的包根索引兼容；新增业务规范延续包根 index.md 与实际主题布局。


## Session 2: Servora 与 Plateau 统一为单 Go module
<!-- trellis-session: v=2 fp=d318a9c47417d10e -->

**Date**: 2026-09-15
**Task**: Servora 与 Plateau 统一为单 Go module
**Package**: plateau
**Branch**: `main`

### Summary

Servora 合并生成代码到根 module、发布 v0.9.7 并验证 Buf CI 自动维护 BSR labels；Plateau 合并 API 与三个服务到根 module，移除仓库 go.work，修正 Just/Go tools/集成测试入口并同步可执行规范。

### Git Commits

| Hash | Message |
|------|---------|
| `1d331c0d` | refactor(go)!: 合并生成代码到根模块 |
| `d1aab7dc` | docs(api): clarify automatic BSR publishing |
| `1f907e0a` | refactor(go)!: 合并平台后端到根模块 |

### Testing

- [OK] 两仓固定 Go 1.27.0 且 GOWORK=off 的 tidy/list/build/lint/generation 门禁通过。
- [OK] Plateau 排除既有 IAM 配置基线项后的全仓短测试、三个 leaf build/lint 与 Example SQLite 集成测试通过。

### Status

[OK] **Completed**

### Next Steps

- 保留 Admin 初始化与 spec 重组的并行工作区改动，另行完成对应任务。


## Session 3: 配置契约修复与 Servora v0.9.9 发布
<!-- trellis-session: v=2 fp=2d743d62ddd01906 -->

**Date**: 2026-09-23
**Task**: 配置契约修复与 Servora v0.9.9 发布
**Package**: servora
**Branch**: `main`

### Summary

完成两仓配置契约提交，发布 Servora v0.9.9，验证 Plateau 正式依赖并归档任务。

### Main Changes

- 配置处理统一为 Apply；修复默认值、必填、集合、跨包和失败清理，相关说明使用易读中文。
- Servora main 与 v0.9.9 标签已推送，GitHub Release 和 BSR 发布成功；Plateau Go 依赖与插件版本升级为 v0.9.9，BSR 保留默认引用并由锁文件固定。

### Git Commits

| Hash | Message |
|------|---------|
| `fe93c3d397cb228d9e3213711ef227f83ae9cc08` | fix(conf)!: 统一配置应用契约 |
| `0cf02934` | refactor(conf)!: 接入统一配置应用契约 |
| `d25ff73a` | build(deps): 升级 Servora 至 v0.9.9 |

### Testing

- [OK] Servora 本地753项短测试通过；远端 main CI、Release 与 Buf CI 成功。
- [OK] Plateau GOWORK=off 的 list/build、257项短测试、根目录及服务 lint、三个服务构建、TypeScript检查与 Example真实HTTP请求均通过。

### Status

[OK] **Completed**

### Next Steps

- 第三仓 servora-example 升级时需要迁移 logger.New 的三个返回值；本次未修改该仓。


## Session 4: Go 1.27.3 升级与 etcd 重试修复
<!-- trellis-session: v=2 fp=d1d280e04dc95e8c -->

**Date**: 2026-11-09
**Task**: Go 1.27.3 升级与 etcd 重试修复
**Package**: plateau
**Branch**: `main`

### Summary

完成三个本地模块 Go 1.27.3 升级和指定语法优化，移除旧示例工作区成员，修复 etcd 重试通知及既有集成 fixture；四仓业务改动已提交，任务已归档。

### Main Changes

- Plateau、Servora、TCP 模块及父级 go.work 升至 Go 1.27.3；servora-example 四成员移出，仅本机工作区修改，不提交父级 go.work。
- 迁移 new(expr)、errors.AsType、strings.CutPrefix；删除四个私有取址 helper；修复 SQLite fixture 构造参数与 etcd 失败信号通道。
- GitNexus/OpenSSL 临时绕过及永久修复待办记录到 nix-config/TODO.md；nix-config 的 Zed 设置改动保持未提交。
- 任务归档至 .trellis/tasks/archive/2026-11/11-08-go-1-27-3-upgrade；直接 main 任务使用 skip-branch-validation，补齐未跟踪目录造成的自动归档提交失败，并修复归档上下文引用。

### Git Commits

| Hash | Message |
|------|---------|
| `3f87fe124579306dab20a7514f5977e38317948e` | build: 升级 Go 1.27.3 并精简语法 |
| `599252632613439266bf08b6c7524d23a1a838d8` | build: 升级 Go 1.27.3 并精简语法 |
| `265559baa8eb3534629a861e5f21f29847093d1b` | fix(registry): 明确 etcd 心跳失败重试信号 |
| `cb9d326a477dc56384cdff185a87a6e68e44f630` | chore(go): upgrade to Go 1.27.3 |
| `945e282a5ff1ea9cfb5b9a24cf26e1f41b305951` | docs: note GitNexus OpenSSL workaround |

### Testing

- [OK] Plateau 独立 build、27 个测试包的 short/race 测试与全仓 lint 通过。
- [OK] Servora 独立 build、45 个测试包的 short/race 测试与全仓 lint 通过；etcd 故障注入 20 轮通过。
- [OK] TCP build/test、三模块工作区 build、真实 SQLite integration、CLI/插件生成执行和服务二进制 smoke 均通过。
- [OK] CGO 验证按命令临时使用 Xcode clang/SDK；已恢复同版本 Nacos 缓存并清理旧构建索引；无依赖升级和全局配置修改。

### Status

[OK] **Completed**

### Next Steps

- GitNexus/OpenSSL 永久修复另见 nix-config/TODO.md；本任务不发布版本标签。


## Session 5: 完成 10-18-admin-v1-iam 实现、会话过滤公共化与结项归档
<!-- trellis-session: v=2 fp=9e400984387928ea -->

**Date**: 2026-11-12
**Task**: 完成 10-18-admin-v1-iam 实现、会话过滤公共化与结项归档
**Package**: plateau
**Branch**: `main`

### Summary

完成 IAM 用户软删除/恢复/永久删除、管理建号与发信拆分、首次改密、自助删除及 IAM Web 交互；提炼 security/session.NewFilter 三类路径防护并清理 *bootstrap.Runtime 误注入与冗余判空；通过全量单元/集成测试与 lint 并归档任务。

### Git Commits

| Hash | Message |
|------|---------|
| `1b44d10a` | feat(security): 统一浏览器会话 HTTP 路由过滤与跨源写防护 |
| `23075871` | feat(iam): 补齐账号生命周期、软删除恢复、永久清理、自助删除与首次改密 |
| `f3a2bc18` | chore(api): 同步 protoc-gen-go 生成器版本注释 |
| `40439aca` | docs: 同步 IAM 与会话安全规范、AGENTS 编码规范及 TODO 清单 |

### Status

[OK] **Completed**


## Session 6: 完成 10-18-admin-v1-backend 规划、实施、共享安全组件提炼与结项归档
<!-- trellis-session: v=2 fp=75847045772320e2 -->

**Date**: 2026-11-13
**Task**: 完成 10-18-admin-v1-backend 规划、实施、共享安全组件提炼与结项归档
**Package**: plateau
**Branch**: `main`

### Summary

完成 Admin BFF 后端与 OpenFGA 三层授权、乱序启动惰性种子与 OIDC PKCE/nonce 接入；提炼 HTTPSessionMixin、session.NewPostgres、openfga.NewDefault、security.NormalizeEmail 与共享 security/oidc；清理两仓废弃 api-linter 残留并通过 243 项单元/集成测试与 lint 门禁后归档。

### Git Commits

| Hash | Message |
|------|---------|
| `68ccfbf5` | feat(security): 提炼共享会话存储、默认主体映射、邮箱规范化与 OIDC 客户端 |
| `3ecef6e1` | feat(iam): 迁移至共享安全模块并补齐用户列表邮箱过滤与总数查询 |
| `de1f4f51` | feat(admin): 实现 Admin BFF 后端、OpenFGA 三层授权、种子同步与端到端集成测试 |
| `666b3b2b` | docs: 清理废弃 api-linter 注释并同步平台规范、任务记录与 TODO 清单 |

### Status

[OK] **Completed**


## Session 7: 完成 11-13-servora-crud-optimize 跨仓 CRUD 优化与结项归档
<!-- trellis-session: v=2 fp=5d614e2c7f8f4e5b -->

**Date**: 2026-11-13
**Task**: 完成 11-13-servora-crud-optimize 跨仓 CRUD 优化与结项归档
**Package**: plateau
**Branch**: `main`

### Summary

在 servora 实现 ResourceMapper 嵌套点路径映射与单行强类型 WithFlatten 同名拍平，并让 protoc-gen-servora-crud 生成结构化 INVALID_RESOURCE_NAME 错误；清理 plateau 三个服务的重复样板与 TODO 清单并通过全量测试后归档。

### Git Commits

| Hash | Message |
|------|---------|
| `c962aa50` | refactor(crud): 接入 WithFlatten 与结构化资源名解析并清理三服务样板 |
| `d15a5cb3` | docs: 同步 Servora CRUD 规范、任务记录与 TODO 清单 |

### Status

[OK] **Completed**


## Session 8: 完成 11-14-security-authn-refactor 平台认证重构与结项归档
<!-- trellis-session: v=2 fp=66f9d6fd20f5f681 -->

**Date**: 2026-11-15
**Task**: 完成 11-14-security-authn-refactor 平台认证重构与结项归档
**Package**: plateau
**Branch**: `main`

### Summary

重构 security/authn/jwt（ActorClaims 泛型约束与 AccessClaims/ServiceClaims/HumanClaims）、security/authn/session（直接基于 *userpb.User 的 SaveUser/NewUserAuthenticator/UserFrom）与 security/oidc（移除 VerifiedIdentity，CompleteLogin 直出 *userpb.User）；删除 AdminPrincipal 与 Admin 私有 authn 包，通过全量测试与 lint 门禁后归档。

### Git Commits

| Hash | Message |
|------|---------|
| `f76995b6` | refactor(security): 统一平台认证组件与 OIDC 用户契约 |
| `39779e5b` | chore(api): 同步 Proto 描述符生成产物 |
| `b4199888` | docs: 同步认证架构规范、任务记录与 TODO 清单 |

### Status

[OK] **Completed**


## Session 9: 完成 Admin Web 交付、跨仓传输契约统一与端到端验收
<!-- trellis-session: v=2 fp=e25127bb225e164a -->

**Date**: 2026-11-22
**Task**: 完成 Admin Web 交付、跨仓传输契约统一与端到端验收
**Package**: plateau
**Branch**: `main`

### Summary

提取 @servora/proto-utils/transport 并改造 protoc-gen-typescript-http 按需导入（servora 打标 v0.10.0）；统一 @plateau/client 传输类型与非安全方法 Content-Type；裁剪 Vben 冗余模块并实现 Admin Web OIDC 登录、轻量总览与 IAM 用户全生命周期管理界面；修复 IAM 用户状态枚举筛选转换与表格多行高度截断，完成真实浏览器全链路验收与规范更新。

### Git Commits

| Hash | Message |
|------|---------|
| `ff9d7f3` | fix(iam,admin): 修复用户状态枚举筛选转换与管理端 OpenAPI 路径 |
| `40b4389` | feat(web): 统一生成客户端传输契约并对齐非安全方法请求头 |
| `ac43b6d` | chore(admin-web): 裁剪无关演示应用、Mock 与冗余插件 |
| `4d29ca1` | feat(admin-web): 实现 OIDC 登录、轻量总览与 IAM 用户管理界面 |
| `d323c7f` | docs: 同步前端传输规范、AGENTS 与子任务记录 |

### Status

[OK] **Completed**


## Session 10: 发布 servora v0.10.1、升级正式依赖并归档 10-04-admin-v1
<!-- trellis-session: v=2 fp=6beae7a700c4e0a0 -->

**Date**: 2026-11-22
**Task**: 发布 servora v0.10.1、升级正式依赖并归档 10-04-admin-v1
**Package**: plateau
**Branch**: `main`

### Summary

修复 IAM Web 已登录用户访问公开认证入口时的自动跳转；发布 @servora/proto-utils v0.1.11 与 servora v0.10.1，移除 Plateau 本地 link 覆盖并升级至正式版本，通过 GOWORK=off 独立全量验证后归档父任务 10-04-admin-v1。

### Git Commits

| Hash | Message |
|------|---------|
| `ad592a4c` | fix(iam-web): 已登录访问公开认证入口时自动跳转账户中心 |
| `0fe8005d` | chore(deps): 升级 servora v0.10.1 与 @servora/proto-utils v0.1.11 |

### Status

[OK] **Completed**


## Session 11: 清理 example 与 test 示例服务
<!-- trellis-session: v=2 fp=cd0fe1036a945e3a -->

**Date**: 2026-11-23
**Task**: 清理 example 与 test 示例服务
**Package**: plateau
**Branch**: `main`

### Summary

移除 Plateau 中的 app/example 与 app/test 服务及其 Proto、生成产物、Just 编排、依赖锁与规范，同步更新 ../servora/docs/crud.md（8ca99bbb）

### Main Changes

- 删除 app/example、app/test、.trellis/spec/{example,test} 及 api/gen/{go,ts}/{example,test}
- web/packages/client/test/kratos_stream_fixture.go 改用 structpb.Struct，清理 IAM OIDC 中 test-web 残留配置与单测环境变量
- 更新 buf.yaml、justfile、just/{service,services,webs}.just、go.mod、pnpm-lock.yaml 与 AGENTS/规范，并同步 ../servora/docs/crud.md

### Git Commits

| Hash | Message |
|------|---------|
| `9e4b4774` | chore: 清理 example 与 test 示例服务及其生成产物 |

### Testing

- [OK] GOWORK=off just gen-fresh、just lint、GOWORK=off CC=/usr/bin/clang go test ./...（288 passed）
- [OK] pnpm --filter @plateau/client test/typecheck、just web::lint、just web::build 与锁文件二次复验通过

### Status

[OK] **Completed**


## Session 12: 完成 Plateau GitHub CI、prek 本地钩子与 Renovate 接入
<!-- trellis-session: v=2 fp=74405e9afd32ac8a -->

**Date**: 2026-11-23
**Task**: 完成 Plateau GitHub CI、prek 本地钩子与 Renovate 接入
**Package**: plateau
**Branch**: `main`

### Summary

引入 mise.toml 与 go.mod tool 固定工具链及 protoc 插件，配置三层 prek 钩子并移除 admin-web 失效的 lefthook/commitlint，新增 ci.yml（路径分流、集成测试、ci-ok 聚合门禁）、security.yml（govulncheck）与 renovate.json5；配置 main 分支保护（必过 ci-ok），清理 app/iam/web 遗留孤立 pnpm workspace，并通过 minimumReleaseAgePackageManagerSync 与根 pnpm-workspace.yaml 对齐 pnpm v12 冷却策略，PR #3（fix(deps): update root-web）验收全部通过（CLEAN）并归档任务。

### Git Commits

| Hash | Message |
|------|---------|
| `62e7cea1` | style: 按 gofmt、buf format 与文件卫生规则统一现有代码格式 |
| `0b35caef` | build: 以 go.mod tool 固定 protoc 插件并用 mise 统一工具版本 |
| `f3461d20` | build: 引入 prek 本地钩子并移除 admin-web 失效的 lefthook 与 commitlint |
| `b4c95506` | ci: 新增 GitHub CI 门禁、govulncheck 扫描与 Renovate 依赖更新 |
| `a2f90344` | docs: 同步 CI、工具版本与本地钩子规范及任务记录 |
| `cbf8099e` | fix(admin-web): 按 oxfmt 格式化 prek.toml 并纳入 toml 格式检查 |
| `8ad628a3` | fix(just): 避免 set export 用空 FGA_API_URL 覆盖服务配置默认值 |
| `a1b93701` | fix(deps): 升级 brotli、klauspost/compress 并固定 go1.27.4 toolchain 修复 govulncheck 告警 |
| `85389519` | chore(just): 移除 OPENFGA_API_URL 上的说明注释 |
| `154be221` | docs(spec): 记录 toolchain 补丁、just set export 与 prek 配置暂存约定 |
| `feeba1bb` | docs(spec): go 指令约定不再假设存在父级 go.work |
| `7bdc0d5b` | docs: AGENTS.md 跨仓联调说明改为通用写法，不绑定本机目录布局 |
| `bc1e1a45` | ci(admin-web): 单元测试固定 TZ，适配 Vben 时区用例对 UTC runner 的假设 |
| `083f6c01` | docs(task): 记录 plateau-ci-prek 远端 CI 验证结果 |
| `bdb838da` | docs(task): 记录 main 分支保护与 Renovate 面板前置条件 |
| `680f7ba0` | docs(task): 更正 Renovate 模式说明，plateau 需切换为 Interactive |
| `ac69102e` | ci(renovate): go 指令不再接收补丁升级，protoc 插件模块归入 go-tools 分组 |
| `1687788c` | chore(iam-web): 删除脚手架遗留的独立 pnpm workspace 与 lockfile |
| `8b72e1a8` | ci(renovate): 改用 renovate.json5 并同步 pnpm 供应链冷却策略 |
| `e37d659e` | docs(task): 补全 plateau-ci-prek 的 PR 路径分流与 Renovate 最终验收记录 |

### Status

[OK] **Completed**


## Session 13: 全平台审计服务重建、多服务统一审计定稿与 Admin Web 审计视图交付
<!-- trellis-session: v=2 fp=d1cb3e336c7e1c4b -->

**Date**: 2026-11-25
**Task**: 全平台审计服务重建、多服务统一审计定稿与 Admin Web 审计视图交付
**Package**: plateau
**Branch**: `main`

### Summary

完成 Servora 至 Plateau 审计运行时归位、audit.service 与 ClickHouse 重建、IAM/Admin 审计生产与查询编排、ListServices 动态发现及 Admin Web 审计视图全链路验收

### Main Changes

- 新增 audit.event.v1 与 admin.audit.v1 ListServices 生产服务枚举接口并对齐全平台多服务共享审计定位
- 在 Admin Web 落地一级审计日志菜单、细粒度权限路由守卫、折叠筛选、无 totalSize 游标翻页、同 trace_id 关联抽屉及用户详情双向跳转

### Git Commits

| Hash | Message |
|------|---------|
| `b20c5ada` | docs(task): 新增 audit-v1 规划并记录 runtime 子任务交付 |
| `cd656b67` | feat(audit): 重建 audit 微服务、ClickHouse 存储与服务间鉴权 |
| `b860573f` | feat(audit): 接入 IAM 与 Admin 控制面审计生产及查询编排 |
| `f3e135f1` | feat(audit): 新增 ListServices 生产服务枚举接口并对齐全平台审计规范 |
| `f74cd99a` | feat(admin-web): 落地全平台审计日志视图、同链路详情抽屉与用户页互跳 |

### Testing

- [OK] GOWORK=off just gen-check、just openfga-model-test、just lint、vitest、just web::lint、just web::build 与本地全栈浏览器联调通过

### Status

[OK] **Completed**


## Session 14: 开发与运维启动链路治理交付
<!-- trellis-session: v=2 fp=b3faaf629669d9a3 -->

**Date**: 2026-11-25
**Task**: 开发与运维启动链路治理交付
**Package**: plateau
**Branch**: `main`

### Summary

完成 OpenFGA 平台服务元组幂等同步、IAM keygen 原生密钥生成、Just/Air 启动修复、Traefik 双数据源本地回环网关（*.plateau.localhost:8080）与 process-compose 全栈进程编排（含 SSE MCP）验收归档

### Main Changes

- 新增 manifests/openfga/tuples/platform-services.yaml 与 openfga.{sh,ps1} sync-tuples、app/iam/service/cmd/keygen 幂等密钥生成子命令，修复 Air 构建标识与 Just 并发生成竞态
- 启用 Traefik consulCatalog 后端路由自治 + routes.yaml 纯前端低优兜底，提取共享 security.IsLoopbackHost 放行 RFC 6761 *.localhost 回环入口
- 落地 process-compose 全栈 DAG 探针编排与 :18091 内置 SSE MCP Server，同步 README、AGENTS.md 与 .trellis/spec 规范

### Git Commits

| Hash | Message |
|------|---------|
| `98879d52` | feat(bootstrap): 治理 OpenFGA 元组同步、IAM 密钥生成、Traefik 本地网关与全栈进程编排 |

### Testing

- [OK] GOWORK=off 全套门禁、prek、Traefik 网关重建实测与 process-compose 全栈联调通过

### Status

[OK] **Completed**


## Session 15: 阶段一：Servora 工具链与工程化门禁统一
<!-- trellis-session: v=2 fp=69bc58e340d8f28d -->

**Date**: 2026-11-26
**Task**: 阶段一：Servora 工具链与工程化门禁统一
**Package**: plateau
**Branch**: `main`

### Summary

完成 ../servora 遗留 Makefile/cmd/svr/docker-compose 清理，落地 mise.toml、go.mod tool、prek 三阶段钩子、ci-ok 路径分流门禁、govulncheck 与 Renovate 配置且远端 CI 全绿；同步更新本仓 .trellis/spec/servora 规范与长期工程化路线图。

### Git Commits

| Hash | Message |
|------|---------|
| `52586d83` | docs(spec): 同步 servora 单一来源工具链、prek 钩子与 CI 门禁规范 |
| `345a719f` | docs(task): 新增 servora-kit 工程化路线图并记录阶段一门禁交付 |

### Status

[OK] **Completed**


## Session 16: 阶段二+三：Servora 瘦身发版与 Plateau 承接 CRUD、基础设施及前端工具包
<!-- trellis-session: v=2 fp=a06050051a5984f2 -->

**Date**: 2026-11-26
**Task**: 阶段二+三：Servora 瘦身发版与 Plateau 承接 CRUD、基础设施及前端工具包
**Package**: plateau
**Branch**: `main`

### Summary

完成 ../servora 剥离 CRUD 与数据缓存 contrib 并发布 v0.12.0 及 @servora/proto-utils@0.2.0；在 plateau 落位 crud、protoc-gen-plateau-crud、infra/{entgo,gorm,redis,cache} 与统一前端包 @servora/plateau-utils，完成全仓引用切换、规范同步与独立门禁验收。

### Main Changes

- 从 ../servora 移除 core/crud、conformance、protoc-gen-servora-crud、contrib/{db,cache} 与对应 Proto/TS 模块，正式发布 servora v0.12.0、BSR v0.12.0 与 @servora/proto-utils@0.2.0
- 在 plateau 迁入 plateau.crud.v1 / plateau.infra.redis.v1 契约、crud 运行时（含跨语言测试向量）、protoc-gen-plateau-crud 与 infra/{entgo,gorm,redis,cache}
- 合并构建公开前端包 @servora/plateau-utils（导出 . / ./client / ./crud / ./error-reasons/*），升级上游依赖并同步 AGENTS.md、README.md、docs/crud.md 与 .trellis/spec 规范

### Git Commits

| Hash | Message |
|------|---------|
| `32d99332` | feat: 承接 CRUD 与数据缓存生态、合并 @servora/plateau-utils 并升级 servora v0.12.0 |
| `91de2a1b` | docs(spec): 同步 servora 微内核裁剪与 plateau CRUD、基础设施及前端工具包规范 |
| `2a579188` | docs(task): 新增 CRUD 与基础设施迁移子任务并更新工程化路线图进度 |

### Testing

- [OK] [OK] GOWORK=off 全量 Go/Proto/Web 门禁、gofmt 后定向包单测（324 passed）、GitNexus 图变更分析与本地 go.work 编译验证通过

### Status

[OK] **Completed**


## Session 17: 阶段四：Plateau 单一 BSR 统一命名空间、CGO 门禁与原子发布闭环
<!-- trellis-session: v=2 fp=ce3a60c5fa2e6303 -->

**Date**: 2026-11-27
**Task**: 阶段四：Plateau 单一 BSR 统一命名空间、CGO 门禁与原子发布闭环
**Package**: plateau
**Branch**: `main`

### Summary

完成 29 个公开 Proto 集中统一至 plateau.*.*.v1 与单一模块 buf.build/servora/plateau、根级单一 buf.openapi.gen.yaml、0.x 阶段关闭自动 breaking 拦截、三处 CGO_ENABLED=0 构建门禁及 BSR/Go/NPM 自动化发布工作流，实发 plateau v0.1.1 与 @servora/plateau-utils@0.1.0 并完成仓库外隔离消费验证，归档阶段四子任务与 servora-kit 工程化父任务。

### Main Changes

- 将 12 个服务 Proto 补齐顶层前缀迁至 api/protos/plateau/{iam,admin,audit}/.../v1（全仓 29 个公开 Proto 统一为 plateau.*.*.v1 并保留 /v1/ 路由），声明单一模块 buf.build/servora/plateau 并合并为根级唯一 buf.openapi.gen.yaml
- 新增 buf-ci.yml、release.yml（强制校验 origin/main 祖先与 ci.yml 成功后再串行推送 BSR 标签与 GitHub Release）与 publish-plateau-utils.yml（NPM OIDC），在 ci.yml、just/service.just 与 prek.toml 三处锁定 CGO_ENABLED=0 构建并在 0.x 阶段关闭自动 breaking 拦截
- 同步更新 AGENTS.md、README.md 与 .trellis/spec 规范，实发 github.com/Servora-Kit/plateau@v0.1.1、buf.build/servora/plateau:v0.1.1 与 @servora/plateau-utils@0.1.0

### Git Commits

| Hash | Message |
|------|---------|
| `ba49accb` | refactor(api): 集中服务 Proto 至根 api/protos 并声明 buf.build/servora/plateau |
| `b08d2072` | ci(release): 锁定 CGO_ENABLED=0 构建门禁并新增 BSR、Go 与 NPM 发布流水线 |
| `64590cbd` | docs: 同步集中式 Proto 契约规范、对外发布说明与阶段四任务规划 |
| `a73e5e53` | fix(plateau-utils): 显式声明 tsconfig node 类型以修复独立筛选安装下的类型检查 |
| `d09b39a4` | ci(release): 关闭 0.x 自动 breaking 拦截并收紧 CGO 与 BSR 发布门禁 |
| `4239b3cd` | refactor(api): 统一服务 Proto 命名空间至 plateau.*.*.v1 并归拢根级 OpenAPI 模板 |
| `991515a2` | docs: 同步 plateau.*.*.v1 契约规范、0.x 兼容策略与阶段四任务规划 |
| `ae643308` | docs(task): 勾选阶段四 v0.1.1 实发验收项与父级工程化路线图清单 |

### Testing

- [OK] GOWORK=off 与 CGO_ENABLED=0 全套本地门禁、远端 CI/Buf CI/Release 工作流全绿及仓库外临时目录三制品隔离消费验证通过

### Status

[OK] **Completed**


## Session 18: IAM Auth Flow 认证状态机一期落地、前端死循环修复与 Kafka 审计异步化
<!-- trellis-session: v=2 fp=473b3c808777ac40 -->

**Date**: 2026-11-27
**Task**: IAM Auth Flow 认证状态机一期落地、前端死循环修复与 Kafka 审计异步化
**Package**: plateau
**Branch**: `main`

### Summary

完成 IAM Auth Flow 认证状态机一期（密码登录与首次改密）及 OIDC RFC 6749/8176/9207 对齐；修复登录页敏感输入回调依赖导致的 GetAuthFlow 无限循环请求；将审计 Kafka 发射器改为异步非阻塞并通过 WithBackend 统一透传 logger，同时补齐本地 kafka-provision 幂等 Topic 预建与 Trellis v0.7.0-beta.4 模板升级。

### Git Commits

| Hash | Message |
|------|---------|
| `a732da4e` | chore(trellis): 升级 Trellis 模板与脚本至 v0.7.0-beta.4 |
| `dddd821b` | feat(iam)!: 落地 Auth Flow 认证状态机一期并对齐 OIDC RFC 6749/8176/9207 |
| `6fa42ca4` | fix(audit): 审计 Kafka 投递改为异步非阻塞并补齐本地 Topic 预建 |

### Status

[OK] **Completed**


## Session 19: 动态 OAuth Client 管理全栈落地
<!-- trellis-session: v=2 fp=12c670f503b3c3e6 -->

**Date**: 2026-11-28
**Task**: 动态 OAuth Client 管理全栈落地
**Package**: plateau
**Branch**: `main`

### Summary

完成动态与静态双源 OAuth Client 管理、多密钥零停机轮换、第三方 Consent 流程与 Google 风格个人中心应用管理，并通过全仓静态检查与集成测试

### Git Commits

| Hash | Message |
|------|---------|
| `98a876e` | feat(api): add OAuth client and consent contracts |
| `d8fe703` | feat(iam): add dynamic OAuth client and consent |
| `c9c6f95` | feat(admin): add OAuth client BFF endpoints |
| `2c344ce` | feat(web): add OAuth client UI and consent flow |
| `ec01735` | docs(iam): document dual-source OAuth clients |

### Status

[OK] **Completed**


## Session 20: 外部 IdP 连接器落地与三服务文件命名整理
<!-- trellis-session: v=2 fp=22ac0909c267f58f -->

**Date**: 2026-11-29
**Task**: 外部 IdP 连接器落地与三服务文件命名整理
**Package**: plateau
**Branch**: `main`

### Summary

落地动态外部 OIDC 与 GitHub OAuth 2.0 身份源连接器（Proto/OpenFGA、Ent/AES-256-GCM 密钥加密、zitadel/oidc 与 go-github 官方适配、同邮箱验密关联、无密码账号设密找回注销、Admin BFF 与 Vben 管理台、IAM 登录注册与个人中心绑定），统一三服务三层领域前缀命名与 ExternalIdentity 命名，修复管理台预设卡片标签排版并通过实机联调。

### Git Commits

| Hash | Message |
|------|---------|
| `0e43475` | feat(api): add external IdP and link contracts |
| `f2e1d56` | feat(iam): add external IdP login and account link |
| `fb02549` | feat(admin): add external IdP BFF endpoints |
| `addcc4c` | feat(web): add external IdP console and login UI |
| `dac82e3` | docs(iam): document external IdP federation |

### Status

[OK] **Completed**


## Session 21: MCP 平台工具包与 Admin 试点落地
<!-- trellis-session: v=2 fp=19456bfe4974a742 -->

**Date**: 2026-11-30
**Task**: MCP 平台工具包与 Admin 试点落地
**Package**: plateau
**Branch**: `main`

### Summary

落地平台级 Streamable HTTP MCP 服务端、protoc-gen-plateau-mcp 与 CRUD 资源类型常量生成、IAM CIMD 及 RFC 8707 资源受众令牌与审计 client_id、transport/errors 跨服务错误映射、本地 smallstep HTTPS 网关及 Admin 全量 MCP 工具试点

### Git Commits

| Hash | Message |
|------|---------|
| `9e2d644d` | feat(transport): add MCP server and error mapper |
| `5c7599fb` | feat(api): add MCP contracts and CRUD type consts |
| `d0196471` | feat(iam): add CIMD and RFC 8707 resource tokens |
| `068febea` | feat(admin): add MCP endpoint and error mapping |
| `b7295dd1` | chore(dev): add local TLS gateway and MCP docs |

### Status

[OK] **Completed**


## Session 22: 重构 Servora v0.13.0 与 Plateau Transport 层及 Dialer 连接共享复用
<!-- trellis-session: v=2 fp=6679fb79cbc4a881 -->

**Date**: 2026-11-30
**Task**: 重构 Servora v0.13.0 与 Plateau Transport 层及 Dialer 连接共享复用
**Package**: plateau
**Branch**: `main`

### Summary

在 servora/transport 实现 gRPC/HTTP Dialer 按 target 共享实例与统一 Close 生命周期，废除双端 ChainBuilder、清理零调用死代码与单测专用钩子、消除构造期 panic 并发布 v0.13.0；在 plateau 升级依赖、对齐 MCP/Kafka 与三服务服务端装配、移除 Admin 数据层 dialService 与各下游仓储独立 cleanup 并通过全量 GOWORK=off 门禁

### Git Commits

| Hash | Message |
|------|---------|
| `d1140f00` | refactor(transport): adopt servora dialer reuse and server options |
| `6b06533a` | docs(spec): sync transport and mcp assembly guidelines |
| `56b481b2` | build(deps): bump servora to v0.13.0 |

### Status

[OK] **Completed**


## Session 23: 迁移可观测栈至 OpenObserve 并重构 Servora 可观测模块
<!-- trellis-session: v=2 fp=a6e0739ec02681a8 -->

**Date**: 2026-12-01
**Task**: 迁移可观测栈至 OpenObserve 并重构 Servora 可观测模块
**Package**: plateau
**Branch**: `main`

### Summary

重构 servora 可观测性 Proto 与三信号对称 OTLP 运行时并由 bootstrap.Runtime 统一托管（85ddfb19）；将 plateau 本地可观测栈从 5 容器精简为 OpenObserve + OTel Collector 2 容器，升级 Traefik v3.7 全信号 OTLP，迁移 4 个 Go 服务配置与 Wire，统一 docker-compose/.env 并完成端到端实测验证。

### Git Commits

| Hash | Message |
|------|---------|
| `80b89752` | feat(obs): 迁移本地可观测栈至 OpenObserve、全量接入 OTLP 并统一环境配置 |

### Status

[OK] **Completed**


## Session 24: 完成博客服务二期提交、三期双模评论限流与全阶段归档
<!-- trellis-session: v=2 fp=2efa3cb330ad5904 -->

**Date**: 2026-12-01
**Task**: 完成博客服务二期提交、三期双模评论限流与全阶段归档
**Package**: plateau
**Branch**: `main`

### Summary

完成 S3 对象存储与博客二期附件页面友链提交，落地博客三期 OIDC 与匿名访客双模嵌套评论、Redis 双档限流、工作台个人画像与站长设置页拆分，并归档博客全部父子任务。

### Git Commits

| Hash | Message |
|------|---------|
| `fba73141` | feat(infra): 新增 S3 对象存储客户端与网关编排 |
| `cd03905b` | feat(blog): 实现二期附件中心、独立页友链与视觉对齐 |
| `64c2d117` | feat(infra,security): 提取客户端元信息公共方法并补充 Redis 可选构造 |
| `26b0b20c` | feat(blog): 实现双模站内评论、轻量限流并拆分工作台设置页 |

### Status

[OK] **Completed**


## Session 25: 本地开发编排优化与容器化部署体系
<!-- trellis-session: v=2 fp=dfd235abfc4d6efb -->

**Date**: 2026-12-01
**Task**: 本地开发编排优化与容器化部署体系
**Package**: plateau
**Branch**: `main`

### Summary

协同 servora(0e24ee84) 新增 WithAPIDocsData 并完成 Plateau 3 个服务 OpenAPI 内嵌；优化 just/process-compose 与开发 Compose 叠层拆分；实现 OpenFGA 客户端按 store_name 自动发现最新 Store/Model；补齐框架级非 root Dockerfile、生产自托管 Compose、k3s Kustomize 基础骨架与全量验证。

### Git Commits

| Hash | Message |
|------|---------|
| `b4abebce` | feat(server): 接入 OpenAPI 内嵌并升级 servora 依赖 |
| `42446d6a` | chore(dev): 优化 process-compose 编排并拆分开发 Compose 叠层 |
| `e46a92e9` | feat(openfga): 支持按 store_name 自动发现 Store 与最新模型 |
| `5f1b5e60` | feat(deploy): 新增框架级 Dockerfile、生产自托管 Compose 与容器配置参数化 |
| `2ddcf843` | feat(deploy): 新增 k3s Kustomize 单机部署基础骨架 |
| `5898bf73` | docs: 同步开发编排与容器化部署文档 |

### Status

[OK] **Completed**


## Session 26: 彻底精简与深化 CRUD 生态并对齐全仓消费
<!-- trellis-session: v=2 fp=9aabe9f7885165f7 -->

**Date**: 2026-12-02
**Task**: 彻底精简与深化 CRUD 生态并对齐全仓消费
**Package**: plateau
**Branch**: `main`

### Summary

为 protoc-gen-plateau-crud 新增 MustFormat 与 UpdateFields，将 crud 26 个文件归并为 4 个核心文件并移除冗余抽象，补齐 mapper/entcrud WithEnum、去泛型 ClearHelper 与 MapListResult，修复枚举分页游标与 iam-web 资料清空缺陷，完成四后端服务、双前端应用与文档规范对齐。

### Git Commits

| Hash | Message |
|------|---------|
| `860cde58` | feat(crud): 为代码生成器新增 MustFormat 与 UpdateFields |
| `3195cbf7` | refactor(crud): 归并核心运行时并增强枚举与清空适配 |
| `7bf35216` | refactor(service): 迁移四后端服务统一消费平台 CRUD 能力 |
| `4dbe7908` | refactor(web): 对齐前端 CRUD 消费并修复资料清空缺陷 |
| `59001017` | docs(crud): 同步 CRUD 架构文档与 Trellis 开发规范 |

### Status

[OK] **Completed**


## Session 27: SaaS 前置重构子任务 1：工程契约解耦、Identity 更名与 Platform 授权收敛
<!-- trellis-session: v=2 fp=976434441b881d56 -->

**Date**: 2026-12-03
**Task**: SaaS 前置重构子任务 1：工程契约解耦、Identity 更名与 Platform 授权收敛
**Package**: plateau
**Branch**: `main`

### Summary

公开源 Proto 迁至 proto/plateau/，服务私有配置迁至 internal/conf/gen/，OpenAPI 通过 OPENAPI_PROTO_PATHS 按需生成；全仓完成 iam -> identity 破坏性更名并合并为 plateau.identity.v1；OpenFGA 统一为 platform.fga + blog.fga；精简 postgres-provision 并同步本地 .env 与全部部署/规范文档，全量校验通过。

### Git Commits

| Hash | Message |
|------|---------|
| `a1cfee30` | refactor(proto)!: 迁移公开 Proto 根目录、隔离私有配置并合并 Identity 契约 |
| `c34ef92d` | refactor(identity)!: 完成 iam 到 identity 全栈更名与 Platform 授权重构 |
| `01229a0c` | chore(deploy): 同步部署配置、运维脚本与架构规范文档 |

### Status

[OK] **Completed**


## Session 28: 全仓 AIP-191 契约统一与 ResourceManager 顶层多租户底座落地
<!-- trellis-session: v=2 fp=8b3f3fe5eee6766a -->

**Date**: 2026-12-03
**Task**: 全仓 AIP-191 契约统一与 ResourceManager 顶层多租户底座落地
**Package**: plateau
**Branch**: `main`

### Summary

将 admin/audit/blog/identity 统一为 AIP-191 单包与简洁文件名并清理 blog.site_id 冗余配置；新增 plateau.resourcemanager.v1 契约、OpenFGA 多租户授权模型、resourcemanager.service 后端与全链路测试；修复 crud/mapper 对 Protobuf state 字段的碰撞并在 infra/entgo 沉淀方言兼容 ForUpdate 辅助；补齐部署编排、规范文档与 TODO 规划，归档 SaaS 前置重构子任务及父任务。

### Git Commits

| Hash | Message |
|------|---------|
| `5a86fd8d` | refactor(proto)!: 统一全仓对外业务域为 AIP-191 单包与简洁文件名 |
| `7b3930c2` | feat(resourcemanager): 定义多租户资源目录 Proto 契约与 OpenFGA 授权模型 |
| `cb85779b` | fix(crud): 修复读投影 Protobuf state 字段碰撞并沉淀 Ent 行锁辅助 |
| `7818dd90` | feat(resourcemanager): 实现 resourcemanager.service 后端与全链路测试 |
| `1aba6d22` | chore(deploy): 集成 ResourceManager 部署编排、规范文档与 TODO 规划 |

### Status

[OK] **Completed**


## Session 29: Admin 租户管理模块与审计文案调整
<!-- trellis-session: v=2 fp=8f6e83fd357a64be -->

**Date**: 2026-12-04
**Task**: Admin 租户管理模块与审计文案调整
**Package**: plateau
**Branch**: `main`

### Summary

实现 app/admin 租户管理 Proto 契约、后端 gRPC 编排与 8 个 MCP 工具、部署配置及 Vben Admin 租户巡检与冻结/解冻界面，同步将 AUDIT_CATEGORY_AUTHZ 中文文案调整为授权与权限。

### Git Commits

| Hash | Message |
|------|---------|
| `00f978c` | feat(admin): 定义租户管理 Proto 契约并生成全仓产物 |
| `f9adc4c` | feat(admin): 实现租户管理后端编排、MCP 工具与部署配置 |
| `c5afbe4` | feat(admin-web): 实现租户管理前端视图并调整审计分类文案 |

### Status

[OK] **Completed**


## Session 30: 全面转向 K8s 原生编排、Envoy Gateway 与无状态 Admin
<!-- trellis-session: v=2 fp=e953edce297d5332 -->

**Date**: 2026-12-05
**Task**: 全面转向 K8s 原生编排、Envoy Gateway 与无状态 Admin
**Package**: plateau
**Branch**: `main`

### Summary

下线 Docker Compose、Traefik 与进程编排旧配置，全面迁移至原生 Kustomize (overlays/local & overlays/prod)、Envoy Gateway v1.10.0、cert-manager v1.21.3 与 Tilt 热更新编排；重构 Admin 为零数据库无状态 AccessService 配合网关 OIDC 卸载；支持集群内 OIDC internal_url 与可信内部服务 HTTP JWKS 拉取并兼容 PKCE 无 nonce 授权流；通过本地 OrbStack 集群全链路验证。

### Git Commits

| Hash | Message |
|------|---------|
| `ef1cd2f4` | chore(dev): 更新工具链版本、Git 钩子豁免与仓库忽略配置 |
| `1eb000c7` | feat(security,identity): 支持集群内 OIDC 后端通信并兼容 PKCE 无 nonce 授权 |
| `7528311e` | refactor(admin)!: 下线会话 BFF 并切换为无状态 AccessService 与网关 OIDC |
| `c14dc4cd` | feat(deploy,dev): 全面转向 K8s 原生 Kustomize、Envoy Gateway 与 Tilt 编排 |
| `36b83406` | docs(roadmap): 新增云平台业务演进与技术选型路线图任务文档 |

### Status

[OK] **Completed**


## Session 31: 项目级机器身份与单一控制面网关对齐
<!-- trellis-session: v=2 fp=f3d40e0b777f8d85 -->

**Date**: 2026-12-06
**Task**: 项目级机器身份与单一控制面网关对齐
**Package**: plateau
**Branch**: `main`

### Summary

落地项目级 ServiceAccount/ServiceAccountKey、TenantClaims 三主体正交鉴权、共享 gRPC 拨号器与 api.plateau.localhost 单一控制面网关，并通过本地 OrbStack 全栈端到端验收

### Git Commits

| Hash | Message |
|------|---------|
| `957975ce` | feat(proto,security,transport)!: 引入机器身份契约、TenantClaims 与共享 gRPC 拨号器 |
| `573586ba` | feat(identity): 支持租户机器账号客户端注册与短期 JWT 签发 |
| `a73cedbf` | feat(resourcemanager,admin)!: 落地项目级 ServiceAccount、多角色成员模型并统一分层命名 |
| `7c15f42c` | feat(deploy,docs)!: 切换单一云控制面网关 api.<domain> 并同步开发规范 |
| `6f1534e9` | docs(task): 记录机器身份任务方案并勾选路线图任务 2.1 |

### Status

[OK] **Completed**


## Session 32: Plateau Cloud Console 初版搭建、全局网关治理与三端界面打磨
<!-- trellis-session: v=2 fp=673213f87f53fe65 -->

**Date**: 2026-12-06
**Task**: Plateau Cloud Console 初版搭建、全局网关治理与三端界面打磨
**Package**: plateau
**Branch**: `main`

### Summary

落地服务级用户只读查询与成员资料关联契约，交付基于 Geist Precision 设计系统的 Plateau Cloud Console 可插拔工作台，接入网关 OIDC resources 与全局 BackendTrafficPolicy，并统一三端前端 ID 术语与无括号产品话术。

### Git Commits

| Hash | Message |
|------|---------|
| `0b140f7e` | feat(identity,resourcemanager): 支持服务级用户只读查询与成员资料关联 |
| `8169af72` | feat(console): 搭建 Plateau Cloud Console 初版工作台与设计系统 |
| `2342ea97` | refactor(identity,admin): 统一界面 ID 术语并移除多余括号描述 |
| `9aa02511` | feat(deploy,docs): 接入控制台网关策略、全局流量治理与开发规范 |
| `05b8fce3` | docs(task): 记录云控制台初版方案并勾选路线图任务 2.2 |

### Status

[OK] **Completed**


## Session 33: 基于 einride/aip 的资源名统一与 OpenFGA 租户状态排除
<!-- trellis-session: v=2 fp=2caa881018caf3f4 -->

**Date**: 2026-12-08
**Task**: 基于 einride/aip 的资源名统一与 OpenFGA 租户状态排除
**Package**: plateau
**Branch**: `main`

### Summary

切换 CRUD 资源名生成与运行时校验至 einride/aip 并补齐 resource_definition、AIP-156 单例及父资源访问器；新增 AuthzRule.resource_name 多段路径裸 ID 提取；落地 OpenFGA 组织冻结与项目软删状态排除模型及 ResourceManager 通配符元组幂等同步。

### Git Commits

| Hash | Message |
|------|---------|
| `7b38c35a` | feat(crud): 基于 einride/aip 重构资源名生成与运行时校验 |
| `f535b4a3` | feat(authz): 支持从多段 AIP 资源路径提取目标裸 ID 鉴权 |
| `66527b69` | feat(resourcemanager): 落地 OpenFGA 冻结与软删状态排除及元组同步 |
| `7699533f` | docs(spec): 同步 AIP 资源名、AuthZ 提取与租户状态排除规范 |

### Status

[OK] **Completed**


## Session 34: Console Catppuccin 设计语言重构
<!-- trellis-session: v=2 fp=ad1163a8d6c5d77d -->

**Date**: 2026-12-08
**Task**: Console Catppuccin 设计语言重构
**Package**: plateau
**Branch**: `main`

### Summary

将 Plateau Cloud Console 设计系统重构为 Catppuccin Latte 亮色与 Mocha 暗色双主题，采用 Catppuccin Blue 主操作色与 Mantle/Base 原生表面层次，消除 globals.css 重复色值并在 Alma 应用内浏览器完成双主题与切换验证

### Git Commits

| Hash | Message |
|------|---------|
| `4b3291d` | feat(console): 重构设计语言为 Catppuccin Latte 与 Mocha 双主题 |
| `8b28973` | docs(spec): 同步控制台 Catppuccin 双主题与令牌映射规范 |

### Status

[OK] **Completed**


## Session 35: 多集群连接池、Locations Mixin 与 Knative 数据面网关底座就绪
<!-- trellis-session: v=2 fp=973565b0dafb3920 -->

**Date**: 2026-12-08
**Task**: 多集群连接池、Locations Mixin 与 Knative 数据面网关底座就绪
**Package**: plateau
**Branch**: `main`

### Summary

交付基于 Labeled Cluster Secret 与 client-go SharedInformer 的多集群动态连接池、pcp-* 20 字符定长租户工作负载 Namespace 幂等初始化器与后端中立的 infra/location 只读处理器；离线集成 Knative Serving 与 net-gateway-api v1.24.1，落地常数级内外 Envoy Gateway 数据面入口、*.run.<domain> 泛域名证书与三层超时策略，并通过本地 OrbStack 集群全链路 E2E 冒烟验证。

### Git Commits

| Hash | Message |
|------|---------|
| `4c6b56c2` | feat(infra): 实现多集群动态连接池、工作负载 Namespace 初始化与 Locations 处理器 |
| `d8c4ce06` | feat(deploy,k8s): 离线集成 Knative Serving 并配置数据面网关与三层超时治理 |
| `9fd4f607` | docs(spec): 沉淀多集群、工作负载沙箱与数据面网关规范并记录任务 2.4 |

### Status

[OK] **Completed**


## Session 36: 平台共享分布式任务队列与零 Any 强类型 LRO 底座交付
<!-- trellis-session: v=2 fp=d9e61789545513c8 -->

**Date**: 2026-12-09
**Task**: 平台共享分布式任务队列与零 Any 强类型 LRO 底座交付
**Package**: plateau
**Branch**: `main`

### Summary

交付基于 hibiken/asynq 的第一层分布式任务队列（infra/asynq、transport/server/asynq）与第二层零 google.protobuf.Any 强类型 LRO 底座（proto/plateau/lro/v1、17 列 infra/lro/ent OperationMixin、infra/lro Manager/Handler 及 @horonlee/plateau-utils/lro），同步更新 protoc-gen-plateau-crud 异步返回常量与完整请求生命周期校验，完成全仓无 CGO 编译、竞态单测、Web 校验与规范沉淀。

### Git Commits

| Hash | Message |
|------|---------|
| `1d1228d9` | feat(lro,codegen): 定义零 Any 强类型 LRO 契约并支持异步标准 CRUD 校验 |
| `b4fd658f` | feat(infra,transport,web): 实现 Asynq 任务队列传输层、强类型 LRO 运行时与前端辅助 |
| `7d617fc8` | docs(spec): 沉淀 Asynq 队列与强类型 LRO 架构规范 |

### Status

[OK] **Completed**


## Session 37: 交付 CloudRun 容器服务控制面与实时排障 v1 并提炼共享基础设施
<!-- trellis-session: v=2 fp=ebf62cc4ee3d8f22 -->

**Date**: 2026-12-10
**Task**: 交付 CloudRun 容器服务控制面与实时排障 v1 并提炼共享基础设施
**Package**: plateau
**Branch**: `feat/cloudrun-service-control-plane`

### Summary

定义平台原生零 Any 的 plateau.location.v1 与 plateau.cloudrun.v1 契约及 OpenFGA 项目级授权模型；提炼 crud.NewUUIDv7/NewETag 与 infra/k8s.ClientCache 泛型客户端缓存；基于官方 knative.dev/serving 实现 app/cloudrun 四层微服务、受管 K8s Secret 零明文编排、双端流式日志鉴权、最小权限 RBAC、Envoy Gateway 流式超时豁免与规范文档同步。

### Git Commits

| Hash | Message |
|------|---------|
| `0322504` | feat(location,crud,infra): 定义原生 location 契约并提炼 CRUD 标识与 K8s 泛型客户端缓存 |
| `47f441c` | feat(api,openfga): 新增 plateau.cloudrun.v1 服务契约与项目级授权模型 |
| `fa60e7b` | feat(cloudrun): 实现容器服务控制面、受管密钥编排与双端实时日志流 |
| `24517b1` | feat(deploy,docs): 配置 CloudRun 集群清单、网关流式路由与架构规范 |

### Status

[OK] **Completed**


## Session 38: Servora v0.15.0 多模块拆分发版与 Plateau 全仓迁移
<!-- trellis-session: v=2 fp=8e1e896f0a540e0e -->

**Date**: 2026-12-11
**Task**: Servora v0.15.0 多模块拆分发版与 Plateau 全仓迁移
**Package**: plateau
**Branch**: `main`

### Summary

完成 Servora 协议源与生成产物分家、DI 中立启动运行时重构、12 个独立子模块拆分及 v0.15.0 多模块自动打标发版，并同步完成 Plateau 全仓消费侧适配、锁文件升级、GOWORK=off 独立门禁验证与开发规范更新。

### Git Commits

| Hash | Message |
|------|---------|
| `512412c9` | refactor!: split multi-module governance drivers and DI-neutral bootstrap |
| `c4a0fdd3` | refactor: 适配 servora v0.15.0 多模块架构与扁平化配置契约 |
| `4f0b4836` | docs(spec): 更新 servora 多模块与服务启动装配规范 |
| `92386b27` | chore(deps): 同步 servora v0.15.0 模块依赖与 BSR 锁文件 |

### Status

[OK] **Completed**


## Session 39: 阶段二：Plateau 通用应用套件回沉 Servora 与消费侧瘦身
<!-- trellis-session: v=2 fp=bc00bf772e4b36cb -->

**Date**: 2026-12-12
**Task**: 阶段二：Plateau 通用应用套件回沉 Servora 与消费侧瘦身
**Package**: plateau
**Branch**: `main`

### Summary

将 15 个通用 Proto、公开 codegen 插件工具库、4 款 protoc-gen-servora-{crud,authn,authz,audit} 插件、AIP CRUD 核心、13 个独立 go.mod 基础设施与令牌会话子模块以及单职责拆分的 @servora/proto-utils@0.3.0 回沉至 servora v0.16.1（共 26 个 Go 模块）；将 password、safehttp、client_meta 与实验期 asynq 成套保留于 plateau，完成 plateau 全栈切换瘦身、锁文件更新与规范文档同步。

### Git Commits

| Hash | Message |
|------|---------|
| `28fdcc2` | refactor: adopt servora v0.16.1 generic suite |
| `5fa1488e` | feat: add crud, codegen, infra, and proto-utils |
| `df1c6a54` | fix(cache): track infra/cache and bump v0.16.1 |

### Status

[OK] **Completed**


## Session 40: Cloud Run 服务工作台与不可变凭据快照
<!-- trellis-session: v=2 fp=be1fe7b06d9bd312 -->

**Date**: 2026-12-12
**Task**: Cloud Run 服务工作台与不可变凭据快照
**Package**: plateau
**Branch**: `main`

### Summary

完成路线图 3.2，交付 Console Cloud Run 服务工作台，解决轮换或移除凭据后历史版本缩零再启动失败的问题。

### Main Changes

- 按版本固定受管环境密钥与镜像仓拉取凭据；内容不变时复用，按 UID 处理历史引用、失败补偿和回收。
- Console 支持地域筛选、部署编辑、分流、Tag 预览、回滚、诊断事件及 SSE 实时日志。更新前后端规范与验收记录。

### Git Commits

| Hash | Message |
|------|---------|
| `fd5a67ac` | fix(cloudrun): pin managed credentials to immutable revisions |
| `776d2674` | feat(console): add Cloud Run service workspace |
| `04b37113` | docs: complete Cloud Run console milestone |

### Testing

- [OK] CloudRun 全量竞态测试、lint 和 CGO_ENABLED=0 构建通过；Console lint、双 TypeScript 类型检查、45 项测试和生产构建通过。
- [OK] OrbStack 与 Ardia 同源验收：缩零后 100 次分流请求全部成功，命中 51/49；0% Tag、回滚、36.6 秒 SSE、删除回收和同名重建通过。用户恢复应用监听端口后复测成功。

### Status

[OK] **Completed**

### Next Steps

- 真实私仓认证、日志终端初始化失败注入和完整下载流程未实测，详见归档实施记录。


## Session 41: Console 全局导航与产品侧栏重构
<!-- trellis-session: v=2 fp=c0fbdab820abc2f7 -->

**Date**: 2026-12-13
**Task**: Console 全局导航与产品侧栏重构
**Package**: plateau
**Branch**: `main`

### Summary

统一全局抽屉、项目欢迎页和模块导航，沿用 Lucide 并修复 Tooltip 与 Sonner 双主题配色。

### Main Changes

- 由注册表统一提供导航、快速访问和快捷搜索；Cloud Run 默认进入服务列表，保留详情页签及原有 URL。

### Git Commits

| Hash | Message |
|------|---------|
| `e5621f83` | feat(console): introduce global navigation drawer and module sidebars |

### Testing

- [OK] Console 49 个测试、Lint、类型检查、生产构建及模拟接口下的桌面和移动浏览器验证通过。

### Status

[OK] **Completed**

### Next Steps

- 待本地网关启动后核对真实登录、授权和日志长连接。


## Session 42: Servora v0.17.0 配置契约强类型化发版与 Plateau 全仓同步
<!-- trellis-session: v=2 fp=2e99e95be55d8fa5 -->

**Date**: 2026-12-14
**Task**: Servora v0.17.0 配置契约强类型化发版与 Plateau 全仓同步
**Package**: plateau
**Branch**: `main`

### Summary

将 Servora ClickHouse、Kafka、Consul、Session 配置升级为强类型枚举并修复 Kafka 非 ALL 确认级别幂等写冲突与嵌套凭据脱敏传播，将 Database 合并为单一脱敏 dsn 字段并在 infra/entgo 新增 OpenDB 共享连接池构造，发布 Servora v0.17.0；同步完成 Plateau Identity OIDC 私有配置强类型化、共享连接池复用、K8s 与服务配置切换、锁文件升级及规范文档沉淀。

### Git Commits

| Hash | Message |
|------|---------|
| `b7ea8c80` | refactor(proto,infra)!: harden config enums, single-dsn db, and secret redaction |
| `aa5ffd7e` | refactor(config,data): adopt strong config enums, database.dsn, and entgo.OpenDB |
| `78b21ef7` | docs(trellis): update servora config/provider specs and task artifacts |
| `0da71eb0` | chore(deps): bump servora modules to v0.17.0 |

### Status

[OK] **Completed**


## Session 43: Deliver sva CLI v1, official dual-layout templates, and Servora v0.18.0
<!-- trellis-session: v=2 fp=4be81130cb1d7907 -->

**Date**: 2026-12-15
**Task**: Deliver sva CLI v1, official dual-layout templates, and Servora v0.18.0
**Package**: plateau
**Branch**: `main`

### Summary

Implemented pure-leaf cmd/sva CLI v1 in servora (877fb914, 4ef1e2f9), released Servora v0.18.0 (including cmd/sva/v0.18.0), initialized and pushed sva-layout-monolith and sva-layout-micro templates with green GitHub Actions CI, and synchronized servora Trellis specs.

### Git Commits

| Hash | Message |
|------|---------|
| `f9ddd80d` | docs(trellis): sync servora cmd/sva specs for v0.18.0 |

### Status

[OK] **Completed**


## Session 44: Cloud Run 无状态部署诊断与 OTel 应用日志精简重构及双仓发版
<!-- trellis-session: v=2 fp=b5bb329508c44950 -->

**Date**: 2026-12-16
**Task**: Cloud Run 无状态部署诊断与 OTel 应用日志精简重构及双仓发版
**Package**: plateau
**Branch**: `main`

### Summary

完成 12-13 部署诊断审阅与 12-15 组件精简重构：删除常驻观察器、4 张附加 PG 表、LogGap 双管道与日志 TTL initContainers，独立工作负载节点 OTel 采集目录 deploy/k8s/otel，实现只读 infra/logging 与无状态历史端口对照诊断；母仓发布 servora v0.19.0 与 @servora/proto-utils v0.4.0 并完成子仓依赖升级与全链路验收。

### Git Commits

| Hash | Message |
|------|---------|
| `b39e6d73` | chore(deps): bump servora modules to v0.19.0 and proto-utils to v0.4.0 |
| `1956fbbe` | feat(cloudrun): add stateless deployment diagnostics and OTel application logs |
| `cd146571` | docs(trellis): sync cloudrun logging specs and task artifacts |

### Status

[OK] **Completed**


## Session 45: 使用 NATS JetStream 替换 Plateau Kafka 并发布 Servora v0.19.1
<!-- trellis-session: v=2 fp=03561dd5271044f3 -->

**Date**: 2026-12-16
**Task**: 使用 NATS JetStream 替换 Plateau Kafka 并发布 Servora v0.19.1
**Package**: plateau
**Branch**: `main`

### Summary

在 Servora 新增 NATS 配置契约、infra/nats 与 transport/server/nats 并统一各 infra/* 的 New/NewOptional 构造后发布 v0.19.1（保留 Servora Kafka 模块）；在 Plateau 彻底移除 Kafka 依赖与部署清单，精简 AuditEmitter 为 {enabled, subject}，切换全部 6 个微服务与本地 K8s/Tilt 至 NATS JetStream（常驻内存 14.67 MB），完成端到端实测、独立 GOWORK=off 全量检查并清理旧 kafka-data PVC。

### Git Commits

| Hash | Message |
|------|---------|
| `15de45b2` | feat(audit)!: switch audit delivery and consumer to NATS JetStream |
| `f5268a7b` | chore(deploy): replace Kafka manifests and Tiltfile deps with NATS |
| `799f867f` | docs: sync NATS JetStream architecture, specs, and task records |

### Status

[OK] **Completed**


## Session 46: 完成 D0 DevOps 基础设施准备与全链路验收
<!-- trellis-session: v=2 fp=5823134bd1b31e51 -->

**Date**: 2026-12-18
**Task**: 完成 D0 DevOps 基础设施准备与全链路验收
**Package**: plateau
**Branch**: `main`

### Summary

在单根 go.mod 下通过 Kubebuilder 建立 controller/ 与 Application CRD；切换 Knative Operator 持久控制面（72h GC）；离线固化官方 Forgejo、Zot、Tekton（PaC/Results/Pruner + Rootless BuildKit）与 Argo CD Operator 清单并统一接入 Identity OIDC PKCE；在本地集群跑通从源码提交到 GitOps 发布、错误端口保护与回退的完整链路并归档 D1-D6 脱敏证据。

### Git Commits

| Hash | Message |
|------|---------|
| `b6b90e35` | chore(devops): 拆分平台与 DevOps 路线图，接入 Kubebuilder 工具链 |
| `02587a88` | feat(devops): 完成 D0 基础设施编排、控制器骨架与全链路验收 |

### Status

[OK] **Completed**


## Session 47: 交付 DevOps D1 应用、仓库连接、Zot 换票与控制台工作台
<!-- trellis-session: v=2 fp=4f5e4562e97b2a7f -->

**Date**: 2026-12-24
**Task**: 交付 DevOps D1 应用、仓库连接、Zot 换票与控制台工作台
**Package**: plateau
**Branch**: `main`

### Summary

发布 servora v0.20.0 CRUD 扩展并完成 plateau D1 全链路交付（OpenFGA devops 授权、RepoConnection 与 Application 控制器、无状态 devops-service 与 Zot /v2/token 动态换票、Console DevOps 工作台及 401 熔断与下拉菜单交互修复）。

### Git Commits

| Hash | Message |
|------|---------|
| `ec3e9d34` | feat(security,identity): extract atomic keyfile helper and harden OIDC |
| `0024f027` | feat(authz,resourcemanager): grant service-account management relation |
| `284f1873` | feat(api): add plateau.devops.v1 contracts and regenerate redact code |
| `53d83975` | refactor(cloudrun,audit): adopt servora v0.20.0 crud and list adapters |
| `2cf8e356` | feat(devops,controller): add D1 controllers, service, and Zot token auth |
| `90f3a3c9` | feat(console): add DevOps pages and fix reauth loop and modal lock |
| `1846c3c1` | docs(trellis): update devops and console specs and D1 task records |

### Status

[OK] **Completed**


## Session 48: 完成 DevOps D2 源码与流水线验收
<!-- trellis-session: v=2 fp=a297ec3b74935ad7 -->

**Date**: 2026-12-24
**Task**: 完成 DevOps D2 源码与流水线验收
**Package**: plateau
**Branch**: `main`

### Summary

按应用导入 Git 仓库、查看流水线与执行历史；项目统一管理连接和跨应用执行记录。

### Main Changes

- 仓库契约统一为 RepoConn、connRef 与 artifact.repo，接入凭据选仓、自动 Webhook、原生 PaC 模板、按 UID 合并实时及归档记录。
- Console 按项目与应用切换上下文，应用创建支持直接连接仓库；按分支、状态和应用筛选历史。仓库工具固定 gopls 0.25.0。

### Git Commits

| Hash | Message |
|------|---------|
| `82687e6b` | build(mise): pin gopls for project tooling |
| `1d676ee2` | feat(devops)!: deliver source pipelines and history |
| `84248f0c` | docs(devops): record D2 acceptance and D3 design |

### Testing

- [OK] 独立本地项目中，API 和 Worker 各自改动只触发一条构建，两个镜像均推送成功；清理单条运行后用原 UID 查询归档，撤权和软删后五个 CI 查询均立即返回 403。
- [OK] 生成漂移、Proto、Kustomize、OpenFGA 36 项、DevOps 竞态与 lint、控制器 envtest、Console 73 项测试和全 Web 构建通过。验收明细见 D2 归档 implement.md。

### Status

[OK] **Completed**

### Next Steps

- D3 按项目与运行 UID 打开独立执行详情，展示阶段图、失败步骤和实时及历史日志。


## Session 49: 完成 DevOps D3 执行详情与日志交付验收
<!-- trellis-session: v=2 fp=dc06fcb9417fb730 -->

**Date**: 2026-12-25
**Task**: 完成 DevOps D3 执行详情与日志交付验收
**Package**: plateau
**Branch**: `main`

### Summary

实现网关统一流式策略与 PaC Console 回跳参数注入，扩展 PipelineRun 拓扑与 WatchPipelineRunLogs 契约，基于 Tekton v1 官方强类型实现双源拓扑装配与实时/S3 归档步骤日志拆流，交付 Console 方案 A 横向阶段图与可折叠步骤终端，并加固 Tiltfile tekton-dashboard 端口转发。

### Git Commits

| Hash | Message |
|------|---------|
| `ed749187` | feat(k8s,controller): 统一网关流式策略、扩展只读 RBAC 并注入 PaC 回跳参数 |
| `f771df85` | feat(api): 扩展 PipelineRun 执行拓扑模型与 WatchPipelineRunLogs 流式契约 |
| `04ea8891` | feat(devops): 引入 Tekton v1 强类型实现执行拓扑装配与双源步骤日志流 |
| `e9805be9` | feat(console): 实现执行详情阶段图、可折叠步骤终端并同步规范文档 |

### Status

[OK] **Completed**


## Session 50: D4 制品关联实施、联调验收与规范同步
<!-- trellis-session: v=2 fp=051a0f5a53a935c6 -->

**Date**: 2026-12-26
**Task**: D4 制品关联实施、联调验收与规范同步
**Package**: plateau
**Branch**: `main`

### Summary

完成 DevOps D4 制品关联：配置 Zot 集群内只读策略与网关编码斜杠透传，重构 OCI 令牌标准分层与 go:embed 起步流水线模板，实现双级构建产物提取与按不可变 Digest 聚合的 ArtifactService，落地 Console 项目级与应用级制品视图、表格列序打磨与 Zot 深链直达，并通过本地集群全链路人工验收与全量工程门禁。

### Git Commits

| Hash | Message |
|------|---------|
| `2117b6ea` | chore(task): 新增 D4 制品关联规划并同步路线图导航 |
| `9e96eb43` | feat(k8s): 配置 Zot 内部只读策略并保留网关编码斜杠路径 |
| `aa0466ac` | feat(api): 新增 ArtifactService 只读契约并扩展构建产物字段 |
| `1e6cf447` | feat(devops): 重构 OCI 令牌分层、嵌入流水线模板并实现制品聚合 |
| `aa039ed2` | feat(console): 实现双层级制品视图、Zot 深链跳转并同步规范文档 |

### Status

[OK] **Completed**


## Session 51: 完成 D5 项目环境与 Argo CD 租户隔离
<!-- trellis-session: v=2 fp=7d7fd335bc679e7a -->

**Date**: 2026-12-29
**Task**: 完成 D5 项目环境与 Argo CD 租户隔离
**Package**: plateau
**Branch**: `main`

### Summary

完成 Plateau DevOps D5 项目环境与 Argo CD 多租户隔离：扩展 infra/k8s 子作用域 20 字符命名空间与 IsInCluster 并精简既有命名；Identity 仅为受信任内置客户端开放按需 OIDC groups Scope，并通过私有静态配置 group_mappings（含 first_match）在 data 层通用投影 OpenFGA 关系（由 openfga.RelationGroup 统一三段冒号格式，保持 Identity 零业务硬编码并在单测校验 .fga 存在性）；清理 Argo CD 静态 demo 清单；新增 Env Proto/CRD、ClusterSecretReconciler、EnvReconciler、AppReconciler 与共享 AppProject 细粒度角色同步；实现 app/devops/service EnvService 与 ApplicationService 环境强校验；上线 Console 项目「环境」管理页与应用表单原地新建环境联动；完成本地集群端到端、Argo CD Casbin 策略验证与全量独立门禁并同步规范文档。

### Git Commits

| Hash | Message |
|------|---------|
| `fb82ff48` | docs(task): 启动 D5 项目环境与 Argo CD 租户隔离任务 |
| `7acccf17` | feat(devops)!: 实现项目环境管理与 Argo CD 多租户隔离 |

### Status

[OK] **Completed**


## Session 52: Plateau Kubernetes 命名空间体系重构
<!-- trellis-session: v=2 fp=8ae3852f53607a87 -->

**Date**: 2026-12-31
**Task**: Plateau Kubernetes 命名空间体系重构
**Package**: plateau
**Branch**: `main`

### Summary

新增 internal/ns 统一声明 pdo-*、pdoi-*、pdod-* 与 pcr-* 命名空间规则并扩展 infra/k8s 按需创建、归属核验与 UID 条件删除；补齐 DevOps 资源归属冲突 409 错误契约，实现 CI 空间按需初始化、ProjectRegistry 单飞凭据协调与带定长摘要的 Argo Application 命名防碰撞；解耦 CloudRun 10 位公网路由短码与命名空间并禁用双连字符；完成代码与单测精简降噪、envtest 回收验证及规范与路线图同步。

### Git Commits

| Hash | Message |
|------|---------|
| `8dd8a79f` | docs(trellis): 规划 Kubernetes 命名空间重构 |
| `5003c313` | fix(devops): 补齐资源归属冲突的 409 错误契约 |
| `b31eaa7a` | refactor(k8s)!: 重构租户命名空间与资源归属体系 |
| `07ad9905` | docs: 同步命名空间规范与后续规划 |

### Status

[OK] **Completed**


## Session 53: 完成 DevOps D6 部署详情、资源排障与 Servora v0.20.1 发版
<!-- trellis-session: v=2 fp=04183464b0984df1 -->

**Date**: 2027-01-02
**Task**: 完成 DevOps D6 部署详情、资源排障与 Servora v0.20.1 发版
**Package**: plateau
**Branch**: `main`

### Summary

发布 Servora v0.20.1（补充 slicecrud Proto 反射绑定与 HTTP Dialer.InvokeStream），并在 Plateau 完成 DevOps D6 部署详情页、Argo CD 资源树/事件/脱敏清单/容器日志流对接、HTTPRoute 访问地址提取及 Shiki 双主题 YAML 高亮，通过本地集群全链路演练与 GOWORK=off 全量门禁。

### Git Commits

| Hash | Message |
|------|---------|
| `f94583d1` | feat(devops): 完成 D6 部署详情、资源排障抽屉与 Shiki YAML 高亮 |

### Status

[OK] **Completed**
