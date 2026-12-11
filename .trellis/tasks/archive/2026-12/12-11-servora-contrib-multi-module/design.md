# 技术设计：阶段一 Servora 核心与多 go.mod 职责化模块拆分及 Bootstrap 重构

## 1. 架构与模块职责划分

### 1.1 目标仓库目录与多 `go.mod` 拓扑（`../servora`）

废除 `contrib/` 与 `core/` 中间层，所有模块直接在框架根目录按职责平铺。全仓由 **1 个纯净核心根 `go.mod` + 12 个独立子 `go.mod`**（1 个官方可选 `wire` 桥接子模块 + 11 个按职责×后端隔离的治理/基础设施子模块）构成：

```text
servora/
├── go.mod                              # 根模块: github.com/Servora-Kit/servora（零重型治理 SDK、零 google/wire）
├── buf.yaml                            # path: proto -> buf.build/servora/servora
├── buf.go.gen.yaml                     # 输出至 api/go
├── buf.typescript.gen.yaml             # 输出至 web/packages/proto-utils/src/gen
├── scripts/
│   ├── gomod.sh                        # Unix 多模块拓扑遍历与锁版本维护脚本
│   └── gomod.ps1                       # Windows PowerShell 对偶脚本
├── proto/servora/                      # 全部公开源 Proto（配置类型 Proto 统一中文注释）
│   ├── bootstrap/v1/app.proto          # App (section = true)
│   ├── obs/v1/observability.proto      # Observability (section = true)
│   ├── conf/v1/annotations.proto       # 配置 section/field 扩展注解
│   ├── errors/v1/annotations.proto     # 错误码扩展注解
│   ├── redact/v3/redact.proto          # 日志脱敏注解
│   ├── security/tls/v1/config.proto    # TLS 配置
│   ├── transport/
│   │   ├── server/v1/config.proto      # Server (section = true: HTTP / GRPC / Listen / Advertise)
│   │   ├── client/v1/config.proto      # Client (section = true: Service / Endpoint)
│   │   └── http/{apidocs,cors}/v1/config.proto
│   ├── infra/
│   │   ├── db/v1/config.proto          # Database (section = true: driver / source / 连接池可选参数)
│   │   ├── k8s/v1/config.proto         # Kubernetes 客户端配置 (section = true)
│   │   ├── etcd/v1/config.proto        # Etcd 客户端配置 (section = true, 含 TLS)
│   │   ├── consul/v1/config.proto      # Consul 客户端配置 (section = true, 含 TLS)
│   │   └── nacos/v1/config.proto       # Nacos v2 客户端配置 (section = true)
│   ├── config/
│   │   ├── etcd/v1/config.proto        # Source (组合 infra.etcd.v1.Etcd + key/prefix)
│   │   ├── consul/v1/config.proto      # Source (组合 infra.consul.v1.Consul + key)
│   │   └── nacos/v1/config.proto       # Source (组合 infra.nacos.v1.Nacos + group/data_id/format)
│   └── registry/
│       ├── k8s/v1/config.proto         # Registry (enable + 可选 infra.k8s.v1.Kubernetes)
│       ├── etcd/v1/config.proto        # Registry (组合 infra.etcd.v1.Etcd + namespace/ttl/max_retry)
│       ├── consul/v1/config.proto      # Registry (组合 infra.consul.v1.Consul + health_check/tags)
│       └── nacos/v1/config.proto       # Registry (组合 infra.nacos.v1.Nacos + group/cluster/weight)
├── api/go/servora/...                  # Go Proto 生成产物（属根 go.mod，纯数据结构零 SDK 依赖）
├── config/                             # 根包（属根 go.mod）：Load、Scan、SourceDriver 显式 Option 契约
│   ├── loader.go
│   ├── scan.go
│   ├── driver.go
│   ├── etcd/go.mod                     # 子模块: .../servora/config/etcd   (依赖根模块 + infra/etcd)
│   ├── consul/go.mod                   # 子模块: .../servora/config/consul (依赖根模块 + infra/consul)
│   └── nacos/go.mod                    # 子模块: .../servora/config/nacos  (依赖根模块 + infra/nacos, 纯 v2 SDK)
├── registry/                           # 无根包全局表；按后端拆分子模块（Registrar + Discovery 合一）
│   ├── k8s/go.mod                      # 子模块: .../servora/registry/k8s    (依赖根模块 + infra/k8s + kratos k8s registry)
│   ├── etcd/go.mod                     # 子模块: .../servora/registry/etcd   (依赖根模块 + infra/etcd)
│   ├── consul/go.mod                   # 子模块: .../servora/registry/consul (依赖根模块 + infra/consul + kratos consul registry)
│   └── nacos/go.mod                    # 子模块: .../servora/registry/nacos  (依赖根模块 + infra/nacos + kratos nacos registry)
├── infra/                              # 底层共享客户端封装层（按后端设独立子 go.mod）
│   ├── k8s/go.mod                      # 子模块: .../servora/infra/k8s    (k8s.io/client-go)
│   ├── etcd/go.mod                     # 子模块: .../servora/infra/etcd   (go.etcd.io/etcd/client/v3)
│   ├── consul/go.mod                   # 子模块: .../servora/infra/consul (github.com/hashicorp/consul/api)
│   └── nacos/go.mod                    # 子模块: .../servora/infra/nacos  (github.com/nacos-group/nacos-sdk-go/v2)
├── bootstrap/                          # 属根 go.mod：DI 中立扁平化 Runtime、显式 Option 与 LIFO 生命周期
├── wire/                               # 独立子模块: .../servora/wire（仅依赖根模块 + google/wire，导出 Runtime ProviderSet）
│   ├── go.mod
│   ├── runtime.go
│   └── runtime_test.go
├── transport/                          # 属根 go.mod：HTTP/gRPC Server & Client Dialer
├── obs/                                # 属根 go.mod：logger / tracing / metrics
├── security/tls/                       # 属根 go.mod：TLS 构造器
├── cmd/protoc-gen-*/                   # 属根 go.mod：4 个代码生成插件（tool 块管理）
└── web/packages/proto-utils/           # @servora/proto-utils 前端共享包
```

