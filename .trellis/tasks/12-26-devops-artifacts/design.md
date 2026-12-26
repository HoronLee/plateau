# D4 制品关联技术设计

[D4 PRD](prd.md) · [实施计划](implement.md) · [DevOps 架构规范](../../spec/devops/architecture.md) · [DevOps 后端规范](../../spec/devops/backend.md) · [Console 架构规范](../../spec/console/architecture.md) · [Console 前端规范](../../spec/console/frontend.md)

## 1. 架构总览与分层重构

`app/devops/service` 继续保持纯无状态架构（零自建 PostgreSQL 表），在 `D4` 中完成 `internal/zotauth` 清理并引入只读 `ArtifactService`：

```mermaid
flowchart LR
  Console["Console Web\n(项目级制品 / 应用级制品 / 执行详情 / 概览)"] -->|"GET /v1/devops/.../artifactRepos & /artifacts"| DevOps["app/devops/service\n(:20060/:20061)"]
  RegistryClients["buildctl / kubelet / docker"] -->|"GET /v2/token (Basic)"| Gateway["Envoy Gateway\nregistry-route"] --> DevOps
  DevOps -->|"OpenFGA can_view_devops / can_manage_devops"| OpenFGA["OpenFGA"]
  DevOps -->|"sa_* client_credentials\ninternal/data/identity_token.go"| Identity["Identity /oauth/token"]
  DevOps -->|"内部只读 JWT (sub=service:devops)\ninternal/data/oci_registry.go"| Zot["Zot (集群内 :5000)\n/v2/_zot/ext/search + OCI v2"]
  DevOps -->|"Application / PipelineRun / TaskRun"| K8s["K8s API (pcp-* NS)"]
  DevOps -->|"归档 PipelineRun / TaskRun"| Results["Tekton Results API"]
```

### 1.1 删除 `internal/zotauth/` 后的目录归属

删除 `app/devops/service/internal/zotauth/` 全部文件，不新增任何外部包，严格回归标准 6 目录：

| 层次与文件 | 职责 | 说明 |
| --- | --- | --- |
| `internal/conf/devops.proto` | 私有运行时配置 | 新增字段 `13`：`optional string registry_url`（默认 `http://zot.plateau.svc.cluster.local:5000`，使用中文注释），与 `forgejo_internal_url` 对称 |
| `internal/biz/oci_token.go` | 签名器 + 换票领域用例 | `OCITokenSigner`（`NewOCITokenSignerFromPEM`、`LoadOCITokenSignerFromFiles`、`Issue`、`IssueInternalReadToken`）、`AccessEntry`、`Claims`、`IdentityTokenExchanger` 接口及 `OCITokenUsecase`（`ExchangeBearerToken`）。`cmd/keygen/main.go` 改为直接调用 `biz.LoadOCITokenSignerFromFiles` |
| `internal/data/identity_token.go` | Identity 出站客户端 | 实现 `biz.IdentityTokenExchanger`，通过 `loopback.NewHTTPClient(5 * time.Second)` 调用 `identity_internal_url + "/oauth/token"` 换取 `sa_*` 令牌 |
| `internal/service/oci_token.go` | HTTP 入站协议适配 | `OCITokenService` 实现 `http.Handler`（`ServeHTTP`）：校验 `GET`、解析 `BasicAuth` 与 `scope` 参数、输出 OCI JSON 与 `WWW-Authenticate` 响应头，注册于 `internal/service/service.go` |
| `internal/server/server.go` 与 `http.go` | 纯传输层装配 | `server.go` 删除 `NewZotTokenHandler` 恢复纯 `ProviderSet`；`http.go` 注入 `*service.OCITokenService` 并在 `WithServices` 中保留一行 `s.Handle("/v2/token", audit.HTTPHandler(...)(ociTokenSvc))` |
| `internal/biz/oci_registry.go` | 镜像库查询接口与领域模型 | 定义 `OCIRegistry` 接口、`RegistryRepoSummary`、`RegistryImage`、仓库地址规范化与 `<project_id>/buildcache/**` 过滤纯函数 |
| `internal/data/oci_registry.go` | 镜像库出站客户端实现 | 识别内建 Zot 主机并路由至 `registry_url`，优先走 Zot GraphQL `/v2/_zot/ext/search`，保留标准 OCI Distribution v2 兜底与未来外部 Docker Hub / Harbor / GHCR 扩展结构 |
| `internal/assets/assets.go` 与 `internal/assets/tekton/*.yaml.tmpl` | 起步流水线静态嵌入模板 | 对齐 `app/identity/service/internal/assets/assets.go` 惯例，统一导出 `TektonFS`（`common.yaml.tmpl`、`main-push.yaml.tmpl`、`pr-check.yaml.tmpl`），保持 `internal/biz/` 为纯 Go 代码 |
| `internal/biz/pipeline_starter.go` | 起步流水线模板渲染器 | 约 25 行标准库 `text/template`（`.Delims("[[", "]]")` + `ParseFS` + `ExecuteTemplate`）替代 `pipeline.go` 中的 `fmt.Sprintf` 拼接，不做多余的自定义组装引擎 |

