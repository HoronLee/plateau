# 云控制台前端壳层与工程规范

适用于 `app/console/web`（Vite 6 + React 19 + `@tanstack/react-router` 文件路由 + `@tanstack/react-query` + Tailwind CSS v4 + `shadcn/ui` `radix-nova`），纳入根 `pnpm-workspace.yaml` 统一管理；架构范围见 [架构](architecture.md)。

- **样式与令牌约束**：`src/styles/design-tokens.css` 由 `pnpm --filter @plateau/console-web run tokens:export` 从 `DESIGN.md` 生成并经 `src/styles/globals.css` 的 `:root`（Latte）与 `.dark`（Mocha）通过 `var(--color-*)` 单向桥接至 Tailwind v4 `@theme inline` 与 shadcn 语义变量，组件与 `globals.css` 均禁止硬编码散乱 Hex 色值；为避免与 `@theme inline` 同名变量（`--color-primary`、`--color-border`、`--color-accent`）形成自引用循环，`DESIGN.md` 在保留 `primary` 满足 `missing-primary` 规则的同时声明 `brand-primary`、`hairline`、`hairline-strong` 等无冲突字面量令牌；`DESIGN.md` 中 `spacing` 令牌必须使用 `space-*` 等前缀命名，禁止使用裸 `xs` / `sm` / `md` / `lg` / `xl` / `2xl` 以免导出的 `--spacing-*` 覆盖 Tailwind v4 容器宽度令牌（`max-w-xs`～`max-w-xl`）；`DialogContent` 必须固定声明 `grid-cols-[minmax(0,1fr)]` 防止内部 `<pre>` / `<code>` 按 `min-content` 撑出弹窗右框，侧滑抽屉 `SheetContent` 默认宽度不得使用带 `data-[side=*]:` 的高优先级类以免压制业务侧 `sm:max-w-*` 覆写，`DropdownMenu` 默认保持 `modal={false}` 以免与 `Dialog`、`Sheet` 或 `⌘K` 叠加切换时残留 `document.body.style.pointerEvents = "none"` 或引发焦点争抢；顶栏与侧栏统一采用 `--sidebar` / `--sidebar-border`（`Mantle` 外框层），主题切换菜单与 `⌘K` 面板支持“亮色（Latte） / 暗色（Mocha） / 跟随浏览器”三态并经 `ThemeProvider`（`plateau_console_theme`）实时同步根节点 `.dark` 类名。
- **顶栏与文案**：`48px` 顶栏包含全局菜单、`<ConsoleBrandMark /> / [Organization ▾] / [Project ▾]` 斜杠层级切换器、`⌘K` 命令面板、三态主题切换菜单、消费同源 `GET /userinfo` 的个人菜单与外跳账号中心入口。面向用户的界面严禁暴露“软删除”、“回收站”、“短标识 / Slug”等底层实现词汇，统一使用“ID”（如组织 ID、项目 ID、服务账号 ID）、“删除项目 / 已删除项目”、“删除组织 / 已删除的组织”与精炼无括号产品话术；表头、导航、分组、按钮与提示禁止使用「XX与XX」/ `"A and B"` 并列式复合标签，统一采用简短单一核心名词（如「提交」「分支」「时间」「托管平台」「CI / CD」）；当活跃组织处于 `ORGANIZATION_STATE_FROZEN` 时，壳层顶部自动展示全局只读横幅并禁用破坏性变更入口。
- **传输、引导与错误映射**：`src/api/client.ts` 使用 `@servora/proto-utils/client` 的 `createHttpClient({ baseURL: "/", credentials: "same-origin", retry: 0 })`；各业务通过 `createTransport(consoleHttpClient, { signal })` 构造 `@plateau/api` 生成的客户端。资源名和局部更新统一使用 `*.crud` 生成的 `*Name`、`*UpdateFields` 及 `@servora/proto-utils/crud` 的 `buildUpdatePatch` 或 `makeUpdateMask`，禁止手拼路径、掩码或复制客户端。当用户尚无任何组织时，路由守卫引导至单卡片必填初始化页 `/onboarding`（默认预填 `<Name>'s Organization`，仅初始化个人或团队组织，不自动创建空壳 `Project`）；所有错误统一经 `resolveConsoleError` 映射领域错误枚举与网关 `BackendTrafficPolicy` 本地 `401`/`429` JSON 错误体；`401` 重认证经 `decideReauthAction` 执行两阶段恢复与熔断（首次刷新触发网关重授权、15s 内仍 `401` 时跳 `/oauth2/logout` 清理失效网关 Cookie、30s 内再次 `401` 停止自动跳转展示手动重新登录入口，各查询 `queryFn` 严禁在 `200` 时自动调用 `clearReauthState()` 以防 `/userinfo` 与 `/v1/*` 返回状态不一致时重置时间窗引发无限刷新风暴，仅在用户手动点击重新登录时显式调用）；用户头像外链必须经 `normalizeSafeAvatarUrl` 过滤协议后渲染，服务账号密钥明文 `client_secret` 仅在签发弹窗内存中单次展示且绝不落入本地存储。
- **质量门禁**：生成路由树 `src/routeTree.gen.ts` 由 `tsr generate` 维护并在 `prek.toml` 排除钩子改写；修改 `DESIGN.md` 或源码后执行 `just web::console::lint`（含 `design.md lint`、`eslint` 与双 `tsconfig` 类型检查）、`just web::console::test` 与 `just web::console::build`。

