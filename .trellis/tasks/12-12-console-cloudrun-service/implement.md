# Console CloudRun Service 实施计划

## 1. 有序实施清单

### 阶段 A：依赖安装、本地代理、错误映射与壳层导航入口
- [ ] 按 `design.md` §1.2 读取 `tanstack-query`、`core-tanstack`、`table-features`、`vercel-react-best-practices` 和 `vercel-composition-patterns`，复核 Console 的实际依赖和现有表格组件。
- [ ] 在仓库根通过 `pnpm --filter @plateau/console-web add` 安装满足发布冷静期的最新兼容稳定版 `@wterm/dom` 与 `@wterm/react`，核对同版 peer、CSS 入口、只读与初始化 API，更新根锁文件。
- [ ] 更新 `app/console/web/vite.config.ts`，增加 `/v1/cloudrun` 开发代理（目标 `process.env.CONSOLE_CLOUDRUN_PROXY_TARGET ?? "http://127.0.0.1:20050"`）。
- [ ] 更新 `app/console/web/src/api/errors.ts` 与 `app/console/web/src/api/errors.test.ts`，引入 `@plateau/api/plateau/cloudrun/v1/service.errors` 的 `ServiceErrorReason` 与 `isServiceErrorReason`。覆盖 9 类业务错误、未知兜底、401 / 403，验证配额 429 不被通用限流分支截获。
- [ ] 更新 `app/console/web/src/modules/registry.ts`（及 `registry.test.ts`）、`app/console/web/src/components/shell/command-palette.tsx` 与 `app/console/web/src/routes/_console/projects/$projectId/index.tsx`，在项目侧栏 `概览` 下方注册 `无服务器 -> Cloud Run` 入口，并同步补齐 `⌘K` 命令面板与项目概览快捷入口。

### 阶段 B：CloudRun 领域纯函数与 API / SSE 数据层（TDD 先行）
- [ ] 实现 `app/console/web/src/features/cloudrun/quota.ts` 与 `quota.test.ts`：按 `Location.metadata` 过滤预设档位，覆盖合法零值、缺省交给后端、非预设值保留及换区重验。
- [ ] 实现 `app/console/web/src/features/cloudrun/form-model.ts` 与 `form-model.test.ts`：
  - [ ] 覆盖 ID、镜像、端口、探针、扩缩容、环境变量名和保留名、`.env` 空值/多等号/重名及禁止静默覆盖；
  - [ ] 用生成的 `*Name`、`ServiceUpdateFields` 与 `@servora/proto-utils/crud` 构造请求。断言实际 `body`、`updateMask` 和 `etag`，覆盖无变化、元数据、模板单字段、清空数组、同名密钥保留/改名、仅清凭据和混合清除、探针换类型与删除；
  - [ ] 区分期望和实际流量，验证跟随最新与固定版本互斥、本服务归属、整数及总和、0% Tag、Tag 格式和唯一性、回滚保留 Tag 且仅更新 `traffic`。
- [ ] 实现 `app/console/web/src/features/cloudrun/log-buffer.ts` 与 `log-buffer.test.ts`：2000 条和 8 MiB 双上限、已观测实例、关键字过滤、清屏、导出与 ANSI/OSC 等控制字符净化。
- [ ] 实现 `app/console/web/src/features/cloudrun/api.ts`：复用 `consoleHttpClient` 和 Query `signal`，隔离项目、地域和完整资源名。覆盖地域取全、服务与版本加载更多、`GetRevision` 深链、事件按需读取、仅详情调谐期轮询、写后刷新与删除清理。
- [ ] `useRevisionLogStream` 按 `design.md` §2.5 管理订阅，验证切换或卸载时 `close()`、迟到回调失效、参数范围、暂停重连、历史查询、缩零判定和真实错误透传。测试复用现有测试入口，不为测试增加生产接口。

### 阶段 C：服务列表页与双栏渐进式创建/编辑工作台
- [ ] 实现 `app/console/web/src/features/cloudrun/components/status-badges.tsx`：统一映射 `Service` / `Revision` 的 `reconciling` 与 `Ready` Condition（含 `ClusterUnavailable` 与 `ServiceNotFound` 降级状态）为语义化 `StatusIndicator` 与诊断列表。
- [ ] 实现 `app/console/web/src/routes/_console/projects/$projectId/cloudrun/index.tsx`：
  - [ ] 顶栏子模块切换页签：`服务`（激活）与 `作业`、`工作池`、`自定义域名`（禁用占位）；
  - [ ] 页头 `+ 部署容器` 主按钮（冻结组织禁用）与 `连接代码仓`、`编写函数` 禁用占位按钮及刷新按钮；
  - [ ] 全地域 `locations/-` / 指定地域筛选、已加载服务本地搜索、高密度表格、行操作菜单，区分加载、局部异常、失败重试、无服务和无匹配。