---

## 2. Zot 集群内只读策略与安全隔离

### 2.1 `zot-values.yaml` 静态最小权限读策略

查看 `deploy/k8s/devops/zot-values.yaml` 与生成的 `deploy/k8s/vendor/zot/install.yaml`，当前 `http.accessControl.repositories["**"]` 中 `defaultPolicy` 与 `anonymousPolicy` 均为空数组。为使 `devops-service` 能在集群内读取项目仓库索引（`RepoListWithNewestImage` 与 `ImageList`）且绝不获得写/删权限，在 `repositories["**"]` 新增一条静态只读策略：

```json
"accessControl": {
  "adminPolicy": {
    "users": ["admin", "admin@plateau.local"],
    "actions": ["read", "create", "update", "delete"]
  },
  "repositories": {
    "**": {
      "policies": [
        {
          "users": ["service:devops"],
          "actions": ["read"]
        }
      ],
      "defaultPolicy": [],
      "anonymousPolicy": []
    }
  }
}
```

**安全不变量**：
1. 外部入站端点 `GET /v2/token` 仅允许签发 `"user:" + actor.ID` 或 `"service_account:" + actor.ID` 两种 `sub`，任何外部调用方在协议层均无法获得 `sub: "service:devops"` 令牌。
2. 签发私钥 `zot-token.key` 仅挂载在 `devops-service` Pod 内；内部只读票据通过 `IssueInternalReadToken(access)` 签发（有效期 `60s`，仅附带 `pull` 动作）。
3. `devops-service` 在入口处先经 OpenFGA 校验 `project#can_view_devops`，并在 Go 层严格限定所有查询与返回结果必须满足 `strings.HasPrefix(repoName, projectID+"/")` 且不为 `<project_id>/buildcache` 或 `<project_id>/buildcache/...`。
4. `deploy/k8s/overlays/prod/kustomization.yaml` 中的 `ConfigMap/zot-config` 生产覆写保持同等的 `service:devops` 只读策略。
5. **Envoy Gateway 编码斜杠透传（`ClientTrafficPolicy`）**：Zot Web UI 使用 `/image/<project>%2F<app>` 与 `/image/<project>%2F<app>/tag/<tag>` 单段编码路径参数；Envoy Gateway 默认的 `escapedSlashesAction: UnescapeAndRedirect` 会返回 `HTTP 307` 将 `%2F` 解码为 `/`，导致 Zot SPA 路由失配并回跳 `/home`。在 `deploy/k8s/gateway/traffic-policy.yaml` 为 `Gateway/plateau-gateway`（`sectionName: https`）增加 `ClientTrafficPolicy/plateau-gateway-client-traffic-policy` 设置 `path.escapedSlashesAction: KeepUnchanged`（同步在 `Tiltfile` 归入 `envoy-gateway-routes`），确保从 Console 深链跳转与在 Zot 页内直接刷新均原样保留 `%2F`。

### 2.2 Zot 查询策略与标准 OCI v2 兜底

在 `internal/data/oci_registry.go` 中实现：
1. **单仓库镜像列表（`ListRepoImages(ctx, projectID, repoPath)`）**：
   - 先校验 `repoPath` 归属内建 Zot 且匹配 `projectID + "/"` 前缀（非 `buildcache`）；
   - 向 `registry_url + "/v2/_zot/ext/search"` 发起 GraphQL `ImageList(repo: $repo)` 查询，一次性取回该仓库所有标签对应的 `Tag`、`Digest`、`Size`、`LastUpdated` 与 `Manifests { Digest Size LastUpdated Platform { Os Arch } }`；
   - 按顶层不可变 `Digest` 合并多个指向同一镜像的 `Tag`（保留有序去重 `Tags` 列表，合并多架构 `Platform` 如 `linux/amd64, linux/arm64`，取最新 `LastUpdated`）；
   - 当 GraphQL 扩展不可用或未开启时，自动回退至标准 OCI Distribution v2（`GET /v2/<repo>/tags/list` + 并发受限的 `GET /v2/<repo>/manifests/<tag>`，读取 `Docker-Content-Digest`、`manifests[]/layers[]` 体积与 `platform`），该兜底路径亦为未来接入 Docker Hub / Harbor / GHCR 的复用基础。
