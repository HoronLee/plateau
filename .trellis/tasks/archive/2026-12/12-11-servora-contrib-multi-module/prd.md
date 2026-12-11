# 阶段一：Servora 核心与多 go.mod 职责化模块拆分及 Bootstrap 重构

## Goal

对 `../servora` 完成从“单一根 `go.mod` + 耦合型 `servora.core.v1.Bootstrap`”到“纯净 DI 中立核心根 `go.mod` + 按框架根级职责拆分的独立子 `go.mod` + 零全局状态的显式 `Option` 扩展注入 + 正交可选 Section 配置体系”的架构重构，建立无仓内 `go.work`（`GOWORK=off`）下的统一锁版本多模块工程门禁与发版自动化，并同步完成 `plateau` 全仓迁移验证，使 Servora 同时适配云原生 K8s 微服务、Docker 单体与轻量独立可执行程序（如 `adk-go` Agent），为阶段二承接 Plateau 通用套件（AIP CRUD、Ent/GORM、Security 生态、MCP 等）回沉奠定模块底座。

## Background & Confirmed Facts

1. **根模块重依赖污染现状**（`../servora/go.mod:18-63`）：
   - Kubernetes：`contrib/k8s/client.go:1-63` 与 `core/registry/kubernetes.go:1-40` 直接引入 `k8s.io/client-go`、`kratos/contrib/registry/kubernetes/v3`，传递拉入 `k8s.io/*`、`sigs.k8s.io/*`、`go-openapi/*`（13 个包）等；
   - Nacos：`core/config/nacos.go:1-69`（通过 `kratos/contrib/config/nacos/v3` 绑死已停更的 `nacos-sdk-go` v1）与 `core/registry/nacos.go:1-110`（使用 `nacos-sdk-go/v2`）导致同时引入 v1+v2 两代 SDK 及 20+ 个 `alibabacloud-go/*`、`aliyun/*` 依赖；
   - Consul：`core/config/consul.go:1-51` 与 `core/registry/consul.go:1-84` 引入 `hashicorp/consul/api`、`kratos/contrib/{config,registry}/consul/v3` 及 `hashicorp/serf` 等；
   - Etcd：`core/config/etcd.go:1-205` 与 `core/registry/etcd.go:1-304`、`etcd_watcher.go:1-95` 引入 `go.etcd.io/etcd/client/v3`。
2. **`Bootstrap` 与 Wire 耦合现状**：
   - `api/protos/servora/core/v1/bootstrap.proto:15-150` 将 `app`、`server`、`data`（其中 `data.database` 在 Servora 内零消费，仅 `plateau/infra/entgo/driver.go:61-95` 消费；`data.client` 仅出站 `transport/client/{grpc,http}` 消费）、`registry`（4 后端硬编码 `oneof`）与 `source`（3 后端硬编码 `oneof`）耦合于单一消息；
   - `core/bootstrap/config/loader.go:48-58` 与 `core/registry/registry.go:12-67` 硬编码 `switch` 分发且初始化失败直接 `panic`；`core/bootstrap/bootstrap.go:98-101` 硬编码特判 `kubernetes.enable` 设置 `serviceID = hostname`；`core/registry/kubernetes.go:23` 调用 `reg.Start()` 后缺少停止回收；
   - 全仓 298 个文件中仅 `core/bootstrap/provider.go:1-12` 引用了已归档的 `github.com/google/wire`；
   - `web/packages/proto-utils/tsconfig.build.json:13-19` 依赖 `rootDir: "src"` 将 `web/packages/proto-utils/src/gen` 编译进 `dist/gen` 发布 NPM。
