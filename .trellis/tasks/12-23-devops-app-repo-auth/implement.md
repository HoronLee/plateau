# D1 应用、仓库连接与项目授权实施计划

依据 [D1 需求](prd.md) 与 [技术设计](design.md)，按 **(a) → (b) → (c) → (d) & (e) → (f) → 全量联调校验** 顺序分步实施。

## 全局工程约束

- **编译与资源限制**：所有 Go 构建、生成与单测命令显式附加 `GOMAXPROCS=4 GOMEMLIMIT=4GiB`（独立门禁加 `GOWORK=off`，生产构建校验加 `CGO_ENABLED=0`）；直接调用 `golangci-lint` 时加 `--concurrency=2`。
- **单根模块与零重依赖污染**：保持仓库唯一根 `go.mod`；控制器访问 PaC `Repository` 与 Argo CD `AppProject`/`Application` 统一通过 `unstructured.Unstructured`，严禁 `go get` 引入 `argoproj/argo-cd` 或 `pipelines-as-code`。
- **配置 Proto 注释与前端文案**：`app/devops/service/internal/conf/devops.proto` 全量使用中文注释；Console 页面按钮保持简短操作名，后果放在说明文案中。
- **GitNexus 门禁**：修改任何已有函数、类型或方法（如 `resourcemanager`、`application_types.go`、Console `registry.ts`）前必须先执行 `gitnexus__impact` 上游影响分析；提交前必须执行完整 `detect_changes` 且无 `partial`/`truncated`。
- **集群数据保护**：联调时复用现有集群与持久化数据，严禁运行 `just dev-reset`、清理 PVC 或卸载既有 Operator CRD。

---

## 阶段 (a)：OpenFGA 授权模型、Identity 客户端与 ResourceManager 服务权限放行

### 目标文件
- `manifests/openfga/{fga.mod,platform.fga,devops.fga,devops.fga.yaml}`
- `manifests/openfga/tuples/platform-services.yaml`
- `app/identity/service/configs/oidc.yaml`
- `app/resourcemanager/service/internal/biz/{consts.go,service_account.go,membership.go}` 及对应单测 `*_test.go`

### 实施清单
1. [ ] 新增 `manifests/openfga/devops.fga`（`can_view_devops`、`can_manage_devops`）并注册到 `fga.mod`；在 `platform.fga` 增加 `service_manage_service_accounts: [service]`，在 `platform-services.yaml` 为 `service:controller` 与 `service:devops` 补充平台服务元组，编写 `devops.fga.yaml` 模型测试（覆盖 viewer/editor、软删项目与冻结组织拦截）。
2. [ ] 在 `app/identity/service/configs/oidc.yaml` 登记 `devops` 与 `controller` 两个 `client_credentials` 客户端。
3. [ ] 对 `app/resourcemanager/service/internal/biz` 目标方法执行 GitNexus `impact` 分析后，向 `CreateServiceAccount`、`IssueServiceAccountKey`、`DeleteServiceAccountKey`、`AddProjectMember`、`UpdateProjectMemberRoles` 传入 `RelationServiceManageServiceAccounts`，补充 `ActorTypeService` 正反例单元测试。

### 验证命令
```sh
just openfga-model-validate
just openfga-model-test
GOWORK=off GOMAXPROCS=4 GOMEMLIMIT=4GiB go test -race -count=1 ./app/resourcemanager/service/...
```

---

## 阶段 (b)：`plateau.devops.v1` 公开 Proto 契约与多端产物生成

### 目标文件
- `proto/plateau/devops/v1/{location.proto,repository_connection.proto,application.proto}`
- `api/gen/go/plateau/devops/v1/**`、`api/gen/ts/plateau/devops/v1/**`

### 实施清单
1. [ ] 按 `design.md` 第 3 节编写 `location.proto`、`repository_connection.proto`（只写脱敏凭据字段、URL 校验、错误码 `RepositoryConnectionErrorReason`）与 `application.proto`（仅 CI / 仅 CD / CI+CD 可选结构、`cascade_delete_workloads`、错误码 `ApplicationErrorReason`），补齐 AuthN / AuthZ / Audit 规则注解。
2. [ ] 运行生成与格式、Lint、TS 类型校验。

### 验证命令
```sh
just fmt-proto-check
just lint-proto
GOWORK=off GOMAXPROCS=4 GOMEMLIMIT=4GiB just api
just api-ts-check
```

