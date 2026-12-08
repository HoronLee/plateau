# Console Catppuccin 设计语言重构

## Goal

将 **Plateau Cloud Console**（`app/console/web`）的视觉设计系统从原先的高对比黑白灰单色工程风格（Geist Precision）重构为基于 **Catppuccin Latte（亮色）** 与 **Catppuccin Mocha（暗色）** 的双主题设计系统：以 `app/console/web/DESIGN.md` 为唯一色彩令牌事实来源，采用 **Catppuccin Blue**（Latte `#1e66f5` / Mocha `#89b4fa`）驱动主操作按钮与导航高亮，按 Catppuccin 官方层次（工作区 `Base`、顶栏与侧栏 `Mantle`、`Surface 0` `1px` 结构线框）重塑界面深度，同时在主题切换入口显式标识 `亮色（Latte）` 与 `暗色（Mocha）`，保留既有 `Geist Sans` / `Geist Mono` 排版、紧凑圆角与 `1px` 线框布局规范。

## Background & Constraints

1. **单一事实来源与 `@google/design.md` 校验约束**：
   - 控制台样式令牌由 `app/console/web/DESIGN.md` 定义，并经 `app/console/web/package.json:9,12` 中的 `design.md lint DESIGN.md` 校验与 `design.md export --format css-tailwind DESIGN.md > src/styles/design-tokens.css` 导出。
   - `@google/design.md`（`v0.4.0`）内置 `missing-primary`、`orphaned-tokens` 与 `contrast-ratio`（要求所有 `components` 的 `backgroundColor` / `textColor` 配对在 sRGB 下满足 WCAG AA `>= 4.5:1`）规则；`DESIGN.md` 中的 `spacing` 令牌须保留 `space-*` 前缀，避免覆盖 Tailwind CSS v4 容器宽度令牌（`.trellis/spec/console/frontend.md:5`）。
2. **现有样式链路与硬编码双写问题**：
   - `app/console/web/src/styles/globals.css:46-109` 当前在 `:root` 与 `.dark` 中重复手写了 Hex 色值，未直接引用 `src/styles/design-tokens.css` 导出的 `--color-*` 变量。
   - `app/console/web/src/components/shell/console-shell.tsx:163` 与 `app/console/web/src/routes/onboarding.tsx:109` 的 `48px` 顶栏当前使用 `bg-card border-border`，需与侧栏（`console-shell.tsx:442`，`bg-sidebar border-sidebar-border`）统一归入 `Mantle` 外框层。
3. **既有排版与组件不变量**：
   - 字体栈（`Geist Sans` + `tabular-nums`、`Geist Mono`）、圆角（`6px` / `8px`）、间距尺寸、`DialogContent` 的 `grid-cols-[minmax(0,1fr)]` 与 `SheetContent` 宽度优先级约束（`.trellis/spec/console/frontend.md:5`）保持不变。
   - 主题状态持久化键值 `plateau_console_theme` 与 `"light" | "dark" | "system"` 三态存储格式（`app/console/web/src/lib/theme.tsx:11-14`）保持兼容。

## Requirements

1. **R1 — 重构 `app/console/web/DESIGN.md` 为 Catppuccin Latte & Mocha 双主题体系**：
   - 更新设计系统元信息与 8 个规范章节（`Overview`、`Colors`、`Typography`、`Layout`、`Elevation & Depth`、`Shapes`、`Components`、`Do's and Don'ts`），基于 `catppuccin/palette` 官方色板定义 Latte 亮色与 Mocha 暗色令牌，保留既有 `typography`、`rounded` 与 `spacing` 刻度。
   - **主强调色与主按钮**：采用 **Catppuccin Blue**（Latte `#1e66f5` 配纯白前景 `#ffffff`；Mocha `#89b4fa` 配 Mocha `Crust` `#11111b`）同时承载主操作按钮（`primary`）、品牌标识底色、激活态导航高亮与焦点环。
   - **原生表面层次**：工作区画布采用 `Base`（Latte `#eff1f5` / Mocha `#1e1e2e`）；`48px` 顶栏与可折叠侧栏采用 `Mantle`（Latte `#e6e9ef` / Mocha `#181825`）；结构线框采用 `Surface 0`（Latte `#ccd0da` / Mocha `#313244`）与 `Surface 1`（Latte `#bcc0cc` / Mocha `#45475a`）；次级交互与表头层采用 Latte `Crust` `#dce0e8` / Mocha `Surface 0` `#313244`。
   - **WCAG AA 可访问语义状态色**：基于官方 Catppuccin `Green`、`Yellow`、`Red` 及 `color-mix(in srgb, ...)` 派生亮暗双态成功、警告、危险前景与浅底色，确保 `DESIGN.md` 全部组件配对满足 `>= 4.5:1` 对比度且无孤立令牌。