3. **工程门禁与 `plateau` 消费现状**：
   - `../servora` 的 `justfile:140-172`、`prek.toml:97-106` 与 `.github/workflows/ci.yml:126-134` 当前仅在根目录执行 `./...`，无法覆盖拥有独立 `go.mod` 的子目录；
   - `plateau` 6 个服务均未使用远端 `source`，全部启用 `registry.kubernetes.enable: true` 并在 `app/*/service/internal/server/server.go` 引用 `registry.NewRegistrar` / `NewDiscovery`，在 `plateau/go.mod:94-260` 中被动携带了全套阿里云、Nacos v1/v2、Consul 与 Etcd 间接依赖；`app/identity/service/cmd/keygen/main.go:96-105` 与各服务 `cmd/server/config_test.go:74-110` 因缺少独立的 `config.Scan` 而被迫伪造残缺的 `&bootstrap.Runtime{Config: cfg}`。

## Requirements

### R1. 废除 `contrib/` 与 `core/`，按根目录职责拆分多 `go.mod`

- **R1.1 纯净根模块（`module github.com/Servora-Kit/servora`）**：
  - 废除 `contrib/` 与 `core/` 目录，根级目录按职责平铺：`bootstrap/`、`config/`（本地文件/环境变量加载器、通用 `Scan` 与显式远端配置源 `Option` 接口）、`transport/`、`obs/`、`security/tls/`、`cmd/protoc-gen-{go-errors,redact,servora-conf,typescript-http}`、`proto/`、`api/go/`、`web/`；
  - 根 `go.mod` 彻底移除 `k8s.io/*`、`etcd`、`consul`、`nacos`、`alibabacloud-go/*`、`aliyun/*`、`kratos/contrib/{config,registry}/*` 以及 `github.com/google/wire`，保持 100% DI 框架中立且不含任何 `init()` 全局可变驱动表。
- **R1.2 独立子 `go.mod` 职责矩阵（共 12 个轻量独立子模块）**：
  - 官方可选 DI 桥接层：`wire/go.mod`（仅依赖根模块与 `github.com/google/wire`，导出 `ProviderSet` 展开 `*bootstrap.Runtime` 公开字段并附带字段名反射校验单测，严禁引入任何 `infra/*` 重依赖，供 `plateau` 与后续大单体等 Wire 项目跨仓复用，避免下游重复编写桥接样板）；
  - 底层共享客户端封装层：`infra/k8s/go.mod`、`infra/etcd/go.mod`、`infra/consul/go.mod`、`infra/nacos/go.mod`；
  - 独立配置中心驱动层：`config/etcd/go.mod`、`config/consul/go.mod`、`config/nacos/go.mod`（均复用对应 `infra/<backend>` 客户端封装；其中 `infra/nacos` 与 `config/nacos` 统一基于 `nacos-sdk-go/v2` 实现，彻底清除 `nacos-sdk-go` v1 与旧版阿里云依赖）；
  - 服务注册与发现合一驱动层：`registry/k8s/go.mod`、`registry/etcd/go.mod`、`registry/consul/go.mod`、`registry/nacos/go.mod`（均复用对应 `infra/<backend>` 客户端封装）；
  - 所有子模块构造函数将原有的初始化失败 `panic` 统一改为标准 `error` 返回。

### R2. `proto/` 与 `api/go/` 目录分家及标准正交 Section 配置契约

- **R2.1 源 Proto 与生成物分家**：
  - 源 `.proto` 统一迁至顶层 `proto/servora/...`（所有配置类型 Proto 统一使用清晰的中文注释），根 `buf.yaml` 指向 `path: proto`（维持单一 BSR 模块 `buf.build/servora/servora`）；
  - Go 生成物统一输出至顶层 `api/go/servora/...`（归属根 `go.mod`，纯 Protobuf 结构体零外部 SDK 依赖），`go_package` 统一为 `github.com/Servora-Kit/servora/api/go/servora/<domain>/v1`；
  - `@servora/proto-utils` 内建 TS 生成路径保持 `web/packages/proto-utils/src/gen` 不变。