### 1.2 三层模块依赖有向无环图（DAG）

```mermaid
flowchart TD
    Root["Layer 0: 根模块 github.com/Servora-Kit/servora<br/>(api/go, config, bootstrap, transport, obs, security/tls, cmd)"]
    WireMod["Layer 1: wire (可选 Google Wire 桥接)"] --> Root
    InfraK8s["Layer 1: infra/k8s"] --> Root
    InfraEtcd["Layer 1: infra/etcd"] --> Root
    InfraConsul["Layer 1: infra/consul"] --> Root
    InfraNacos["Layer 1: infra/nacos (v2 SDK only)"] --> Root

    CfgEtcd["Layer 2: config/etcd"] --> InfraEtcd
    CfgEtcd --> Root
    CfgConsul["Layer 2: config/consul"] --> InfraConsul
    CfgConsul --> Root
    CfgNacos["Layer 2: config/nacos"] --> InfraNacos
    CfgNacos --> Root

    RegK8s["Layer 2: registry/k8s"] --> InfraK8s
    RegK8s --> Root
    RegEtcd["Layer 2: registry/etcd"] --> InfraEtcd
    RegEtcd --> Root
    RegConsul["Layer 2: registry/consul"] --> InfraConsul
    RegConsul --> Root
    RegNacos["Layer 2: registry/nacos"] --> InfraNacos
    RegNacos --> Root
```

- **同仓本地 `replace` 规范**：
  - Layer 1（`wire/go.mod`、`infra/<backend>/go.mod`）：分别声明 `replace github.com/Servora-Kit/servora => ..` 与 `replace github.com/Servora-Kit/servora => ../..`
  - Layer 2（`config/<backend>/go.mod`、`registry/<backend>/go.mod`）：同时声明 `replace github.com/Servora-Kit/servora => ../..` 与 `replace github.com/Servora-Kit/servora/infra/<backend> => ../../infra/<backend>`。
  - 外部业务仓通过 `go get` 拉取任意模块时，Go 工具链自动忽略子模块 `replace`，按锁版本 `require` 解析精确版本；仓内 `GOWORK=off` 编译测试时直接命中本地最新源码。

