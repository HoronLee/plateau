# Plateau Docker Compose 自托管部署指南

## 1. 组合说明

根目录 [docker-compose.yaml](../../docker-compose.yaml) 只包含共享基础设施与可观测栈（不含 `mailpit`、不含宿主机开发端口、不含开发态 `traefik`）；开发叠加层位于 [docker-compose.override.yaml](../../docker-compose.override.yaml)。

生产部署显式传 `-f` 参数时，Docker Compose **不会**自动加载 `docker-compose.override.yaml`，天然隔离开发工具与宿主机端口暴露。

## 2. 快速启动（单机全栈自托管）

```bash
# 1. 复制并编辑环境变量（替换全部占位密钥、域名与真实 SMTP 配置）
cp deploy/compose/.env.prod.example deploy/compose/.env.prod

# 2. 按需在 deploy/compose/traefik/traefik.yaml 中开启 Let's Encrypt 或挂载自有 TLS 证书

# 3. 构建并一键拉起全栈（自动执行数据库初始化、OIDC 密钥生成与 OpenFGA 模型/元组同步）
docker compose \
  -f docker-compose.yaml \
  -f deploy/compose/docker-compose.prod.yaml \
  --env-file deploy/compose/.env.prod \
  up -d --build
```

首次启动后，可在 `identity-service` 日志中查看初始管理员的随机密码：

```bash
docker compose -f docker-compose.yaml -f deploy/compose/docker-compose.prod.yaml logs identity-service
```

## 3. 覆写外接云托管中间件

如果数据库（PostgreSQL）、缓存（Redis）、消息队列（Kafka）、对象存储（S3）或 OpenFGA 使用外部托管服务，只需在 `deploy/compose/.env.prod` 中替换对应连接环境变量，并仅启动应用叠层（或按需挑选服务）：

```bash
docker compose \
  -f deploy/compose/docker-compose.prod.yaml \
  --env-file deploy/compose/.env.prod \
  up -d --build
```

> 若外接托管 OpenFGA，可按 `FGA_STORE_NAME` 自动发现对应 Store 与最新 Model，或在 `.env.prod` 中显式填写 `FGA_STORE_ID` 与 `FGA_MODEL_ID` 锁定版本（显式填写 `FGA_STORE_ID` 时启动期不发发现请求）。

## 4. 早期演示阶段的更新与重置

### 4.1 升级应用代码 / 增量数据库 Schema 变更

`identity`、`admin`、`blog`、`resourcemanager`（`resourcemanager-service`，端口段 `20030–20039`）启动自带幂等 Ent `Schema.Create`，`audit` 启动自带 ClickHouse `EnsureEventsTable`。新增表、列或索引时直接重建并更新容器即可：

```bash
docker compose \
  -f docker-compose.yaml \
  -f deploy/compose/docker-compose.prod.yaml \
  --env-file deploy/compose/.env.prod \
  up -d --build
```

### 4.2 OpenFGA Model 或静态 Tuples 更新

`openfga-setup` 容器是幂等的：会复用同名 Store、将最新 `manifests/openfga/fga.mod` 写入生成新版本模型，再以 `--on-duplicate ignore` 补齐新增静态 tuples。各 Go 服务在未显式固定 `FGA_STORE_ID` / `FGA_MODEL_ID` 时，重启即按 `FGA_STORE_NAME` 自动拉取最新模型版本：

```bash
# 重新构建并强制重跑 openfga-setup
docker compose \
  -f docker-compose.yaml \
  -f deploy/compose/docker-compose.prod.yaml \
  --env-file deploy/compose/.env.prod \
  up -d --build --force-recreate openfga-setup

# 重启 Go 服务自动载入最新 Model（若显式固定了 FGA_MODEL_ID 请先更新 .env.prod）
docker compose \
  -f docker-compose.yaml \
  -f deploy/compose/docker-compose.prod.yaml \
  --env-file deploy/compose/.env.prod \
  restart identity-service audit-service admin-service blog-service resourcemanager-service
```

> 若移除了旧的静态 tuple，演示环境可通过 `fga tuple delete` 清理，或直接执行下方清卷重置。

### 4.3 破坏性表结构变更或重置演示数据

早期演示阶段未引入版本化 SQL 迁移框架；遇到改列类型、删约束或需要清空演示数据时，一键清卷重建：

```bash
docker compose \
  -f docker-compose.yaml \
  -f deploy/compose/docker-compose.prod.yaml \
  --env-file deploy/compose/.env.prod \
  down --remove-orphans --volumes

docker compose \
  -f docker-compose.yaml \
  -f deploy/compose/docker-compose.prod.yaml \
  --env-file deploy/compose/.env.prod \
  up -d --build
```
