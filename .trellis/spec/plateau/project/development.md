# 开发与单机交付

## 1. 适用范围

变更 `justfile`、`just/`、`dekit.yaml`、Compose、环境变量或初始化步骤时，核对 [README](../../../../README.md) 和[端口表](../../../../AGENTS.md#本地端口)。工作树交替运行，不改父级 `go.work` 或 pnpm workspace。端口被占用时明确报告，不抢占进程或换端口。

## 2. 入口与副作用

| 入口 | 契约 |
| --- | --- |
| `just init` | 安装 mise 工具、prek 和两套 pnpm 依赖，不创建、复制或覆盖 `.env`。 |
| `cp .env.example .env` | 首次开发手动执行一次。使用固定的开发凭据；签名、加密密钥单独初始化，已有合法材料复用。 |
| `just dev` | 后台运行开发依赖、初始化任务和宿主机应用；已运行时复用进程。初始化成功且服务就绪后才返回成功。 |
| `just dev-ui` / `just dev-down` | 前者附加同一环境，退出界面不停止服务；后者先停应用再停本项目 Compose，保留数据卷。 |
| `docker compose --env-file deploy/compose/.env.prod -f deploy/compose/docker-compose.prod.yaml up -d --build --wait` | 从未加载开发变量的 shell 启动生产栈。先手动准备 `.env.prod` 并用同一前缀 `config --quiet` 校验。生产不依赖宿主机开发工具。 |

## 3. 配置与依赖

- [开发 Compose](../../../../docker-compose.yaml) 与 [dekit](../../../../dekit.yaml) 共用根 `.env`。数据库就绪后建库；OpenFGA 导入模型、同步服务元组后让后续进程读取最新的 `FGA_API_URL`、`FGA_STORE_ID`、`FGA_MODEL_ID`。Identity 签发和公钥可用后再启动依赖服务。运行环境和私钥不入库。
- 开发 Caddy 只发布 `127.0.0.1:80`，通过宿主机网关访问应用。[生产 Compose](../../../../deploy/compose/docker-compose.prod.yaml) 公开 80/443，容器之间用服务名，环境、密钥和卷独立。`IDENTITY_PUBLIC_ORIGIN`、`ADMIN_PUBLIC_ORIGIN`、`ADMIN_OIDC_REDIRECT_URI` 和 `ADMIN_MCP_RESOURCE_URI` 使用本机回环 HTTP 或生产 HTTPS。`SESSION_COOKIE_SECURE=false` 和无 `__Host-` 前缀的会话名只在开发 `.env` 指定。`IDENTITY_GRPC_ENDPOINT`、`AUDIT_GRPC_ENDPOINT` 直连目标，`IDENTITY_INTERNAL_ORIGIN` 和 `IDENTITY_JWKS_URI` 指定后端访问路径。
- 单一 `configs/`；URL 和路径均将完整值放在 `${KEY:default}` 中，防止 Kratos 展开后截掉后缀。字符串数组中避免使用会被解析成 bool/int 的默认值。Just 的 `set export` 会把顶层变量导出给子进程，避免与业务变量同名；嵌套调用自定义环境时显式传递 `--dotenv-path`。
- 三项 Go 服务默认输出标准输出和滚动文件，不推送 OTLP。审计独立走 JetStream → Audit → ClickHouse，见 [Audit 规范](../../audit/backend.md)。

## 4. 失败定位

| 现象 | 判定与操作 |
| --- | --- |
| 容器或初始化失败 | `docker compose ps -a`，按服务 `docker compose logs --tail 30 <service>`；依赖未通过不得报告全栈就绪。 |
| 应用被阻塞或退出 | `dekit ls --json`、`dekit why admin --json` 查依赖，`dekit logs admin -n 30 --json` 查有限日志，区分依赖与自身退出。 |
| 等待超时 | `dekit wait admin --timeout 0 --json` 查看 `wait` 与 `blocked_by`。dekit 等待返回 0 为成功、1 为失败、124 为超时，超时不等于进程退出。 |
| 生产缺少配置 | 缺少必填凭据时渲染失败，不能回退到开发值；日志、诊断输出不打印连接串和密钥。 |

## 5. 运行用例

- 初次：空的专用卷和手工复制的配置可登录后台、访问用户并查询已有审计事件。
- 重复：再次 `just dev` 不创建第二组进程。`dekit restart admin --wait --wait-timeout 90s` 必须等新进程就绪。停止再启动不重置密码、不恢复已交接的授权、不轮换密钥或丢失审计。
- 异常：Audit 启动时 NATS 或 ClickHouse 不可用就不能就绪；保留卷和日志，按依赖修复。

## 6. 工程门禁

- `GOWORK=off`；Go 版本取根 `go.mod`，CLI 取 [mise.toml](../../../../mise.toml)。`go tool` 调用 protoc 插件、Wire 和 Ent。改依赖后运行 `GOWORK=off go mod tidy`，不以父级源码联调代替独立验证。
- [生成入口](../../api/proto/generation.md)：`just api`、`just gen`、`just gen-check`。`just lint` 包含 Go、Proto 与 API TS；`just test` 保持 CGO 供 `-race` 和测试专用 SQLite，生产构建、pre-push 与 CI 使用 `CGO_ENABLED=0`。独立检查根和 Admin 两套前端，见 `just web::lint`、`just web::test`、`just web::build`。
- [prek](../../../../prek.toml) 执行文件卫生、Go/Proto/Just 格式、Conventional Commits 与 pre-push 构建、lint、生成漂移检查。改 Just 文件执行 `just --fmt --check --unstable --justfile <path>`。自动生成物不手改。
- [CI](../../../../.github/workflows/ci.yml) 按路径分流，`ci-ok` 聚合结果；只验证本分支，不推送 BSR、npm 或发布标签。变更编排时验证开发和生产模板、缺少生产凭据的失败路径及初始化幂等性。

## 7. 反例与正例

错误：在加载了开发 `.env` 的 Just recipe 中执行生产 Compose，期望 `--env-file` 覆盖所有同名变量。正确：在干净 shell 中直接用生产命令；Compose 优先使用进程环境，开发变量可能覆盖生产配置。