---

## 2. 数据流、配置契约与运行时接口设计

### 2.1 正交 Section 配置契约（支持单文件或多文件 YAML）

淘汰 `servora.core.v1.Bootstrap` 与 `Data` 外层容器，所有配置消息均标注 `option (servora.conf.v1.section) = true`，按消息短名转 `snake_case` 映射 YAML 顶层段：

| YAML 顶层键 | Proto 消息全名 | Go 生成包路径 | 消费方 |
| --- | --- | --- | --- |
| `app` | `servora.bootstrap.v1.App` | `.../servora/api/go/servora/bootstrap/v1` | `bootstrap.NewRuntime`、`obs`、业务层 |
| `obs` | `servora.obs.v1.Observability` | `.../servora/api/go/servora/obs/v1` | `bootstrap.NewRuntime`、`obs/*`、`transport` |
| `server` | `servora.transport.server.v1.Server` | `.../servora/api/go/servora/transport/server/v1` | 按需 `Scan`，传入 `svrhttp.NewServer` / `svrgrpc.NewServer` |
| `client` | `servora.transport.client.v1.Client` | `.../servora/api/go/servora/transport/client/v1` | 按需 `Scan`，传入 `transport/client/{grpc,http}.NewDialer` |
| `cors` | `servora.transport.http.cors.v1.CORS` | `.../servora/api/go/servora/transport/http/cors/v1` | 按需 `Scan`，传入 `svrhttp.WithCORS` |
| `database` | `servora.infra.db.v1.Database` | `.../servora/api/go/servora/infra/db/v1` | 按需 `Scan`，供 `plateau/infra/entgo`（及阶段二 ORM 模块）消费 |
| `source.<name>` | `servora.config.<name>.v1.Source` | `.../servora/api/go/servora/config/<name>/v1` | `config.Load` 匹配显式传入的 `SourceDriver` 解码并 `Apply()` |
| `registry.<name>` | `servora.registry.<name>.v1.Registry` | `.../servora/api/go/servora/registry/<name>/v1` | `bootstrap.NewRuntime` 匹配显式传入的 `RegistryDriver` 解码并 `Apply()` |

### 2.2 根级 `config` 包接口（`github.com/Servora-Kit/servora/config`）

```go
package config

// ConfApplier 是配置消息解码后执行默认值填充、必填检查与 protovalidate 校验的统一接口。
type ConfApplier interface {
    Apply() error
}

// SourceDriver 描述一个按需注入的远端配置中心驱动（无全局注册表）。
type SourceDriver struct {
    Name  string                                       // 对应 YAML source.<Name> 子键，如 "etcd"、"consul"、"nacos"
    Build func(val kconfig.Value) (kconfig.Source, error)
}

type Option func(*options)

func WithEnvPrefix(prefix string) Option
func WithRemoteSource(drivers ...SourceDriver) Option
func WithSources(extra ...kconfig.Source) Option

// Load 执行两阶段配置加载：
// 1. 先加载 [本地文件/目录展开源..., env.NewSource(envPrefix)] 至预读实例（确保 source 段内的 ${ENV:default} 占位符同样生效）；
// 2. 检查顶层 "source" 段：
//    - 若未配置 "source" 段：跳过远端配置源；
//    - 若配置了 "source.<name>"：在本次传入的 drivers 中查找 Name == <name>（若配置了多个子键则报错拒绝歧义；若未找到对应 driver 则立即 Fail-Fast 返回错误，提示向 NewRuntime/Load 传入对应驱动 Option）；
//    - 调用 driver.Build(tempCfg.Value("source." + name)) 构造远端 kconfig.Source；
// 3. 按 [本地文件源..., remoteSource(若有), extraSources..., env.NewSource(envPrefix)] 构造最终 Config 并 Load；
// 4. 返回包装后的 kconfig.Config，其 Close() 幂等先停 Kratos watcher，再关闭实现 io.Closer 的远端 source。
func Load(configPath string, opts ...Option) (kconfig.Config, error)

// Scan 按描述符 section 标记读取配置段（缺段跳过），非 section 消息扫描整份配置，解码后调用 ConfApplier.Apply()。
func Scan(cfg kconfig.Config, targets ...any) error
```