## 导航与反馈

- `src/modules/registry.ts` 统一定义组织和项目下的模块、图标、默认页、子页面和快速访问资格。全局抽屉仅列入口，未选项目时仅列组织管理；`⌘K` 保留项目及所属组织的子页面直达能力，相同地址不重复，禁用项不生成链接或搜索结果。壳层不硬编码产品菜单。
- 选择组织进入项目列表，选择项目进入欢迎页。欢迎页无侧栏，只显示项目身份和快速访问，不为计数拉取成员或服务账号。模块默认页仅用于模块入口，不能覆盖深链接。例如 `/projects/demo/cloudrun/new` 应选中「服务」，不能匹配项目概览或重定向回列表。用 `src/modules/registry.test.ts` 覆盖尾斜杠、同名设置页、子路径和禁用项。
- 桌面模块侧栏共享 `plateau_console_sidebar_collapsed`（`1` 为 `56px`，`0` 为 `224px`）。窄屏用模块名旁的下拉菜单，独立于折叠偏好且与全局抽屉互斥。导航开合不得重新挂载业务页、重置表单或重连日志。
- 菜单沿用 `16px` Lucide 图标与 `currentColor`，纯图标控件需具备可访问名称。折叠菜单的 Tooltip 在悬停和键盘聚焦时均可见，箭头与浮层同色。提示与通知使用 `--popover`、`--popover-foreground`、`--border` 和至少 `13px` 的正文。Sonner 默认样式读取 `--normal-bg`、`--normal-text`、`--normal-border`，仅设置亮暗模式或工具类仍可能出现黑白底色；在全局通知组件映射这些变量，在亮暗模式与跟随浏览器时核对实际显示。

## DevOps 项目与应用导航

- `/projects/$projectId/devops` 的默认页是 `applications`。项目侧栏列「应用」「流水线」「制品」「环境」，底部「设置」进入 `settings/repositories`；点击项目侧栏任一菜单均保持在项目侧栏内，仅点击具体应用、流水线执行记录、制品仓库或环境详情中的应用部署行才进入对应应用侧栏。项目「环境」页（`environments`）使用单一核心名词表头「环境 / 地域 / 应用 / 状态」（汇总该环境下的部署异常提示），点击环境行进入仍停留在项目侧栏的环境详情页 `environments/$envId`（「已部署应用」表头为「应用 / 交付方式 / 状态 / 制品 / 访问地址」，点击应用行带 `?from=env` 进入部署详情并支持一键返回原环境详情）。新建与编辑应用页 `ApplicationForm` 在开启持续部署时展示「交付方式」卡片（内置 `Argo CD GitOps` 与置灰 `后续支持` 扩展通道）及 `清单目录` 右侧的轻量「清单示例」弹窗入口，可以原地连接仓库或原地新建环境，新增成功后只回填发起操作的字段并保留其余草稿；仓库连接与环境均归项目，可被多个应用复用。
- 新建仓库连接时，设置页和仅部署入口默认不自动配置 Webhook，源码入口在托管平台支持且凭据可用时默认开启。显式选择优先，重新打开时按当前入口初始化；编辑不得隐式重配远端 Hook。环境空间名及 Argo 外链取服务端结果，不用环境 ID 替代。
- `applications/$applicationId/{overview,pipelines,artifacts,deployments,settings}` 使用应用侧栏，显示「全部应用」、应用切换器、概览与应用设置。应用侧栏支持条目级 `available` 过滤并自动隐藏空组：「持续集成」分组按需展示「流水线」（配置源码连接时可见）与「制品」（配置制品仓库或源码连接时可见），「持续部署」分组按需展示「部署」（配置部署目标时可见）。分组不用英文后缀，不显示空组或未交付菜单。应用概览与部署列表（`applications/$applicationId/deployments`，6 列表头「环境 / 地域 / 交付方式 / 状态 / 制品 / 访问地址」，不重复放置右上角「应用设置」按钮）点击环境直接进入部署详情 `deployments/$envId`：前端通过 `resolveDeploymentStatusBadge` 将后端同步与健康双维状态合成为单一「状态」列（消除双绿标与子资源空横线），统一采用领域词「制品」（多镜像时收敛为首项与 `+N`）、「资源」（对齐 Argo CD `Resources` 树形展开工作负载下属 `ReplicaSet` / `Pod`，首次空目录时展示含「清单示例」的引导卡片）与「同步记录」，点击「日志」或「详情」从右侧滑出「日志 / 事件 / 清单」三合一排障抽屉（`useDeploymentLogs` 采用 `requestAnimationFrame` 合帧 `5,000` 行环形缓冲，切换参数或关闭抽屉立即 `AbortController` 断流；所有只读 YAML 视图统一经 `YamlCodeBlock` 复用 `@shikijs/core` 纯 JS 引擎与 `catppuccin-latte` / `catppuccin-mocha` 双主题着色并展示行号）。切换应用时在目标应用保留可用的页面，否则回概览；清除原应用的筛选、草稿和弹窗。最近访问按用户和项目隔离，只显示当前可见的应用。
- 制品页在项目级（`artifacts`）与应用级（`applications/$applicationId/artifacts`）均采用紧凑横向表格，按不可变 `Digest` 聚合版本与多次构建，提供一键复制 `@sha256:` 与 `:tag` 拉取地址、跳转构建详情与打开镜像库外链；执行详情与概览仅在 `SUCCEEDED` 构建存在 `imageDigest` 时展示产出制品，失败或运行中构建绝不沿用旧制品。
- `runs` 按项目查询执行记录，不读取 Git 定义。应用流水线使用路由中的应用 ID 限定 `ListPipelines` 和 `ListPipelineRuns`，流水线、分支和状态筛选随 URL 保存；不再选择应用。历史为主视图，按需打开定义与原始 YAML，定义入口提示异常数量。
- `repoRefs` 中 `MISSING` 才引导起步；`UNREACHABLE` 展示读取失败和重试，`UNSUPPORTED_PROVIDER` 说明不支持。重试定义不影响历史。定义存在但没有运行时显示「未发现对应的执行记录」，不推断原因。单文件 `parseError` 不阻断其他定义，`resultsDegraded` 保留实时记录并提示归档暂不可用。查询失败不能当作空列表。

