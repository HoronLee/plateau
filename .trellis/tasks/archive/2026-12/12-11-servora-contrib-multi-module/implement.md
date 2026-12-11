# 实施执行计划：阶段一 Servora 核心与多 go.mod 职责化模块拆分及 Bootstrap 重构

## 1. 前置检查（`task.py start` 与编码前必做）

- [ ] 用户已审阅并明确批准最终规划摘要，已运行 `python3 ./.trellis/scripts/task.py start .trellis/tasks/12-11-servora-contrib-multi-module` 将任务状态切换为 `in_progress`。
- [ ] 执行 `trellis-before-dev`，完整读取 `implement.jsonl` 中登记的全部 Servora 与 Plateau 规范文件。
- [ ] 对即将修改的公开符号（如 `NewRuntime`、`LoadBootstrap`、`Scan`、`NewServer`、`NewDialer`、`NewDriver`）先按项目约定执行 GitNexus `impact` 上游影响分析。

---

## 2. 有序实施清单

### Step 1：`../servora` 源 Proto 重组与 `proto/` + `api/go/` 分家

1. 将 `../servora/api/protos/servora/{conf,errors,redact,security,transport}` 迁移至 `../servora/proto/servora/`，删除旧 `api/protos/` 与 `api/gen/go/`。
2. 按 `design.md` §2.1 创建新职责化 Proto（所有配置类型 `.proto` 统一编写中文注释）：
   - `proto/servora/bootstrap/v1/app.proto`（`App`，`section = true`）
   - `proto/servora/obs/v1/observability.proto`（`Observability`，`section = true`）
   - `proto/servora/transport/server/v1/config.proto`（`Server`，`section = true`）
   - `proto/servora/transport/client/v1/config.proto`（`Client`，`section = true`）
   - `proto/servora/infra/db/v1/config.proto`（`Database`，`section = true`）
   - `proto/servora/infra/{k8s,etcd,consul,nacos}/v1/config.proto`（纯净客户端连接配置，`section = true`，Etcd/Consul 包含 `servora.security.tls.v1.TLS`）
   - `proto/servora/config/{etcd,consul,nacos}/v1/config.proto`（组合 `client` 连接配置 + 配置源参数）
   - `proto/servora/registry/{k8s,etcd,consul,nacos}/v1/config.proto`（组合 `client` 连接配置 + 注册发现参数）
3. 将全部 `.proto` 的 `option go_package` 统一更新为 `github.com/Servora-Kit/servora/api/go/servora/...`。
4. 更新 `../servora/buf.yaml`（`path: proto`）、`buf.go.gen.yaml`（`out: api/go`）、`buf.typescript.gen.yaml`（`inputs` 指向 `proto`）、`justfile`（`_gen-go-pb`、`clean`、`gen-check` 指向 `api/go`）与 `prek.toml`（`exclude` 指向 `api/go/**`）。
5. 更新 `cmd/` 下 4 个 `protoc-gen-*` 插件及其 `plugintest` 中对生成包路径 `api/gen/go` 的引用为 `api/go`，执行 `GOWORK=off just gen-fresh` 生成全新 `api/go/` 与 `web/packages/proto-utils/src/gen/`。

### Step 2：`../servora` DI 中立核心根模块重构（废除 `core/`、移除 `google/wire`）

1. 调整 `obs/`、`transport/`、`security/tls/` 对新生成包路径（`api/go/servora/{bootstrap,obs,transport,security}/...`）的 import。
2. 新建根级 `config/` 包（`loader.go`、`scan.go`、`driver.go` + 单元测试）：
   - 实现 `Load(configPath, opts...)`（预读阶段含 `env.NewSource`、显式 `WithRemoteSource` 匹配与未传驱动 Fail-Fast 报错、`Close()` 幂等先停 watcher 再关 source）；
   - 迁入并重构 `Scan(cfg, targets...)` 与 `ConfApplier`。
3. 将 `core/bootstrap` 拍平至根级 `bootstrap/` 并删除 `core/` 目录：
   - 删除 `provider.go`（零 `google/wire` 引用）；
   - 实现扁平化 7 字段 `Runtime`、`WithConfigSource`、`WithRegistry`（含未传驱动 Fail-Fast 报错、`ServiceID` 覆盖策略、LIFO `Close` 首位释放 `registry`）、`rt.NewApp` 自动挂载 `Registrar` 以及 `bootstrap.Scan` 薄转发；
   - 补齐 `bootstrap/` 与 `config/` 完整单元测试（覆盖正常激活、缺段休眠、`enable: false` 休眠、未传 Option Fail-Fast、多驱动冲突报错、LIFO 关闭顺序与错误合并）。