2. **项目级仓库总览（`ListProjectRepos(ctx, projectID)`）**：
   - 向 `/v2/_zot/ext/search` 发起 `RepoListWithNewestImage` 查询，在 Go 侧严格按 `projectID + "/"` 前缀过滤并剔除 `buildcache`；
   - 对未开启 search 扩展的场景，回退 `GET /v2/_catalog` 过滤前缀后按已知仓库取最新镜像。
3. **优雅降级**：若 Zot 临时不可达（超时或 5xx），返回 `degraded=true` 供上层保留基于平台 CI `PipelineRun` 记录提取的镜像摘要，并在响应中置 `registry_degraded = true` 向前端提示，而非在仅有构建记录时直接白屏报错。

---

## 3. 公开 Proto 契约

### 3.1 `proto/plateau/devops/v1/pipeline_run.proto` 扩展

在 `PipelineRun` 消息末尾追加两个 `OUTPUT_ONLY` 字段：

```proto
  string image_url = 27 [(google.api.field_behavior) = OUTPUT_ONLY];
  string image_digest = 28 [(google.api.field_behavior) = OUTPUT_ONLY];
```

### 3.2 新增 `proto/plateau/devops/v1/artifact.proto`

遵循 AIP-191 单包多 service（`plateau.devops.v1`）与 OpenFGA 项目级 `can_view_devops` 鉴权规范：

```proto
syntax = "proto3";

package plateau.devops.v1;

service ArtifactService {
  option (servora.security.authn.v1.service_default) = {mode: AUTHN_MODE_REQUIRED};
  option (servora.security.audit.v1.service_default) = {mode: AUDIT_MODE_DISABLED};

  // ListArtifactRepos 列举项目下各应用及内建镜像仓库的最新制品摘要。
  rpc ListArtifactRepos(ListArtifactReposRequest) returns (ListArtifactReposResponse) {
    option (google.api.http) = {get: "/v1/devops/{parent=projects/*}/artifactRepos"};
    option (google.api.method_signature) = "parent";
    option (servora.security.authz.v1.rule) = {
      mode: AUTHZ_MODE_REQUIRED
      action: "can_view_devops"
      resource_type: "project"
      resource_name: {
        field: "parent"
        pattern: "projects/{project}"
      }
    };
  }

  // ListArtifacts 按不可变 Digest 聚合返回单个应用的制品版本及关联构建。
  rpc ListArtifacts(ListArtifactsRequest) returns (ListArtifactsResponse) {
    option (google.api.http) = {get: "/v1/devops/{parent=projects/*/applications/*}/artifacts"};
    option (google.api.method_signature) = "parent";
    option (servora.security.authz.v1.rule) = {
      mode: AUTHZ_MODE_REQUIRED
      action: "can_view_devops"
      resource_type: "project"
      resource_name: {
        field: "parent"
        pattern: "projects/{project}/applications/{application}"
        variable: "project"
      }
    };
  }
}
```

核心消息结构：
- `ArtifactErrorReason`：`NOT_FOUND` (404)、`APPLICATION_NOT_FOUND` (404)、`INVALID_ARGUMENT` (400)、`CLUSTER_UNAVAILABLE` (503)、`REGISTRY_UNAVAILABLE` (503)。
- `ArtifactBuildRun`（单条产出该摘要的成功 CI 运行摘要）：
  - `string pipeline_run_uid = 1;`
  - `string k8s_name = 2;`
  - `string pipeline_name = 3;`
  - `string target_branch = 4;`
  - `string commit_sha = 5;`
  - `string commit_title = 6;`
  - `string commit_url = 7;`
  - `string actor = 8;`
  - `string build_tag = 9;`（构建当次推送的标签，保留历史上下文）
  - `google.protobuf.Timestamp complete_time = 10;`
  - `int64 duration_ms = 11;`
  - `PipelineRunStorageSource storage_source = 12;`
