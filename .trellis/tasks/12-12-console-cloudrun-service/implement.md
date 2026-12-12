# Console CloudRun Service 实施计划

## 1. 有序实施清单

### 阶段 A：依赖安装、本地代理、错误映射与壳层导航入口
- [x] 按 `design.md` §1.2 读取 `tanstack-query`、`core-tanstack`、`table-features`、`vercel-react-best-practices` 和 `vercel-composition-patterns`，复核 Console 的实际依赖和现有表格组件。
- [x] 在仓库根通过 `pnpm --filter @plateau/console-web add` 安装满足发布冷静期的最新兼容稳定版 `@wterm/dom` 与 `@wterm/react`，核对同版 peer、CSS 入口、只读与初始化 API，更新根锁文件。
- [x] 更新 `app/console/web/vite.config.ts`，增加 `/v1/cloudrun` 开发代理（目标 `process.env.CONSOLE_CLOUDRUN_PROXY_TARGET ?? "http://127.0.0.1:20050"`）。
- [x] 更新 `app/console/web/src/api/errors.ts` 与 `app/console/web/src/api/errors.test.ts`，引入 `@plateau/api/plateau/cloudrun/v1/service.errors` 的 `ServiceErrorReason` 与 `isServiceErrorReason`。覆盖 9 类业务错误、未知兜底、401 / 403，验证配额 429 不被通用限流分支截获。
- [x] 更新 `app/console/web/src/modules/registry.ts`（及 `registry.test.ts`）、`app/console/web/src/components/shell/command-palette.tsx` 与 `app/console/web/src/routes/_console/projects/$projectId/index.tsx`，在项目侧栏 `概览` 下方注册 `无服务器 -> Cloud Run` 入口，并同步补齐 `⌘K` 命令面板与项目概览快捷入口。

### 阶段 B：CloudRun 领域纯函数与 API / SSE 数据层（TDD 先行）
- [x] 实现 `app/console/web/src/features/cloudrun/quota.ts` 与 `quota.test.ts`：按 `Location.metadata` 过滤预设档位，覆盖合法零值、缺省交给后端、非预设值保留及换区重验。
- [x] 实现 `app/console/web/src/features/cloudrun/` 下的 `form-model.ts`、`service-model.ts`、`traffic.ts` 与对应测试：
  - [x] 覆盖 ID、镜像、端口、探针、扩缩容、环境变量名和保留名、`.env` 空值/多等号/重名及禁止静默覆盖；
  - [x] 用生成的 `*Name`、`ServiceUpdateFields` 与 `@servora/proto-utils/crud` 构造请求。断言实际 `body`、`updateMask` 和 `etag`，覆盖无变化、元数据、模板单字段、清空数组、同名密钥保留/改名、仅清凭据和混合清除、探针换类型与删除；
  - [x] 区分期望和实际流量，验证跟随最新与固定版本互斥、本服务归属、整数及总和、0% Tag、Tag 格式和唯一性、回滚保留 Tag 且仅更新 `traffic`。
- [x] 实现 `app/console/web/src/features/cloudrun/log-buffer.ts` 与 `log-buffer.test.ts`：2000 条和 8 MiB 双上限、已观测实例、关键字过滤、清屏、导出与 ANSI/OSC 等控制字符净化。
- [x] 实现 `app/console/web/src/features/cloudrun/api.ts`：复用 `consoleHttpClient` 和 Query `signal`，隔离项目、地域和完整资源名。覆盖地域取全、服务与版本加载更多、`GetRevision` 深链、事件按需读取、仅详情调谐期轮询、写后刷新与删除清理。
- [x] `useRevisionLogStream` 按 `design.md` §2.5 管理订阅，验证切换或卸载时 `close()`、迟到回调失效、参数范围、暂停重连、历史查询、缩零判定和真实错误透传。测试复用现有测试入口，不为测试增加生产接口。

### 阶段 C：服务列表页与双栏渐进式创建/编辑工作台
- [x] 实现 `app/console/web/src/features/cloudrun/components/status-badges.tsx`：统一映射 `Service` / `Revision` 的 `reconciling` 与 `Ready` Condition（含 `ClusterUnavailable` 与 `ServiceNotFound` 降级状态）为语义化 `StatusIndicator` 与诊断列表。
- [x] 实现 `app/console/web/src/routes/_console/projects/$projectId/cloudrun/index.tsx` 和 `components/service-list.tsx`：
  - [x] 顶栏子模块切换页签：`服务`（激活）与 `作业`、`工作池`、`自定义域名`（禁用占位）；
  - [x] 页头 `+ 部署容器` 主按钮（冻结组织禁用）与 `连接代码仓`、`编写函数` 禁用占位按钮及刷新按钮；
  - [x] 全地域 `locations/-` / 指定地域筛选、已加载服务本地搜索、高密度表格、行操作菜单，区分加载、局部异常、失败重试、无服务和无匹配。