### 2.3 根级 `bootstrap` 包接口（`github.com/Servora-Kit/servora/bootstrap`）

```go
package bootstrap

// RegistryContext 向注册中心驱动提供已解析的应用身份与主机环境信息。
type RegistryContext struct {
    AppName  string
    Hostname string
    Logger   *slog.Logger
}

// RegistryInstance 承载激活后的注册/发现实例、可选 ServiceID 覆盖及关闭钩子。
type RegistryInstance struct {
    Registrar kregistry.Registrar
    Discovery kregistry.Discovery
    ServiceID string                      // 非空时覆盖默认的 "<app.name>-<hostname>"
    Close     func(context.Context) error // 纳入 Runtime.Close LIFO 首位释放
}

// RegistryDriver 描述一个按需注入的服务注册与发现驱动（无全局注册表）。
type RegistryDriver struct {
    Name  string // 对应 YAML registry.<Name> 子键，如 "k8s"、"etcd"、"consul"、"nacos"
    Build func(ctx RegistryContext, val kconfig.Value) (*RegistryInstance, error)
}

// Runtime 展平导出启动期核心产物，保持 100% DI 框架中立（零 google/wire 依赖）。
type Runtime struct {
    App       *bootstrapv1.App
    Obs       *obsv1.Observability
    Config    kconfig.Config
    Logger    *slog.Logger
    Metrics   *metrics.Metrics
    Registrar kregistry.Registrar
    Discovery kregistry.Discovery

    serviceID string
    closeOnce sync.Once
    closeErr  error
    cleanups  []func(context.Context) error
}

func Name(name string) Option
func Version(version string) Option
func WithEnvPrefix() Option
func WithLogHandlerFunc(f slogger.LogHandlerFunc) Option
func WithConfigSource(drivers ...config.SourceDriver) Option
func WithRegistry(drivers ...RegistryDriver) Option
```

- **`NewRuntime` 初始化与失败回滚顺序**：
  `config.Load` -> `config.Scan(cfg, app, obs)` -> 解析 `App` 身份与默认 `serviceID` (`<app.name>-<hostname>`) -> `logger.New`（并绑定 `klog.SetDefault`） -> `tracing.New` -> `metrics.New` -> 解析顶层 `registry` 段并匹配显式传入的 `RegistryDriver`（未配置则跳过；配了多个子键或未传对应 `WithRegistry` 驱动则立即报错并逆序回滚已创建资源；若驱动返回非空 `ServiceID` 如 `registry/k8s` 返回 `Hostname` 则覆盖 `serviceID`）。
- **`Runtime.Close` 严格 LIFO 顺序**：
  `registry -> metrics -> tracing -> logger -> config`。
- **`Runtime.NewApp(opts ...kratos.Option)`**：
  组装 `ID`、`Name`、`Version`、`Metadata`，当 `r.Registrar != nil` 时自动追加 `kratos.Registrar(r.Registrar)`，最后追加调用方 `opts...`（允许调用方显式覆盖）。
- **`bootstrap.Scan(rt *Runtime, targets ...any) error`**：
  校验 `rt != nil && rt.Config != nil` 后委托 `config.Scan(rt.Config, targets...)`。

### 2.4 各子模块核心实现要点

