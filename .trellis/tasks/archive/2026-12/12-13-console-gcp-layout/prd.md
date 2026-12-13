# Console 仿 GCP 导航与产品侧栏布局重构

## Goal

Plateau Cloud Console（`app/console/web`）是以项目为中心的云控制台，面向个人和团队提供部署与管理入口。参考 Google Cloud Console 的组织、项目和产品导航方式，让用户从项目欢迎页进入产品，在产品内管理资源，随时能切换产品，避免两套菜单同时常驻。

## Confirmed Facts

- **现有壳层布局**：[`app/console/web/src/components/shell/console-shell.tsx:164-582`](../../../app/console/web/src/components/shell/console-shell.tsx) 采用 `48px` 顶栏（`≡` 仅在 `< md` 窄屏显示，桌面端隐藏）+ 桌面端全站常驻可折叠单列侧栏（`224px` 展开 / `56px` 折叠图标轨，`localStorage` 键 `plateau_console_sidebar_collapsed`）+ `max-width: 1320px` 主内容区。
- **进入与切换上下文**：访问 `/` 时，无组织则引导初始化；有组织时优先恢复最近可访问且活跃的项目，否则进入最近或首个可用组织的项目列表。主动切换组织进入该组织的项目列表，选择项目进入该项目概览。见 [入口跳转](../../../app/console/web/src/routes/_console/index.tsx#L24) 和 [顶栏切换](../../../app/console/web/src/components/shell/console-shell.tsx#L194)。
- **现有声明式模块注册表**：[`app/console/web/src/modules/registry.ts:35-115`](../../../app/console/web/src/modules/registry.ts) 按 `scope: "organization" | "project"` 平铺定义了 4 组菜单：
  - `organization`：`项目`（`/orgs/$orgId/projects`）、`成员与权限`（`/orgs/$orgId/members`）、`组织设置`（`/orgs/$orgId/settings`）。
  - `project`：`概览`（`/projects/$projectId`）、`无服务器 -> Cloud Run`（`/projects/$projectId/cloudrun`）、`IAM 与管理 -> 成员授权 / 服务账号 / 项目设置`（`/projects/$projectId/{iam,service-accounts,settings}`）。
- **现有项目概览页**：[`app/console/web/src/routes/_console/projects/$projectId/index.tsx:45-210`](../../../app/console/web/src/routes/_console/projects/$projectId/index.tsx) 当前渲染标准 `PageHeader`、4 格元数据统计条（含额外请求 `useProjectMembersQuery` 与 `useServiceAccountsQuery` 计数）和纵向快捷入口列表。
- **现有 Cloud Run 子模块占位与路由**：
  - [`app/console/web/src/features/cloudrun/components/service-list.tsx:55-63`](../../../app/console/web/src/features/cloudrun/components/service-list.tsx) 在服务列表页顶部通过横向 `Tabs` 放置了 `服务`（激活）与 `作业`、`工作池`、`自定义域名`（均为 `disabled` 占位）。
  - [项目菜单](../../../app/console/web/src/modules/registry.ts#L82)、[项目概览快捷入口](../../../app/console/web/src/routes/_console/projects/$projectId/index.tsx#L123) 和 [命令面板](../../../app/console/web/src/components/shell/command-palette.tsx#L99) 都指向 `/projects/$projectId/cloudrun`，当前[直接展示服务列表](../../../app/console/web/src/routes/_console/projects/$projectId/cloudrun/index.tsx#L4)，没有单独的产品概览页。
  - Cloud Run 现有子路由还包括 `/projects/$projectId/cloudrun/new`（创建服务）、`/projects/$projectId/cloudrun/$locationId/services/$serviceId`（服务详情）及 `.../edit`（部署新版本）。[服务详情](../../../app/console/web/src/features/cloudrun/components/service-detail.tsx#L22) 的「概览与配置 / 版本与流量 / 实时日志 / 诊断事件」切换的是同一服务的视图，与列表上方的产品菜单用途不同。
  - [Cloud Run 产品路线图](../12-13-cloudrun-roadmap/prd.md) 将服务、作业、工作器池列为三类工作负载，自定义域名列在服务的后续能力下。部署表单中已有禁用的[添加自定义网址](../../../app/console/web/src/features/cloudrun/components/service-form.tsx#L141)入口。路线图没有确定控制台菜单层级或上线时间。
- **设计系统与规范约束**：[`app/console/web/DESIGN.md:247-272`](../../../app/console/web/DESIGN.md) 与 [`.trellis/spec/console/frontend.md:5-8`](../../spec/console/frontend.md) 为单一视觉与壳层规范来源（Catppuccin Latte / Mocha 双主题、`1px` 结构线框、零硬编码 Hex、通过 `design.md lint DESIGN.md` 校验）；重构布局模型时须同步更新 `DESIGN.md` 与 `.trellis/spec/console/`。
- **图标与提示现状**：[shadcn 配置](../../../app/console/web/components.json#L13)已选 Lucide。[折叠侧栏提示](../../../app/console/web/src/components/ui/tooltip.tsx#L44)将正文与画布颜色反用，箭头沿用正文色；[全局通知](../../../app/console/web/src/main.tsx#L21)已同步亮暗模式，但未覆盖 Sonner 默认的纯白和纯黑底色。

## Requirements

### R1. 全局导航与上下文切换
- 桌面和移动端的顶栏最左侧均保留 `≡`。点击后从左侧打开全局抽屉，选择入口后关闭。全局菜单不再常驻，也不承担模块内的子页面切换。
- 已选项目时，「概览」直达项目欢迎页，不设二级悬浮菜单；下方提供「Cloud Run」「IAM 与管理」两个模块入口。未选项目时抽屉只显示「组织管理」。
- 保留顶栏的组织、项目双选择器及 `⌘K` 快速搜索。切换组织进入目标组织的项目列表，切换项目进入目标项目的欢迎页，不沿用此前打开的资源。访问 `/` 时保留现有初始化和最近访问恢复规则。

### R2. 项目欢迎页
- `/projects/$projectId` 不显示常驻侧栏。居中展示「欢迎使用 Plateau Cloud」、当前项目名称、可一键复制的项目 ID 和所属组织。
- 「快速访问」仅展示「Cloud Run」和「IAM 与管理」两个模块入口，分别直达当前项目的服务列表和成员授权页。移除原统计条、纵向子页面列表和仅为统计发起的成员、服务账号列表请求。

### R3. Cloud Run 产品专属左侧菜单
- 进入 `/projects/$projectId/cloudrun` 直接展示「服务」列表，不新增 Cloud Run 产品概览页。项目「概览」和单个服务的「概览与配置」保留各自用途。
- 移除[服务列表](../../../app/console/web/src/features/cloudrun/components/service-list.tsx#L55)顶部的产品级横向页签。左侧一级菜单依次为「服务」「作业」「工作器池」，暂不列出「自定义域名」。
- 仅「服务」可用。「作业」「工作器池」置灰禁用，提示「即将支持」，不创建占位页面或路由。

### R4. 项目与组织管理
- 「IAM 与管理」使用项目专属侧栏，依次展示「成员授权」「服务账号」「项目设置」。从模块入口进入时默认打开「成员授权」。
- 「组织管理」使用组织专属侧栏，依次展示「项目」「成员与权限」「组织设置」。从模块入口进入时默认打开「项目」列表。
- 模块默认页只用于打开模块入口。保留全部现有页面地址；通过原有链接、浏览器历史或快捷搜索直达子页面时，显示目标页面并选中对应菜单项。

### R5. 模块导航在不同屏幕上的行为
- Cloud Run、IAM 与管理、组织管理使用一致的交互，每次只展示当前模块的导航。桌面侧栏展开宽 `224px`，顶部显示模块名称与折叠按钮；收起后为 `56px` 图标栏，仍可辨认菜单项和当前选中项。同一浏览器的所有模块共享已有桌面折叠偏好，移动端单独控制菜单开合。
- 移动端不常驻侧栏，通过模块名称旁的下拉按钮打开当前模块菜单。顶栏 `≡` 始终打开全局抽屉。选择子页面后收起模块菜单，两套菜单不同时展开。

### R6. 导航图标与提示配色
- 沿用现有 Lucide 线性图标和独立的 Plateau 品牌标识。同一入口在抽屉、欢迎页、模块菜单与搜索中使用一致的图标。折叠后的图标有可访问名称，鼠标悬停与键盘聚焦均可识别其含义。
- 悬浮提示及箭头、右下角操作通知均使用 Console 浮层配色、`1px` 结构线和不小于 `13px` 的文字，随亮色、暗色、跟随浏览器模式实时更新。通知通过图标和文案表达状态，不只依赖颜色。

## Acceptance Criteria

- **R1 → R2**：在桌面和窄屏上，从顶栏打开全局菜单，选择「概览」后回到当前项目欢迎页。抽屉关闭，页面没有常驻全局侧栏，也没有「信息中心」入口。
- **R1 → R4**：从项目内切换组织，落在新组织的项目列表，抽屉仅显示「组织管理」；选择项目后进入该项目的欢迎页。没有组织时仍进入初始化流程，冻结组织仍显示只读提示并限制写入。
- **R2**：首次打开欢迎页能复制当前项目 ID，所属组织与项目匹配。页面仅有两个快速访问入口，不显示统计条，也不为计数请求成员或服务账号列表。
- **R1 → R3**：从全局菜单、项目欢迎页或 `⌘K` 进入 Cloud Run，均直接显示当前项目的服务列表并选中「服务」。全局菜单不占用工作区，列表上方不再重复显示产品级页签。
- **R3**：产品侧栏只有「服务」「作业」「工作器池」三项。后两项显示禁用状态并能获知「即将支持」；通过鼠标、触控或键盘尝试激活时，当前地址、选中项和页面内容均保持不变。
- **R3**：直接打开或刷新创建服务、服务详情及部署新版本的已有链接，仍进入原页面，产品导航定位到「服务」。打开带 `tab=logs` 和 `revision` 的有效详情链接，仍能查看指定服务和版本的日志，四个详情页签仍可切换。
- **R4**：从欢迎页或全局菜单打开「IAM 与管理」默认选中「成员授权」，从「组织管理」进入默认选中「项目」。两组各三个页面均可切换；刷新「服务账号」或通过 `⌘K` 打开「组织设置」时不跳回默认页。
- **R5**：桌面收起 Cloud Run 侧栏后，切换到 IAM 与管理并刷新仍显示 `56px` 图标栏，展开后恢复 `224px`。窄屏用模块下拉菜单切换子页面，用 `≡` 切换模块；两者不会相互遮挡，切回桌面时保留原折叠偏好。亮色、暗色下当前项和禁用项均可区分。
- **R6**：对照抽屉、欢迎页和 `⌘K` 中的同名入口，图标一致。折叠后用鼠标和 Tab 聚焦可用项，提示文字清晰，箭头与浮层同色，不出现反色块或重复提示。
- **R6**：在亮、暗和跟随浏览器模式下触发成功、错误及信息通知，检查实际渲染的背景、文字、描边与主题浮层一致，切换主题无需刷新；通知位置、关闭行为与原有反馈保持不变。

## Out of Scope

- 暂不建设企业员工应用门户，不增加组织级「我的应用」、员工应用分配或启动器。后续有独立需求时再评估。
- [平台路线图](../12-04-cloud-platform-roadmap/prd.md#渐进式上层场景业务)中的应用市场、云端开发环境和游戏云面板由后续产品任务交付，本次不添加占位入口。
- Cloud Console「信息中心（Dashboard）」监控图表、账单卡片与自定义小组件（待后续业务规模扩大后再建设）。
- Cloud Run「作业（Job）」「工作器池（Worker Pool）」「自定义域名」「代码仓/函数构建」的真实前后端业务实现。
- 后端微服务、Protobuf 契约或 Envoy Gateway 路由变更。