### Step 3：拆分 12 个独立子 `go.mod`（`wire` + 11 个基础设施/治理子模块）并完成 Nacos v2 统一

0. 创建官方可选 DI 桥接子模块 `../servora/wire/`（`module github.com/Servora-Kit/servora/wire`，含 `replace github.com/Servora-Kit/servora => ..`）：
   - `wire/runtime.go` 导出 `ProviderSet`（`wire.FieldsOf(new(*bootstrap.Runtime), "App", "Obs", "Config", "Logger", "Metrics", "Registrar", "Discovery")`）；
   - `wire/runtime_test.go` 用反射断言上述 7 个字段在 `bootstrap.Runtime` 中全部存在且可导出，防止字符串字面量漂移。
1. 废除 `../servora/contrib/` 目录，创建 Layer 1 共享客户端子模块（均含独立 `go.mod` 与 `replace github.com/Servora-Kit/servora => ../..`）：
   - `infra/k8s`：重构客户端构造（支持 `kubeconfig` / InCluster / 默认回退）、`GetCurrentNamespace`、`GetPodName` 及单元测试；
   - `infra/etcd`：封装 `NewClient(*etcdv1.Etcd)`（含 TLS 支持与参数校验）；
   - `infra/consul`：封装 `NewClient(*consulv1.Consul)`（含 TLS 支持与参数校验）；
   - `infra/nacos`：仅依赖 `nacos-sdk-go/v2`，封装共享 `ClientConfig`/`ServerConfig` 映射及 `NewConfigClient`、`NewNamingClient`。
2. 创建 Layer 2 配置中心驱动子模块（`config/{etcd,consul,nacos}/go.mod`，含指向 `../..` 与 `../../infra/<backend>` 的 `replace`）：
   - 各模块实现 `NewSource(cfg)`（返回 `(kconfig.Source, error)`，消除全部 `panic`）与 `Driver() config.SourceDriver`；
   - `config/nacos` 基于 `nacos-sdk-go/v2` 的 `IConfigClient` 实现 `Load`、`Watch`（`ListenConfig` / `CancelListenConfig`）与 `Close`，补齐单元测试。
3. 创建 Layer 2 服务注册与发现合一驱动子模块（`registry/{k8s,etcd,consul,nacos}/go.mod`，含指向 `../..` 与 `../../infra/<backend>` 的 `replace`）：
   - 各模块实现 `New(cfg)`（消除全部 `panic`）与 `Driver() bootstrap.RegistryDriver`；
   - `registry/k8s` 实现 `ServiceID: ctx.Hostname` 与关闭回收钩子，补齐单测。
4. 在 `../servora` 根目录运行 `GOWORK=off go mod tidy`，确认根 `go.mod` 已彻底剥离 `k8s.io/*`、`etcd`、`consul`、`nacos`、`alibabacloud-go/*`、`aliyun/*` 及 `google/wire`。

### Step 4：`../servora` 多模块工程脚本、门禁、CI/Release 与文档更新

1. 编写 `../servora/scripts/gomod.sh` 与 `../servora/scripts/gomod.ps1`，实现拓扑自动发现与 `list`/`tidy`/`dep`/`fmt`/`vet`/`build`/`lint`/`test`/`test-all`/`verify-versions`/`sync-version`/`tag` 子命令。
2. 更新 `../servora/justfile`、`../servora/prek.toml`、`../servora/.github/workflows/ci.yml`、`../servora/.github/workflows/release.yml` 与 `../servora/renovate.json5`。
3. 更新 `../servora/AGENTS.md` 与 `../servora/proto/README.md`（原 `api/protos/README.md`）。
4. 在 `../servora` 执行完整 `GOWORK=off` 门禁验证。

### Step 5：`plateau` 消费侧全仓同步迁移与双仓验证

1. 若本地存在 `/Users/horonlee/projects/go/servora-kit/go.work`，更新加入 `./servora/wire`、`./servora/infra/k8s` 与 `./servora/registry/k8s` 以便本地源码联调。
2. 更新 `plateau` 共享包：
   - `infra/entgo/driver.go` 及测试切换至 `*dbv1.Database`；
   - `transport/client/grpc/dialer.go`、`transport/server/mcp/*`、`infra/{clickhouse,kafka,redis,lro}` 等所有引用 `servora/api/gen/go/...` 的路径切换至 `servora/api/go/...`。
