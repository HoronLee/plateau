# Plateau Kubernetes 命名空间重构：实施与验收计划

执行依据：[需求与验收](prd.md) · [技术设计](design.md)。DevOps、CloudRun 和部署清单统一切换命名契约，不保留 `pcp-*` 兼容分支，也不引入超出实际运行需求的防御状态机与冗余单测。

## 1. 实施清单

### A. 共享命名与归属（`infra/k8s`、`internal/ns`）

- [x] 在 `infra/k8s/namespace.go` 实现 `IdentityCode`、`ProjectNsRule`、`ScopedNsRule`（`Name`、`Verify`、`Get`、`Ensure`、`Delete`），`ScopedNsRule` 校验作用域 1–40 字符，删除采用 `Preconditions{UID}`，不在 `Ensure` 中对已有同主空间执行标签修补 `Update`。
- [x] 在 `internal/ns/{devops,cloudrun}.go` 声明 `ns.DevOps`（`pdo`）、`ns.DevOpsCI`（`pdoi`）、`ns.DevOpsCD`（`pdod`）、`ns.CloudRun`（`pcr`）；移除旧 `WorkloadNSName` 等旧入口，`infra/k8s` 测试保持产品中立不反向依赖 `internal/ns`。

### B. DevOps 服务端、Proto 错误契约与 Console 建连（`proto`、`app/devops`、`app/console`）

- [x] 在 `artifact.proto`、`pipeline.proto`、`pipeline_run.proto` 补齐 `*_ERROR_REASON_CONFLICT`（409）并重新生成 `@plateau/api` 与 Go 代码，`service` 层统一使用生成的错误构造函数。
- [x] `app/devops/service/internal/data` 区分管理空间 `pdo-H` 与构建空间 `pdoi-H`，读路径只 `Get` 不 `Ensure`，不在 `context.Context` 中维护跨仓储隐式空间缓存，环境展示推导统一遵守 1–40 字符约束。
- [x] Console 仓库连接弹窗按入口区分自动配置 Webhook 默认值（普通与部署建连默认关闭，源码建连保留可用默认项，重开重置，编辑不重配旧 Hook）；后端 `biz/repo_conn.go` 仅响应显式 Hook 请求。

### C. DevOps 控制器（`controller`）

- [x] `EnvStatus` 仅新增 `targetClusterUID` 记录已绑定物理集群身份；`EnvReconciler` 保持单轮清晰调谐与删除确认（目标集群空间实际消失后释放 Finalizer），移除多阶段 Status 检查点与 `Pool` 双读。
- [x] `AppReconciler` 使用长度分帧摘要 `ArgoApplicationName` 消除多段拼接碰撞，按对象 `owner-uid` 与业务标签核对 Argo `Application`，保持简洁的 `status.targets`。
- [x] 抽取由 `controller/cmd/main.go` 显式注入的项目镜像凭据协调器（内聚 `RegistryHost` 规范化/默认值回退与进程内 `singleflight` 并发合并），将 `pdo-H/plateau-registry` 投影至按需创建的 `pdoi-H`（本地 Watch 按所在 Namespace 反查）及各就绪 `pdod-H-<envID>`。
- [x] `ClusterSecretReconciler` 核对并按 `source-secret` 与 `owner-uid` 清理已删除或失效集群的 `argocd` 投影 Secret。

### D. CloudRun、部署配置与规范文档（`app/cloudrun`、`deploy`、`.trellis/spec`）

- [x] PostgreSQL `services` 表新增不可变非空 `route_code` 与 `(route_code, service_id)` 唯一索引；后端与 Console 同步禁用 `service_id` 和流量 `tag` 中的 `--`。
- [x] `app/cloudrun/service/internal/data` 切换至 `ns.CloudRun`（`pcr-H`），顶层写入 `plateau.dev/route-code`，沿用 `plateau.dev/service-uid` 归属核对与创建失败同步回滚目录，遵守 `data` 层文件内固定方法顺序。
- [x] 更新 `deploy/k8s/operators/base/knative-serving.yaml`、`deploy/k8s/otel/daemonset.yaml`、`Tiltfile`、`deploy/docker/controller.Dockerfile`，清理残留 `pcp-*` 注释与测试夹具，同步 `README.md` 与 `.trellis/spec` 文档。

## 2. 自动化验证门禁

保持精简、聚焦真实契约的单测与 envtest（覆盖 Namespace `Terminating` 等待与实际消失后的释放语义），并执行以下检查：

```sh
export GOWORK=off GOMAXPROCS=4 GOMEMLIMIT=4GiB
just gen-check
go test -race -count=1 ./infra/k8s ./internal/ns
go test -race -count=1 ./app/devops/service/internal/{biz,data,service}
go test -race -count=1 ./app/cloudrun/service/internal/{biz,data,server,service}
just controller::test
CGO_ENABLED=0 go build ./controller/cmd ./app/devops/service/cmd/server ./app/cloudrun/service/cmd/server
golangci-lint run --concurrency=2 ./infra/k8s ./internal/ns ./controller/... ./app/devops/service/internal/{biz,data,service} ./app/cloudrun/service/internal/{biz,data,service,server}
just k8s::validate
pnpm --filter @plateau/console-web exec node --experimental-strip-types --test src/features/devops/model.test.ts src/features/cloudrun/{form-model,traffic,service-model}.test.ts
just web::console::lint
just web::console::build
```

## 3. 本地重置与联调说明（R6）

联调时确认当前 Kubernetes context 指向本地开发集群，执行已授权的 `just dev-reset` 清空持久化卷后通过 `just dev` 全新启动，验证空库初始化、CI 按需创建、环境部署与回收、CloudRun 主域名与标签预览访问及新空间日志采集。
