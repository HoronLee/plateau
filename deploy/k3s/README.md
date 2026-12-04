# Plateau k3s 部署基础骨架（Kustomize）

本目录提供面向单机轻量 **k3s** 的原生 Kustomize 应用层骨架，直接复用 `deploy/docker/` 构建的容器镜像与 `configs/docker/` 参数化契约。

## 架构特点

- **免部署 Consul**：通过 `base/configs/*-bootstrap.yaml` 覆盖镜像内 `bootstrap.yaml`（省略 `registry` 段），服务间 gRPC 直接走 k3s 内置 CoreDNS Service（`identity-service:20001`、`audit-service:20011`、`resourcemanager-service:20031`），公网入口直接走 k3s 内置 Traefik `Ingress`，显著降低单机内存占用。
- **零 root 与只读根文件系统**：所有工作负载默认开启 `runAsNonRoot: true`、`readOnlyRootFilesystem: true`、`capabilities.drop: [ALL]`，并配置 `/healthz` 与 `/readyz` 探针。
- **与未来 `deploy/k8s/` Helm Chart 正交**：本骨架聚焦轻量单机快速验证，后续如需在 `deploy/k8s/` 引入 Helm Chart，可直接沿用同一套镜像、环境变量与配置目录约定。

## 部署前准备

### 1. 有状态中间件接入

本骨架不包含生产级有状态数据库/消息队列 StatefulSet。单机演示可直接采用外部托管服务，或按需使用官方 Helm Chart / 单节点部署以下依赖并更新 `base/configmap-env.yaml` 与 `plateau-secrets`：
- PostgreSQL 18（执行 `manifests/scripts/postgres/create-databases.sh` 建库）
- Redis 8.6
- OpenFGA v1.23+（先执行 `openfga migrate`）
- Kafka（KRaft，创建 `plateau.audit.events`）
- ClickHouse（供 `audit-service`）
- Meilisearch & RustFS/S3（供 `blog-service`）
- 可选：OTel Collector + OpenObserve

### 2. 生成并创建密钥 Secret

```bash
kubectl apply -f deploy/k3s/base/namespace.yaml

# 1. 创建敏感环境变量 Secret（先复制 secret-env.example.yaml 并替换占位值，不要提交到 Git）
cp deploy/k3s/base/secret-env.example.yaml /tmp/plateau-secrets.yaml
# 编辑 /tmp/plateau-secrets.yaml 后应用：
kubectl apply -f /tmp/plateau-secrets.yaml
rm -f /tmp/plateau-secrets.yaml

# 2. 使用 identity-service 镜像幂等生成 OIDC 密钥并导入 Secret
mkdir -p /tmp/plateau-oidc-keys
docker run --rm -u "$(id -u):$(id -g)" -v /tmp/plateau-oidc-keys:/keys plateau/identity-service:dev \
  /app/bin/keygen -signing-key /keys/oidc-signing.pem -crypto-key /keys/oidc-crypto.key
kubectl -n plateau create secret generic identity-oidc-keys \
  --from-file=oidc-signing.pem=/tmp/plateau-oidc-keys/oidc-signing.pem \
  --from-file=oidc-crypto.key=/tmp/plateau-oidc-keys/oidc-crypto.key
rm -rf /tmp/plateau-oidc-keys
```

### 3. 初始化 OpenFGA Model 与 Tuples

```bash
kubectl apply -f deploy/k3s/base/configmap-env.yaml
kubectl apply -f deploy/k3s/base/openfga-setup-job.yaml
kubectl -n plateau wait --for=condition=complete job/openfga-setup --timeout=120s
kubectl -n plateau logs job/openfga-setup
```

默认无需手工回填 ID：各 Go 服务启动时会按 `FGA_STORE_NAME`（默认 `plateau`）自动发现对应 Store 与最新 Model；若需要严格锁定版本，可将日志中输出的 `store_id` 与 `model_id` 填入 `deploy/k3s/base/configmap-env.yaml`（或通过 overlay patch 注入 `FGA_STORE_ID` / `FGA_MODEL_ID`）。

### 4. 部署全部应用

```bash
# 如在本机构建镜像并直接导入单机 k3s containerd：
# docker save plateau/identity-service:dev | sudo k3s ctr images import -

kubectl apply -k deploy/k3s/overlays/single-node
```

## 演示期更新流程

- **应用代码 / 增量表结构变更**：更新镜像标签后执行 `kubectl apply -k deploy/k3s/overlays/single-node`（Ent 与 ClickHouse 启动时自动同步增量结构）。
- **OpenFGA Model / Tuples 更新**：删除旧 Job 后重新应用 `openfga-setup-job.yaml`，直接重启 Go 服务即可自动发现最新 Model（若显式固定了 `FGA_MODEL_ID` 需先更新 ConfigMap）：
  ```bash
  kubectl -n plateau rollout restart deploy/identity-service deploy/audit-service deploy/admin-service deploy/blog-service deploy/resourcemanager-service
  ```
