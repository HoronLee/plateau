# Vite + TanStack Router + Tailwind CSS v4 + shadcn/ui 官方工程规范调研

## 1. TanStack Router 官方 Vite 文件路由配置（`@tanstack/router-plugin`）

来源：Context7 `/tanstack/router` 官方文档（`packages/router-core/skills/router-core/SKILL.md`、`docs/router/guide/creating-a-router.md`）。

1. **Vite 插件顺序**：
   - 在 `vite.config.ts` 中必须将 `tanstackRouter({ target: 'react', autoCodeSplitting: true })` 置于 `react()` **之前**，以确保文件路由树（`src/routeTree.gen.ts`）在 React 编译前自动生成并支持按路由自动代码分割。
2. **Router 类型注册（强制要求）**：
   - 在 `src/router.ts`（或 `src/main.tsx`）中通过 `createRouter({ routeTree })` 实例化路由后，**必须**执行 TypeScript 模块声明合并，使全局 `<Link>`、`useNavigate`、`useParams` 获得完整静态类型推导：
     ```ts
     declare module '@tanstack/react-router' {
       interface Register {
         router: typeof router
       }
     }
     ```
3. **文件路由目录约定（`src/routes/`）**：
   - `__root.tsx`：根布局路由（`createRootRouteWithContext<RouterContext>()`，注入 `QueryClient` 等上下文）。
   - `onboarding.tsx`：无组织新用户极简初始化独立路由（不包裹左侧常驻导航栏）。
   - `_console.tsx`：Pathless Layout Route（承载顶栏 `<ConsoleTopbar />`、组织冻结横幅与左侧可折叠 `<ConsoleSidebar />`）。
   - `_console/index.tsx`：根重定向（读取最近访问或首个组织并导航至对应路径，若无任何组织则重定向至 `/onboarding`）。
   - `_console/orgs/$orgId/{projects,members,settings}.tsx`：组织级视图。
   - `_console/projects/$projectId/{index,iam,service-accounts,settings}.tsx`：项目级视图。
4. **生成产物管理**：
   - `src/routeTree.gen.ts` 由 `@tanstack/router-plugin/vite` 自动维护，配置 Prettier / ESLint 忽略该生成文件，并在 `tsc --noEmit` 前确保生成最新路由树（可通过 `@tanstack/router-cli` `tsr generate` 在 `typecheck` / `prebuild` 中确定性生成）。

## 2. shadcn/ui 官方 Vite + Tailwind CSS v4 规范

来源：Context7 `/websites/ui_shadcn` 官方文档（`https://ui.shadcn.com/docs/installation/vite`）及仓库现有 `app/identity/web/components.json`。

1. **Tailwind CSS v4 Vite 原生插件**：
   - 使用官方 `@tailwindcss/vite` 插件（而非旧版 PostCSS 配置桥接），在 `src/styles/globals.css` 中使用 `@import "tailwindcss";`、`@import "tw-animate-css";`、`@import "shadcn/tailwind.css";`。
2. **`tsconfig` 双层引用与 `@/*` 路径别名**：
   - 保持标准 Vite 官方三文件结构：`tsconfig.json`（含 `references` 指向 `tsconfig.app.json` 与 `tsconfig.node.json`，并声明 `"baseUrl": "."` 与 `"paths": { "@/*": ["./src/*"] }` 供 `shadcn` CLI 识别）、`tsconfig.app.json`、`tsconfig.node.json`。
3. **`components.json` 对齐仓库规范**：
   - 对齐 `app/identity/web/components.json`：`"style": "radix-nova"`、`"rsc": false`、`"tsx": true`、`"baseColor": "neutral"`、`"cssVariables": true`、`"iconLibrary": "lucide"`，确保后续任何开发者执行 `pnpm dlx shadcn@latest add <component>` 都能零配置落入 `src/components/ui/`。

## 3. `@google/design.md` 与 Tailwind CSS v4 `@theme` 衔接

来源：本地 `@google/design.md@0.4.0` 官方规范（`dist/spec.md`）。

1. `app/console/web/DESIGN.md` 顶部维护 YAML Frontmatter（`version: alpha`、`name`、`colors`、`typography`、`rounded`、`spacing`、`components`），正文严格遵循 8 节规范顺序：`Overview`、`Colors`、`Typography`、`Layout`、`Elevation & Depth`、`Shapes`、`Components`、`Do's and Don'ts`。
2. `just web::console::lint` 执行 `design.md lint app/console/web/DESIGN.md`（零 error / 零对比度 warning）、ESLint 与 `tsc --noEmit`。
3. `src/styles/design-tokens.css` 由 `design.md export --format css-tailwind DESIGN.md` 导出并在 `globals.css` 中引入映射至语义 CSS 变量（`:root` 与 `.dark`），保证 `DESIGN.md` 成为真实样式的唯一权威源。
