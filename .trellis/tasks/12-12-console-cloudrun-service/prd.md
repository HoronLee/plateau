# Console CloudRun Service 控制台工作台

## Goal

在 `Plateau Cloud Console`（`app/console/web`）交付面向租户项目的 **Cloud Run `Service` 前端工作台**，直接消费同源控制面契约 `plateau.cloudrun.v1`（`LocationService`、`ServiceService`、`RevisionService`），为用户提供跨地域服务总览、对标 Google Cloud Run 双栏渐进式容器部署与配置变更、不可变 `Revision` 百分比流量切分与 Tag 预览网址/一键回滚、K8s 诊断事件，以及基于 `wterm.dev`（`@wterm/react`）的多实例 SSE 实时只读日志终端，同时为路线图后续规划的 Cloud Run 子模块与构建/计费能力预留固定布局占位。

## Confirmed Facts

- **同源入口**：`deploy/k8s/gateway/httproutes.yaml` 已声明 `https://console.plateau.localhost/v1/cloudrun` 到 `cloudrun-service:20050` 的转发。`cloudrun-stream` 对 `:watchLogs` 豁免普通请求的 30s 超时，仍需处理空闲断流和客户端建连失败。Vite 代理仅用于独立开发，登录与长连接验收走同源网关。
- **TypeScript SDK**：`@plateau/api/plateau/cloudrun/v1` 提供客户端与消息类型，资源名、更新字段和错误守卫分别从生成的 `*.crud`、`*.errors` 子路径引入。Console 已使用 `@servora/proto-utils`；当前 `0.3.0` 的 `ServerStream` 支持事件、错误和主动关闭，不通知正常结束。
- **动态地域配额元数据**：`app/cloudrun/service/internal/data/data.go` 中的 `LocationService` 已在 `Location.metadata` 下发当前服务配置的默认规格与配额上下限（`default_cpu`、`min_cpu_milli`、`max_cpu_milli`、`default_memory`、`min_memory_bytes`、`max_memory_bytes`、最小/最大实例数、最大并发、超时秒数及可选 `run_domain`）。
- **设计系统与文案纪律**：单一视觉事实来源为 `app/console/web/DESIGN.md`（Catppuccin Latte / Mocha 双主题、`1px` 线框、禁止卡片套卡片、禁止硬编码 Hex 色值、通过 `design.md lint DESIGN.md` 校验）；界面文案须克制精炼，严禁输出内部实现术语（如 `Slug`、`pcp-*`、`KPA`、`Queue-Proxy`）或显而易见的冗余架构解释。

## Requirements

### R1. 导航注册、快捷入口与本地开发代理
- **侧栏挂载**：在 `app/console/web/src/modules/registry.ts`（`scope: "project"`）中，于顶部 `概览` 下方、`IAM 与管理` 上方新增分组标题 **`无服务器`**，包含一级直达菜单项 **`Cloud Run`**（目标路径 `/projects/${projectId}/cloudrun`），为未来归入 `计算` 分组的轻量云服务器（KubeVirt 虚拟机）预留清晰并列层级。
- **全局检索与项目概览联动**：在项目概览页 `app/console/web/src/routes/_console/projects/$projectId/index.tsx` 快捷入口与 `⌘K` 命令面板 `app/console/web/src/components/shell/command-palette.tsx` 的当前项目导航中同步补充 `Cloud Run` 入口。
- **开发代理与错误映射**：在 `app/console/web/vite.config.ts` 增加 `/v1/cloudrun` 本地开发代理；在 `app/console/web/src/api/errors.ts`（`resolveConsoleError`）接入 `isServiceErrorReason` 映射全部 `ServiceErrorReason` 为简明中文提示。
- **统一写保护**：冻结组织中的列表、详情、直达创建/编辑页和已打开的弹窗均禁止发起写请求，查看与排障仍可用。权限不足、配额耗尽、网关限流、登录失效分别反馈；同一操作提交期间防止重复提交。

