# Console 全局导航与模块导航设计

适用范围见 [PRD](prd.md)。沿用一个 Console、现有组织和项目两种上下文，不更改 URL、后端契约或登录流程。

## 导航定义与数据流

[模块注册表](../../../app/console/web/src/modules/registry.ts) 统一描述模块所属上下文、名称、图标、默认入口、子页面和快速访问资格。模块默认入口引用可用的子页面，避免在四个界面重复维护地址。「概览」是独立直达项，没有模块侧栏。

| 消费位置 | 从注册表选择的内容 |
| --- | --- |
| 全局抽屉 | 当前上下文的直达项和模块入口，不展开子页面 |
| 项目欢迎页 | 标为快速访问的项目模块，当前为 Cloud Run、IAM 与管理 |
| 模块侧栏与移动菜单 | 当前模块的有序子页面，包括带禁用原因、没有导航目标的占位项 |
| `⌘K` | 保留项目与所属组织的可用页面直达能力。相同目标不重复，禁用项不进入结果；切换组织、切换项目、主题等操作仍由命令面板负责 |

[ConsoleShell](../../../app/console/web/src/components/shell/console-shell.tsx) 从当前地址解析上下文，再按注册表匹配模块和子页面。当前选中项只由 URL 决定，不另存上次选中的模块。组织页面使用组织 ID，项目页面使用项目 ID；项目内的组织快捷命令沿用已解析的所属组织。缺少必要 ID 时不生成跳转目标。

## 路由匹配与页面职责

| 上下文 | 匹配规则 | 显示结果 |
| --- | --- | --- |
| `/projects/$projectId` | 仅精确匹配，兼容尾斜杠 | 欢迎页，无常驻侧栏 |
| 项目下的 `cloudrun` | 列表及创建、详情、部署新版本均归入「服务」 | Cloud Run 导航；保留详情的 `tab`、`revision` 和创建页的 `location` 参数 |
| 项目下的 `iam`、`service-accounts`、`settings` | 三个平级地址按所属模块聚合 | IAM 与管理；默认成员授权 |
| 组织下的 `projects`、`members`、`settings` | 按组织上下文匹配，区分同名设置页 | 组织管理；默认项目列表 |

复用现有路径段匹配规则。模块入口才使用默认页；匹配已有地址时不重定向、不改写查询参数。打开抽屉或折叠侧栏不重新挂载当前业务页面，避免丢失表单和重连日志。未知地址交由原路由处理。

欢迎页只读取项目和所属组织信息，不再为计数拉取成员和服务账号列表。Cloud Run 仅移除服务列表上方的产品页签，保留列表工具栏、筛选、服务详情页签及原有写入限制。

## 交互与兼容

- 延续 `48px` 顶栏、双选择器、最近访问恢复、冻结组织提示、主题和账号菜单。全局抽屉沿用现有窄屏抽屉；选择入口、关闭或按 Escape 后收起，取消操作时焦点回到触发按钮。
- 桌面模块侧栏共享 `plateau_console_sidebar_collapsed`，沿用 `1` 收起、`0` 展开。窄屏用模块名称旁的下拉按钮，开合状态不写入桌面偏好。全局抽屉与模块菜单互斥。
- 折叠图标具备可访问名称，禁用原因不能只靠鼠标悬停传达。亮暗主题、减弱动效与线框遵循 [DESIGN.md](../../../app/console/web/DESIGN.md)。

## 图标与提示浮层

- 沿用 `lucide-react` 和注册表的 `LucideIcon` 类型。概览、Cloud Run、IAM 与管理、组织管理分别使用 `LayoutDashboard`、`Cloud`、`ShieldCheck`、`Building2`；服务、作业、工作器池分别使用 `Box`、`ListChecks`、`Boxes`。相同入口复用注册表图标，品牌标识保留 `ConsoleBrandMark`。菜单图标用 `16px`，随文字继承主题色；图标按钮由控件提供可访问名称。
- [TooltipContent](../../../app/console/web/src/components/ui/tooltip.tsx#L32) 的面板和箭头共用 `popover` 表面，文字用 `popover-foreground`，描边用 `border`，正文用 `13px`。保留悬停、聚焦、定位和关闭逻辑。原生 HTML `title` 由浏览器绘制，不能用主题 CSS 改色；同一节点已有 Tooltip 时不叠加 `title`。
- [ThemedToaster](../../../app/console/web/src/main.tsx#L21) 保留 `resolvedTheme`、右下角位置和现有 `toast.*` 调用。Sonner 的内置样式直接读取 `--normal-bg`、`--normal-text`、`--normal-border`，在全局通知容器把它们映射到 `--popover`、`--popover-foreground`、`--border`；图标使用现有成功、警告、危险和品牌色。无需新增调色板或修改生成的设计令牌。
- 复用 [globals.css 的主题映射](../../../app/console/web/src/styles/globals.css#L51)。Dialog 和 Sheet 内容已使用浮层语义色，保留其布局、遮罩与交互；不批量替换业务页面的原生提示。

## 与产品路线图的关系

按 [PCP 路线图](../12-04-cloud-platform-roadmap/prd.md#渐进式上层场景业务) 和 [架构约定](../12-04-cloud-platform-roadmap/design.md#6-产品技术选型索引)，基础设施聚焦 Cloud Run（PCR）和 Compute Engine（PCE）。应用市场、云端开发环境和游戏云面板可按需注册为独立项目模块，不必按承载它们的基础设施拆分入口。导航定义仅描述入口，实际数据和授权仍归对应业务服务。平台级跨租户治理继续由 Admin 承担。

应用市场的用途是从模板部署服务。例如，团队在项目中部署知识库并管理运行资源，员工通过知识库自己的网址访问。Console 暂不提供员工应用门户，不为此新增导航层级、路由或授权模型。

## 发布与回退

导航注册表、壳层和消费页面随同一前端版本交付。无需路由迁移、后台开关或存储迁移；发生导航回归时整体回退 Console 前端版本，原链接和折叠偏好仍可复用。