0. **`wire`（官方可选 Google Wire 桥接子模块 `github.com/Servora-Kit/servora/wire`）**：
   - `wire/go.mod` **严格仅依赖** `github.com/Servora-Kit/servora` 与 `github.com/google/wire`，不引入任何 `infra/*`、`config/*`、`registry/*` 子模块；
   - `wire/runtime.go`（`package wire`，下游通常以 `svrwire "github.com/Servora-Kit/servora/wire"` 导入）导出 `var ProviderSet = wire.NewSet(wire.FieldsOf(new(*bootstrap.Runtime), "App", "Obs", "Config", "Logger", "Metrics", "Registrar", "Discovery"))`；
   - `wire/runtime_test.go` 使用 `reflect.TypeFor[bootstrap.Runtime]()` 对上述 7 个字段名与公开导出性做单元测试校验，杜绝 `Runtime` 字段演进时字符串字面量失配。
1. **`infra/{k8s,etcd,consul,nacos}`**：
   - `infra/k8s`：提供 `NewRESTConfig(*k8sv1.Kubernetes)`、`NewClientset(*k8sv1.Kubernetes)`、`GetCurrentNamespace()`、`GetPodName()`，返回 `(..., error)`。
   - `infra/etcd`：提供 `NewClient(*etcdv1.Etcd) (*clientv3.Client, error)`，接入 `security/tls.BuildClientTLS(cfg.GetTls())`。
   - `infra/consul`：提供 `NewClient(*consulv1.Consul) (*api.Client, error)`，接入 `security/tls.BuildClientTLS(cfg.GetTls())`。
   - `infra/nacos`：**仅依赖 `github.com/nacos-group/nacos-sdk-go/v2`**，统一构造 `vo.NacosClientParam`，导出 `NewConfigClient(*nacosv1.Nacos) (config_client.IConfigClient, error)` 与 `NewNamingClient(*nacosv1.Nacos) (naming_client.INamingClient, error)`。
2. **`config/{etcd,consul,nacos}`**：
   - 每个包导出标准构造函数 `NewSource(cfg *<backend>cfgv1.Source) (kconfig.Source, error)` 与注入选项辅助 `Driver() config.SourceDriver`；
   - `config/nacos` 基于 `nacos-sdk-go/v2` 的 `IConfigClient`（`GetConfig` 加载初始内容、`ListenConfig` 推送变更至 watcher channel、`CancelListenConfig` + `CloseClient` 在 `Close()` 释放资源）自实现 `kconfig.Source`，彻底移除 `kratos/contrib/config/nacos/v3` 与 `nacos-sdk-go` v1。
3. **`registry/{k8s,etcd,consul,nacos}`**：
   - 每个包导出 `New(cfg *<backend>regv1.Registry) (*Registry, error)`（或返回同时满足 `Registrar` 与 `Discovery` 的实例及关闭函数）与 `Driver() bootstrap.RegistryDriver`；
   - `registry/k8s`：当 `!cfg.GetEnable()` 时 `Driver().Build` 返回 `(nil, nil)`；启用时构造 K8s `Clientset` 与 `kuberegistry.Registry`，调用 `reg.Start()`，返回 `ServiceID: ctx.Hostname`，并在关闭时释放底层资源。

---

## 3. 多模块工程、锁版本与发版自动化设计

### 3.1 跨平台多模块维护脚本（`scripts/gomod.sh` & `scripts/gomod.ps1`）

脚本动态扫描仓内所有 `go.mod`（排除 `node_modules`、`.git` 等隐藏目录），按内部依赖度计算拓扑层级（Layer 0 根 `.` -> Layer 1 `wire`、`infra/*` -> Layer 2 `config/*`、`registry/*`，未来阶段二新增 `security/*`、`transport/*`、`crud/*` 子模块无需改脚本即可按 `require` 自动分层），全程强制设置 `GOWORK=off`：