- `Artifact`（`devops.plateau.dev/Artifact`，`pattern: "projects/{project}/applications/{application}/artifacts/{artifact}"`）：
  - `string name = 1 [(google.api.field_behavior) = IDENTIFIER];`
  - `string digest = 2 [(google.api.field_behavior) = OUTPUT_ONLY];`（不可变 `sha256:...`）
  - `string repo = 3 [(google.api.field_behavior) = OUTPUT_ONLY];`（完整镜像仓库路径，不含 tag/digest）
  - `repeated string tags = 4 [(google.api.field_behavior) = OUTPUT_ONLY];`（当前在镜像库挂载的标签，按语义版本/时间优先排序）
  - `string platform = 5 [(google.api.field_behavior) = OUTPUT_ONLY];`（如 `linux/amd64` 或 `linux/amd64, linux/arm64`）
  - `int64 size_bytes = 6 [(google.api.field_behavior) = OUTPUT_ONLY];`
  - `bool in_registry = 7 [(google.api.field_behavior) = OUTPUT_ONLY];`（是否在镜像库实存；外部库或已清理镜像为 `false`）
  - `google.protobuf.Timestamp push_time = 8 [(google.api.field_behavior) = OUTPUT_ONLY];`
  - `repeated ArtifactBuildRun runs = 9 [(google.api.field_behavior) = OUTPUT_ONLY];`
- `ArtifactRepoSummary`（项目级单仓库汇总）：
  - `string repo = 1;`（完整仓库地址，如 `registry.plateau.localhost/<project>/hello-app`）
  - `string repo_path = 2;`（项目内短路径，如 `hello-app`）
  - `string application_id = 3;`（未关联应用时为空）
  - `string application_display_name = 4;`
  - `bool registry_external = 5;`
  - `string registry_web_url = 6;`
  - `int32 artifact_count = 7;`（内建仓库的独立 Digest 数量；外部库按记录去重统计）
  - `Artifact latest_artifact = 8;`（该仓库最新制品，含其最新关联构建）
- 分页与筛选：
  - `ListArtifactReposRequest`：`parent`、`query`（关键字过滤仓库名/应用名/标签/摘要/提交）、`page_size`、`page_token`。
  - `ListArtifactsRequest`：`parent`、`query`（关键字过滤标签/摘要/分支/流水线/提交）、`page_size`、`page_token`、`filter`、`order_by`（复用 `servora/crud/slice` 执行确定性排序与游标分页，默认按 `push_time desc`）。

---

## 4. CI 构建产物双级提取与 Digest 聚合规则

### 4.1 产物提取不变量

1. **状态门禁**：仅当 `PipelineRun.state == PIPELINE_RUN_STATE_SUCCEEDED` 时提取制品；`RUNNING`、`QUEUED`、`FAILED`、`CANCELLED`、`TIMED_OUT` 一律返回空 `image_digest` 与 `image_url`，绝不回溯借用上次成功构建。
2. **格式与缓存过滤**：
   - 识别结果键 `IMAGE_DIGEST`（不区分大小写兼容，去除首尾空白/换行）并强制匹配 `^sha256:[0-9a-f]{64}$`；
   - 识别结果键 `IMAGE_URL`（拆分出规范化 `repo` 与当次 `build_tag`），显式忽略 `CACHE_REF` 以及路径命中 `/buildcache/` 的镜像引用。
3. **双级兜底查询（不漏掉未声明顶层 `results` 的旧流水线）**：
   - **一级（O(1) 零额外请求）**：从 `PipelineRun.Status.Results` 直接提取（实时与归档 `PipelineRun` 均适用）；
   - **二级（自动兜底）**：
     - 在 `GetPipelineRun` 中已经加载了全部 `TaskRun`，若顶层结果为空则直接遍历成功 `TaskRun.Status.Results` 提取；
     - 在 `ListPipelineRuns` 与 `ArtifactService` 中，对命名空间内存在成功且缺少顶层结果的活跃 `PipelineRun`，执行**单次**命名空间 `TaskRunList` 批量补齐（零 N+1）；对归档且缺少顶层结果的最近若干条成功运行（如上限最近 20 条），按需读取 `ListResultRecords` 提取 `TaskRun.Status.Results`。

### 4.2 应用级 Digest 聚合规则