### R2. Cloud Run 服务列表页与子模块占位（`/projects/$projectId/cloudrun`）
- **页内子模块页签占位**：页头下方展示子模块切换页签栏——`服务`（当前激活）以及 `作业`、`工作池`、`自定义域名`（均为禁用占位态，提前固定 Cloud Run 工作区顶层布局）。
- **页头操作与未来构建入口占位**：主操作按钮为 `+ 部署容器`（组织处于 `ORGANIZATION_STATE_FROZEN` 冻结只读态时自动禁用），并列保留禁用占位的 `连接代码仓` 与 `编写函数` 按钮及手动刷新按钮。
- **跨地域聚合与筛选**：默认以 `projects/{project}/locations/-` 分页请求服务列表，可选地域来自完整 `ListLocations` 结果。按服务 ID、显示名称或配置镜像筛选已加载的服务，标明筛选范围，有下一页时可继续「加载更多」。区分加载中、查询失败可重试、尚无服务与已加载项无匹配。按完整资源名区分不同地域的同名服务。
- **高密度列表**：展示状态与文字、名称与 ID、区域、访问端点、网络入口、最新就绪版本、当前配置镜像、更新时间和行菜单（部署新版本、管理流量、查看日志、删除服务）。网址仅使用接口已返回的有效 HTTP(S) 地址，支持复制与外跳，内部地址标注可见范围。空状态不加装饰插画。
- **局部异常**：`ClusterUnavailable`、`ServiceNotFound` 分别提示地域不可达、服务资源缺失；不把缺失的模板或状态显示为默认规格或就绪，不开放依赖该数据的变更操作。可刷新，其他地域照常使用。

### R3. 双栏渐进式创建服务与部署新版本（`/projects/$projectId/cloudrun/new` & `.../services/$serviceId/edit`）
- **左栏自上而下渐进表单（复刻 GCP Cloud Run 交互骨架）**：
  1. **部署来源三选一卡片**：`从现有容器镜像部署`（激活选中） | `从代码仓库持续部署`（禁用占位） | `使用内嵌编辑器创建函数`（禁用占位）。
  2. **容器镜像与私有仓凭据**：必填容器镜像地址输入框，提供「填入示例镜像」快捷测试操作，以及按需展开的「私有镜像仓拉取凭据（`RegistryAuth`：仓库地址 / 用户名 / 密码）」（编辑已有凭据的服务时标示“已配置拉取凭据”，支持保持不变、替换新凭据或清除凭据）。
  3. **基础配置与网址占位**：创建态输入服务 ID（实时校验 `^[a-z]([a-z0-9-]{0,28}[a-z0-9])?$`，创建后不可修改）、可选显示名称与描述、选择部署区域（创建后不可修改）；仅在选择公网入口且所选区域提供 `Location.metadata.run_domain` 时展示不可点击的地址格式示例。编辑态展示已分配的 `uri` 及实际可见范围；下方预留禁用的 `+ 添加自定义网址` 占位按钮。
  4. **结算与服务扩缩**：保留只读禁用的「结算方式（基于请求 / 基于实例）」展示占位；提供自动扩缩「最小实例数 / 最大实例数」输入（默认值与上下限动态取自所选 `Location.metadata`，最小实例为 `0` 时简短标注无请求自动休眠，设为 `1` 及以上减少冷启动）。
  5. **Ingress 网络入口**：`全部`（`INGRESS_TRAFFIC_ALL`）与 `仅限内部`（`INGRESS_TRAFFIC_INTERNAL_ONLY`）二选一（不添加任何关于数据面无平台 OIDC 校验的冗余说明文案）。
  6. **底部默认折叠面板「容器、变量与网络」**：展开后设四个子页签：
     - `设置`：容器端口（默认 `8080`）、内存与 CPU 规格选择（动态读取 `Location.metadata` 默认值与配额上下限）、单实例最大并发与请求超时秒数、容器入口命令（`command`）与参数（`args`）、可选启动探针（`Startup Probe`）与存活探针（`Liveness Probe`，支持 `HTTP GET` 与 `TCP Socket`）；
     - `变量和密钥`：管理普通明文变量与受管密钥（`secretValue`，创建后零明文回显；编辑态已有受管密钥默认采用 `retainSecret: true` 保持原值，支持一键替换新密钥值或移除；支持 `.env` 多行文本粘贴导入；实时拦截 `PORT`、`K_SERVICE`、`K_REVISION`、`K_CONFIGURATION` 保留变量名与重名变量）；
     - `网络`：`使用 HTTP/2 端到端（h2c）` 开关（映射 `CONTAINER_PORT_PROTOCOL_H2C` 与默认 `CONTAINER_PORT_PROTOCOL_HTTP1`）；
     - `存储卷`：禁用占位子页签。