3. 更新 `plateau` 全部 6 个微服务（`identity`、`audit`、`admin`、`resourcemanager`、`cloudrun`、`blog`）与 `identity/cmd/keygen`：
   - `configs/bootstrap.yaml` 迁移为顶层 `database:`、`client:`、`registry.k8s:`；
   - `cmd/server/main.go` 接入 `bootstrap.WithRegistry(k8sreg.Driver())`、按需 `bootstrap.Scan` `Server`/`Database`/`Client`、简化 `newApp`；
   - `internal/server/server.go` 移除 `registry.NewRegistrar` / `NewDiscovery`，`internal/server/{http,grpc,mcp}.go`、`internal/data/data.go`、`internal/biz/*` 切换至新 Proto 类型；
   - `cmd/server/wire.go` 切换至 `svrwire.ProviderSet`（`svrwire "github.com/Servora-Kit/servora/wire"`）并运行 `just wire` 重新生成 `wire_gen.go`；
   - `cmd/server/config_test.go` 与 `app/identity/service/cmd/keygen/main.go` 切换至 `config.Load` + `config.Scan`。
4. 更新 `plateau` 下的 `.trellis/spec/servora/**`、`.trellis/spec/service/backend/**`、`.trellis/spec/plateau/**` 与 `AGENTS.md` 规范文档。

### Step 6：跨文件代码复用巡检、过度防御清理与全量门禁验收

1. **代码质量主动巡检**：
   - 检查 `infra/*`、`config/*`、`registry/*` 及 `plateau` 6 个服务是否存在重复的私有辅助函数（如超时转换、TLS 装配、客户端关闭包装），可复用的统一提炼至对应 `infra/<backend>` 或共享层；
   - 清理无意义的接收者判空、`ctx == nil` 判空、无意义空切片包装等过度防御代码，确认零测试专用私有变量/方法。
2. 运行两仓 GitNexus `detect_changes` 图变更分析与全套 `GOWORK=off` 质量门禁。

---

## 3. 验证命令清单

### `../servora` 验证命令（均在 `../servora` 根目录运行）

```bash
GOWORK=off ./scripts/gomod.sh tidy
GOWORK=off ./scripts/gomod.sh verify-versions
GOWORK=off just gen-check
GOWORK=off ./scripts/gomod.sh build          # 全模块 CGO_ENABLED=0 go build ./...
GOWORK=off just lint                         # web-check + web-typecheck + lint-proto + 全模块 lint-go
GOWORK=off just fmt-proto-check
GOWORK=off just test                         # 全模块 -short -race 单元测试
GOWORK=off just web-test                     # @servora/proto-utils 构建、类型检查与单测
```

### `plateau` 验证命令（在 `plateau` 根目录运行）

```bash
just gen                                     # 重新生成 API、conf、OpenAPI、Wire、Ent
just test                                    # go test -race -count=1 ./...
CGO_ENABLED=0 go build ./...                 # 生产无 CGO 构建校验
just lint                                    # api-ts-check + buf lint + golangci-lint
just fmt-proto-check
# 待 servora 发布新锁版本 Tag 并同步 BSR 后执行独立门禁终验：
GOWORK=off go mod tidy
GOWORK=off just gen-check
GOWORK=off CGO_ENABLED=0 go build ./...
GOWORK=off just lint
GOWORK=off just test
```

---

## 4. 高风险文件与检查点

| 风险位置 | 潜在风险 | 缓解与回滚检查点 |
| --- | --- | --- |
| `../servora/cmd/protoc-gen-servora-conf` 及 `plugintest` | 硬编码了旧 `servora/conf/v1` Go import 路径 `api/gen/go/...`，路径未同步会导致 `just gen-fresh` 失败 | 在 Step 1 优先修改 `cmd/` 内路径常量并单独跑通 `GOWORK=off go test ./cmd/...` 后再运行 `just gen-fresh` |
| `../servora/config/nacos`（v2 SDK 重写） | `ListenConfig` 回调线程安全与 `Close()` 时 `CancelListenConfig` 顺序不当可能引发 channel panic 或泄漏 | 使用带缓冲信号 channel + `context.CancelFunc` 控制 watcher 退出，绝不向已关闭 channel 发送，编写并发单测 `-race` 验证 |
| `../servora/scripts/gomod.{sh,ps1}` 拓扑顺序 | Layer 2 子模块在 `tidy` 时若早于 Layer 1 执行，可能因缺少 `go.sum` 条目告警 | 脚本固定按 `Layer 0 (.) -> Layer 1 (wire, infra/*) -> Layer 2 (其余子模块)` 顺序遍历 |
| `plateau` BSR 依赖与 `GOWORK=off` 门禁衔接 | `plateau` 的 `buf.lock` 引用 BSR 上的 `buf.build/servora/servora`，在 `servora` 推送新 Proto 至 BSR 前，`plateau` 执行 `buf generate` 看到的仍是旧 BSR schema | 本地开发期可通过 `buf generate` 本地 input 或先验证 `servora` 全绿并推送 `main`/tag 更新 BSR，再在 `plateau` 执行 `buf dep update` 与 `GOWORK=off just gen-check` |