1. 解析应用 `artifact.repo`（若未显式填写但有源码，则按内建规则派生 `<registry_host>/<project_id>/<app_id>`，并与构建结果中实际 `repo` 核对）。
2. 判断是否归属内建 Zot：
   - **内建 Zot**：拉取 Zot 中该仓库的全部真实镜像（按 `Digest` 建表，`in_registry=true`），再遍历该应用的全部成功 `PipelineRun`（过滤出有合法 `image_digest` 且仓库匹配本应用的运行），按 `Digest` 合并：
     - 同一 `Digest` 关联多条成功运行（如同提交重跑）时，全部归集到 `runs[]` 并按 `complete_time desc` 排序；
     - Zot 中存在但无平台构建记录的 `Digest`（如外部 `docker push`），`runs` 为空数组，正常展示；
     - 历史构建产出过但已在 Zot 被手工清理的 `Digest`，如实保留构建关联并标记 `in_registry=false`、`tags` 保留构建时的 `build_tag`（由 UI 明确区分“已清理 / 仅构建记录”或仅对存在镜像展示操作）。
   - **外部镜像库**：不请求外部未知仓库，`registry_external=true`，直接以该应用的成功 CI 构建记录按 `Digest` 聚合生成列表（`in_registry=false`，`size_bytes=0`）。

### 4.3 起步流水线 `//go:embed` 模板与上游原稿标注

参考 `app/identity/service/internal/assets/assets.go` 的 `MailFS` 惯例，在 `app/devops/service/internal/assets/assets.go` 中追加 `//go:embed tekton/*.yaml.tmpl` 导出 `var TektonFS embed.FS`，目录仅保留 3 个精简文件：

```text
app/devops/service/internal/assets/tekton/
├── common.yaml.tmpl      # 使用 [[ define ]] 抽离跨流水线复用块：task-git-clone、task-verify-source、task-buildkit-oci 及各 workspace-*
├── main-push.yaml.tmpl   # 主分支 push 触发头 + 引用 task-git-clone 与 task-buildkit-oci + 顶层 pipelineSpec.results
└── pr-check.yaml.tmpl    # PR 触发头 + 引用 task-git-clone 与 task-verify-source（不挂载镜像推送凭据）
```

设计要点：
1. **触发场景与构建块解耦，构建与推送在单步内保持原子**：Daemonless BuildKit 在短命 Pod 内必须通过 `buildctl build --output type=image,...,push=true` 同一步构建并推送，因此集群共享 Task 保留精确工具名 `buildkit-oci`（流水线 DAG 节点名为 `build-and-push`）；而在模板层通过原生 `[[ define "task-buildkit-oci" ]]` 把构建任务块与 `main-push` 触发外壳拆开，后续新增 `tag-release.yaml.tmpl` 等触发模板时可直接复用构建块，且 Go 侧无需写任何自定义 DAG 组装器。
2. **自定义分隔符 `.Delims("[[", "]]")`**：避免与 PaC 原生动态变量 `{{ repo_url }}`、`{{ revision }}`、`{{ git_auth_secret }}` 冲突，模板中直接原样书写 PaC 占位符，无需转义。
3. **文件顶部标注上游原稿与文档 URL（输出自动剥离）**：每个 `.yaml.tmpl` 顶部第 1 行用 `[[/* ... */ -]]` 块注释注明与当前集群版本（Tekton Pipelines `v1.6.10`、Pipelines-as-Code `v0.55.0`、`git-clone` `v1.7.1`）对齐的上游链接，便于后续升级语法核对，渲染输出给开发者仓库的 YAML 自动剥离维护注释：
   ```yaml
   [[/*
   Upstream syntax references (Tekton Pipelines v1.6.10, Pipelines-as-Code v0.55.0):
   - PaC PipelineRun authoring & dynamic variables ({{ repo_url }}, {{ revision }}, {{ git_auth_secret }}):
     https://pipelinesascode.com/docs/guides/creating-pipelines/
     https://github.com/tektoncd/pipelines-as-code/tree/v0.55.0/docs/content/docs/guides
   - PaC event / branch / path matching annotations:
     https://pipelinesascode.com/docs/guides/event-matching/
   - Tekton PipelineRun & pipelineSpec.results:
     https://tekton.dev/docs/pipelines/pipelineruns/
     https://tekton.dev/docs/pipelines/pipelines/#emitting-results-from-a-pipeline
   - Tekton cluster resolver & shared task contracts:
     https://tekton.dev/docs/pipelines/cluster-resolver/
     https://raw.githubusercontent.com/tektoncd-catalog/git-clone/v1.7.1/task/git-clone/git-clone.yaml
     deploy/k8s/devops/tekton-tasks/buildkit-oci.yaml
   */ -]]
   ```