- **右栏 Sticky「价格摘要」面板**：醒目展示 **`内测期间免费使用`**，并实时联动反映左栏当前所选的区域、CPU / 内存规格、实例扩缩范围与网络入口摘要。
- **区域与表单状态**：创建时优先沿用列表所选的有效具体区域，否则默认选中首个可用区域并明确展示；没有可用区域时禁止提交。换区后更新未改动的默认值，保留并重新校验用户输入。编辑从当前服务配置初始化，轮询不得覆盖草稿；折叠区域内的错误须能展开并定位。窄屏改为单栏，摘要不遮挡提交区。
- **保存与并发**：只提交改动项，无变化时不发送请求。更新、切流、回滚、删除均使用开始操作时所见的 `etag`；版本冲突时提示重新加载并确认，禁止自动覆盖。受管密钥、仓库密码只用于本次提交，禁止持久化或在响应、摘要和错误中回显。保存成功进入相应服务详情，部署结果以最新状态为准。

### R4. 服务详情工作台与调谐自动轮询（`/projects/$projectId/cloudrun/$locationId/services/$serviceId`）
- **页头与主操作**：展示服务标题、状态、已分配的访问网址、`部署新版本` 和轻量元数据/Ingress 编辑入口。列表和详情共用删除确认，展示地域与服务 ID，输入匹配后才能永久删除；成功后回到当前项目的 Cloud Run 服务列表。调谐中自动刷新，已就绪或明确失败后停止，后台暂停，允许手动刷新。
- **四页签工作区（支持 `?tab=overview|revisions|logs|events` URL 参数同步）**：
  1. **概览与配置（`overview`）**：单层 `1px` 分割摘要条与配置详情（当前流量分配与 Tag 预览网址、容器镜像、CPU/内存/端口/协议/并发/超时/扩缩容配置、环境变量清单［受管密钥仅显示已托管标记不回显任何明文］、健康探针摘要及 `Conditions` 就绪诊断明细）。
  2. **版本与流量（`revisions`）**：按创建时间倒序分页展示版本名、镜像与 `imageDigest`、实例数 `actualReplicas / desiredReplicas`、实际流量和 Tag 地址。支持查看配置快照、直达指定版本日志。流量抽屉区分「跟随最新版本」与「固定版本」，按期望配置编辑，按实际状态展示生效结果。各目标为 0–100 的整数百分比，总和 100%，允许 0% + Tag。按 CloudRun 契约校验非空 Tag：唯一、最长 15 位，仅小写字母、数字和连字符，首尾不能是连字符，不能含 `---`。预览地址以实际分配结果为准。仅对本服务已就绪的历史版本提供「一键回滚」：确认后将 100% 流量固定至该版本，原 Tag 保留为 0% 预览入口；明确告知不再自动跟随新版本，且不会还原服务配置或旧密钥。
  3. **实时日志（`logs`）**：容器只读日志终端（详见 R5）。
  4. **诊断事件（`events`）**：调用 `ServiceService.ListServiceEvents` 展示最近关联事件列表（区分 `Warning` 与 `Normal` 级别、事件原因、对象名称、累计次数、最近发生时间与详情消息），支持手动刷新与级别筛选。

