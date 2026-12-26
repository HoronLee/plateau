# D4 制品关联实施计划

[D4 PRD](prd.md) · [技术设计与 API 契约](design.md) · [DevOps 架构规范](../../spec/devops/architecture.md) · [DevOps 后端规范](../../spec/devops/backend.md) · [Console 架构规范](../../spec/console/architecture.md) · [Console 前端规范](../../spec/console/frontend.md)

## 实施顺序总览

按依赖由底向上分 5 个阶段推进。修改任何既有 Go/TS 符号前先执行 GitNexus `impact` 分析，每个阶段完成即运行本层单测与校验；全部完成后在本地 Tilt 集群执行端到端验收及全量工程门禁。

---

## 阶段 1：Zot 静态只读策略、私有配置扩展与公开 Proto 生成

### 目标文件
- `deploy/k8s/devops/zot-values.yaml`
- `deploy/k8s/vendor/zot/install.yaml`（由 Zot Helm chart 重新渲染同步，保留 `checksum/configFiles` 更新）
- `deploy/k8s/overlays/prod/kustomization.yaml`（同步 `ConfigMap/zot-config` 中 `service:devops` 只读策略）
- `deploy/k8s/gateway/traffic-policy.yaml` 与 `Tiltfile`（新增 `ClientTrafficPolicy/plateau-gateway-client-traffic-policy` 设置 `escapedSlashesAction: KeepUnchanged`，避免 Envoy `307` 破坏 Zot `/image/<project>%2F<app>` 路由）
- `app/devops/service/internal/conf/devops.proto`（新增字段 `13` `registry_url`，中文注释）
- `proto/plateau/devops/v1/pipeline_run.proto`（`PipelineRun` 新增 `image_url = 27`、`image_digest = 28`）
- `proto/plateau/devops/v1/artifact.proto`（新建：`ArtifactService`、`ListArtifactRepos`、`ListArtifacts` 与配套消息/错误码）
- 生成产物：`app/devops/service/internal/conf/gen/**`、`api/gen/go/plateau/devops/v1/**`、`api/gen/ts/plateau/devops/v1/**`、`app/devops/service/internal/assets/openapi.yaml`

### 实施步骤
1. [x] 在 `deploy/k8s/devops/zot-values.yaml` 的 `http.accessControl.repositories["**"]` 中新增 `policies: [{"users": ["service:devops"], "actions": ["read"]}]`（严格只读，不改动 `defaultPolicy: []` 与 `anonymousPolicy: []`），并同步更新 `deploy/k8s/vendor/zot/install.yaml` 与 `deploy/k8s/overlays/prod/kustomization.yaml`；在 `deploy/k8s/gateway/traffic-policy.yaml` 与 `Tiltfile` 新增 `ClientTrafficPolicy`（`escapedSlashesAction: KeepUnchanged`）保留 Zot 编码斜杠路径段。
2. [x] 在 `app/devops/service/internal/conf/devops.proto` 追加 `optional string registry_url = 13`（默认 `"http://zot.plateau.svc.cluster.local:5000"`），运行 `just service::devops::gen-conf`（或 `just conf`），在 `app/devops/service/internal/biz/config.go` 同步默认值规范化。
3. [x] 在 `proto/plateau/devops/v1/pipeline_run.proto` 追加只读 `image_url`、`image_digest`，新建 `proto/plateau/devops/v1/artifact.proto`，执行 `just gen` 与 `just service::devops::openapi`。

### 阶段验证
```bash
just k8s::validate
just fmt-proto-check
just lint-proto
just api-ts-check
GOWORK=off GOMAXPROCS=4 GOMEMLIMIT=4GiB just gen-check
```

---

## 阶段 2：消除 `internal/zotauth/` 标准分层重构与起步 YAML `go:embed` 化

### 目标文件
- 删除：`app/devops/service/internal/zotauth/**`
- 新增：`app/devops/service/internal/biz/oci_token.go`、`oci_token_test.go`
- 新增：`app/devops/service/internal/data/identity_token.go`
- 新增：`app/devops/service/internal/service/oci_token.go`、`oci_token_test.go`
- 修改：`app/devops/service/cmd/keygen/main.go`、`main_test.go`
- 修改：`app/devops/service/internal/server/server.go`、`http.go`
- 修改：`app/devops/service/internal/biz/biz.go`、`internal/data/data.go`、`internal/service/service.go`
- 修改：`app/devops/service/internal/assets/assets.go`（新增 `//go:embed tekton/*.yaml.tmpl` 导出 `TektonFS`）
- 新增：`app/devops/service/internal/assets/tekton/common.yaml.tmpl`、`main-push.yaml.tmpl`、`pr-check.yaml.tmpl`
- 新增：`app/devops/service/internal/biz/pipeline_starter.go`
- 修改：`app/devops/service/internal/biz/pipeline.go`、`pipeline_test.go`
- 重新生成：`app/devops/service/cmd/server/wire_gen.go`

