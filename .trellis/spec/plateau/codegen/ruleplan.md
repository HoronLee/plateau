# 共享规则规划（`servora/codegen`）

适用于母框架公开的 `github.com/Servora-Kit/servora/codegen/{optionmerge,ruleplan,plugintest,protoreach}`，同时服务于 `../servora/cmd/protoc-gen-servora-*`、留守 Plateau 的 `cmd/protoc-gen-plateau-mcp` 以及下游单体项目自定义的 `protoc-gen-*` 插件。

## 合并和克隆

`optionmerge.Merge` 约定 `mode` 为字段 1：方法规则 `mode` 非零时整体替换 `service_default`；方法不存在或 `mode` 为零时继承有效 `default`；两侧都没有非零 `mode` 时无规则。结果深克隆，不做字段逐个叠加。

## Build 顺序

`ruleplan.Build`：
1. 遍历请求内文件，索引 service 与 method 显式声明并执行 `ValidateDeclared`。
2. 只对 `file.Generate` 的文件形成输出；按生成目录分组并拒绝同一目录内冲突的 Go import path / package name。
3. 合并后调用 `AcceptMerged` 做领域验收；按完整 `/ServiceFullName/Method` 去重。
4. 排序目录和 operation 后返回 `Group`。没有有效规则的目录不产生空输出文件。

`plugintest` 为插件单测提供生成代码隔离编译与 `go vet` / `go test` 验证：通过在单测工作目录运行 `go list -m` 自动识别调用方所在仓库的主模块路径、目录、Go 版本及本地 `go.work`/`replace` 映射，无需在下游仓库重复拷贝测试设施。