### R5. 基于 `wterm.dev` 的多实例 SSE 实时日志终端
- **只读终端**：使用兼容的最新稳定版 `@wterm/dom` 与 `@wterm/react`。禁止交互式执行、键盘回显与执行容器输出的终端控制指令；保留拖选复制和已渲染文本的页内查找。初始化失败时提示重试。
- **日志来源**：使用链接指定的版本，未指定时选最新创建版本。指定版本不可用时提示重选，无版本时不建流。默认合流建连时最多 5 个实例，可按已观察到的实例筛选。支持初始行数、时间范围、实时追踪、暂停与重连，以及独立的「上次容器日志」历史查询。暂停保留现有内容，恢复重新请求；关键字仅在本地过滤，清屏清空缓冲，`.log` 仅导出当前筛选命中的缓冲内容。
- **缩零与异常**：按所选 `Revision` 的状态快照展示「当前 0 个实例」和重新连接入口，重连时可刷新该状态。实时日志是否有输出、是否结束都不用于推断休眠。历史查询仍可尝试，SDK 报告的错误正常展示。不要求实时感知连接期间发生的缩零。
- **资源释放**：内存最多保留 2000 条记录且限制总字节数。切换项目、服务、版本或服务端查询参数，暂停、切出日志页签、删除服务或卸载时立即关闭旧流，不混入旧日志或迟到的错误。

## Acceptance Criteria

- [ ] 项目侧栏在 `概览` 下方展示 `无服务器 -> Cloud Run` 直达入口，项目概览页快捷入口与 `⌘K` 命令面板均可跳转至 `/projects/$projectId/cloudrun`；组织处于冻结状态时，创建、编辑、切流、回滚与删除按钮均按只读保护禁用。
- [ ] 直达表单、打开弹窗后组织被冻结时均不能提交；401 按 Console 流程恢复，403 明确提示，配额类 429 不显示为网关限流。
- [ ] 列表默认全地域，跨地域同名行跳转正确。输入关键字不自动拉取后续页，加载更多后新行参与筛选；单地域异常不影响其他行，翻页失败不误报空列表。R2 列出的未来入口均禁用。
- [ ] R3 双栏、全部占位和折叠项齐全，窄屏可操作。有可用区域时仅填镜像与合法服务 ID 可用默认规格创建；无区域禁止提交，换区重新校验，自定义已有规格不丢失。
- [ ] 无变化不提交；元数据和流量更新不带模板。未改 `env` 时不发送它，改动时同名旧密钥可保留，改名须重填。单独清除拉取凭据能发出 `registry_auth` 掩码；探针可替换或清空。受管密钥和密码不回显、不持久化。轮询不改草稿或原 `etag`，冲突不自动重试。
- [ ] 调谐结束或失败后停止轮询；可区分跟随最新与固定版本、期望与实际流量。能校验 100% 总和、非法/重复/超长 Tag，支持 0% 预览和保留 Tag 的确认回滚。事件可按 `Warning / Normal` 筛选并刷新；删除成功后列表和详情缓存同步。
- [ ] 指定历史版本直达日志准确。版本快照确认缩零时显示提示，冷启动、无匹配和断流不会误报休眠。SDK 报告的错误可见，静默结束时仍可手动重连。验证多实例切换、暂停重连、`previous`、清屏、过滤导出、条数/字节上限、控制字符处理、只读复制和初始化失败重试。切页、快速切换及卸载后旧流全部关闭，旧回调无效。
- [ ] 亮暗主题、窄屏、键盘操作符合 `DESIGN.md`，零硬编码 Hex、无卡片套卡片。通过 `pnpm --filter @plateau/console-web run typecheck`、`just web::console::lint`、`just web::console::test` 与 `just web::console::build`，按 `implement.md` 记录同源联调结果。

## Out of Scope

- 修改公开 Proto、生成 SDK、CloudRun 后端、网关或 Servora 传输层；不新增日志归档、完整实例清单或精确断点续传。
- 进入运行中容器的交互式 Web Shell（`pods/exec` / SSH）。
- 自定义域名绑定的实际前后端功能实现（归属总路线图独立任务 `3.3`，此处仅做禁用 UI 占位）。
- `Cron / Job`、`Worker` 工作池及 `moby/buildkit` 代码仓/函数构建的实际功能实现（归属 PCR 非主线后置扩展，此处仅做禁用 UI 占位）。