| 子命令 | 行为说明 |
| --- | --- |
| `list` | 按拓扑顺序输出所有模块相对路径（`.`、`infra/consul`、...） |
| `tidy` / `dep` / `fmt` / `vet` | 按拓扑顺序在各模块目录执行 `go mod tidy` / `go mod download` / `go fmt ./...` / `go vet ./...` |
| `build` | 在各模块目录执行 `CGO_ENABLED=0 GOWORK=off go build ./...` |
| `lint` | 在各模块目录执行 `GOWORK=off golangci-lint run ./...` |
| `test` / `test-all` | 在各模块目录执行 `go test -short -race -count=1 ./...` / `go test -race -count=1 ./...`（支持根模块或合并输出 `coverage.out`） |
| `verify-versions [vX.Y.Z]` | 校验所有子模块 `go.mod` 中对 `github.com/Servora-Kit/servora*` 同仓模块的 `require` 版本全部一致（传入 `vX.Y.Z` 时进一步校验精确等于 `vX.Y.Z`），且本地 `replace` 完整存在 |
| `sync-version <vX.Y.Z>` | 使用 `go mod edit -require` 将所有子模块对同仓模块的引用统一更新为 `<vX.Y.Z>`，再按拓扑序执行 `go mod tidy` |
| `tag <vX.Y.Z>` | 校验工作区干净且 `verify-versions <vX.Y.Z>` 通过后，在当前 HEAD 本地创建根标签 `vX.Y.Z` 与全部子模块标签 `<subpath>/vX.Y.Z` |

### 3.2 CI、Prek 与 Release 工作流改造

- **`justfile`**：`dep`、`tidy`、`fmt`、`vet`、`test`、`test-all`、`lint-go` 委托 `scripts/gomod.{sh,ps1}` 执行全模块检查，新增 `build`、`sync-version`、`verify-versions` 配方；`clean` / `gen-check` 路径从 `api/gen/go` 更新为 `api/go`。
- **`prek.toml`**：`exclude` 中 `api/gen/**` 更新为 `api/go/**`；`pre-push` 增加全模块 `go-build-nocgo` 与 `verify-versions`，`just lint-go` 自动覆盖全模块。
- **`.github/workflows/ci.yml`**：
  - `changes` 过滤器更新：`api/gen/go/**` -> `api/go/**`，`api/protos/**` -> `proto/**`，移除 `contrib/**`/`core/**` 并加入 `bootstrap/**`/`config/**`/`registry/**`/`infra/**`/`scripts/**` 及 `**/go.mod`、`**/go.sum`；
  - `go` 任务依次运行：`verify-versions` -> 全模块 `CGO_ENABLED=0` `build` -> 全模块 `lint-go` -> 全模块竞态 `test`。
- **`.github/workflows/release.yml`**：
  - 监听根标签 `v*`（GitHub Actions `tags: ["v*"]` 仅匹配 `v` 开头的根标签，不会与 `<subpath>/v*` 循环触发）；
  - 步骤 1：校验标签提交位于 `origin/main` 且 `ci.yml` 结论为 `success`；
  - 步骤 2：运行 `./scripts/gomod.sh verify-versions "${GITHUB_REF_NAME}"`，确保子模块 `go.mod` 同仓 `require` 已对齐该发布版本；
  - 步骤 3：遍历 `./scripts/gomod.sh list` 中除 `.` 外的所有子模块，在 `$GITHUB_SHA` 上幂等创建并 `git push origin` 全部 `<subpath>/${GITHUB_REF_NAME}` 标签；
  - 步骤 4：生成 Changelog 并创建 GitHub Release。
- **`renovate.json5`**：新增一条 `packageRules` 禁用 Renovate 自动单独 bump 同仓内部依赖 `github.com/Servora-Kit/servora/**`（由发版前 `just sync-version` 统一锁版本管理），移除已废弃的 `nacos-sdk-go` v1 hold 规则，保留 `hashicorp/consul/api <2.0.0` 规则。

---

## 4. `plateau` 消费侧同步迁移设计

1. **直接复用 `github.com/Servora-Kit/servora/wire`**：
   - `plateau` 与后续大单体项目均无需在各自仓库重复维护 `internal/runtimewire` 桥接代码，直接在 `go.mod` 引入 `github.com/Servora-Kit/servora/wire`，并在各服务 `cmd/server/wire.go` 中使用 `svrwire.ProviderSet`。