- [x] 实现 `app/console/web/src/features/cloudrun/components/service-form.tsx` 并装配至 `cloudrun/new.tsx` 与 `cloudrun/$locationId/services/$serviceId/edit.tsx`：
  - [x] 左栏：部署来源、示例镜像、私有仓凭据、ID、区域、网址、结算、扩缩容、Ingress 及「容器、变量与网络」四子页签，按 PRD R3 逐项实现。
  - [x] 右栏：Sticky「价格摘要」面板（展示 `内测期间免费使用` 与联动的区域、规格、扩缩范围、网络入口），窄屏改为单栏；校验失败定位到具体折叠项。
  - [x] 创建仅允许有效具体地域，编辑锁定地域和服务 ID。表单、抽屉和删除确认锁定初始 `etag`，写操作统一检查冻结状态、重复提交与冲突，敏感输入不进 Query/Mutation 缓存、存储或日志。

### 阶段 D：服务详情四页签工作台、流量切分抽屉与 `wterm` 日志终端
- [x] 实现 `app/console/web/src/features/cloudrun/components/traffic-drawer.tsx`：从 `traffic` 编辑，按 `trafficStatuses` 展示实际分配与网址。回滚确认展示停止跟随最新、保留 Tag，说明目标版本使用部署时的配置和凭据，当前模板不变。
- [x] 实现 `app/console/web/src/features/cloudrun/components/revision-log-terminal.tsx`（并在 `globals.css` 补充 Catppuccin Latte / Mocha 语义样式适配）：
  - [x] 按需加载 `@wterm/react` 与 `@wterm/react/css`，显式 `autoResize`、`cursorBlink={false}`、`onData={noop}`，限制回滚历史；`onReady` 后建流，加载或初始化失败可重试；
  - [x] 顶部工具栏：目标 `Revision` 选择、动态实例 `podName` 筛选、行数/时间范围、`follow` 暂停重连、`previous` 崩溃前容器日志开关、关键字过滤、清屏与 `.log` 下载；
  - [x] 复用所选 `Revision` 快照展示零实例提示，未加载的目标或手动重连再查 `GetRevision`。覆盖 `Active=Unknown` 冷启动、过滤为空、正常结束和协议错误，不用流状态推断缩零。
- [x] 实现 `app/console/web/src/routes/_console/projects/$projectId/cloudrun/$locationId/services/$serviceId/index.tsx`：
  - [x] 顶部状态指示器、已分配网址安全复制/外跳、调谐自动轮询、`部署新版本`、轻量元数据/Ingress 修改弹窗与列表共用的删除确认弹窗；
  - [x] 装配 `overview`（流量分布条、Tag 预览链接、运行配置、受管密钥仅显示标记、`Conditions`）、`revisions`（版本表、快照抽屉、切流抽屉、一键回滚、直跳日志）、`logs`（`wterm` 实时日志终端）与 `events`（`ListServiceEvents` 告警与正常事件列表）四个 URL 同步页签。

### 阶段 E：跨文件代码复用巡检、质量门禁与规范沉淀
- [x] 主动巡检新增代码：合并跨组件可复用的辅助函数，清理无意义的空值防御包装与冗余文案，确认全量样式零硬编码 Hex 色值、零卡片套卡片。
- [x] 执行全套前端验证命令确保零报错通过。
- [x] 按 `trellis-update-spec` 检查并更新 `.trellis/spec/console/frontend.md`（核对实际 `@servora/proto-utils` 导入、`src/features/<product>/` 组织方式、`/v1/cloudrun` 同源接入与只读日志流规范）。

---

## 2. 验证命令与质量门禁

- [x] 路由生成与双 `tsconfig` 类型检查：`pnpm --filter @plateau/console-web run typecheck`
- [x] 设计系统与代码规范检查：`just web::console::lint`（覆盖 `design.md lint DESIGN.md` 与 `eslint .`）
- [x] 单元测试：`just web::console::test`（含服务、表单、配额、流量、历史版本独立凭据、日志、错误及导航）
- [x] 生产静态构建验证：`just web::console::build`
- [ ] 浏览器验收：亮暗主题、窄屏、键盘焦点、历史版本深链与前进后退；验证冻结直达和弹窗中途冻结、不同地域同名行、筛选后加载更多、翻页失败重试与详情轮询停止。
- [ ] 日志验收：在 React StrictMode 下快速切项目/版本/实例和页签，检查旧流即时关闭、无重复订阅，过滤和主题切换不重连；覆盖空响应、断流、重连、`previous`、清屏、下载、异常控制字符及初始化失败重试。
- [x] 已登录同源网关联调：在授权测试项目验证创建、更新、冲突、切流、Tag、回滚、事件、缩零与唤醒重连、超过 30 秒的 SSE 和删除。记录证据及未验证项，不能以模拟成功替代真实验证。
- [x] 运行 GitNexus `detect_changes`（`scope: "all", repo: "plateau"`），核对调用和变更影响。提交前按最终差异再查一次。

### 2026-12-12 验证记录

