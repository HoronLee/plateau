# DevOps 后端与控制器编码约定

## 无状态服务分层（`app/devops/service`）

- 遵循 `service -> biz <- data`，读操作仅按 `k8s.WorkloadNamespaceName(projectID)` 解析命名空间，不在读请求上创建 Namespace；写操作通过 `*k8s.Pool.EnsureWorkloadNamespace` 按需幂等初始化 `pcp-*` 命名空间。`internal/data/` 层仓储文件统一采用 `<resource>_repo.go` 命名（如 `repo_connection_repo.go`、`application_repo.go`、`pipeline_repo.go`、`pipeline_run_repo.go`），外部协议客户端与共享辅助使用无 `_repo` 后缀文件名（如 `k8s_common.go`、`git_provider.go`、`tekton_results.go`）。数据层统一复用 `servora/infra/k8s/crud`（`Get`/`Create`/`ListNamespace`/`Update`/`Delete` 与 `WithObjectMeta`/`WithConditionStatus`）、`servora/crud/mapper`（`ResourceMapper` 与 `SpecMapper`）和 `servora/crud/slice` 执行 CRD 投影与 AIP-160 列表分页；`biz` 层通过 `PreparedUpdate.ApplyTo` 合并局部更新。
- `RepoConnection` 仅接受 HTTP/HTTPS Git URL（支持内建 Forgejo `owner/repo` 简写展开），统一去除末尾 `/` 与 `.git`，未传 `repo_connection_id` 时按仓库路径段自动推导连字符 ID（如 `owner-repo`），并在同项目命名空间内强校验 `spec.repoURL` 唯一性（冲突返回 `409 ALREADY_EXISTS`）。
- 写只读不回显凭据拆分为 `credentials`（`username`、`token`）与 `webhook_secret`，落盘于同命名空间受管 Secret `devops-repo-<id>`（携带 `plateau.dev/managed-by: plateau` 与 `plateau.dev/connection-name: <id>` 标签）；更新时严格按 `update_mask` 决定保留、轮换或清空对应键。
- 删除 `RepoConnection` 前同时检查 `status.referencedBy` 与命名空间内实时 `ApplicationList` 引用，存在引用时返回 `409 IN_USE`；删除 `Application` 时默认不级联销毁已部署工作负载，仅当 `cascade_delete_workloads=true` 时先写入注解 `devops.plateau.dev/delete-policy: cascade` 再执行删除。

## Zot 动态换票（`internal/zotauth`）

- `GET /v2/token` 通过 HTTP Basic 接受两类主体：`sa_*` 机器账号直连集群内 Identity `/oauth/token`（`grant_type=client_credentials` + `resource=cloud_api_audience`）后验证 `TenantClaims`；个人访问令牌直接校验 `TenantClaims`。
- 仅放行 `scope=repository:<project_id>/<subpath>:<actions>` 形态请求；`pull` 校验 `can_view_devops`，`push`/`delete` 校验 `can_manage_devops`，单次请求内按 `(project_id, action)` 缓存 OpenFGA 检查结果。鉴权未通过的 scope 返回空 `actions: []` 由 Zot 拒绝，认证失败返回 `401 Unauthorized` 与标准 `WWW-Authenticate: Bearer` 响应头，所有响应均带 `Cache-Control: no-store`。

## 控制器调谐（`controller/internal/controller/devops`）

- `RepoConnectionReconciler` 维护 `devops.plateau.dev/repo-connection` Finalizer：被引用时阻塞删除并写入 `Ready=False (DeletingBlockedInUse)`，引用归零后依次回收 PaC `Repository`、`argocd` 仓库 Secret 与受管凭据 Secret；由于 Tekton PaC 准入 Webhook 会对控制器 ServiceAccount 执行 `SubjectAccessReview`，控制器 ClusterRole 必须保留 `tekton.dev/pipelineruns` 的 `create` 权限。
- `ApplicationReconciler` 维护 `devops.plateau.dev/application` Finalizer：当 `Secret/plateau-registry` 存在且含 `.dockerconfigjson` 时零 RPC 跳过；缺失时读取 Namespace `plateau.dev/project-id` 注解通过 `resourcemanagerv1` 幂等自愈重建；删除应用时默认剥离 Argo CD `resources-finalizer.argocd.argoproj.io` 保留运行态工作负载，存在 `devops.plateau.dev/delete-policy: cascade` 注解时主动附加该 Finalizer 后删除，且始终保留项目共享的 `Secret/plateau-registry` 与 `AppProject`。

## 检查入口

```sh
GOWORK=off GOMAXPROCS=4 GOMEMLIMIT=4GiB CGO_ENABLED=0 go build ./controller/... ./app/devops/service/...
GOWORK=off GOMAXPROCS=4 GOMEMLIMIT=4GiB go test -race -count=1 ./controller/... ./app/devops/service/...
golangci-lint run --concurrency=2 ./controller/... ./app/devops/service/...
```