2. **共享层迁移**：
   - `plateau/infra/entgo/driver.go`：入参从 `*corev1.Data` 改为 `*dbv1.Database`（`github.com/Servora-Kit/servora/api/go/servora/infra/db/v1`）；
   - `plateau/transport/client/grpc/dialer.go`：入参从 `(*corepb.Data, *corepb.Observability, ...)` 改为 `(*clientv1.Client, *obsv1.Observability, ...)`；
   - 全仓 Proto 生成产物引用与手写 import 从 `github.com/Servora-Kit/servora/api/gen/go/...` 更新至 `github.com/Servora-Kit/servora/api/go/...`。
3. **6 个微服务（`identity`、`audit`、`admin`、`resourcemanager`、`cloudrun`、`blog`）统一改造**：
   - `configs/bootstrap.yaml`：`data.database` 提升为顶层 `database:`，`data.client` 提升为顶层 `client:`，`registry.kubernetes` 更新为 `registry.k8s`；
   - `cmd/server/main.go`：
     - `bootstrap.NewRuntime` 增加 `bootstrap.WithRegistry(k8sreg.Driver())`；
     - `bootstrap.Scan` 增加按需扫描 `&serverv1.Server{}`、用到的 `&dbv1.Database{}`（`identity`/`resourcemanager`/`cloudrun`/`blog`）及用到的 `&clientv1.Client{}`（`admin`/`resourcemanager`）；
     - `newApp` 移除 `reg registry.Registrar` 参数（改由 `rt.NewApp` 自动挂载）；
   - `cmd/server/wire.go`：`bootstrap.ProviderSet` 替换为 `svrwire.ProviderSet`（`svrwire "github.com/Servora-Kit/servora/wire"`），入参加入对应的 `*serverv1.Server` / `*dbv1.Database` / `*clientv1.Client`，重新执行 `just wire`；
   - `internal/server/server.go`：移除 `registry.NewRegistrar` 与 `registry.NewDiscovery`；
   - `cmd/server/config_test.go` 与 `app/identity/service/cmd/keygen/main.go`：切换为直接调用 `config.Load` + `config.Scan`，彻底移除伪造 `&bootstrap.Runtime{Config: cfg}` 的历史写法。
4. **依赖与本地开发工作区同步**：
   - `plateau/go.mod` 依赖 `github.com/Servora-Kit/servora`、`github.com/Servora-Kit/servora/wire` 与 `github.com/Servora-Kit/servora/registry/k8s`；
   - 若本机存在父级 `../go.work`，同步将 `./servora/wire`、`./servora/infra/k8s` 与 `./servora/registry/k8s` 加入 `use` 块以便本地联调；最终验收必须在 `GOWORK=off` 下独立通过。

---

## 5. 关键权衡与风险回滚考虑

1. **破坏性变更与跨仓提交顺序**：
   - 本次对 `servora` 的 Proto 包路径、`api/go` 生成路径、`bootstrap` 签名做了彻底清理。本地开发阶段先通过父级 `go.work` 完成 `servora` 与 `plateau` 双仓联调验证；提交发版时，严格遵循：**先合入 `servora` -> 运行 `just sync-version v0.15.0` -> 打 `v0.15.0` 根标签由 CI 自动补齐 11 个子模块标签并推送 BSR -> 在 `plateau` 执行 `GOWORK=off` 升级 `v0.15.0`、`buf dep update`、`just gen` 并验证全套门禁**。
2. **BSR `breaking` 策略**：
   - 两仓当前均处于 `0.x` 阶段（`ci.yml`、`buf-ci.yml`、`prek.toml` 已关闭自动 breaking 拦截），`servora` 删除 `servora.core.v1` 并重组 `proto/servora/` 符合 `0.x` 演进预期；推送到 BSR 后 `plateau` 需同步 `buf dep update` 更新 `buf.lock`。
3. **回滚锚点**：
   - `servora` 与 `plateau` 为两个独立 Git 仓库；在 `servora` 正式推送 `v0.15.0` 标签前，所有变更均可在本地分支原子回退；`plateau` 保持现有 `v0.14.3` 锁定直至新版本全链路测试绿灯。