---

## 阶段 (c)：`RepositoryConnection` 与 `Application` CRD、控制器调谐及 `envtest` 验证

### 目标文件
- `controller/PROJECT`、`controller/cmd/main.go`
- `controller/api/devops/v1alpha1/{repositoryconnection_types.go,application_types.go,application_types_test.go,zz_generated.deepcopy.go}`
- `controller/internal/controller/devops/{repositoryconnection_controller.go,application_controller.go,registry_provisioner.go,unstructured_helpers.go,suite_test.go,*_test.go}`
- `deploy/k8s/controller/crd/bases/*.yaml`、`deploy/k8s/controller/rbac/role.yaml`、`deploy/k8s/controller/manager.yaml`

### 实施清单
1. [ ] 对现有 `Application` 相关类型执行 GitNexus `impact` 分析；新增 `RepositoryConnection` 类型并按精简定案更新 `Application` 类型（`DeliveryTarget.AutoSync *bool` + `+kubebuilder:default=true`），更新 `controller/PROJECT`。
2. [ ] 实现 `RegistryCredentialProvisioner`（基于 `transport/client/grpc.NewServiceDialer` 调用 `resourcemanagerv1` 幂等准备 `devops-registry` 机器账号、绑定 `PROJECT_ROLE_EDITOR`、轮换托管密钥并生成 `.dockerconfigjson`）。
3. [ ] 实现 `RepositoryConnectionReconciler` 与 `ApplicationReconciler`（含双向 Watch 映射、`unstructured` 维护 PaC `Repository` / Argo 仓库 Secret / `AppProject` / Argo `Application`、4 项 `Conditions` 状态机、引用防删 Finalizer、镜像 Secret 误删自愈、默认解绑保留工作负载与 `devops.plateau.dev/delete-policy: cascade` 级联清理），在 `controller/cmd/main.go` 完成装配。
4. [ ] 执行 `just controller::generate` 与 `just controller::manifests`，编写 `envtest` 测试套件（内置最小 PaC `Repository` 与 Argo `AppProject`/`Application` 测试 CRD fixture）验证全部正反例状态流转。

### 验证命令
```sh
just controller::generate
just controller::manifests
GOWORK=off GOMAXPROCS=4 GOMEMLIMIT=4GiB CGO_ENABLED=0 go build ./controller/...
GOWORK=off GOMAXPROCS=4 GOMEMLIMIT=4GiB just controller::test
```

---

## 阶段 (d) & (e)：无状态 `app/devops/service`、Zot `/v2/token` 换票与 K8s / Tilt 编排

### 目标文件
- `buf.yaml`、`just/services.just`、`app/devops/service/justfile`
- `app/devops/service/cmd/{server,keygen}/main.go`
- `app/devops/service/configs/*.yaml`
- `app/devops/service/internal/conf/devops.proto`（中文注释）及 `gen/`
- `app/devops/service/internal/{server,service,biz,data,zotauth}/**` 及 `*_test.go`
- `app/devops/service/internal/assets/openapi.yaml`
- `deploy/k8s/devops/zot-values.yaml`、`deploy/k8s/apps/{devops-service.yaml,rbac.yaml,configmap-env.yaml,kustomization.yaml}`、`deploy/k8s/gateway/httproutes.yaml`、`Tiltfile`

### 实施清单
1. [ ] 搭建 `app/devops/service`（无 `database`/Ent）：编写中文注释 `internal/conf/devops.proto`，注册至 `buf.yaml` 与 `just/services.just`，生成配置、OpenAPI 与 Wire 依赖注入。
2. [ ] 在 `data` 层基于 `*k8s.Pool`（`EnsureWorkloadNamespace` + `ClientCache` `controller-runtime` `client.Client`）实现 `RepositoryConnection`、`Application` 与同命名空间 Git 凭据 Secret 的无状态 CRUD（含 Forgejo `owner/repo` 展开、同命名空间 `repoURL` 唯一性检查、`resourceVersion` `etag` 并发冲突映射、被引用连接 `409 IN_USE` 拦截、级联删除注解写入）。
3. [ ] 实现 `zotauth`（`GET /v2/token`）：支持 `sa_<id>:<client_secret>`（实时向 Identity `/oauth/token` `client_credentials` 校验）与个人云控制面 JWT（`jwt.TenantClaims` 验签）双主体认证，解析 `scope` 首段 `<project_id>` 实时核验 OpenFGA `can_view_devops` / `can_manage_devops` 并使用独立 Zot 签名私钥签发 300s Bearer Token；编写全覆盖单测（含跨项目拒绝、viewer 推送拒绝、软删/禁用拒绝）。
4. [ ] 更新 `zot-values.yaml` 切换静态 `http.auth.bearer`（挂载验签公钥证书，移除测试静态 `htpasswd` 仓库列表），补充 `deploy/k8s/apps/devops-service.yaml`、最小 K8s RBAC、`httproutes.yaml`（`/v1/devops`、`/docs/devops`、`registry-route` `Exact /v2/token`）与 `Tiltfile` 热更新配置。

