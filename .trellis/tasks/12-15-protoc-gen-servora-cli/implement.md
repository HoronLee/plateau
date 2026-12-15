# Implementation Plan: Servora Proto CLI 代码生成插件与运行时

> 本任务全部工作位于 `../servora` 单仓（加规范回写 `.trellis/spec/servora/`），与 `12-14-sva-cli-v1` 完全解耦，可随时独立实施、发版与归档。

## 1. Ordered Execution Checklist

### Stage 1: `servora.cli.v1` 公开注解与基础类型生成（对应 R1）
- [ ] 新增 `../servora/proto/servora/cli/v1/cli.proto`（`50600` Method `rule`、`50601` Service `service_default` / Field `field`、`50602` Service `service`；16 个纯结构控制字段）。
- [ ] 在 `../servora` 运行 `just fmt-proto`、`just lint-proto` 与 `just _gen-go-pb` 生成 `../servora/api/go/servora/cli/v1/cli.pb.go`。

### Stage 2: 根模块零新增依赖运行时 `../servora/cli/`（对应 R1 至 R3；AC1 至 AC3）
- [ ] 实现 `../servora/cli/descriptor.go` 与 `registry.go`（`ServiceSpec`、`CommandSpec`、`FlagSpec`、`AIPUpdateSpec`、`ClientProvider`、`Registry` 及 `RegisterService`）。
- [ ] 实现 `../servora/cli/bind.go`（标量、`optional`、枚举无歧义短名、`repeated`、`map`、点分嵌套、真实 `oneof` 互斥、`Timestamp`/`Duration`、`@filepath` 读文件、四层合并、本地 `protovalidate` 校验及基于 `ExplicitFlags` 的 AIP `Update` 自动 `FieldMask` 计算）。
- [ ] 实现 `../servora/cli/invoker.go`、`guard.go`、`render.go` 与 `exitcode.go`（远程惰性拨号执行、Server Streaming NDJSON、`--dry-run` 经 `redact` 脱敏预览、`golang.org/x/term` 非 TTY 与 AI 宿主检测、`confirm` 保护、`table`/`json`/`yaml` 渲染及 `0..7` 语义化退出码）。
- [ ] 编写覆盖上述核心路径的表驱动单元测试（`cli/*_test.go`），确保根 `go.mod` 零新增第三方外部依赖。

### Stage 3: 独立子模块 `../servora/cli/cobra/`（对应 R1 至 R3；AC1 至 AC3）
- [ ] 新建 `../servora/cli/cobra/go.mod`（仅依赖 `servora` 根模块 + `spf13/cobra` + `spf13/pflag`，配相对路径 `replace` 与统一锁版本）。
- [ ] 实现 `mount.go`、`flags.go`、`completion.go` 与 `mount_test.go`：将 `*cli.Registry` 映射为原生 `*cobra.Command` 与 `*pflag.FlagSet`（采集 `Flag.Changed`），支持 `WithServiceHook` / `WithCommandHook` 宿主定制钩子与枚举动态 Shell 补全。
- [ ] 运行 `GOWORK=off ./scripts/gomod.sh verify-versions` 与 `GOWORK=off ./scripts/gomod.sh build`，确认多模块拓扑发现与锁版本校验全部通过。

### Stage 4: 代码生成插件 `../servora/cmd/protoc-gen-servora-cli/`（对应 R1 至 R2；AC1 至 AC2）
- [ ] 实现 `main.go`、`validate.go`、`plan.go`、`generate.go`：复用 `codegen/{optionmerge,ruleplan}`，实现基于 `.proto` 注释、原生 `deprecated = true`、`google.api.{http,field_behavior,resource,resource_reference}` 与 `buf.validate` 的 8 类自动推导，严格执行 `ValidateDeclared`/`AcceptMerged` 编译期校验，输出零 Cobra 耦合的 `*_cli.pb.go`。
- [ ] 在 `../servora/go.mod` `tool (...)` 块注册 `github.com/Servora-Kit/servora/cmd/protoc-gen-servora-cli`。
- [ ] 基于 `codegen/plugintest` 编写 `main_test.go`（覆盖 1 行注解推导、AIP `Create`/`Update` 裁剪、`optional bool confirm` 三态、短参数与非法路径编译期报错、沙箱 `GOWORK=off go test` 编译与端到端行为验证）。

### Stage 5: 全仓独立门禁与 Trellis 规范回写
- [ ] 主动巡检新增代码，合并可复用私有辅助函数并清理无意义判空防御代码。
- [ ] 在 `../servora` 跑通全部 `GOWORK=off` 质量门禁。
- [ ] 回写 `.trellis/spec/servora/proto/annotations.md`（登记 `506xx` 号段）、`.trellis/spec/servora/cmd/plugins.md`（登记 `protoc-gen-servora-cli` 契约）与 `.trellis/spec/servora/framework/providers.md`（登记 `cli/cobra` 独立子模块）。

---

## 2. Validation Commands

### `../servora` (`GOWORK=off`)
```bash
GOWORK=off just fmt-proto-check
GOWORK=off just lint-proto
GOWORK=off just gen-check
GOWORK=off just verify-versions
GOWORK=off just lint
GOWORK=off just build
GOWORK=off just test
```

---

## 3. Risky Files, Rollback Points & Pre-Start Checks

- **根 `go.mod` 纯度红线**：任何改动不得在 `../servora/go.mod` 引入 `spf13/cobra`、`spf13/pflag` 或重型外部库；YAML 编解码直接复用 Kratos v3 既有能力或标准库方案。
- **多模块锁版本校验（`../servora/cli/cobra/go.mod`）**：新增独立子模块必须通过 `scripts/gomod.sh verify-versions` 与拓扑序编译，确保后续 `just sync-version` 与发版 Tag 脚本自动覆盖该子模块。
- **编译期报错定位**：所有 `ValidateDeclared` / `AcceptMerged` 错误信息必须包含源 `.proto` 路径、方法名或字段路径，便于消费方快速定位配置问题。
- **启动前检查**：确认 `task.py validate 12-15-protoc-gen-servora-cli` 通过且用户批准后再执行 `task.py start 12-15-protoc-gen-servora-cli`。