## Cloud Run 服务工作台

- **范围**：`src/routes/_console/projects/$projectId/cloudrun/` 处理类型安全的参数、导航与装配，查询、表单和视图归 `src/features/cloudrun/`。日常迭代使用 `just web::console::dev`（Vite `:20042`），`CONSOLE_CLOUDRUN_PROXY_TARGET` 默认 `http://127.0.0.1:20050`；需要登录和网关验证时再用 `just dev` 启动 Tilt，访问 `https://console.plateau.localhost`。
- **调用**。`createCloudRunApi(signal?)` 消费同源 `/v1/cloudrun`。仅跨地域列表允许 `locations/-`。列表按完整 parent 分页，历史与流量候选分开缓存。服务调谐或部署期间刷新服务与子查询。独立查看仍在部署的版本时继续刷新，归档后停止。事件按版本和级别先筛选再分页。
- **写入**：以打开编辑器时的 `etag` 和初始值构造差量。改动 `env` 才发送完整数组，保留同名受管密钥用 `retainSecret: true`。敏感输入不进入 Query 或 Mutation 缓存。流量按 `traffic` 编辑，`trafficStatuses` 仅用于展示实际结果。
- **访问地址**：服务 ID 和流量标签均保留 `--` 分隔符，输入中只允许单连字符。地址来自后端的实际状态，禁止用项目名或 Namespace 拼接。
- **历史版本与密钥**。版本使用部署时的[不可变凭据快照](../cloudrun/backend.md)。禁止比较当前模板与历史变量来推断故障。`已回收` 和部署结果分别展示。回滚仅用 `updateMask: "traffic"` 将流量固定到仍存续且已就绪的版本，保留原 Tag 为 0% 入口，不覆盖当前模板。
- **校验与错误**：冻结组织禁写，`409` 要求刷新确认，不重试写请求。`SERVICE_ERROR_REASON_QUOTA_EXCEEDED` 优先于网关 `429`。不可向用户回显提交配置的原始错误正文。
- **诊断**。服务主状态与版本阶段分别显示。日志页用选中版本的诊断和服务当前的 `trafficStatuses`。`重新部署` 打开当前配置，按 `fieldPath` 定位，由用户提交。平台事件默认显示中文原因，脱敏原文折叠。应用打印的地址照原文显示。
- **导航**。独立 `/projects/$projectId/cloudrun/$locationId/services/$serviceId/logs` 保留旧 `?tab=logs&revision=...` 指定的版本。显式选择不随新部署切换。最新部署未创建版本时不自动显示旧版日志。非法版本提示重选。
- **读取**。`ListRevisionLogs` 回看，`WatchRevisionLogs` 追踪同一筛选范围。版本或参数变化、离页时取消请求并关闭旧流。缩零时等待，已回收版本只读。仅 `hasPrevious` 为真时提供上次输出。临时断线保留已有行，授权失效或资源删除则清空。缺口单独显示，禁止混入正文。
- **原文**。易读与原始输出共用缓存、暂停状态和订阅。按 UID 去重，迟到行追加并标「补入」。复制和下载仅导出已加载的应用正文，保留 Tab、空行和行尾空格，移除终端指令和双向控制符。
- **验证**。单测检查差量请求、`etag`、归档、流量、原文保真、缓存上限和旧回调隔离。经已登录网关核对深链接、部署修复、静默订阅、视图切换和下载。
- **易错示例**：`registryAuth` 只写。比较 `{}` 和 `{ registryAuth: null }` 会漏掉清除操作；已有凭据时将 `hasRegistryAuth` 作为初始比较值，对当前 `null` 启用 `clearableFields`，断言掩码含 `registry_auth` 且正文无凭据。
