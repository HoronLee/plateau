# framework 首次拆分实施清单

[首期验收](prd.md#验收条件) · [设计](design.md)。以下命令为实施和验收计划；规划阶段不切分支、不启动服务。

## 1. 隔离改动并保留工程能力（A1）

- [ ] 最终规划获批后，核对工作区与分支，在 `main` 所在目录执行 `git worktree add ../plateau-framework -b framework main`。若目标分支或路径已存在，先核对来源，不强制覆盖。将未跟踪的 `12-26-framework-init` 任务资料带入新工作树，在那里激活任务并实施。原工作树及用户未提交的改动不动，不改写旧 `compose`、不推送。
- [ ] 先读两份布局 Skill 和涉及的分层规范，对将改的符号执行 GitNexus 上游影响分析及必要的 LSP 引用检查。区分保留的共享包和云平台专属资源；不直接移植旧版 `go.mod` 或生成产物。
- [ ] 同步裁剪应用、控制器、集群部署、Just 模块、mise、Docker 构建输入、Buf 模块和生成列表、pnpm 工作区、依赖锁、CI 及发布触发条件。保留管理端独立 workspace。避免 `framework` 发布或覆盖 `main` 的 BSR 模块及产物。
- [ ] Framework 单独安装依赖，Go 命令在工作树内使用 `GOWORK=off`，不调整父级联调配置。验证前确认原环境已让出 80/443 和应用端口，保持现有端口分配；同步 Caddy 域名、公开 origin、OIDC 回调和 MCP 受众。

## 2. 恢复三服务直连与应用登录（A1、A3、A4）

- [ ] 按设计移除租户契约及其前后端和 MCP 调用方。清理三服务 Kubernetes 启动装配和 Admin 的 ResourceManager 端点、受众及权限；保留 Identity、Audit 的服务凭据与必要授权。
- [ ] 以现行公共库恢复 Go Admin 登录、回调、持久化会话和退出，保留实时 `GetAccess`、MCP 独立受众。对齐 Vben 跳转、Identity 注册和配置。同步既有鉴权、前端跳转和服务启动测试，覆盖回调失败、退出失效和浏览器与 MCP 凭据隔离。
- [ ] 依源契约生成 Proto、Ent、OpenAPI、Wire、TS 产物，不手改生成代码。移除重复的旧访问接口。默认关闭 OTLP 推送，不改变 Audit 存储与消费实现。

## 3. 打通 Compose、Caddy、dekit（A2、A3、A5）

- [ ] 复用现有服务与 Web 构建文件，更新根开发 Compose 及 `deploy/compose/docker-compose.prod.yaml`。后者全容器运行；仅公开 Caddy 入口。准备两份环境模板、独立卷与服务健康检查。按设计分开开发、生产凭据和地址。
- [ ] 完成 PostgreSQL 建库、密钥准备、OpenFGA 模型和服务元组的幂等初始化，再接通三项服务与前端；Caddy 正确分流协议端点、静态路由和本地前端热更新。检查宿主机入口、Caddy 容器访问宿主机以及 Compose 内部 DNS 三种地址。
- [ ] 在 mise 管理 dekit 版本；配置 `dekit.yaml`、`just dev`、`just dev-ui`、`just dev-down`。手动复制 `.env`，`just init` 不触碰环境文件。同步分支的启动、信任开发 CA、登录、退出和停止说明。

## 4. 实施完成后验证

| 验收 | 检查及预期 |
| --- | --- |
| A1 | 在独立环境用 `GOWORK=off just gen`、`just lint-proto`、`just api-ts-check`、`just openfga-model-validate`、`just openfga-model-test` 检查保留契约与模型。使用 `GOWORK=off CGO_ENABLED=0 go build ./app/{identity,admin,audit}/service/cmd/server` 和两个 Web 构建入口确认无移除目标依赖。生成漂移门禁在干净候选版本执行 `just gen-check`。 |
| A2 | 在无 `.env` 的开发副本验证 `just init` 不创建文件，然后手动 `cp .env.example .env`。两次 `just dev` 不重复拉起实例；`dekit ls --json`、`dekit why admin --json`、`dekit logs admin -n 30 --json` 结果可读；`just dev-ui` 退出后服务仍可用，`dekit restart admin --wait --wait-timeout 90s` 等待新进程。`just dev-down` 后重启不丢数据。 |
| A3 | 独立生产配置下用 `docker compose --env-file deploy/compose/.env.prod -f deploy/compose/docker-compose.prod.yaml config --quiet` 渲染并验证缺少必填凭据会失败，再启动完整 Compose。分别在本地开发和容器交付方式下用浏览器完成登录、用户查询、审计回看、后台退出、再次 SSO。确认 Cookie 不跨子域，后台退出不退出账号中心。 |
| A4 | 按变更运行 Admin HTTP、MCP、身份登录及配置测试和 Vben `src/store/__tests__/auth.test.ts` 等直接相关用例。验证无会话 401、无权限 403、依赖错误不重定向、退出后旧 Cookie 不能访问、错误受众及 Cookie 不能访问 MCP、合法令牌和资源发现可用。 |
| A5 | 用现有受审计操作验证 NATS、ClickHouse 和 Admin 查询链路，重启后仍可回查；在本项目的开发副本验证启动期缺少 NATS 或 ClickHouse 不能就绪，`dekit` 能区分失败和超时。确认公网不存在 Audit 业务路由，日志不输出凭据。 |

失败时只停止本项目的进程和容器，保留数据与证据。不执行删除卷、覆盖用户配置或远端分支操作。首次拆分验收完成后另行规划 PostgreSQL 审计改造，不在这里创建后续任务。
