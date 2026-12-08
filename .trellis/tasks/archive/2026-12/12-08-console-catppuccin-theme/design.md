# Console Catppuccin 设计语言重构技术方案

## 架构与职责划分

此次重构聚焦于 `app/console/web` 的视觉令牌与壳层主题表现，形成严格的单向派生链路：

```
app/console/web/DESIGN.md (Catppuccin Latte & Mocha 唯一色彩事实来源)
  │
  ▼  pnpm --filter @plateau/console-web run tokens:export
app/console/web/src/styles/design-tokens.css (Tailwind v4 @theme 静态令牌)
  │
  ▼  var(--color-*) 单向映射（零硬编码 Hex）
app/console/web/src/styles/globals.css (:root → Latte, .dark → Mocha, @theme inline → shadcn 语义类名)
  │
  ▼  语义工具类（bg-background, bg-sidebar, bg-card, bg-primary, text-brand, bg-status-*）
ConsoleShell / Onboarding / UI 组件 / 业务路由
```

不改动路由结构、API 传输层、`ThemeProvider` 状态机存储协议以及 `Geist Sans` / `Geist Mono` 排版尺寸。

## 令牌契约与 WCAG AA 对比度设计

### 1. 避免 `@theme inline` 同名变量自引用

在 Tailwind CSS v4 中，`globals.css` 的 `@theme inline` 定义了 `--color-primary: var(--primary)`、`--color-accent: var(--accent)`、`--color-border: var(--border)`、`--color-border-strong: var(--border-strong)`。若 `:root` 同时书写 `--primary: var(--color-primary)`，会与 `@theme inline` 覆盖后的同名属性形成循环引用。

解决方案：
- 在 `DESIGN.md` 中保留 `primary: "#1e66f5"` 以满足 `design.md lint` 的 `missing-primary` 规则，同时声明无冲突别名令牌：
  - `brand-primary: "{colors.primary}"`（导出 `--color-brand-primary`）
  - `hairline: "#ccd0da"` / `hairline-strong: "#bcc0cc"`（导出 `--color-hairline` / `--color-hairline-strong`）
  - 暗色令牌统一带 `dark-` 前缀（导出 `--color-dark-*`，天然不与 `@theme inline` 冲突）
- `globals.css` 的 `:root` 与 `.dark` 统一引用上述无冲突 `--color-*` 变量，彻底消除 `globals.css` 中的手写色值。

### 2. Catppuccin Latte（亮色）与 Mocha（暗色）全量色彩映射表

所有基础色值均取自官方 `catppuccin/palette`（`v1.8.0`）；针对 Latte 柔和浅灰底（`Base` `#eff1f5`）上直接渲染官方绿/黄/红字无法满足 `design.md lint` `contrast-ratio`（`>= 4.5:1`）的问题，使用规范原生支持的 `color-mix(in srgb, ...)` 从官方色值与 `Crust`/`Base` 派生可访问色阶：

| 语义角色 | `DESIGN.md` 令牌（Latte / Mocha） | Latte 取值（来源） | Mocha 取值（来源） | `globals.css` 映射目标 |
| --- | --- | --- | --- | --- |
| 工作区画布 | `canvas` / `dark-canvas` | `#eff1f5`（Latte Base） | `#1e1e2e`（Mocha Base） | `--background` |
| 顶栏与侧栏外框 | `chrome` / `dark-chrome` | `#e6e9ef`（Latte Mantle） | `#181825`（Mocha Mantle） | `--sidebar` |
| 卡片与浮层台面 | `surface` / `dark-surface` | `color-mix(in srgb, #ffffff 55%, #eff1f5)` | `#1e1e2e`（Mocha Base） | `--card`, `--popover` |
| 次级表面 / 表头 / 悬停 | `surface-subtle` / `dark-surface-subtle` | `#dce0e8`（Latte Crust） | `#313244`（Mocha Surface 0） | `--muted`, `--secondary`, `--accent` |
| 结构细线 | `hairline` / `dark-hairline` | `#ccd0da`（Latte Surface 0） | `#313244`（Mocha Surface 0） | `--border`, `--sidebar-border` |
| 强调线框 / 输入框 | `hairline-strong` / `dark-hairline-strong` | `#bcc0cc`（Latte Surface 1） | `#45475a`（Mocha Surface 1） | `--border-strong`, `--input` |
| 主文本 | `text-primary` / `dark-text-primary` | `#4c4f69`（Latte Text） | `#cdd6f4`（Mocha Text） | `--foreground`, `--card-foreground`, `--popover-foreground`, `--sidebar-foreground` |
| 辅助文本 | `text-muted` / `dark-text-muted` | `#5c5f77`（Latte Subtext 1） | `#a6adc8`（Mocha Subtext 0） | `--muted-foreground` |
| 主操作与品牌强调色 | `primary`, `brand-primary` / `dark-primary` | `#1e66f5`（Latte Blue） | `#89b4fa`（Mocha Blue） | `--primary`, `--brand`, `--ring` |
| 主操作按钮前景 | `on-primary` / `dark-on-primary` | `#ffffff` | `#11111b`（Mocha Crust） | `--primary-foreground` |
| 成功状态前景 | `success` / `dark-success` | `color-mix(in srgb, #40a02b 65%, #11111b)` | `#a6e3a1`（Mocha Green） | `--status-success` |
| 成功状态浅底 | `success-subtle` / `dark-success-subtle` | `color-mix(in srgb, #40a02b 10%, #eff1f5)` | `color-mix(in srgb, #a6e3a1 12%, #1e1e2e)` | `--status-success-bg` |
| 警告状态前景 | `warning` / `dark-warning` | `color-mix(in srgb, #df8e1d 55%, #11111b)` | `#f9e2af`（Mocha Yellow） | `--status-warning` |
| 警告状态浅底 | `warning-subtle` / `dark-warning-subtle` | `color-mix(in srgb, #df8e1d 12%, #eff1f5)` | `color-mix(in srgb, #f9e2af 12%, #1e1e2e)` | `--status-warning-bg` |
| 危险状态前景 | `danger` / `dark-danger` | `color-mix(in srgb, #d20f39 85%, #11111b)` | `#f38ba8`（Mocha Red） | `--status-danger` |
| 危险状态浅底 | `danger-subtle` / `dark-danger-subtle` | `color-mix(in srgb, #d20f39 10%, #eff1f5)` | `color-mix(in srgb, #f38ba8 12%, #1e1e2e)` | `--status-danger-bg` |
| 实心危险动作 | `danger-solid` / `dark-danger-solid` | `#d20f39`（Latte Red） | `#f38ba8`（Mocha Red） | `--destructive` |