- [ ] 实现 `app/console/web/src/features/cloudrun/components/service-form.tsx` 并装配至 `cloudrun/new.tsx` 与 `cloudrun/$locationId/services/$serviceId/edit.tsx`：
  - [ ] 左栏：顶部部署来源三选一卡片（容器镜像激活，代码仓/函数禁用占位）、镜像输入框与示例镜像快捷填入、可展开私有仓凭据（编辑态支持保持/替换/清除）、服务 ID 与区域选择、预计端点格式提示、`+ 添加自定义网址` 禁用占位、结算方式只读占位、最小/最大实例扩缩容、Ingress 单选（无冗余 OIDC 说明文案）、底部默认折叠的「容器、变量与网络」四子页签（`设置`［端口、CPU/内存动态档位、并发、超时、命令参数、启动与存活探针］、`变量和密钥`［明文/受管密钥、`retainSecret`、`.env` 批量导入］、`网络`［`HTTP/2 端到端 h2c` 开关］、`存储卷`［禁用占位］）；
  - [ ] 右栏：Sticky「价格摘要」面板（展示 `内测期间免费使用` 与联动的区域、规格、扩缩范围、网络入口），窄屏改为单栏；校验失败定位到具体折叠项。
  - [ ] 创建仅允许有效具体地域，编辑锁定地域和服务 ID。表单、抽屉和删除确认锁定初始 `etag`，写操作统一检查冻结状态、重复提交与冲突，敏感输入不进 Query/Mutation 缓存、存储或日志。

### 阶段 D：服务详情四页签工作台、流量切分抽屉与 `wterm` 日志终端
- [ ] 实现 `app/console/web/src/features/cloudrun/components/traffic-drawer.tsx`：从 `traffic` 编辑，按 `trafficStatuses` 展示实际分配与网址。回滚确认展示停止跟随最新、保留 Tag 和不恢复配置/密钥的影响；与列表入口复用。
- [ ] 实现 `app/console/web/src/features/cloudrun/components/revision-log-terminal.tsx`（并在 `globals.css` 补充 Catppuccin Latte / Mocha 语义样式适配）：
  - [ ] 按需加载 `@wterm/react` 与 `@wterm/react/css`，显式 `autoResize`、`cursorBlink={false}`、`onData={noop}`，限制回滚历史；`onReady` 后建流，加载或初始化失败可重试；
  - [ ] 顶部工具栏：目标 `Revision` 选择、动态实例 `podName` 筛选、行数/时间范围、`follow` 暂停重连、`previous` 崩溃前容器日志开关、关键字过滤、清屏与 `.log` 下载；
  - [ ] 复用所选 `Revision` 快照展示零实例提示，未加载的目标或手动重连再查 `GetRevision`。覆盖 `Active=Unknown` 冷启动、过滤为空、正常结束和协议错误，不用流状态推断缩零。
- [ ] 实现 `app/console/web/src/routes/_console/projects/$projectId/cloudrun/$locationId/services/$serviceId/index.tsx`：
  - [ ] 顶部状态指示器、已分配网址安全复制/外跳、调谐自动轮询、`部署新版本`、轻量元数据/Ingress 修改弹窗与列表共用的删除确认弹窗；
  - [ ] 装配 `overview`（流量分布条、Tag 预览链接、运行配置、零明文环境变量清单、`Conditions`）、`revisions`（版本表、快照抽屉、切流抽屉、一键回滚、直跳日志）、`logs`（`wterm` 实时日志终端）与 `events`（`ListServiceEvents` 告警与正常事件列表）四个 URL 同步页签。

### 阶段 E：跨文件代码复用巡检、质量门禁与规范沉淀
- [ ] 主动巡检新增代码：合并跨组件可复用的辅助函数，清理无意义的空值防御包装与冗余文案，确认全量样式零硬编码 Hex 色值、零卡片套卡片。
- [ ] 执行全套前端验证命令确保零报错通过。
- [ ] 按 `trellis-update-spec` 检查并更新 `.trellis/spec/console/frontend.md`（核对实际 `@servora/proto-utils` 导入、`src/features/<product>/` 组织方式、`/v1/cloudrun` 同源接入与只读日志流规范）。

---

## 2. 验证命令与质量门禁

- [ ] 路由生成与双 `tsconfig` 类型检查：`pnpm --filter @plateau/console-web run typecheck`
- [ ] 设计系统与代码规范检查：`just web::console::lint`（覆盖 `design.md lint DESIGN.md` 与 `eslint .`）
- [ ] 单元测试：`just web::console::test`（覆盖 `errors.test.ts`、`registry.test.ts`、`quota.test.ts`、`form-model.test.ts`、`log-buffer.test.ts`）
- [ ] 生产静态构建验证：`just web::console::build`
- [ ] 浏览器验收：亮暗主题、窄屏、键盘焦点、历史版本深链与前进后退；验证冻结直达和弹窗中途冻结、不同地域同名行、筛选后加载更多、翻页失败重试与详情轮询停止。
- [ ] 日志验收：在 React StrictMode 下快速切项目/版本/实例和页签，检查旧流即时关闭、无重复订阅，过滤和主题切换不重连；覆盖空响应、断流、重连、`previous`、清屏、下载、异常控制字符及初始化失败重试。
- [ ] 已登录同源网关联调：在授权测试项目验证创建、更新、冲突、切流、Tag、回滚、事件、缩零与唤醒重连、超过 30 秒的 SSE 和删除。记录证据及未验证项，不能以模拟成功替代真实验证。
- [ ] 提交前代码图谱变更分析：运行 GitNexus `detect_changes`（`scope: "all", repo: "plateau"`）确认变更影响清晰可控

---

## 3. 重点检查项

- `app/console/web/src/styles/globals.css` & `DESIGN.md`：任何样式桥接严禁破坏 `design.md lint DESIGN.md` 与 Tailwind v4 `@theme inline` 单向引用关系（禁止引入循环变量或硬编码散乱 Hex）。
- `app/console/web/src/routeTree.gen.ts`：由 `tsr generate` 自动生成，严禁手改。
- `app/console/web/src/features/cloudrun/api.ts`（SSE 连接）：切换页签或卸载组件时必须确保 `ServerStream.close()` 立即触发，防止后台悬挂 `:watchLogs` 连接。
