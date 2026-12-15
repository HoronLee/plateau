# Servora Proto CLI 代码生成插件与运行时：技术设计

[产品需求与验收](prd.md) · [实施计划](implement.md) · [插件与代码生成调研](research/proto-cli-codegen.md)

状态：已收敛待审。全部变更收敛于 `../servora` 单仓内，严守核心根模块零重型第三方依赖红线；`servora.cli.v1` 采用极简纯结构 16 字段契约，文案与弃用状态 100% 由 `.proto` 注释及原生 `deprecated` 推导，客户端个性化定制统一通过宿主挂载钩子完成。

## 1. 模块归属与根模块纯度隔离（R1）

| 路径（`../servora/`） | 归属 Go Module | 职责与依赖约束 |
| --- | --- | --- |
| `proto/servora/cli/v1/cli.proto` | BSR `buf.build/servora/servora` | 公开 CLI 注解契约（`506xx` 号段） |
| `api/go/servora/cli/v1/cli.pb.go` | 根 `go.mod` (`package clipb`) | 由 `just gen` 生成的注解 Go 类型 |
| `cmd/protoc-gen-servora-cli/` | 根 `go.mod` (`tool` 块) | 代码生成插件，复用 `codegen/{optionmerge,ruleplan,plugintest}` |
| `cli/` | 根 `go.mod` | 零新增第三方依赖核心运行时（仅复用标准库、`protobuf`、`grpc`、`kratos/v3`、`protovalidate`、`golang.org/x/term`；YAML 编解码复用 Kratos v3 已注册编解码器） |
| `cli/cobra/` | 独立子模块 `cli/cobra/go.mod` | 仅依赖 `servora` 根模块 + `spf13/cobra` + `spf13/pflag`，接入 `scripts/gomod.{sh,ps1}` 锁版本校验 |

> 采用“根模块零外部依赖描述符 `cli/` + 独立子模块 `cli/cobra/`”而非直接在 `*_cli.pb.go` 中 import `spf13/cobra`：既保证任何生成至 `api/go/` 的公开 Proto 不破坏 `servora` 根模块纯度，也使根模块内的 `plugintest.AssertGeneratedGoTests` 沙箱单测无需引入第三方 CLI 框架即可完成全链路编译与行为验证。

## 2. 对标 `gh` / `tea` 的 80/20 模型与 `506xx` 扩展号段（R1；AC1）

### 2.1 80/20 分工定位
成熟的云/服务端终端工具（如 GitHub `gh`、Gitea `tea`）均由两层组成：80% 是将服务端资源接口映射为终端子命令树、Flag 解析与结构化输出；20% 是本地登录态管理（如 `gh auth login`、`tea login add`）、多环境切换与复合工作流。

`protoc-gen-servora-cli` + `servora/cli/cobra` 精准负责零手写自动生成 80% 的远程 gRPC 客户端命令树，仅生成 `<Service>CLIClient` 窄接口与 `Register<Service>CLIClient` 注册函数（不提供进程内 `CLIServer`）。宿主程序通过惰性 `ClientProvider` 注入连接地址与认证 Metadata，并可在同一 `*cobra.Command` 根节点下并排挂载手写本地命令。

### 2.2 全仓 Extension 号段盘点与 `506xx` 分配

遵循 `servora` 规范（`annotation` 号段按命名空间从 `5xx00` 起：方法/消息使用 `+0`，服务/字段使用 `+1`，同宿主第二扩展顺延 `+2`），全仓真实 `.proto` 已占用号段如下：

| 命名空间号段 | Proto 包名 | 宿主 Options 类型 | 已占用字段与编号 |
| --- | --- | --- | --- |
| `501xx` | `servora.security.audit.v1` | `MethodOptions` / `ServiceOptions` | `rule = 50100` / `service_default = 50101` |
| `502xx` | `servora.security.authz.v1` | `MethodOptions` / `ServiceOptions` | `rule = 50200` / `service_default = 50201` |
| `503xx` | `servora.security.authn.v1` | `MethodOptions` / `ServiceOptions` | `rule = 50300` / `service_default = 50301` |
| `504xx` | `servora.conf.v1`（及 Plateau `mcp.v1`） | `Message`/`Field`（`Method`/`Service`） | `section = 50400`, `section_key = 50402`, `field = 50401`（MCP `50400`/`50401`） |
| `505xx` | `servora.errors.v1` | `EnumOptions` / `EnumValueOptions` | `default_code = 50500` / `code = 50501` |
| `54123..54126` / `90102` | `servora.redact.v3` | `File/Service/Method/Message/FieldOptions` | `file_skip = 90102`，其余 `54123..54126` |
| **`506xx`（新增）** | **`servora.cli.v1`** | `Method` / `Service` / `Field` | **Method `rule = 50600` (`+0`)；Service `service_default = 50601` (`+1`), `service = 50602` (`+2`)；Field `field = 50601` (`+1`)** |