### 实施步骤
1. [x] 对 `zotauth.LoadSignerFromFiles`、`zotauth.NewHandler`、`server.NewZotTokenHandler`、`biz.RenderStarterPipeline` 执行 GitNexus `impact` 分析，确认所有调用方与测试。
2. [x] 迁移 `zotauth` 至标准分层：`OCITokenSigner` + `OCITokenUsecase`（含 `IssueInternalReadToken`）迁入 `internal/biz/oci_token.go`，Identity `/oauth/token` 换票客户端迁入 `internal/data/identity_token.go`，`/v2/token` HTTP 适配迁入 `internal/service/oci_token.go`；清理 `internal/server/server.go` 中的 `NewZotTokenHandler` 并在 `http.go` 挂载 `service.OCITokenService`；更新 `cmd/keygen/main.go` 改用 `biz.LoadOCITokenSignerFromFiles`；删除 `internal/zotauth/`。
3. [x] 将 `RenderStarterPipeline` 迁至 `internal/assets/tekton/{common,main-push,pr-check}.yaml.tmpl` + `internal/biz/pipeline_starter.go`（标准库 `text/template` `.Delims("[[", "]]")` + 原生 `[[ define ]]` 块复用 + 顶部 `[[/* ... */ -]]` 上游原稿 URL 注释，保留集群共享 Task 名称 `buildkit-oci`），`main-push.yaml.tmpl` 补齐顶层 `pipelineSpec.results`（`IMAGE_URL`、`IMAGE_DIGEST`）；在 `pipeline_test.go` 断言渲染产物可被 `ParseTektonPipelineYAML` 零错误解析、完整保留 PaC `{{ repo_url }}`/`{{ revision }}`/`{{ git_auth_secret }}` 占位符、含结果声明且已剥离顶部维护用 URL 注释。
4. [x] 运行 `just wire`（或 `just service::devops::wire`）并验证重构后全套 `app/devops/...` 单测与 `cmd/keygen` 单测绿灯。

### 阶段验证
```bash
GOWORK=off GOMAXPROCS=4 GOMEMLIMIT=4GiB go test -race -count=1 ./app/devops/...
GOWORK=off GOMAXPROCS=4 GOMEMLIMIT=4GiB golangci-lint run --concurrency=2 ./app/devops/...
```

---

## 阶段 3：CI 产物提取、`OCIRegistry` 客户端与 `ArtifactService` 实现

### 目标文件
- 新增：`app/devops/service/internal/biz/oci_registry.go`、`artifact.go`、`artifact_test.go`
- 新增：`app/devops/service/internal/data/oci_registry.go`、`oci_registry_test.go`、`artifact_repo.go`、`artifact_repo_test.go`
- 新增：`app/devops/service/internal/service/artifact.go`、`artifact_test.go`
- 修改：`app/devops/service/internal/data/pipeline_run_repo.go`、`pipeline_run_detail.go`、`pipeline_run_repo_test.go`、`pipeline_run_detail_test.go`
- 修改：`app/devops/service/internal/server/http.go`、`grpc.go`、`internal/biz/biz.go`、`internal/data/data.go`、`internal/service/service.go`
- 重新生成：`app/devops/service/cmd/server/wire_gen.go`

### 实施步骤
1. [x] 对 `normalizePipelineRun`、`attachPipelineRunDetail`、`PipelineRunRepo` 执行 GitNexus `impact` 分析后，实现 CI 构建产物双级提取：
   - 仅 `SUCCEEDED` 运行允许提取 `IMAGE_DIGEST`（严格校验 `^sha256:[0-9a-f]{64}$`）与 `IMAGE_URL`（忽略 `CACHE_REF` 与 `/buildcache/`）；
   - 一级读 `PipelineRun.Status.Results`，二级在 `GetPipelineRun` 及列表/制品聚合中按单次命名空间 `TaskRunList` 与归档记录兜底提取 `TaskRun.Status.Results`。
2. [x] 实现 `internal/data/oci_registry.go`：
   - 识别目标仓库是否命中内建 Zot（对比 `registry_public_url`），强制前缀 `projectID + "/"` 校验与 `buildcache` 排除；
   - 优先调用集群内 `registry_url + "/v2/_zot/ext/search"`（`RepoListWithNewestImage`、`ImageList`），携带 `IssueInternalReadToken` 签发的 60 秒只读 JWT；
   - 提供标准 OCI Distribution v2（`/v2/<repo>/tags/list` + `/v2/<repo>/manifests/<tag>`）兜底解析与多架构平台/压缩大小归集，以及 Zot 不可达时的 `registry_degraded` 优雅降级。