- Vite 与本机模拟接口：已验证跨地域同名、区域不可用、筛选后翻页失败与重试、创建后停止轮询、冻结直达和弹窗中途冻结（未发出 PATCH）、历史日志深链、零实例和 `previous`。无效版本参数提示重选。暂停和切页后活动流归零；重复暂停、恢复和重连均收到日志。初始化失败注入和完整下载流程仍待验证。
- OrbStack 与 Ardia：通过 `just dev --stream` 启动本机平台，使用已登录的 `https://console.plateau.localhost` 验证项目快捷入口、空服务列表、`Local` 地域（0.5 vCPU、512Mi、0 至 10 实例）及创建页。手动触发 `cloudrun-compile` 和 `console-web`，保持手动更新。
- 原故障：旧版依赖的固定名 Secret 被新版移除，旧版从零扩容卡在 `CreateContainerConfigError`，应用容器未启动且没有日志。原服务 50/50 分流时主地址 10 次请求 7 次失败。未修改原服务或补造旧值。恢复旧流量应先移至健康版本，再用可用凭据重新部署新版本。
- 独立测试服务：同源网关创建第 1 版，单独轮换环境密钥产生第 2 版，旧 `etag` 返回 `409 ETAG_MISMATCH`。在控制台移除普通变量、密钥和拉取凭据产生第 3 版，前两版分别引用原环境快照，共同持有原拉取凭据。
- 确认第 1、2 版实际副本都为零，日志页显示「当前 0 个实例」。在控制台配置第 2、3 版各 50%，第 1 版为 0% + `preview`。请求 `/api/pod` 100 次，分别命中 51、49 次，逐次检查旧值和已移除变量，全部符合预期；预览地址也能唤醒第 1 版并读取原值。
- 已验证诊断事件、历史版本日志深链、浏览器后退及前进、暂停和重连。第 2 版唤醒后收到 4 条日志，同源 SSE `200 text/event-stream` 持续 36.6 秒后主动关闭。
- 一键回滚第 2 版后 12/12 请求均命中，保留第 1 版预览，当前模板仍不含变量和凭据。单独新增、轮换、清除模拟拉取凭据分别生成第 4、5、6 版，流量始终固定到第 2 版。使用公开镜像，未验证真实私有仓库拉取认证。
- 核对测试服务 UID 后由控制台删除，详情返回 `404`，列表已移除；集群中该服务、6 个版本、5 份不可变快照及测试 Pod 均已消失。
- 同名重建获得新服务 UID 和独立快照，容器只读到新值。再次删除后返回 `404`，已确认无测试资源残留。
- 用户复测通过：`podinfo` 第 2 版的更新同时包含 `template.container.env` 和 `template.container.container_port`，端口变为 `9847`；第 3 版只更新环境变量，沿用该端口。两版应用实际监听 `9898`，`queue-proxy` 探测 `9847` 被拒绝。恢复 `9898` 后第 4 版 `Ready=True`，已核实第 1、4 版实际流量各 50%。未确认端口变更的具体输入操作。
- `GOWORK=off` 下 CloudRun 全量 `go test -race -count=1`、`golangci-lint`、`CGO_ENABLED=0` 构建均通过。假集群覆盖写入被拒、响应丢失、失败清理、共享快照最后引用释放；另复现并修复了更新所有者时的 `409`，重读后的注解得到保留。Console lint、双 TypeScript 检查、45/45 单测和生产构建通过。
- GitNexus 对已跟踪改动报告 `CRITICAL`，包含跨服务的同名符号关联。核实了 CloudRun 的创建、更新、删除和 Wire 装配调用；新文件另经代码复查和测试覆盖。

### 已确认：CloudRun 受管凭据随版本固定

- 复现：版本 A 依赖受管密钥，版本 B 将其移除，A 缩零后再分流。`service_secret.go` 的 `syncEnvSecret` 仅按最新模板覆盖服务级 Secret，`service.go` 的 `UpdateRuntime` 在最后一个键移除时删除它，`service_knative.go` 中的旧模板却仍引用原名。替换同名密钥和清除私有仓凭据也有类似风险。
- [x] 两类独立不可变快照、复用与只写投影，直接替换固定名实现，不迁移既有资源。
- [x] 按 UID 区分同名资源；验证仅轮换、并发冲突、失败清理、删除同名重建与最后引用释放。当前模板或保留版本引用时不得回收。
- [x] 删除基于最新模板差异的临时告警和拦截，保留真实错误引导，测试回滚、切流与表单。
- [x] 运行 CloudRun Go 测试和 lint、Console 门禁，手动触发 Tilt，在独立测试服务验收缩零唤醒、分流、Tag、回滚与清理。

---

## 3. 重点检查项

- `app/console/web/src/styles/globals.css` & `DESIGN.md`：任何样式桥接严禁破坏 `design.md lint DESIGN.md` 与 Tailwind v4 `@theme inline` 单向引用关系（禁止引入循环变量或硬编码散乱 Hex）。
- `app/console/web/src/routeTree.gen.ts`：由 `tsr generate` 自动生成，严禁手改。
- `app/console/web/src/features/cloudrun/revision-log-stream.ts` 与 `components/log-terminal-view.tsx`：切换页签或卸载组件时必须确保 `ServerStream.close()` 立即触发，防止后台悬挂 `:watchLogs` 连接。
