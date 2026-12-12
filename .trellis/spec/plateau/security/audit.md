# 平台审计运行时

适用于 `plateau/security/audit`、`plateau/security/audit/kafka`、审计配置契约与服务端中间件装配。

## Scenario: 控制面 RPC 自动审计、鉴权拒绝捕获与显式富化

### 1. Scope / Trigger

- Trigger：为平台微服务声明审计规则注解、挂载 `audit.Server` 中间件、在免鉴权认证流程中补充审计主体/目标，或编解码 CloudEvents Kafka 记录。

### 2. Signatures

- Proto 契约：
  - `servora/security/audit/v1/annotations.proto`（位于 `buf.build/servora/servora`）：`AuditMode`（`UNSPECIFIED`/`DISABLED`/`ENABLED`）、`AuditCategory`（`UNSPECIFIED`/`AUTHN`/`RESOURCE`/`AUTHZ`）、`AuditRule`（extension `50100` `rule` / `50101` `service_default`）。
  - [config.proto](../../../../proto/plateau/security/audit/v1/config.proto)：`message AuditEmitter`（`section = true` 对应 `audit_emitter:` 段，默认 `backend = "noop"`、`topic = "plateau.audit.events"`）。
- 生成器：`github.com/Servora-Kit/servora/cmd/protoc-gen-servora-audit` 输出 `audit_rules.gen.go` 与防御性克隆的 `AuditRules()`。
- 运行时核心接口（[security/audit](../../../../security/audit/auditor.go)）：
  - `type Auditor interface { Emit(ctx context.Context, event cloudevents.Event) error }`
  - `New(cfg *auditconfpb.AuditEmitter, logger *slog.Logger, opts ...Option) (Auditor, error)`（内置 `Noop`、`NewStdout`、`NewLog`、`Multi`；外部后端通过 `WithBackend(name string, fn BackendFunc)` 注册）
  - `Server(auditor Auditor, opts ...rules.Option[*auditpb.AuditRule]) middleware.Middleware`
  - `HTTPHandler(auditor Auditor, eventType, category string, opts ...HTTPOption) func(http.Handler) http.Handler`
  - `NewEvent(ctx context.Context, opts ...EventOption) cloudevents.Event` 与 `SetJSONProtoData(e *cloudevents.Event, msg proto.Message) error`（请求客户端元数据提取委托 `servora/transport/clientmeta`）
  - `SetActor(ctx context.Context, actor security.Actor)` / `SetResource(ctx context.Context, resourceType, resourceName string)`；`SetDetail` / `SetError` / `SetEventOverride` / `Skip`
  - `ExtractResource(msg proto.Message) (resourceType, resourceName string)` / `RedactClone(msg proto.Message) proto.Message`
- Kafka 审计后端与协议绑定（[security/audit/kafka](../../../../security/audit/kafka/kafka.go)）：
  - `NewDefault(cfg *auditconfpb.AuditEmitter, client *kgo.Client, l *slog.Logger) (audit.Auditor, error)` / `Backend(client *kgo.Client) audit.Option` / `New(client *kgo.Client, cfg Config) (audit.Auditor, error)`（借用 `servora/infra/kafka` 构造的 `*kgo.Client`，不接管关闭生命周期）
  - `EncodeRecord(topic string, event cloudevents.Event, mode Mode) (*kgo.Record, error)` / `DecodeRecord(record *kgo.Record) (*cloudevents.Event, error)`

### 3. Contracts

- **CloudEvents v1.0 标准与扩展属性**：
  - 标准属性：`specversion = "1.0"`、`id = <UUIDv7>`、`time = <UTC>`、`source = "//" + appName`、`type`（默认 `"plateau.audit.rpc.v1"`，403 拒绝为 `"plateau.security.authz.denied.v1"`）、`subject = <RPC operation>`。
  - 扩展属性：`category`、`actortype`（`human`/`service_account`/`service`/`anonymous`）、`actorid`、`clientid`、`resourcetype`、`resourcename`、`outcome`、`errorcode`、`errormessage`（`<500` 保留结构化业务错误消息，5xx 统一脱敏为 `"internal server error"`）、`traceparent` / `tracestate`（只要 `SpanContext.IsValid()` 即写入）、`requestid`、`clientip`、`useragent`、`partitionkey`。
  - `data`：对请求消息执行 `RedactClone` 后再序列化为规范 ProtoJSON，绝不修改调用方原始请求对象。
- **中间件顺序契约**：
  - 必须位于 `AuthN` 之后、`AuthZ`（`openfga.Server`）之前：`AuthN -> Audit -> AuthZ -> Handler`。
  - 当下游返回 `SECURITY_ERROR_REASON_PERMISSION_DENIED`（403）时，即使方法规则为 `AUDIT_MODE_DISABLED` 也会自动发出 `authz` 拒绝事件。
- **Kafka 异步非阻塞投递**：`security/audit/kafka` 的 `Emit` 使用 `context.WithoutCancel(ctx)` 配合 `kgo.Client.TryProduce` 异步提交，不阻塞主请求。

### 4. Tests Required

- `GOWORK=off go test -race -count=1 ./security/audit/...`。

### 5. Correct Assembly

```go
ms = append(
    ms,
    session.Server(authn, rules.WithFuncs(pb.AuthnRules)),
    audit.Server(auditor, rules.WithFuncs(pb.AuditRules)),
    openfga.Server(authorizer, rules.WithFuncs(pb.AuthzRules)),
)
```