3. [x] 实现 `internal/biz/artifact.go`、`internal/data/artifact_repo.go`、`internal/service/artifact.go`：
   - `ListArtifactRepos`：合并项目内 `ApplicationList`、Zot 项目仓库汇总与最近成功 `PipelineRun`，按更新时间倒序并支持 `query` 与游标分页；
   - `ListArtifacts`：按不可变 `Digest` 聚合镜像版本与全部关联成功构建（含重跑多构建、外部直推镜像与外部镜像库仅构建记录降级），复用 `servora/crud/slice` 排序与分页；
   - 注册 `ArtifactService` 至 HTTP/gRPC Server 与 Wire。
4. [x] 补充覆盖 Digest 合并、Tag 漂移不改历史、同提交重跑、失败构建不借用、`buildcache` 过滤、跨项目路径拦截、GraphQL/OCI v2 兜底与外部镜像库降级的 Go 单测。

### 阶段验证
```bash
GOWORK=off GOMAXPROCS=4 GOMEMLIMIT=4GiB go test -race -count=1 ./app/devops/...
GOWORK=off GOMAXPROCS=4 GOMEMLIMIT=4GiB golangci-lint run --concurrency=2 ./app/devops/...
```

---

## 阶段 4：Console 双层级制品页、详情联动与文案去 AI 腔

### 目标文件
- 修改：`app/console/web/src/modules/registry.ts`、`registry.test.ts`（项目侧栏新增「制品」、应用侧栏支持条目级 `available` 并新增「持续集成 → 制品」、`⌘K` 命令补充）
- 修改：`app/console/web/src/features/devops/api.ts`、`model.ts`、`model.test.ts`
- 新增：`app/console/web/src/features/devops/components/artifact-list.tsx`（可复用横向表格与复制/展开交互组件）
- 新增：`app/console/web/src/routes/_console/projects/$projectId/devops/artifacts.index.tsx`
- 新增：`app/console/web/src/routes/_console/projects/$projectId/devops/applications.$applicationId.artifacts.tsx`
- 修改：`app/console/web/src/features/devops/components/run-detail.tsx`、`run-history.tsx`
- 修改：`app/console/web/src/routes/_console/projects/$projectId/devops/applications.$applicationId.overview.tsx`、`settings.repositories.tsx`
- 自动更新：`app/console/web/src/routeTree.gen.ts`
- 新增单测：`app/console/web/src/features/devops/components/artifact-list.test.tsx`（如有 Vitest 组件测试配置，或扩展 `model.test.ts` / `registry.test.ts`）

### 实施步骤
1. [x] 对 `getApplicationSections`、`getApplicationTarget`、`applicationModeLabel` 执行 GitNexus `impact` 分析后，升级 `registry.ts` 注册项目级 `/devops/artifacts` 与应用级 `/devops/applications/$applicationId/artifacts`（条目级 `available` 使外部 CI + 内建 Zot 应用同样可见「制品」）。
2. [x] 在 `api.ts` / `model.ts` 增加 `useArtifactRepos`、`useApplicationArtifacts` 及 `formatShortDigest`、`formatBytes`、`buildImagePullRef` 等纯函数与单测；同步清理 `model.ts`（`CI / CD`）、`run-history.tsx`（`提交` / `分支` / `时间`）、`settings.repositories.tsx`（`托管平台`）中的并列式文案。
3. [x] 实现项目级 `artifacts.index.tsx` 与应用级 `applications.$applicationId.artifacts.tsx` 紧凑横向表格页（单一名词表头、关键字筛选、复制 `@sha256:` 与 `:tag` 拉取地址、展开同 Digest 多次构建、跳 Zot 与构建/提交、外部镜像库与降级提示）。
4. [x] 在 `run-detail.tsx` 顶部增加成功构建「产出制品」条（失败构建不沿用旧制品），在 `applications.$applicationId.overview.tsx` 的「最近构建」补充产出制品摘要及「制品列表」入口。

### 阶段验证
```bash
just web::lint
just web::test
just web::build
```

---

## 阶段 5：本地集群端到端验收、规范回写与全量门禁

### 目标文件
- `.trellis/spec/devops/backend.md`（同步移除 `internal/zotauth` 旧描述，补充 `oci_token`、`oci_registry`、`ArtifactService` 与 `//go:embed` 起步模板约定）
- `.trellis/spec/console/frontend.md`（新增项目/应用双层制品视图约定及「禁用『XX与XX』并列式文案」规范）
- `.trellis/spec/console/architecture.md`（如有必要同步项目级制品导航说明）