### 3. 组件对比度验证结果（sRGB 相对亮度公式）

- `app-canvas` / `app-canvas-dark`：`7.06:1` / `11.34:1`
- `shell-chrome` / `shell-chrome-dark`：`6.57:1` / `12.14:1`
- `panel-surface` / `panel-surface-dark`：`7.58:1` / `11.34:1`
- `table-header` / `table-header-dark`：`4.73:1` / `5.65:1`
- `button-primary` / `button-primary-dark`：`4.91:1` / `8.91:1`
- `button-danger` / `button-danger-dark`：`5.43:1` / `8.10:1`
- `nav-link-active` / `nav-link-active-dark`：`4.66:1` / `5.97:1`
- `badge-success` / `badge-success-dark`：`4.98:1` / `8.26:1`
- `banner-warning` / `banner-warning-dark`：`5.11:1` / `9.37:1`
- `banner-danger` / `banner-danger-dark`：`5.09:1` / `5.74:1`

全部 20 组配对均高于 WCAG AA `4.5:1` 门禁。

## 壳层与交互细节调整

1. **顶栏与侧栏统一 `Mantle` 外框**：
   - `app/console/web/src/components/shell/console-shell.tsx:163` 与 `app/console/web/src/routes/onboarding.tsx:109` 顶栏 `<header>` 由 `border-border bg-card` 调整为 `border-sidebar-border bg-sidebar`。
2. **侧栏激活项样式对齐**：
   - `console-shell.tsx:471-473,553-557` 中激活链接由原先固定 `bg-muted text-brand` 调整为 `bg-card font-medium text-brand shadow-2xs dark:bg-muted dark:shadow-none`（亮色在 `Mantle` 侧栏上呈现清透 `surface` 胶囊以保证 `#1e66f5` 文字 `4.66:1` 对比度，暗色在 `Mantle` 侧栏上呈现 `Surface 0` `#313244` 胶囊达到 `5.97:1` 对比度）。
3. **主题菜单与命令面板标识**：
   - `ThemeModeMenu`（`console-brand-mark.tsx:226-253`）：标签更新为 `亮色（Latte）`、`暗色（Mocha）`、`跟随浏览器`，`DropdownMenuContent` 宽度由 `w-36` 调整为 `w-44`。
   - `CommandPalette`（`command-palette.tsx:255-272`）：快捷项文案更新为 `外观切换为亮色（Latte）`、`外观切换为暗色（Mocha）`、`外观跟随浏览器`，并补充 `value` 检索词以支持 `latte` / `mocha` 模糊匹配。

## 兼容性与回滚考量

- `ThemeMode` 类型（`"light" | "dark" | "system"`）、`localStorage` 键 `plateau_console_theme` 与根节点 `.dark` 类切换逻辑完全不变，老用户浏览器缓存零迁移成本。
- 若需回滚，仅需还原 `app/console/web/DESIGN.md`、`src/styles/{design-tokens,globals}.css` 及上述 4 个前端组件文件，不影响任何后端或部署清单。