2. **R2 — 导出 `design-tokens.css` 并消除 `globals.css` 重复色值硬编码**：
   - 通过 `pnpm --filter @plateau/console-web run tokens:export` 从 `DESIGN.md` 重新生成 `app/console/web/src/styles/design-tokens.css`。
   - 重构 `app/console/web/src/styles/globals.css` 的 `:root`（Latte）与 `.dark`（Mocha），全部通过 `var(--color-*)` 引用 `design-tokens.css` 导出的令牌（避开与 `@theme inline` 同名变量的自引用冲突），不再在 `globals.css` 中手写重复色值字面量。
3. **R3 — 统一顶栏/侧栏 `Mantle` 层次与侧栏激活态表现**：
   - 将 `app/console/web/src/components/shell/console-shell.tsx:163` 与 `app/console/web/src/routes/onboarding.tsx:109` 的顶栏背景及底部分割线统一为 `bg-sidebar border-sidebar-border`，使顶栏与侧栏共同构成 `Mantle` 外框层。
   - 对齐侧栏导航激活项背景（`console-shell.tsx:471-473,553-557`）与 `DESIGN.md` `nav-link-active` / `nav-link-active-dark` 定义，保证 Latte 与 Mocha 模式下激活态文本与底色均具备清晰层次与 WCAG AA 对比度。
4. **R4 — 主题切换入口展示 `亮色（Latte）` / `暗色（Mocha）` 标识**：
   - 更新顶栏 `ThemeModeMenu`（`app/console/web/src/components/brand/console-brand-mark.tsx:226-253`）下拉选项文案为 `亮色（Latte）`、`暗色（Mocha）`、`跟随浏览器`，并适配菜单宽度避免文字折行。
   - 同步更新 `CommandPalette`（`app/console/web/src/components/shell/command-palette.tsx:255-272`）快捷操作文案为 `外观切换为亮色（Latte）`、`外观切换为暗色（Mocha）`、`外观跟随浏览器`，支持通过 `latte` / `mocha` 关键字检索触发。
5. **R5 — 同步 `.trellis/spec/console/` 规范文档**：
   - 更新 `.trellis/spec/console/architecture.md` 与 `.trellis/spec/console/frontend.md` 中关于控制台视觉设计系统名称、配色体系及主题菜单标识的规范说明。

## Out of Scope

- 修改 `Geist Sans` / `Geist Mono` 字体栈、字号阶梯、圆角半径（`6px` / `8px`）或页面栅格间距。
- 新增 Frappé 或 Macchiato 等额外 Catppuccin 主题档位，或改动 `plateau_console_theme` 存储键值。
- 涉及 `app/identity/web`、`app/admin/web`、`app/blog/web` 等其他前端应用的主题改造。
- 任何后端服务、Proto 契约或网关配置变更。

## Acceptance Criteria

- [x] AC1：`mise exec -- design.md lint app/console/web/DESIGN.md` 输出 `errors: 0, warnings: 0`；执行 `pnpm --filter @plateau/console-web run tokens:export` 后 `app/console/web/src/styles/design-tokens.css` 无未提交漂移。
- [x] AC2：`app/console/web/src/styles/globals.css` 的 `:root` 与 `.dark` 色彩变量全部通过 `var(--color-*)` 引用 `design-tokens.css` 导出令牌，无重复手写 Hex 色值，且编译生成的 CSS 不存在循环变量引用。
- [x] AC3：亮色（Latte）与暗色（Mocha）模式下，工作区（`Base`）、顶栏与侧栏（`Mantle`）、面板/表格与 `Surface 0` 线框、Catppuccin Blue 主按钮及状态徽章层次分明、对比度合规。
- [x] AC4：顶栏主题菜单与 `⌘K` 命令面板均展示 `亮色（Latte）`、`暗色（Mocha）`、`跟随浏览器`，命令面板输入 `latte` / `mocha` 可检索对应切换项，既有 `localStorage` 主题偏好无缝兼容。
- [x] AC5：`just web::console::lint`、`just web::console::test`、`just web::console::build` 全部零错误通过，`.trellis/spec/console/` 文档已同步更新。