### 验收步骤
1. [x] 复用现有本地 Tilt 集群（`just dev`，**绝不执行 `just dev-reset` 或清空 PVC**），确认更新后的 `zot-config`（含 `service:devops` 只读策略）与 `devops-service` 均就绪。
2. [x] 真实触发一次构建推送并验证：
   - 应用级「制品」页展示真实 `sha256` Digest、Tags、大小、架构与关联构建；`<project_id>/buildcache/**` 不出现；
   - 移动同一可变 Tag 到新构建后，旧构建关联的 Digest 不变；
   - 触发一次故意失败构建，执行详情与制品列表不沿用旧制品；
   - 项目级「制品」页展示各应用最新制品，点击左栏「流水线」与「制品」均保持在项目侧栏，点击具体行准确进入对应应用；
   - 撤除成员权限或对软删项目调用 `ListArtifactRepos` / `ListArtifacts` 返回 `403`。
3. [x] 运行全量工程门禁与 GitNexus 变更分析：
   ```bash
   just k8s::validate
   just fmt-proto-check
   just lint-proto
   just api-ts-check
   GOWORK=off GOMAXPROCS=4 GOMEMLIMIT=4GiB just gen-check
   GOWORK=off GOMAXPROCS=4 GOMEMLIMIT=4GiB CGO_ENABLED=0 go build ./...
   GOWORK=off GOMAXPROCS=4 GOMEMLIMIT=4GiB go test -race -count=1 ./app/devops/... ./controller/...
   GOWORK=off GOMAXPROCS=4 GOMEMLIMIT=4GiB golangci-lint run --concurrency=2 ./app/devops/... ./controller/...
   just web::lint && just web::test && just web::build
   ```
   并使用 GitNexus `detect_changes({scope: "all"})` 确认变更范围完整无遗漏。

---

## 2026-12-26 本地验收记录

在本地 Tilt Kubernetes 集群（`plateau` 命名空间与现有租户项目）经 Envoy Gateway 完成全链路实测与人工验收，所有令牌与凭据均未落盘：

1. **Zot `v2.1.24` 内部只读策略与实测适配**：
   - `deploy/k8s/devops/zot-values.yaml`、`deploy/k8s/vendor/zot/install.yaml` 与 `deploy/k8s/overlays/prod/kustomization.yaml` 同步配置 `service:devops` 仓库只读策略，保持 `defaultPolicy: []` 与 `anonymousPolicy: []`。
   - 结合集群实时 Zot `v2.1.24` GraphQL Schema 对齐单仓库查询 `ImageList(repo)`、`Platform { Os Arch }` 与 `PushTimestamp` 字段，并为 OCI v2 `/v2/_catalog` 兜底补充 `repository::pull` 作用域；消除“镜像库暂不可达”降级提示，项目级与应用级制品列表实时返回真实镜像摘要、标签、体积与推送时间，自动过滤 `<project_id>/buildcache/**`。
2. **标准 6 层目录重构与起步流水线 `//go:embed` 化**：
   - 删除 `app/devops/service/internal/zotauth/`，将签名与换票逻辑归入 `internal/biz/oci_token.go`、`internal/data/identity_token.go`、`internal/service/oci_token.go`，`cmd/keygen` 统一调用 `biz.LoadOCITokenSignerFromFiles`。
   - 起步流水线迁至 `internal/assets/tekton/{common,main-push,pr-check}.yaml.tmpl` 嵌入渲染，保留 PaC `{{ repo_url }}` / `{{ revision }}` / `{{ git_auth_secret }}` 占位符与顶层 `IMAGE_URL` / `IMAGE_DIGEST` 结果声明，渲染输出自动剥离顶部上游参考 URL 注释。
3. **Console 双层级制品视图、列序与文案打磨**：
   - 项目侧栏统一为「应用 / 流水线 / 制品 / 设置」，应用侧栏新增「持续集成 → 制品」并支持条目级可用性过滤；项目级与应用级表格均采用简短单一核心名词表头，并按「身份归属 → 本体规格 → 来源构建 → 时间 → 操作」统一列序。
   - 执行详情页与概览页为成功构建展示产出制品并直连制品页，失败构建不沿用历史制品。
4. **Envoy Gateway 编码斜杠透传与 Zot 深链直达**：
   - 在 `deploy/k8s/gateway/traffic-policy.yaml` 新增 `ClientTrafficPolicy/plateau-gateway-client-traffic-policy`（`path.escapedSlashesAction: KeepUnchanged`）并纳入 `Tiltfile` 的 `envoy-gateway-routes` 分组，`Accepted=True`。
   - 从项目制品页、应用概览与单标签制品行跳转 `https://registry.plateau.localhost/image/<projectId>%2F<appId>` 及 `/tag/<tag>` 均直接返回 `HTTP/2 200`，不再触发 Envoy `307` 重定向回跳 `/home`，人工验收通过。