## 3. 零配置默认推导机制与极简纯结构 `cli.proto`（R1；AC1）

### 3.1 零配置默认推导对照表

除显式开启生成的 `mode` 外，全部文档文案、弃用状态与绝大部分命令结构均直接从既有 `.proto` 源码与标准 AIP / `buf.validate` 注解推导，标准业务服务仅需在 `service` 上写 **1 行** `service_default` 即可开箱生成完整 CLI：

| Cobra / pflag 属性 | 默认自动推导来源（零 `servora.cli.v1` 注解） | 覆写途径 |
| --- | --- | --- |
| 服务命令名 (`Command.Use`) | `service` 名称剥离 `Service` 后缀转 `kebab-case`（如 `ProjectService` $\rightarrow$ `project`） | Proto `service.use` 或 `service.flat` |
| 方法子命令名 (`Command.Use`) | `rpc` 名称剥离关联资源词干（优先取 `google.api.resource` `singular`/`plural`，回退服务名前缀）转 `kebab-case`（如 `ListProjects` $\rightarrow$ `list`、`GetProject` $\rightarrow$ `get`、`UndeleteProject` $\rightarrow$ `undelete`） | Proto `rule.use` |
| 命令简述 / 详述 (`Short` / `Long`) | **唯一来源**：直接提取 `service` / `rpc` 的 Proto Leading Comments（首句/首行作为 `Short`，多段全文作为 `Long`） | 宿主 `cmd` 经 `clicobra.WithCommandHook` / `WithServiceHook` 覆盖 |
| Flag 名称与说明 (`Flag.Name` / `Usage`) | 请求字段路径转点分 `kebab-case`（如 `--project.display-name`）；字段 Leading/Trailing 注释作 `Usage`，并自动拼接 `(google.api.resource_reference)` / `pattern` 格式提示（如 `organizations/{organization}`） | 改名/短参走 Proto `field.name` / `field.shorthand`；文案定制走宿主 `WithCommandHook` |
| 弃用状态 (`Deprecated`) | **唯一来源**：直接读取 Proto 原生 `option deprecated = true;` / `[deprecated = true]`（生成默认弃用提示） | 需定制替代命令提示时走宿主 `WithCommandHook` |
| 只读裁剪与必填提示 | `(google.api.field_behavior) = OUTPUT_ONLY` 自动跳过不生成 Flag（AIP `Update` 资源顶层 `etag` 例外）；`IDENTIFIER` 在 `Create` 子消息自动隐藏；`REQUIRED` 与 `buf.validate` 非空约束自动在帮助中标记必填并本地校验 | 非 `OUTPUT_ONLY` 字段仍需隐藏时写 Proto `field.omit = true` |
| 默认位置参数 (`Command.Args`) | 未显式填 `args` 时，自动从 `(google.api.http)` 单资源路径变量或 AIP 主键识别目标字段（如 `Get`/`Delete`/自定义动作的 `name`，或 `Update` 的 `<resource>.name`），兼支持位置参数与 `--flag` | 非标准 RPC 需自定义位置参数顺序时写 Proto `rule.args` |
| 高危二次确认 (`confirm`) | 未填时，对 `(google.api.http)` 含 `delete` 谓词或方法名以 `Delete` / `BatchDelete` 开头的 RPC **默认开启确认保护**，其余默认关闭 | Proto `optional bool confirm` 显式设 `true` 或 `false` 覆写 |

**1 行注解最小用法示例**：

```proto
// ProjectService 管理租户项目生命周期。
service ProjectService {
  option (servora.cli.v1.service_default) = {mode: CLI_MODE_ENABLED};

  // ListProjects 分页查询组织下的项目。
  rpc ListProjects(ListProjectsRequest) returns (ListProjectsResponse) {
    option (google.api.http) = {get: "/v1/{parent=organizations/*}/projects"};
  }

  // UpdateProject 局部更新项目属性。
  rpc UpdateProject(UpdateProjectRequest) returns (Project) {
    option (google.api.http) = {patch: "/v1/{project.name=projects/*}" body: "project"};
  }

  // DeleteProject 删除指定项目（由 HTTP delete 自动推导开启高危确认与位置参数 name）。
  rpc DeleteProject(DeleteProjectRequest) returns (Project) {
    option (google.api.http) = {delete: "/v1/{name=projects/*}"};
  }
}
```