### 验证命令
```sh
GOWORK=off GOMAXPROCS=4 GOMEMLIMIT=4GiB just service::devops::gen
GOWORK=off GOMAXPROCS=4 GOMEMLIMIT=4GiB CGO_ENABLED=0 go build ./app/devops/service/...
GOWORK=off GOMAXPROCS=4 GOMEMLIMIT=4GiB go test -race -count=1 ./app/devops/service/...
just k8s::validate
```

---

## 阶段 (f)：Console 导航重构、仓库连接页与应用工作台页

### 目标文件
- `app/console/web/src/modules/registry.ts`
- `app/console/web/src/components/shell/console-navigation.tsx`（及消费 `PROJECT_QUICK_ACCESS` 的概览组件）
- `app/console/web/src/api/devops.ts`（或查询 hooks 模块）
- `app/console/web/src/routes/projects/$projectId/devops/{index.tsx,repositories.tsx,applications.$applicationId.tsx}`（按项目实际路由组织）及配套表单/对话框组件与单测

### 实施清单
1. [ ] 对 `registry.ts` 与 `console-navigation.tsx` 执行 GitNexus `impact` 分析；扩展全局菜单分类标题（`计算 -> Cloud Run`、一级 `DevOps`）与模块侧栏分组小标题（顶部共享项「应用工作台」「仓库连接」+ 下方「持续集成 CI」「持续部署 CD」占位项），保持桌面折叠记忆与窄屏菜单体验。
2. [ ] 实现「仓库连接」页面（列表、Forgejo 简写展开提示、只写凭据创建/轮换弹窗、PaC Webhook 地址复制、引用应用展示与被引用防删反馈）。
3. [ ] 实现「应用工作台」列表与详情/表单（支持「仅 CI」「仅 CD」「CI + CD」切换、复用 `RepositoryConnection` 与 `Location`、`autoSync` 默认开启、镜像路径复制、Forgejo/Zot/Argo CD 跳转，以及简短操作按钮 + 显式级联清理线上工作负载复选框的删除弹窗）。

### 验证命令
```sh
just web::lint
just web::test
just web::build
```

---

## 最终全量质量门禁与回滚点

### 全仓门禁命令
```sh
GOWORK=off GOMAXPROCS=4 GOMEMLIMIT=4GiB just gen-check
GOWORK=off GOMAXPROCS=4 GOMEMLIMIT=4GiB CGO_ENABLED=0 go build ./...
GOWORK=off GOMAXPROCS=4 GOMEMLIMIT=4GiB go test -race -count=1 ./app/resourcemanager/service/... ./controller/... ./app/devops/service/...
golangci-lint run --concurrency=2 ./app/resourcemanager/service/... ./controller/... ./app/devops/service/...
just openfga-model-validate && just openfga-model-test
just k8s::validate
just api-ts-check && just web::lint && just web::test && just web::build
```
（若本机 k3s / Tilt 集群就绪，进一步通过 `just dev` 实测 AC1–AC5 端到端闭环；提交前执行 GitNexus `detect_changes` 全量图谱校验。）

### 回滚策略
- **Zot 换票回退**：若联调中发现 Zot `http.auth.bearer` 配置问题，可单独回退 `zot-values.yaml` 与 `registry-route` 的 `/v2/token` 规则，不影响已持久化的 `zot-data` PVC 镜像层数据。
- **控制器回退**：若 Reconciler 调谐出现非预期行为，可将 `deployment/plateau-controller-manager` 缩容至 `0` 暂停调谐，已有 `RepositoryConnection`、`Application` CR 及线上已运行的业务工作负载均不受中断。
