# Proto CLI 插件与代码生成生态调研记录

[产品需求与验收](../prd.md) · [技术设计](../design.md)

本文归档对 `gh`、`gitea/tea`、Google `protoc-gen-go_cli`、Go CLI 路由框架以及 Plateau `protoc-gen-plateau-mcp` 与 `servora/codegen` 的调研核查结论。

## 1. `gh` / `gitea/tea` / Google `protoc-gen-go_cli` 对比

| 参考工具 | 底层 CLI 库 | 架构特征与对 `protoc-gen-servora-cli` 的启示 |
| --- | --- | --- |
| **GitHub `gh`** | `spf13/cobra` | 80% 命令是远程资源操作（`repo/issue/pr`），20% 是本地登录与工作流（`auth login`、`pr checkout`）。极致的 `--help` 与 `--json` 设计让 LLM 直接调 CLI 比 MCP 更省上下文。 |
| **Gitea `tea`**（现演进为 `gitea/cli`） | `urfave/cli` | 同为“多实例本地登录态（`tea login`）+ 远程 API 资源命令树”两层模型。 |
| **Google `protoc-gen-go_cli`**（`gapic-generator-go`） | `spf13/cobra` + `pflag` | 将 Protobuf Service/RPC 映射为 Cobra 子命令树、将请求字段扁平化为 Flag，内置 `--from_file` 与 `--json`；不足在于强绑 GAPIC 客户端且缺少 AIP `Update` 自动 `FieldMask` 计算。 |

## 2. 作为代码生成目标运行时的 Go CLI 框架对比

| 评估维度 | `spf13/cobra` + `pflag`（推荐） | `urfave/cli/v3` | `alecthomas/kong` |
| --- | --- | --- | --- |
| 宿主挂载耦合度 | **最佳**：90%+ Go 云原生 CLI 标配，一行挂载原生 `*cobra.Command` | 中等：若宿主用 Cobra 需额外转接层 | 差：`.pb.go` 无 `kong` tag，需生成冗余镜像 Struct |
| `FieldMask` 零值区分 | **最佳**：`pflag.FlagSet.Changed` 100% 区分“未传参”与“显式传空串/零值” | 较强（`cmd.IsSet`），但动态点分路径略繁琐 | 薄弱：非指针标量难以区分未传参 vs 显式零值 |
| 根模块纯度隔离 | 根模块输出零外部依赖描述符，Cobra 隔离至 `cli/cobra/go.mod` | 同左，但生态复用面不如 Cobra | 影子结构体膨胀生成物 |
| `CGO_ENABLED=0` | 100% 纯 Go 通过 | 100% 纯 Go 通过 | 100% 纯 Go 通过 |

## 3. Plateau `protoc-gen-plateau-mcp` 与 `servora/codegen` 核心范式

核查源码：`plateau/cmd/protoc-gen-plateau-mcp/{main,validate,generate,schema,main_test}.go`、`plateau/proto/plateau/resourcemanager/v1/project.proto`、`servora/codegen/{optionmerge,ruleplan,plugintest}/`。

1. **`optionmerge.Merge`**：约定规则消息字段 1 固定为枚举 `mode`；方法级非零 `mode` 整体替换 `service_default`，零值继承，双侧为零则跳过。
2. **`ruleplan.Build`**：强制 `MethodExtension` 与 `ServiceExtension` 为同一 Go 类型，通过 `ValidateDeclared` 与 `AcceptMerged` 四阶段稳定规划输出。
3. **既有 `.proto` 元数据复用**：标准 AIP `.proto` 已普遍携带 Leading/Trailing Comments、原生 `deprecated = true`、`google.api.{http,field_behavior,resource,resource_reference}` 与 `buf.validate`，可覆盖 8 类默认推导（命令名、文案、弃用、只读裁剪、必填提示、单资源位置参数与删除确认），使 `cli.proto` 得以瘦身为 16 个纯结构控制字段。
4. **薄生成桩 + `plugintest` 沙箱闭环**：生成文件仅含窄接口与静态描述符，通过 `plugintest.AssertGeneratedGoTests` 在根模块内自动完成 `GOWORK=off go test` 验证。
