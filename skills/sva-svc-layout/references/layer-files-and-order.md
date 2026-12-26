# 每层文件职责与代码排列顺序指南

本文档定义 `app/<name>/service/` 内各层每个文件的具体职责、**文件内严格的代码段落排列顺序**以及通用最小骨架。文中 `<org>`、`<project>`、`<domain>`、`Xxx` 为通用占位符。

## 目录

1. [`cmd/server/` 启动与依赖装配层](#1-cmdserver-启动与依赖装配层)
2. [`internal/server/` 传输装配层](#2-internalserver-传输装配层)
3. [`internal/service/` 入站接口适配层（含非 Proto 原生 HTTP 拆法）](#3-internalservice-入站接口适配层含非-proto-原生-http-拆法)
4. [`internal/biz/` 领域用例层](#4-internalbiz-领域用例层)
5. [`internal/data/` 持久化与出站客户端层](#5-internaldata-持久化与出站客户端层)

---

## 1. `cmd/server/` 启动与依赖装配层

### 1.1 `cmd/server/main.go`

**固定代码顺序**：
1. `package main` 与 `import`（包含 `_ "go.uber.org/automaxprocs"`）
2. 包级变量（`Name`、`Version`、`flagconf`）
3. `init()`（仅绑定 `-conf` 命令行参数）
4. `newApp(rt *bootstrap.Runtime, ...)`（调用 `rt.NewApp(kratos.Server(...))`；当 `rt.Registrar` 非空时自动挂载服务注册，不手动重复传递 `Registrar` 或 `Discovery`）
5. `main()`（仅 `flag.Parse()` 与调用 `run()`）
6. `run() error`（构造 `bootstrap.NewRuntime` -> `bootstrap.Scan` 按需扫描配置对象，失败时通过 `errors.Join` 合并 `rt.Close` -> 调用 `rt.Run` 包裹 `wireApp`）

```go
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"

	"github.com/<org>/<project>/app/<name>/service/internal/data"
	dbv1 "github.com/Servora-Kit/servora/api/go/servora/infra/db/v1"
	serverv1 "github.com/Servora-Kit/servora/api/go/servora/transport/server/v1"
	"github.com/Servora-Kit/servora/bootstrap"
	k8sreg "github.com/Servora-Kit/servora/registry/k8s"
	"github.com/go-kratos/kratos/v3"
	"github.com/go-kratos/kratos/v3/transport/grpc"
	"github.com/go-kratos/kratos/v3/transport/http"

	_ "go.uber.org/automaxprocs"
)

var (
	Name     = "<name>.service"
	Version  = "dev"
	flagconf string
)

func init() {
	flag.StringVar(&flagconf, "conf", "./configs", "config path, eg: -conf ./configs")
}

func newApp(rt *bootstrap.Runtime, gs *grpc.Server, hs *http.Server, _ *data.Data) *kratos.App {
	return rt.NewApp(kratos.Server(gs, hs))
}

func main() {
	flag.Parse()
	if err := run(); err != nil {
		panic(err)
	}
}

func run() error {
	rt, err := bootstrap.NewRuntime(
		flagconf,
		bootstrap.Name(Name),
		bootstrap.Version(Version),
		bootstrap.WithRegistry(k8sreg.Driver()),
	)
	if err != nil {
		return err
	}

	serverCfg := &serverv1.Server{}
	dbCfg := &dbv1.Database{}
	if err := bootstrap.Scan(rt, serverCfg, dbCfg); err != nil {
		return errors.Join(fmt.Errorf("scan <name> configs: %w", err), rt.Close(context.Background()))
	}

	return rt.Run(func() (*kratos.App, func(), error) {
		return wireApp(rt, serverCfg, dbCfg)
	})
}
```

### 1.2 `cmd/server/wire.go`

**固定代码顺序**：
1. `//go:build wireinject` 与 `// +build wireinject`
2. `package main` 与 `import`（框架基础 Provider 固定自 `github.com/Servora-Kit/servora/wire` 导入）
3. `func wireApp(...) (*kratos.App, func(), error)`，内部 `wire.Build(...)` 严格按由底向上依赖方向排列：
   `svrwire.ProviderSet` -> `data.ProviderSet` -> `biz.ProviderSet` -> `internalservice.ProviderSet` -> `server.ProviderSet` -> `newApp`

```go
//go:build wireinject
// +build wireinject

package main

import (
	"github.com/<org>/<project>/app/<name>/service/internal/biz"
	"github.com/<org>/<project>/app/<name>/service/internal/data"
	"github.com/<org>/<project>/app/<name>/service/internal/server"
	internalservice "github.com/<org>/<project>/app/<name>/service/internal/service"
	dbv1 "github.com/Servora-Kit/servora/api/go/servora/infra/db/v1"
	serverv1 "github.com/Servora-Kit/servora/api/go/servora/transport/server/v1"
	"github.com/Servora-Kit/servora/bootstrap"
	svrwire "github.com/Servora-Kit/servora/wire"
	"github.com/go-kratos/kratos/v3"
	"github.com/google/wire"
)

func wireApp(
	rt *bootstrap.Runtime,
	serverCfg *serverv1.Server,
	dbCfg *dbv1.Database,
) (*kratos.App, func(), error) {
	panic(wire.Build(
		svrwire.ProviderSet,
		data.ProviderSet,
		biz.ProviderSet,
		internalservice.ProviderSet,
		server.ProviderSet,
		newApp,
	))
}
```

修改后运行 `just wire` 刷新 `wire_gen.go`，严禁手改 `wire_gen.go`。

> 若服务包含纯离线 CLI 工具（如 `cmd/keygen/main.go`）以及 `cmd/server/config_test.go`，直接使用 `servora/config.Load` + `config.Scan`，**不要构造伪 `&bootstrap.Runtime{}`**。

### 1.3 `cmd/server/config_test.go`

清空关联环境变量后加载 `../../configs`，通过 `servora/config.Load` + `config.Scan` 断言默认端口、服务发现地址、`api_docs` 路径与各组件占位符展开值全部符合预期。

---

## 2. `internal/server/` 传输装配层

仅按实际启用的协议拆分生产文件：`server.go`、`http.go`、`grpc.go`、`nats.go` 等（测试文件同包存在）。

### 2.1 `internal/server/server.go`

**纯净约束**：除 `var ProviderSet = wire.NewSet(...)` 外，**不定义任何业务构造函数或 Handler 方法**。

```go
package server

import "github.com/google/wire"

// ProviderSet wires transport servers and shared middleware providers.
var ProviderSet = wire.NewSet(
	NewHTTPServer,
	NewGRPCServer,
)
```

### 2.2 `internal/server/http.go` 与 `grpc.go` / `nats.go`

**固定代码顺序**：
1. `package server` 与 `import`
2. 必要传输层常量（如 NATS 流保留时间默认值；无则省略）
3. `NewHTTPServer` / `NewGRPCServer` / `NewNATSServer` 构造函数：
   - 装配 `WithConfig`、`WithObservability`；
   - HTTP 挂载健康探针 `svrhttp.WithHealthCheck(health.NewHandler())`（边缘网关不向公网转发 `/healthz`、`/readyz`、`/metrics`）；
   - 对外 HTTP 服务通过 `svrhttp.WithAPIDocsData(assets.OpenAPI)` 内嵌 OpenAPI 文档（不在配置里硬编码磁盘路径）；纯内部服务不挂载；
   - 挂载通用中间件（认证、审计、鉴权等）；
   - 在 `WithServices` 中注册生成的服务实现，或以一行 `s.Handle(...)` 挂载 `service` 层提供的原生 HTTP Handler。

```go
package server

import (
	"log/slog"

	domainv1 "github.com/<org>/<project>/api/gen/go/<project>/<domain>/v1"
	"github.com/<org>/<project>/app/<name>/service/internal/assets"
	"github.com/<org>/<project>/app/<name>/service/internal/service"
	obsv1 "github.com/Servora-Kit/servora/api/go/servora/obs/v1"
	serverv1 "github.com/Servora-Kit/servora/api/go/servora/transport/server/v1"
	"github.com/Servora-Kit/servora/obs/metrics"
	svrhttp "github.com/Servora-Kit/servora/transport/server/http"
	"github.com/Servora-Kit/servora/transport/server/http/health"
	khttp "github.com/go-kratos/kratos/v3/transport/http"
)

func NewHTTPServer(
	c *serverv1.Server,
	obs *obsv1.Observability,
	m *metrics.Metrics,
	xxxSvc *service.XxxService,
	l *slog.Logger,
) (*khttp.Server, error) {
	return svrhttp.NewServer(
		svrhttp.WithConfig(c.GetHttp()),
		svrhttp.WithObservability(obs, m, l.With("scope", "<name>/server/http")),
		svrhttp.WithHealthCheck(health.NewHandler()),
		svrhttp.WithAPIDocsData(assets.OpenAPI),
		// svrhttp.WithMiddleware(...), // 按需挂载通用认证、审计、鉴权中间件（注意选项名为单数 WithMiddleware）
		svrhttp.WithServices(func(s *khttp.Server) {
			domainv1.RegisterXxxServiceHTTPServer(s, xxxSvc)
		}),
	)
}
```

对于异步消息消费传输（如 `nats.go`），仅做消息反序列化与订阅配置，解码后的领域批次直接交给 `service` 层适配方法（如 `events.IngestEvents(ctx, decoded)`），不在 `server` 写落库或业务分支。

---

## 3. `internal/service/` 入站接口适配层（含非 Proto 原生 HTTP 拆法）

### 3.1 `internal/service/service.go` 与 `errors.go`

- `service.go`：**仅声明 `var ProviderSet = wire.NewSet(...)`**。
- `errors.go`（可选）：存放同包多个服务文件复用的 `terrors.Map` 领域错误映射基函数与公共身份/ID 提取助手。

### 3.2 `internal/service/<domain>.go`

**固定代码顺序**：
1. `package service` 与 `import`
2. 必要常量（无则省略，不留空块）
3. `type XxxService struct`（嵌入 `<domain>v1.UnimplementedXxxServiceServer`，持有 `*biz.XxxUsecase` 与构造期一次性创建的 `*corecrud.ResourcePlan[*<domain>v1.Xxx]`）
4. `func NewXxxService(uc *biz.XxxUsecase) *XxxService`（如无出错分支直接返回结构体指针，不写无意义的 `if uc == nil` 检查）
5. 导出 RPC 适配方法（按 CRUD 或契约顺序排列：校验请求非空/格式 -> 调用 `ParseXxxName` 解析资源名 -> 调用 `s.plan.Prepare*` -> 调用 `s.uc.*` -> 失败时经 `xxxError(ctx, err)` 映射 -> 成功时经 `s.plan.ToResponse` / `ToResponses` 出站）
6. 同文件无状态私有错误映射函数（`func xxxError(ctx context.Context, err error) error`）

```go
package service

import (
	"context"
	"errors"

	domainv1 "github.com/<org>/<project>/api/gen/go/<project>/<domain>/v1"
	"github.com/<org>/<project>/app/<name>/service/internal/biz"
	corecrud "github.com/Servora-Kit/servora/crud"
	terrors "github.com/Servora-Kit/servora/transport/errors"
	kerrors "github.com/go-kratos/kratos/v3/errors"
)

// XxxService adapts <project>.<domain>.v1.XxxServiceServer to biz.XxxUsecase.
type XxxService struct {
	domainv1.UnimplementedXxxServiceServer
	uc   *biz.XxxUsecase
	plan *corecrud.ResourcePlan[*domainv1.Xxx]
}

// NewXxxService constructs XxxService.
func NewXxxService(uc *biz.XxxUsecase) *XxxService {
	return &XxxService{
		uc:   uc,
		plan: corecrud.MustBuildResourcePlan[*domainv1.Xxx](domainv1.XxxCRUDDescriptor()),
	}
}

func (s *XxxService) GetXxx(ctx context.Context, req *domainv1.GetXxxRequest) (*domainv1.Xxx, error) {
	name, err := domainv1.ParseXxxName(req.GetName())
	if err != nil {
		return nil, err
	}
	res, err := s.uc.GetXxx(ctx, name)
	if err != nil {
		return nil, xxxError(ctx, err)
	}
	return s.plan.ToResponse(res)
}

func xxxError(ctx context.Context, err error) error {
	return terrors.Map(ctx, err, nil, func(err error, _ *kerrors.Error) *kerrors.Error {
		if errors.Is(err, biz.ErrXxxNotFound) {
			return domainv1.ErrorXxxErrorReasonNotFound("resource not found")
		}
		return kerrors.InternalServer("INTERNAL", "internal server error")
	})
}
```

### 3.3 非 Proto 原生 HTTP 端点的标准拆法（如 OCI `/v2/token`、Webhook 回调）

不要新建 `internal/zotauth/` 之类的大杂烩子包，也不要把处理器或构造函数塞进 `internal/server/`，而是严格落入标准四层：

| 层级与文件 | 承担职责 |
| --- | --- |
| `internal/service/registry_token.go` | 定义 `RegistryTokenService`（实现 `http.Handler` / `ServeHTTP`），仅做入站 HTTP 方法校验、解析 `BasicAuth` 与 `scope` 查询参数、调用 `biz.RegistryTokenUsecase`，以及按 OCI 规范写回 JSON 响应或 `401 WWW-Authenticate` 响应头；注册入 `service/service.go` 的 `ProviderSet` |
| `internal/biz/registry_token.go` | 持有轻量内存 JWT Signer、鉴权判定逻辑与 `RegistryTokenUsecase`；通过抽象 Repo 接口触发机器凭据换票或权限校验 |
| `internal/data/registry_token_repo.go`（或对应客户端文件） | 承载出站 HTTP 换票请求（如调 `identity.service` `/oauth/token`）；若本服务自身查询镜像仓库也需要只读短期票据，在 `data` 层私有 `http.RoundTripper` 中调用 Signer 透明注入 `Authorization` 头 |
| `internal/server/http.go` | 仅保留一行 `s.Handle("/v2/token", registryTokenSvc)`（按需包裹通用审计中间件），`server/server.go` 保持纯 `ProviderSet` |

---

## 4. `internal/biz/` 领域用例层

### 4.1 `biz.go`、`consts.go`、`errors.go`

- `biz.go`：**仅声明 `var ProviderSet = wire.NewSet(...)`**，不放接口、用例实现或业务辅助函数。
- `consts.go`（按需）：领域常量。
- `errors.go`（按需）：领域哨兵错误（`var ErrNotFound = errors.New(...)`）。

### 4.2 `internal/biz/<domain>.go`

**严格代码顺序**：
1. `package biz` 与 `import`（**绝不 import `service`、`data`、Ent 或 SQL 驱动**）
2. 必要常量 / 变量或成对枚举存储转换函数（`<Enum>ToStorage` / `<Enum>FromStorage`；无则不建占位）
3. `type XxxRepo interface`（仅定义本领域真实需要的数据端口）
4. `type XxxUsecase struct`（持有 `XxxRepo` 接口及按需生成的下游 `pb.YyyServiceClient` 接口）
5. `func NewXxxUsecase(...) *XxxUsecase`
6. `(uc *XxxUsecase)` 导出用例方法
7. 确有复用价值的私有领域辅助函数

```go
package biz

import (
	"context"
	"strings"

	domainv1 "github.com/<org>/<project>/api/gen/go/<project>/<domain>/v1"
	corecrud "github.com/Servora-Kit/servora/crud"
)

// XxxRepo defines persistence operations required by XxxUsecase.
type XxxRepo interface {
	Create(ctx context.Context, item *domainv1.Xxx) (*domainv1.Xxx, error)
	Get(ctx context.Context, id string) (*domainv1.Xxx, error)
	List(ctx context.Context, query corecrud.ListQuery) (corecrud.ListResult[*domainv1.Xxx], error)
	Update(ctx context.Context, id string, prepared corecrud.PreparedUpdate[*domainv1.Xxx], newEtag string) (*domainv1.Xxx, error)
}

// XxxUsecase orchestrates domain rules and lifecycle transitions for Xxx.
type XxxUsecase struct {
	repo XxxRepo
}

// NewXxxUsecase constructs XxxUsecase.
func NewXxxUsecase(repo XxxRepo) *XxxUsecase {
	return &XxxUsecase{repo: repo}
}

func (uc *XxxUsecase) CreateXxx(ctx context.Context, name domainv1.XxxName, prepared corecrud.PreparedCreate[*domainv1.Xxx]) (*domainv1.Xxx, error) {
	res := prepared.Resource()
	if strings.TrimSpace(res.GetDisplayName()) == "" {
		return nil, ErrInvalidArgument
	}
	res.Name = name.MustFormat()
	res.Etag = corecrud.NewETag()
	return uc.repo.Create(ctx, res)
}
```

---

## 5. `internal/data/` 持久化与出站客户端层

### 5.1 `internal/data/data.go`

**固定代码顺序**：
1. `package data` 与 `import`（Ent 驱动与事务辅助统一来自 `github.com/Servora-Kit/servora/infra/entgo`）
2. `var ProviderSet = wire.NewSet(...)`（注册驱动、客户端、`NewData`、各 `NewXxxRepo` 与下游 gRPC 拨号构造器）
3. `type Data struct`（聚合共享连接与配置）
4. `func NewData(...) *Data`
5. 共享驱动/连接/拨号初始化函数（如 `NewEntDriver` 调用 `entdriver.NewDriver(config)`、`NewDBClient` 返回 `cleanup func()`、`NewDialer` 返回 `cleanup func()`；跨表事务在 Repo 内使用 `entdriver.InTx(ctx, r.ent.Tx, func(tx *entmodel.Tx) error { ... })`）

```go
package data

import (
	"log/slog"

	"entgo.io/ent/dialect"
	entmodel "github.com/<org>/<project>/app/<name>/service/internal/data/ent"
	dbv1 "github.com/Servora-Kit/servora/api/go/servora/infra/db/v1"
	entdriver "github.com/Servora-Kit/servora/infra/entgo"
	"github.com/google/wire"
)

var ProviderSet = wire.NewSet(
	NewEntDriver,
	NewDBClient,
	NewData,
	NewXxxRepo,
)

type Data struct {
	ent *entmodel.Client
}

func NewData(entClient *entmodel.Client) *Data {
	return &Data{ent: entClient}
}

func NewEntDriver(cfg *dbv1.Database) (dialect.Driver, error) {
	return entdriver.NewDriver(cfg)
}

func NewDBClient(drv dialect.Driver, l *slog.Logger) (*entmodel.Client, func(), error) {
	client := entmodel.NewClient(entmodel.Driver(drv))
	cleanup := func() {
		if err := client.Close(); err != nil {
			l.Error("failed to close ent client", "error", err)
		}
	}
	return client, cleanup, nil
}
```

### 5.2 下游单服务 gRPC 客户端文件（`<downstream>_client.go`）

直接调用 `servora/transport/client/grpc.DialClient` 构造生成的 `pb.YyyServiceClient`，由 `data.ProviderSet` 注入 `biz`，不写无意义的一对一 Repo 透传层：

```go
package data

import (
	identityv1 "github.com/<org>/<project>/api/gen/go/<project>/identity/v1"
	grpcclient "github.com/Servora-Kit/servora/transport/client/grpc"
)

const identityServiceName = "identity.service"

func NewIdentityUserClient(dialer *grpcclient.Dialer) (identityv1.UserServiceClient, error) {
	return grpcclient.DialClient(dialer, identityServiceName, identityv1.NewUserServiceClient)
}
```

### 5.3 持久化仓储实现（`internal/data/<resource>_repo.go`）

**严格代码顺序**：
1. `package data` 与 `import`（可 import `biz`）
2. 私有结构体 `type xxxRepo struct`（持有 `*ent.Client` / `*Data` 及构造期一次构建的 `listFields`、`mapper`、`clear`）
3. `func NewXxxRepo(d *Data) (biz.XxxRepo, error)`（**返回 `biz.XxxRepo` 接口**，构造期初始化 CRUD 适配器）
4. `(r *xxxRepo)` 实现 `biz.XxxRepo` 接口方法
5. 私有映射辅助或底层驱动错误转 `biz.Err*` 函数（用 `errors.Join` 保留根因，绝不在此层返回 Kratos/Proto 公共错误）

```go
package data

import (
	"context"
	"errors"
	"fmt"

	domainv1 "github.com/<org>/<project>/api/gen/go/<project>/<domain>/v1"
	"github.com/<org>/<project>/app/<name>/service/internal/biz"
	entmodel "github.com/<org>/<project>/app/<name>/service/internal/data/ent"
	"github.com/<org>/<project>/app/<name>/service/internal/data/ent/xxx"
	corecrud "github.com/Servora-Kit/servora/crud"
	crudmapper "github.com/Servora-Kit/servora/crud/mapper"
	entcrud "github.com/Servora-Kit/servora/infra/entgo/crud"
)

type xxxRepo struct {
	ent        *entmodel.Client
	listFields *entcrud.ListFields[*entmodel.Xxx]
	mapper     *crudmapper.ResourceMapper[*domainv1.Xxx, entmodel.Xxx]
	clear      *entcrud.ClearHelper
}

func NewXxxRepo(d *Data) (biz.XxxRepo, error) {
	listFields, err := entcrud.NewListFields[*entmodel.Xxx](
		entcrud.Columns(xxx.ValidColumn),
		entcrud.Bind(domainv1.XxxFields.CreateTime, xxx.FieldCreateTime).Filter().Order(),
		entcrud.DefaultOrder(domainv1.XxxFields.CreateTime, corecrud.OrderDescending),
		entcrud.CursorKey[string](xxx.FieldID, corecrud.OrderAscending),
	)
	if err != nil {
		return nil, fmt.Errorf("build Xxx ListFields: %w", err)
	}
	mapper, err := crudmapper.NewResourceMapper[*domainv1.Xxx, entmodel.Xxx](
		crudmapper.WithResourceName(func(po *entmodel.Xxx) (string, error) {
			return domainv1.NewXxxName(po.ID).Format()
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("build Xxx ResourceMapper: %w", err)
	}
	clearHelper, err := entcrud.NewClearHelper()
	if err != nil {
		return nil, fmt.Errorf("build Xxx ClearHelper: %w", err)
	}
	return &xxxRepo{
		ent:        d.ent,
		listFields: listFields,
		mapper:     mapper,
		clear:      clearHelper,
	}, nil
}

func (r *xxxRepo) Get(ctx context.Context, id string) (*domainv1.Xxx, error) {
	po, err := r.ent.Xxx.Get(ctx, id)
	if err != nil {
		if entmodel.IsNotFound(err) {
			return nil, errors.Join(biz.ErrXxxNotFound, err)
		}
		return nil, err
	}
	return r.mapper.ToDTO(po)
}
```
