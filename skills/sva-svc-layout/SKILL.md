---
name: sva-svc-layout
description: >-
  Servora Go 微服务（app/<name>/service）内部四层架构与编码规范。
  在以下场景立即触发：（1）在 app/*/service 下新增、修改、评审或重构 cmd/server、internal/{server,service,biz,data} 代码与 Wire 依赖装配；
  （2）确定每层各文件的职责、单层平铺命名（<domain>_<topic>.go、data/<resource>_repo.go）及文件内代码固定排列顺序；
  （3）拆分非 Proto 原生 HTTP/Webhook/Token 端点或评估 internal/<subpkg> 准入（不在 internal/server 写业务 Handler，不随手建外挂子包）；
  （4）处理跨层错误映射（terrors.Map）、消费 Servora AIP CRUD（ResourcePlan、PreparedCreate/Update、ListFields、ResourceMapper、软删除）或编写各层单测。
  涉及仓库顶层目录、端口分配、新增微服务脚手架或模块化 justfile 时，配合 sva-micro-layout。
---

# Servora 微服务内部架构与编码规范（`sva-svc-layout`）

本技能规范单个 Go 微服务（`app/<name>/service/`）内部的分层依赖、文件命名、内部子包准入以及每层文件的代码排列顺序，确保仓内所有微服务结构一致、易于单测且不会因临时需求长出混乱的外挂子包。

## 1. 标准目录与单向依赖（`server -> service -> biz <- data`）

每个 Go 微服务保持精简统一的内部结构：

```text
app/<name>/service/
├── cmd/server/             # 启动入口 main.go、wire.go、wire_gen.go、config_test.go
├── configs/                # 单一运行时配置目录
└── internal/
    ├── assets/             # 【按需】对外 HTTP 文档：assets.go (//go:embed openapi.yaml) + openapi.yaml
    ├── conf/               # 【按需】服务私有运行时配置 <name>.proto 与 conf/gen/
    ├── server/             # 传输装配层（server.go 仅 ProviderSet + http.go / grpc.go / nats.go）
    ├── service/            # 入站接口适配层（纯协议适配，无业务逻辑，不能被 biz import）
    ├── biz/                # 领域用例层（Usecase、领域错误、Repo 接口，不 import service/data/ORM）
    └── data/               # 持久化与出站客户端层（实现 biz Repo、拨号下游客户端，可 import biz）
```

四层核心职责与依赖方向：

- **`server`（传输装配层）**：仅负责构造 HTTP / gRPC / NATS 等传输实例、挂载可观测性、健康探针（`/healthz`、`/readyz`）、内嵌 OpenAPI 文档、通用中间件，以及注册服务路由。**绝不承载业务流程、协议解析逻辑或数据库访问。**
- **`service`（入站接口适配层）**：实现生成的 RPC `Server` 接口，同时承担非 Proto 定义的原生 HTTP 端点的请求解析与响应写回。负责入站格式校验、资源名解析、调用 `biz` Usecase、统一映射对外错误以及出站响应脱敏投影；不承载业务规则，**绝不直接持有 Ent / DB 客户端**。
- **`biz`（领域核心层）**：定义领域模型、哨兵错误、Usecase 与 Repo 接口。只依赖抽象接口，**严禁 import `service`、`data`、Ent 或任何具体存储驱动**；并发控制、幂等选择、软删除与授权决策均在本层明确表达，不让 `data` 层替业务做猜测。
- **`data`（出站基础设施层）**：实现 `biz` 定义的 Repo 接口，封装数据库事务、存储映射、缓存及出站 HTTP/gRPC 客户端。可以 import `biz`。
- **下游单服务 gRPC 客户端免冗余包装**：若 `biz` 需要调用另一个微服务的标准 gRPC 接口，直接依赖 `.pb.go` 生成的 `pb.XxxServiceClient` 接口，`data` 层仅提供一个基于 `servora/transport/client/grpc` 的 `DialClient` 构造函数即可，**无需在 `biz` 与 `data` 中手写无语义转换的一对一透传 Repo 包装**。

---

## 2. 单层单包平铺与文件命名约定

`service/`、`biz/`、`data/` 各自保持**单层单包平铺**，**不在三层内部再拆业务子目录**（如禁止 `biz/order/`、`data/order/`）。平铺结构可避免跨用例共享辅助函数或跨实体事务协作时产生循环依赖，同时保持导入路径简洁：

- **领域文件命名**：主文件命名为 `<domain>.go`（如 `invoice.go`、`account.go`），同领域的子流程或专题拆分为 `<domain>_<topic>.go`（如 `account_flow.go`、`invoice_export.go`），对应单测为 `<domain>_test.go` 或 `<domain>_<topic>_test.go`。
- **`data/` 层持久化仓储后缀区分**：实现 `biz.XxxRepo` 的持久化仓储统一命名为 **`<resource>_repo.go`**（单测 `<resource>_repo_test.go`），与同包内不带 `_repo` 后缀的下游客户端（如 `identity_client.go`）、协议驱动及公共辅助（`data.go`、`errors.go`）清晰区分，也避免与 `biz/`、`service/` 同名文件混淆。
- **Ent Schema 命名**：若使用 Ent，`data/schema/` 按实体单数名一对一命名（如 `invoice.go`、`login_session.go`），不叠加领域前缀。

---

## 3. 严禁 `server` 放 Handler & 严控 `internal/<subpkg>` 准入

日常开发中最容易破坏四层整洁度的是“遇到一个非 Proto 生成的接口或外部集成，就随手在 `server` 里塞 Handler 或在 `internal/` 下另起一个外挂子包”。遵循以下三条铁律：

### 铁律 A：`internal/server/` 绝不放业务或协议 Handler 实现

- `internal/server/server.go` **除了 `var ProviderSet = wire.NewSet(...)`，一般不能有任何其他函数或方法**，严禁在 `server.go` 中编写业务 Handler 构造函数（例如加载业务密钥、拼接领域配置构造 Handler）。
- **非 Proto 定义的原生 HTTP 端点**（如 OCI Registry `GET /v2/token` 动态换票、第三方 Webhook 回调、自定义流式端点）依然按标准四层拆解，**无需新增内部包**：
  1. **`internal/service/<topic>.go`**：实现入站 HTTP 协议适配（如 `ServeHTTP`：解析 BasicAuth / Header / Query / Body、格式校验、调用 `biz` Usecase、按协议写回状态码、响应头与 JSON），并加入 `service.ProviderSet`；
  2. **`internal/biz/<topic>.go`**：承载业务鉴权判定、轻量内存签名或领域规则，通过 Repo 接口请求外部依赖；
  3. **`internal/data/`**：承载出站 HTTP 请求或数据库读写；若服务自身调用外部系统需要附带自动签发的短期票据，把签名逻辑封在 `data` 层私有 `http.RoundTripper` 内部，对上层完全透明；
  4. **`internal/server/http.go`**：只保留一行 `s.Handle("/path", ...)` 将 `service` 层 Handler 挂载到 HTTP Server。

### 铁律 B：高门槛准入 `internal/<subpkg>`，拒绝一锅炖子包

- 默认所有业务逻辑都归入标准的 `server` / `service` / `biz` / `data` 四层，**绝不为单个接口、轻量工具或外部客户端随手新建 `internal/xxx/` 子包**。
- **仅在满足以下准入条件时才允许在 `internal/` 同级拆分独立职责子包**：服务自研或深度集成了**拥有完整独立协议状态机、多文件协作的重型子系统**（例如 IAM 服务自研对接重型 OIDC Provider 的 `internal/oidc`、外部 IdP 联邦协议栈 `internal/idp`、带完整模板渲染体系的邮件引擎 `internal/mail`、独立启动期引导预检 `internal/startup`），将其硬塞入单一四层包会导致严重职责混杂。
- 获准建立的 `internal/<subpkg>` 仍须遵循清晰依赖方向，不得绕过 `biz` 领域校验直接读写持久化层。

### 铁律 C：按通用协议或领域语义命名，不硬绑具体厂商名

实现行业标准协议时（如 OCI Distribution Bearer Token），文件名与类型名采用标准领域语义（如 `registry_token.go`），避免使用具体部署组件厂商名（如 `zotauth`）把标准协议写死在单一实现上。

---

## 4. 跨层编码与代码风格纪律

1. **各层入口文件保持纯净**：
   - `server/server.go`、`service/service.go`、`biz/biz.go` 仅声明 `ProviderSet`；领域常量放 `biz/consts.go`，领域哨兵错误放 `biz/errors.go`（极简服务可将常量/错误留在 `biz.go`，但 `biz.go` 绝不放接口、Usecase 或辅助函数）。
   - `data/data.go` 仅承载 `ProviderSet`、`Data` 结构体、`NewData`、共享驱动/连接初始化及 `cleanup` 函数。
2. **请求 `context.Context` 全链路透传**：
   - 从 transport 传入 `service` -> `biz` -> `data`，禁止在中途替换为 `context.Background()`。构造期一次性初始化可使用独立 context；后台协程由生命周期拥有者负责优雅关闭。
   - 持有外部连接的 Provider 返回 `cleanup func()` 交由 `bootstrap.Runtime.Run` 统一回收，构造中途失败须尽早释放已获取资源。
3. **错误只在改变语义的层转换一次**：
   - 领域源服务的 `data` 层将底层驱动错误转为 `biz` 领域哨兵错误（用 `errors.Join` 保留根因），**不构造公共 Proto/Kratos 错误**；
   - 编排服务的下游 RPC 调用直接原样返回下游生成的结构化协议错误，不拆成无业务消费的中转哨兵变量；
   - `service` 层通过同文件无状态私有映射函数调用 `servora/transport/errors.Map`，统一完成取消/超时归因、对外 Proto `ErrorReason` 编码与下游故障隔离。
   - 请求失败由传输层日志中间件统一记录，`biz`/`data` 不重复打印 `Error` 日志；日志严禁输出明文密码、令牌、密钥或未脱敏敏感资料。
4. **三大代码风格铁律**：
   - **私有方法先看复用性**：写任何私有函数前先判断是否在多处复用或具备独立清晰语义；只在单处顺序调用的碎片逻辑直接内联，避免把简单流程切得支离破碎。
   - **不对无意义变量做 `nil` 判断**：值类型、上下文已保证非空的局部变量或刚构造的对象，不要机械堆砌防御式 `if x == nil`。
   - **严禁为单元测试定义无必要的私有方法和变量**：不在生产代码中为了单测硬加全局钩子变量（如 `var nowFunc = time.Now`）或多余私有方法；生产代码必须保持 `CGO_ENABLED=0` 可编译（`mattn/go-sqlite3` 仅限 `*_test.go` 使用）。

---

## 5. 按任务场景加载参考文档

| 任务场景 | 读取参考文档 |
| --- | --- |
| 编写或审查 `cmd/server`、`server`、`service`、`biz`、`data` 各文件应写什么代码、**文件内严格的代码排列顺序**与非 Proto 原生 HTTP 端点标准拆法 | [`references/layer-files-and-order.md`](references/layer-files-and-order.md) |
| 消费 Servora AIP CRUD 伴随代码（`ResourcePlan`、`PreparedCreate/Update`、`ListFields`、`ResourceMapper`、`ClearHelper`、软删除）及各层单测/集成测试规范 | [`references/crud-and-testing.md`](references/crud-and-testing.md) |