4. **主分支模板导出顶层 `pipelineSpec.results`**：`main-push.yaml.tmpl` 显式声明：
   ```yaml
   results:
     - name: IMAGE_URL
       description: 推送成功的镜像引用
       value: $(tasks.build-and-push.results.IMAGE_URL)
     - name: IMAGE_DIGEST
       description: 推送成功的不可变镜像摘要
       value: $(tasks.build-and-push.results.IMAGE_DIGEST)
   ```
5. **极简渲染器（`app/devops/service/internal/biz/pipeline_starter.go`）**：使用 `template.Must(template.New("tekton").Delims("[[", "]]").ParseFS(assets.TektonFS, "tekton/*.yaml.tmpl"))` 预解析，按预设选择执行 `main-push.yaml.tmpl` 或 `pr-check.yaml.tmpl`，替换原 `pipeline.go` 中约 200 行 `fmt.Sprintf`。

---

## 5. Console 双层级路由、导航注册表与文案规范

### 5.1 导航注册表（`app/console/web/src/modules/registry.ts`）

- **项目级 DevOps 侧栏**：
  - `应用`（`/projects/$projectId/devops/applications`）
  - `流水线`（`/projects/$projectId/devops/runs`）
  - `制品`（`/projects/$projectId/devops/artifacts`，**D4 新增**）
  - 底部 `设置`（`/projects/$projectId/devops/settings/repositories`）
  - **两层交互一致性**：点击项目左栏任一菜单均保持在项目侧栏；只有点击表格中具体某一行（应用、流水线执行记录或制品仓库）才进入对应应用侧栏。
- **应用级侧栏**：
  - 支持条目级 `available?: (app: Application) => boolean` 过滤（空分组自动隐藏）：
  - `持续集成` 分组：
    - `流水线`（`/projects/$projectId/devops/applications/$applicationId/pipelines`，`available: (app) => Boolean(app.source?.connRef)`）
    - `制品`（`/projects/$projectId/devops/applications/$applicationId/artifacts`，**D4 新增**，`available: (app) => Boolean(app.artifact?.repo || app.source?.connRef)`）
- 同步更新 `getNavigationCommands`（`⌘K` 快捷跳转增加 `DevOps · 制品`）与 `registry.test.ts`。

### 5.2 前端新增路由与组件

- 路由文件：
  - `app/console/web/src/routes/_console/projects/$projectId/devops/artifacts.index.tsx`（项目级制品页，横向表格列：`应用` | `最新版本` | `大小` | `最近构建` | `推送时间` | 右侧操作）
  - `app/console/web/src/routes/_console/projects/$projectId/devops/applications.$applicationId.artifacts.tsx`（应用级制品页，横向表格列：`版本` | `架构` | `大小` | `构建` | `推送时间` | 右侧操作；支持展开同 `Digest` 多次构建、点击 Tag 复制标签地址、主按钮复制 `@sha256:...` 不可变拉取地址、外部镜像库提示、Zot 原生外链）
- 业务模块：
  - `app/console/web/src/features/devops/api.ts`：新增 `useArtifactRepos`、`useApplicationArtifacts` hooks。
  - `app/console/web/src/features/devops/model.ts`：新增 `formatShortDigest`、`formatBytes`、`buildImagePullRef` 等纯函数及单测（`model.test.ts`）。
  - `app/console/web/src/features/devops/components/run-detail.tsx`：在页头下方对 `state === SUCCEEDED && Boolean(run.imageDigest)` 渲染简洁「产出制品」条（短 Digest + 复制完整 `@sha256:` 拉取地址 + 跳转对应应用制品页）；失败构建不显示旧制品。
  - `app/console/web/src/routes/_console/projects/$projectId/devops/applications.$applicationId.overview.tsx`：在「最近构建」卡片内对成功构建补充「产出制品」行，并在「镜像仓库」区增加「制品列表」站内链接。

### 5.3 文案去 AI 腔清理清单

| 文件 | 旧文案 | 新文案 |
| --- | --- | --- |
| `features/devops/components/run-history.tsx` | `提交与流水线`、`分支与事件`、`时间与耗时` | `提交`、`分支`、`时间` |
| `routes/.../devops/settings.repositories.tsx` | `托管平台与凭据` | `托管平台` |
| `features/devops/model.ts` | `构建与部署` | `CI / CD` |
| `.trellis/spec/console/frontend.md` | 新增文案约束 | 禁止表头、导航、分组、按钮与提示使用「XX与XX」/ `"A and B"` 并列文案，统一使用简短单一核心名词 |