- **R2.2 淘汰 `servora.core.v1` 与 `Data` 套娃，统一提供职责化正交 Section**：
  - 淘汰 `servora.core.v1`，按职责拆分为 `servora.bootstrap.v1.App`（`section = true`，YAML 顶层 `app:`）与 `servora.obs.v1.Observability`（`section = true`，YAML 顶层 `obs:`）；
  - 删除 `Data` 外层容器，由 Servora 统一提供标准独立 `section = true` 配置消息：`servora.infra.db.v1.Database`（YAML 顶层 `database:`）、`servora.transport.client.v1.Client`（YAML 顶层 `client:`）、`servora.transport.server.v1.Server`（YAML 顶层 `server:`），所有配置段支持写在同一个 YAML 文件或配置目录多文件中；
  - `proto/servora/infra/{k8s,etcd,consul,nacos}/v1` 定义纯净客户端连接消息（Etcd/Consul 补齐 `TLS` 配置）；`proto/servora/config/{etcd,consul,nacos}/v1` 与 `proto/servora/registry/{k8s,etcd,consul,nacos}/v1` 通过 `client` 字段组合复用连接消息并各自声明专属治理参数。

### R3. 显式 `Option` 组合注入、Fail-Fast 防呆与扁平化 `bootstrap.Runtime`

- **R3.1 `config.Load/Scan` 下沉与显式配置源/注册中心 `Option` 注入**：
  - `config` 包提供独立可用的 `config.Load(path, opts...)`（第一阶段预读 `source` 时同样支持环境变量占位符展开）与 `config.Scan(cfg, targets...)`；
  - 服务按需通过 `bootstrap.WithConfigSource(etcdcfg.Driver())`、`bootstrap.WithRegistry(k8sreg.Driver())`（或 `config.WithRemoteSource(...)`）显式注入所需驱动；
  - **防静默失败**：当 YAML 配置了 `source.<driver>` 或 `registry.<driver>`，但调用方未在 `Option` 中传入对应 `<driver>` 时，`config.Load` / `bootstrap.NewRuntime` 必须立即返回明确错误；传入了 `Option` 但 YAML 未配置对应段（或 `enable: false`）时保持休眠不初始化客户端。
- **R3.2 扁平化 `bootstrap.Runtime` 与生命周期托管**：
  - `bootstrap.Runtime` 去除原 `.Bootstrap` 嵌套，直接导出 7 个字段（`App`、`Obs`、`Config`、`Logger`、`Metrics`、`Registrar`、`Discovery`）；
  - 激活的 `registry` 驱动可提供 `ServiceID` 覆盖策略（`registry/k8s` 将 `serviceID` 设为 Pod `hostname`）与 `Close` 回调；`rt.NewApp` 在 `Registrar != nil` 时自动前置注入 `kratos.Registrar`，`rt.Close` 按严格 LIFO 顺序（`registry -> metrics -> tracing -> logger -> config`）释放全部资源。

### R4. 无 `go.work` 统一锁版本多模块工程与门禁体系

- **R4.1 统一锁版本与仓内 `replace`**：
  - 仓库不提交 `go.work`，所有门禁强制 `GOWORK=off`；根模块与 12 个独立子模块保持同一版本号步调（根 `vX.Y.Z` 与子模块 `<subpath>/vX.Y.Z`），子模块 `go.mod` 常驻仓内相对路径 `replace`。
- **R4.2 跨平台多模块脚本与 CI / Release 联动**：
  - 新增 `scripts/gomod.sh` 与 `scripts/gomod.ps1` 并接入 `justfile`，按模块依赖拓扑自动发现并遍历全仓 `go.mod` 支持 `tidy`、`dep`、`fmt`、`vet`、`build`（`CGO_ENABLED=0`）、`lint`、`test`、`test-all`、`verify-versions`、`sync-version <vX.Y.Z>`、`tag <vX.Y.Z>`；
  - 更新 `prek.toml`、`.github/workflows/ci.yml`（覆盖全模块构建/lint/竞态测试与同仓 `require` 版本一致性校验，保持 `ci-ok` 唯一必过检查）与 `renovate.json5`；
  - 更新 `.github/workflows/release.yml`：推送根 `vX.Y.Z` 标签时，校验 `main` CI 成功及子模块同仓 `require` 版本已对齐 `vX.Y.Z`，并自动幂等创建和推送全部子模块的 `<subpath>/vX.Y.Z` 标签。