### 3.2 `proto/servora/cli/v1/cli.proto` 终版定义

共 16 个纯结构控制字段（无 `short`/`long`/`usage`/`deprecated`/`example`、无 LRO、无表格列宽 DSL），严格满足 `optionmerge.Merge`（字段 1 固定为枚举 `mode`）与 `ruleplan.Build[*clipb.CommandRule]`（`MethodOptions.rule` 与 `ServiceOptions.service_default` 同类型）：

```proto
syntax = "proto3";

package servora.cli.v1;

import "google/protobuf/descriptor.proto";

option go_package = "github.com/Servora-Kit/servora/api/go/servora/cli/v1;clipb";

// CliMode 定义 RPC 方法是否生成 CLI 子命令（固定为 CommandRule 1 号字段以适配 optionmerge.Merge）。
enum CliMode {
  CLI_MODE_UNSPECIFIED = 0; // 方法级继承 service_default；双侧均为 0 则不生成
  CLI_MODE_DISABLED = 1;    // 显式跳过该 RPC
  CLI_MODE_ENABLED = 2;     // 生成对应的 CLI 子命令
}

// ServiceRule 映射服务级父 *cobra.Command 的纯结构控制元数据。
// 帮助文案与弃用状态均由 Proto 注释与原生 option deprecated 自动推导。
message ServiceRule {
  string use = 1;              // 覆写 cobra.Command.Use 命令名
  repeated string aliases = 2; // 对应 cobra.Command.Aliases（如 ["projects"]）
  bool hidden = 3;             // 对应 cobra.Command.Hidden
  bool flat = 4;               // 为 true 时不创建服务命令组，直接把启用的 RPC 子命令挂载至父命令
}

// CommandRule 映射方法级叶子 *cobra.Command 的纯结构控制元数据。
// 帮助文案与弃用状态均由 Proto 注释与原生 option deprecated 自动推导。
message CommandRule {
  CliMode mode = 1;            // 暴露开关（optionmerge 字段 1 约定）
  string use = 2;              // 覆写 cobra.Command.Use 动词名
  repeated string aliases = 3; // 对应 cobra.Command.Aliases（如 ["ls"], ["rm"]）
  bool hidden = 4;             // 对应 cobra.Command.Hidden
  repeated string args = 5;    // 覆写默认推导的位置参数字段路径列表（如 ["name"]、["project.name"]）
  optional bool confirm = 6;   // 三态高危确认开关：未填时 Delete/HTTP delete 默认开启；显式 true/false 强制覆写
}

// FieldRule 映射请求消息字段到 *pflag.Flag 的纯结构控制元数据。
// 参数说明与弃用状态均由 Proto 字段注释、资源引用与原生 [deprecated = true] 自动推导。
message FieldRule {
  string name = 1;                   // 覆写 pflag.Flag.Name
  string shorthand = 2;              // 对应 pflag.Flag.Shorthand 单字符短参
  optional string default_value = 3; // 对应 pflag.Flag.DefValue 默认值字面量
  bool hidden = 4;                   // 对应 pflag.Flag.Hidden
  bool omit = 5;                     // 跳过非 OUTPUT_ONLY 字段，不生成 CLI Flag
  bool allow_file = 6;               // 允许通过 @filepath 读取本地文件内容（string 按 UTF-8，bytes 按原始字节，\@ 转义）
}

extend google.protobuf.MethodOptions {
  CommandRule rule = 50600;
}

extend google.protobuf.ServiceOptions {
  CommandRule service_default = 50601;
  ServiceRule service = 50602;
}

extend google.protobuf.FieldOptions {
  FieldRule field = 50601;
}
```

## 4. 编译期校验、参数绑定、自动 `FieldMask` 与宿主挂载（R1 至 R3；AC1 至 AC3）

### 4.1 编译期校验（`cmd/protoc-gen-servora-cli/validate.go`）
- `ValidateDeclared`：拒绝未知枚举值；禁止 `service_default` 设置 `use`/`aliases`/`args`；凡设置了附属属性但 `mode == CLI_MODE_UNSPECIFIED` 时立即报错（防 `optionmerge` 静默忽略）。
- `AcceptMerged`：拒绝 Client Streaming 与 Bidirectional Streaming RPC 启用 CLI；校验同命令组内 `use` + `aliases` 无碰撞；沿 `protoreflect.MessageDescriptor` 校验 `args` 路径存在且为单值标量/枚举；校验所有生成的 Flag 名与 `shorthand` 无重复且不占用保留全局参数（`output/o`、`file/f`、`json`、`header/H`、`timeout`、`yes/y`、`dry-run`、`help/h`）。

