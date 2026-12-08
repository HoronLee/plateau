# Console Catppuccin 设计语言重构执行计划

## 实施清单

1. **步骤 1 — 更新 `DESIGN.md` 并导出 Tailwind v4 令牌**：
   - 编辑 `app/console/web/DESIGN.md`：将主题更新为 Catppuccin Latte（亮色）与 Catppuccin Mocha（暗色），配置完整色彩令牌、组件亮暗配对与 8 节规范正文。
   - 执行 `mise exec -- design.md lint app/console/web/DESIGN.md`，确认 `errors: 0, warnings: 0`。
   - 执行 `mise exec -- pnpm --filter @plateau/console-web run tokens:export` 生成 `app/console/web/src/styles/design-tokens.css`。
2. **步骤 2 — 重构 `globals.css` 语义令牌桥接**：
   - 编辑 `app/console/web/src/styles/globals.css`：将 `:root`（Latte）与 `.dark`（Mocha）所有颜色变量改为 `var(--color-*)` 引用 `design-tokens.css` 导出的令牌，消除硬编码 Hex 字面量与同名变量自引用风险。
3. **步骤 3 — 调整壳层 `Mantle` 顶栏/激活项与主题菜单文案**：
   - 运行 GitNexus 影响面分析（`ThemeModeMenu`、`ConsoleShell`、`CommandPalette`、`OnboardingPage`）。
   - 编辑 `app/console/web/src/components/brand/console-brand-mark.tsx`：将 `ThemeModeMenu` 选项文案更新为 `亮色（Latte）`、`暗色（Mocha）`、`跟随浏览器`，菜单宽度调整为 `w-44`。
   - 编辑 `app/console/web/src/components/shell/command-palette.tsx`：同步主题快捷操作文案并补充 `latte` / `mocha` 搜索 `value`。
   - 编辑 `app/console/web/src/components/shell/console-shell.tsx` 与 `app/console/web/src/routes/onboarding.tsx`：顶栏统一使用 `border-sidebar-border bg-sidebar`，侧栏激活态对齐 `bg-card ... dark:bg-muted`。
4. **步骤 4 — 同步 `.trellis/spec/console/` 文档与全量门禁验证**：
   - 更新 `.trellis/spec/console/architecture.md` 与 `.trellis/spec/console/frontend.md`。
   - 执行下方验证命令并检查构建后 CSS 产物及 GitNexus 图变更分析。

## 验证命令

```bash
mise exec -- design.md lint app/console/web/DESIGN.md
just web::console::lint
just web::console::test
just web::console::build
```

## 风险点与回滚点

- **Tailwind v4 `@theme inline` 同名变量覆盖风险**：构建 `just web::console::build` 后检查 `app/console/web/dist/assets/*.css`，确认 `:root` 与 `.dark` 中的 `--primary`、`--border`、`--accent` 均正确解析至 `--color-brand-primary`、`--color-hairline`、`--color-surface-subtle` 等具体色值，无自引用环。
- **回滚点**：所有改动局限于 `app/console/web/` 与 `.trellis/spec/console/`，`git checkout -- app/console/web .trellis/spec/console` 即可一键回滚。