### R5. `plateau` 消费侧同步重构与规范更新

- 升级 `plateau` 接入重构后的 Servora 根模块、`github.com/Servora-Kit/servora/wire` 与 `github.com/Servora-Kit/servora/registry/k8s`：
  - 各微服务 `cmd/server/wire.go` 直接引用 `svrwire.ProviderSet`（`github.com/Servora-Kit/servora/wire`），无需在 `plateau` 内自建桥接样板包；
  - `plateau/infra/entgo`、`plateau/transport/client/grpc`、全部 6 个微服务（`identity`、`audit`、`admin`、`resourcemanager`、`cloudrun`、`blog`）的代码、`configs/bootstrap.yaml`、`wire.go` / `wire_gen.go`、`config_test.go` 及 `identity/cmd/keygen` 完成新 Section 与 `bootstrap.WithRegistry(k8sreg.Driver())` 迁移；
  - `plateau/go.mod` 清理不再需要的阿里云、Nacos v1/v2、Consul、Etcd 间接依赖；同步更新本地父目录 `go.work`（如存在）及两仓 `AGENTS.md` / `.trellis/spec/` 规范文档。

## Acceptance Criteria

- [ ] **AC1（根模块纯净度与 DI 中立）**：`../servora/go.mod` 不包含 `k8s.io/*`、`go.etcd.io/etcd/*`、`github.com/hashicorp/consul/*`、`github.com/nacos-group/*`、`github.com/alibabacloud-go/*`、`github.com/aliyun/*` 及 `github.com/google/wire`；`infra/nacos` 与 `config/nacos` 不包含 `nacos-sdk-go` v1。
- [ ] **AC2（目录与生成零漂移）**：`../servora` 已废除 `contrib/` 与 `core/`，源 Proto 位于 `proto/servora/`，Go 生成物位于 `api/go/servora/`；在 `GOWORK=off` 下运行 `just gen-check`、`just lint`、`just web-test` 全部零报错、零未跟踪差异。
- [ ] **AC3（显式 `Option` 驱动与 Fail-Fast 验证）**：单元测试覆盖：① 未传对应驱动 `Option` 但 YAML 配置了 `source.<driver>` 或 `registry.<driver>` 时立即返回明确错误；② 传入驱动 `Option` 且配置启用时正常激活并按 LIFO 顺序关闭（含 `registry/k8s` Pod `hostname` 作为 `serviceID` 规则及 Informer 停止回收）；③ 传入驱动 `Option` 但 YAML 未配置或 `enable: false` 时不初始化客户端；④ 无进程级全局可变状态。
- [ ] **AC4（多模块脚本与门禁全绿）**：在 `../servora` 中执行 `GOWORK=off` 下的多模块 `CGO_ENABLED=0` 构建、`golangci-lint`、`-race` 单测及同仓 `require` 版本一致性校验全部通过；`scripts/gomod.sh` 与 `scripts/gomod.ps1` 功能对齐。
- [ ] **AC5（`plateau` 消费侧全绿与依赖瘦身）**：`plateau` 通过 `just gen-check`、`just lint`、`just test` 与 `CGO_ENABLED=0 go build ./...`（含 `GOWORK=off` 独立门禁验证）；`plateau/go.mod` 中不再存在 `alibabacloud-go`、`nacos-sdk-go`、`hashicorp/consul`、`etcd/client/v3` 间接依赖。

## Out of Scope

- 暂不将 `plateau` 中的 AIP CRUD、Ent/GORM 适配、AuthN/AuthZ/Audit 安全生态、LRO、Location、MCP 传输层及 `protoc-gen-plateau-*` 插件搬迁至 `../servora`（留待阶段二）。
- 不修改 `@servora/proto-utils` 的前端运行时 API 与 NPM 发布工作流。