### 4.2 类型映射、四层合并与 AIP `Update` 自动 `FieldMask`
- **全类型映射**：标量、`optional`（仅 `Flag.Changed` 置指针）、枚举无歧义短名（大小写/连字符无关 + Tab 补全）、`repeated string` 用 `StringArray`、`map<K,V>` 按首个 `=` 解析、单值嵌套消息展开为点分 `kebab-case`（自引用环自动截断）、真实 `oneof` 运行期互斥校验、`Timestamp`（RFC3339 / `YYYY-MM-DD` / Unix 秒）与 `Duration` 解析。
- **四层合并优先级（低 $\rightarrow$ 高）**：`FieldRule.default_value` $\rightarrow$ `-f/--file <yaml|json|->` $\rightarrow$ `--json <payload|->` $\rightarrow$ 命令行显式 Flags 与位置参数；合并后先本地执行 `protovalidate.Validate(req)`。
- **AIP `Update` 自动 `FieldMask`**：识别顶层同时含 `google.api.resource` 单值消息字段 `R` 与 `google.protobuf.FieldMask` 字段 `M` 的请求。未显式传 `--update-mask` 时，经 `pflag.FlagSet.Visit` 收集 `flag.Changed == true` 集合并合入 `-f`/`--json` 原始键路径，排除资源 `IDENTIFIER`（`name`）与 `etag`，收敛 `map`/`repeated`/`Struct`/`Timestamp` 叶子路径写入 `update_mask`（显式传 `--project.description=""` 准确计入掩码）。

### 4.3 运行时流分离、语义化退出码与宿主挂载示例
- **流分离与降级**：非 TTY 或检测到 AI Agent 宿主环境变量时，自动禁止交互确认阻塞（高危未传 `--yes` 直接返回退出码 `4`）并默认输出紧凑 JSON；Server Streaming 默认按帧输出 NDJSON；`--dry-run` 经 `protoc-gen-redact` 规则脱敏后直接打印目标请求预览，零网络连接。
- **统一语义化退出码**：`0` 成功（含 `--dry-run`）；`1` 内部错误；`2` 参数缺失或校验失败（`INVALID_ARGUMENT`）；`3` 鉴权拒绝（`UNAUTHENTICATED` / `PERMISSION_DENIED`）；`4` 安全拦截或前置条件不满足（`FAILED_PRECONDITION` / `ABORTED`）；`5` 目标不存在（`NOT_FOUND`）；`6` 已存在冲突（`ALREADY_EXISTS`）；`7` 下游不可达或超时（`UNAVAILABLE` / `DEADLINE_EXCEEDED`）。

```go
func main() {
	rootCmd := &cobra.Command{Use: "myctl", Short: "应用命令行客户端"}

	// 1. 宿主自定义全局参数与手写本地命令（类似 gh auth / tea login）
	var addr string
	rootCmd.PersistentFlags().StringVar(&addr, "addr", "127.0.0.1:9000", "目标 gRPC 服务地址")
	rootCmd.AddCommand(newAuthCmd())

	// 2. 挂载 protoc-gen-servora-cli 生成的远程 gRPC 命令树（惰性拨号，--help / --dry-run 零网络连接）
	reg := cli.NewRegistry()
	projectv1.RegisterProjectServiceCLIClient(reg, func(ctx context.Context) (projectv1.ProjectServiceCLIClient, func(), error) {
		dialer, cleanup, err := clgrpc.NewDialer()
		if err != nil {
			return nil, nil, err
		}
		client, err := clgrpc.DialClient(dialer, addr, projectv1.NewProjectServiceClient)
		return client, cleanup, err
	})
	clicobra.Mount(rootCmd, reg,
		clicobra.WithServiceHook(func(serviceFullName string, cmd *cobra.Command) {
			if serviceFullName == "acme.project.v1.ProjectService" {
				cmd.Example = "  myctl project list\n  myctl project get projects/p-01"
			}
		}),
		clicobra.WithCommandHook(func(operation string, cmd *cobra.Command) {
			if operation == "/acme.project.v1.ProjectService/ListProjects" {
				cmd.Short = "列出当前登录组织下的项目"
			}
		}),
	)

	os.Exit(cli.ExitCode(rootCmd.Execute()))
}
```
