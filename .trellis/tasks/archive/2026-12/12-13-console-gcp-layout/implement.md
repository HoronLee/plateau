# Console 导航重构实施计划

仅覆盖 [PRD](prd.md) 的 R1–R6 和 [设计](design.md) 已确认部分。

## 实施顺序

1. [x] 对现有导航注册表、壳层、命令面板、项目首页和服务列表相关符号执行 GitNexus 上游影响分析。检查直接调用方与未解析引用；高风险项先报告。
2. [x] 扩展 `app/console/web/src/modules/registry.ts` 并更新同目录 `registry.test.ts`。覆盖两种上下文、默认入口、精确及子路径匹配、同名设置页、禁用项和快速访问顺序。
3. [x] 在 `components/shell/console-shell.tsx`、`console-navigation.tsx` 和 `command-palette.tsx` 统一消费注册表。完成全局抽屉、桌面模块侧栏、移动端模块菜单和快捷搜索；保留组织与项目切换、账号与冻结提示。检查旧偏好键和键盘焦点。
4. [x] 简化 `routes/_console/projects/$projectId/index.tsx`，移除计数查询。移除 `features/cloudrun/components/service-list.tsx` 的产品页签。保留原路由文件布局、详情和表单状态，不手改生成路由树。
5. [x] 复用注册表中的 Lucide 图标。核对 `TooltipContent` 和 `ThemedToaster` 的上游影响，在 `components/ui/tooltip.tsx` 与 `src/main.tsx` 统一浮层、箭头和通知配色。不改业务通知调用、浏览器原生提示或弹窗行为。
6. [x] 同步 `app/console/web/DESIGN.md` 与 `.trellis/spec/console/frontend.md` 的导航、图标及提示配色约定，核对 `.trellis/spec/console/architecture.md` 中与新路线图不一致的产品示例。检查菜单、快速访问和命令面板没有重复维护链接或无意义的辅助函数。

## 验证与回退

- [x] `just web::console::test`、`just web::console::lint`、`just web::console::build` 通过，生成路由树、依赖和主题令牌未修改。
- [x] Chromium 配合本地模拟接口验证无组织引导、未选择项目、冻结组织、项目切换、前进后退、折叠偏好和移动菜单。检查 `320px`、`375px`、触屏模拟及桌面布局。欢迎页无成员与服务账号计数请求。
- [x] 检查折叠提示、箭头和成功／错误／信息通知。跟随浏览器切换主题时，已显示通知的背景、文字和描边跟随浮层语义色更新。
- [x] 直达模拟版本日志后，侧栏与抽屉开合未增加订阅，离开日志页后连接关闭；部署表单的未提交内容仍保留。
- [ ] 本机 `https://console.plateau.localhost` 未监听，待登录环境核对真实认证、授权与日志长连接。
- [x] 完成导航入口及工作区复核。纳入新导航组件后，GitNexus 提交前分析为 HIGH，涉及 14 条流程，新增的 3 条涉及全局抽屉与模块菜单。复测浏览器后退会收起全局抽屉。若旧链接、跨组织访问或日志页面回归，暂停发布；已发布时整体回退 Console，不改后端或用户存储。
