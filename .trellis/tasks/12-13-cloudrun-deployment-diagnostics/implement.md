# Cloud Run 部署诊断与应用日志实施清单

从仓库根目录执行。先完成 V1、V2，再按 A 至 F 处理。完成条件见各阶段末尾，命令集中在「生成与验证命令」一节。缺少实例、权限或测试环境时，记录未验证项，保留对应复选框。

## 启动前检查

- [ ] 复核 [PRD 验收场景](prd.md#acceptance-criteria)、[设计分工](design.md#1-已确认的分工)和 [Proto 增量](contracts.md)。从仓库根目录运行下述清单校验。按 [Trellis 1.4](../../workflow.md#L454-L466) 完成规划评审，获准后由主会话激活本任务。
- [ ] 实施者先加载 `implement.jsonl` 中对应层的规范。修改前核对目标符号、调用方及现有测试，保留无关改动。确认可用的测试项目、Knative 工作负载集群、PostgreSQL、隔离的日志库和 Console 登录入口。
- [ ] **版本门禁**　实施开始、提交前各对照一次[最新正式发行清单](design.md#版本选择与锁定)。逐项列出本任务所有新增和复用的 OTel、K8s 镜像及组件（含节点与运维 Collector、内置组件、init 容器与 sidecar、客户端、CLI、CRD 和控制器），记录上游来源、核对日期、选用版本和镜像索引摘要。按目标架构核实镜像存在。因兼容性无法采用最新正式版须明确报告，不自行退回旧版。

```bash
uv run --no-project python .trellis/scripts/task.py validate .trellis/tasks/12-13-cloudrun-deployment-diagnostics
```

## 实施顺序

下文用 `S` 指 `app/cloudrun/service/`，`I` 指 `S/internal/`，`W` 指 `app/console/web/src/`，`C` 指 `W/features/cloudrun/`，`K` 指 `deploy/k8s/`。新文件用「新增」标出。

### 实施首项：版本锁定与 AC16 采集验证

- [ ] V1 对照 `go.mod`、`go.sum`、`mise.toml`、`just/k8s.just`、`deploy/k8s/{vendor,infra,overlays}` 和渲染结果更新版本。分别解析 Serving 与 net-gateway-api，不共用补丁版变量。同步离线清单与 `deploy/k8s/README.md`。平台维护的镜像锁定正式版本及索引摘要，保留上游清单已固定的摘要。不得改用浮动 `:latest`。实测集群版本单列，由运维负责升级。
  - [ ] V1a 对锁定的 Collector 镜像运行 [`components` 及 `validate`](https://opentelemetry.io/docs/collector/configuration/)，对照上游清单逐一检查启用的 receiver、processor、extension、exporter 及其配置，分别覆盖节点和运维管道。更新镜像后重新验证。交付前核对渲染清单、依赖锁与实测版本一致。
- [ ] V2 **AC16 首个技术验证**：在隔离环境使用 V1 选定的真实镜像，对一个 Pod 触发可确认的丢弃后让应用保持运行但停止打印。按[缺口传递方案](design.md#ac16-首项验证丢弃后没有下一行)核对实际丢弃点、定时结算、独立投递和原生表中的可信标记。证明其不依赖下一条正文。若官方组件只能提供总数，记录阻塞点并评审最小调整，不能以模拟数据或手写 SQL 插入作为通过依据。
- [ ] **复核 V**　保留版本、镜像索引摘要、配置验证结果和 V2 的真实缺口记录。版本不符或证据不可归属时，不将该项标为通过。

### A. 先生成契约（AC3、AC5、AC12、AC13）

- [ ] A1 先运行 G0 保存变更前的描述符。按 [契约 §1 至 §3](contracts.md#1-服务状态部署和诊断) 修改 `proto/plateau/cloudrun/v1/{service,revision}.proto`，一并加入 [§4](contracts.md#4-错误与私有配置) 的 `SERVICE_ERROR_REASON_LOG_UNAVAILABLE`。新增 `ListRevisionLogs`，保留 `WatchRevisionLogs` 的消息类型、旧字段号和路由。两个副本数保留 `int32`，只新增 `replica_counts_known`。
- [ ] A2 按 [契约 §4](contracts.md#4-错误与私有配置) 更新 `I/conf/cloudrun.proto`、`S/configs/cloudrun.yaml` 和 `S/cmd/server/config_test.go`。验证缺省 7 天、正数覆盖、零和负数拒绝。运行 G1 后再改消费者，生成文件只由工具写入。
- [ ] **复核 A**　公开契约兼容性检查通过。检查生成的 Go 和 TS 客户端、鉴权规则、错误及 OpenAPI 路由。新查询按 `parent` 解析项目，旧 Watch 默认只收到应用输出。原始输出视图无需新 RPC 或请求参数。

### B. 先打通部署诊断（依赖 A，AC1 至 AC4、AC11、AC12）

- [ ] B1 在 `I/data/schema/` 新增版本快照、发布经过、实例归属和删除清理记录的 Ent 定义，保持 `services` 目录表结构。运行 G2。以不可变 UID 关联记录，保存前移除只写密钥、口令和原始代理日志。
- [ ] B2 在 `I/data/` 新增 `revision_observer.go`。复用 `data.go` 的集群连接池，接入服务启动和退出。按 [设计 §3.1](design.md#31-归并发布过程r2r4r8ac3ac10-至-ac12) 观察受管对象并归并同代重试。调整 `K/apps/rbac.yaml`，只补实际观察对象所需的读取权限。
  - [ ] B2a 在同一实例归属记录中保存并更新 `user-container` 的 `restartCount`，区分未知与零。用同一 Pod 内代理重启次数不同的样本，核对只读取应用容器状态。
- [ ] B3 在 `I/data/{service_knative,revision}.go` 分开投影主入口、版本阶段和实际流量。就绪受阻时按 [设计 §2.1](design.md#21-就绪受阻时读取代理日志) 限量读取代理输出。确认拒绝才提示目标端口，未超时保持等待。把已核实原因写进原版本记录。
- [ ] B4 更新 `I/biz/{service,revision}.go`、`I/data/{service,revision}.go` 和 `I/service/{service_crud,revision}.go`。服务事件先归并筛选再分页。历史列表显式包含归档项，切流和回滚再次校验存续状态。同步 `I/biz/service_test.go` 的仓库替身。
  - [ ] B4a 在 `I/data/revision.go` 的 `ListServiceEvents` 投影中填充 `diagnostic` 和 `internal_probe`，返回前净化集群事件 `message`。在 `I/data/service_test.go` 对照 AC4 验证单纯内部超时与已确认目标端口拒绝分别归类，代理原文和凭据均不出现在响应中。
- [ ] **复核 B**　在 `I/data/service_test.go` 和 `I/biz/service_test.go` 覆盖缺失计数、已知零、端口拒绝和单纯超时。验证同代重试只记一次，未建出版本时新增 100 条事件后仍可筛出原记录。验收时区分“旧版本仍在服”和“新版本部署失败”。

### C. 建立应用日志读取路径（依赖 A、B，AC6 至 AC10、AC13 至 AC17）

- [ ] C1 在 `K/infra/` 新增租户日志 DaemonSet 及 `configs/` 下的采集配置，接入 `kustomization.yaml`。按 [设计 §5.1](design.md#51-最小身份和写入路径r5-至-r7ac5ac6ac8) 采集应用输出并保留首尾空白。验证集群 UID、Pod UID、容器、重启序号、时间、流和记录 UID。与运维 OpenObserve、Audit 分开，禁止转发代理原文。
  - [ ] C1a 用下方 AC5 样本从单一实例输出，逐行比对 CRI 正文和 ClickHouse `Body`。检查空行仍有独立记录，并核对第 2、4、5 行的 Tab 和空格。比较时禁用 `trim`。
  - [ ] C1b 将 V2 验证过的配置落入实际采集管道，覆盖[实例限流和节点容量保护](design.md#53-容量与缺口r10ac15ac16)。核对正文路径无法伪造内部缺口、独立队列不占用应用配额，积压恢复后不误报丢弃。
- [ ] C2 新增 `infra/logging/{reader,query,watch}.go` 与 `reader_test.go`，按 [Go 契约](design.md#54-d4-共享-go-包的调用契约草案) 实现 `List` 和 `Watch`。先限制可信容器组合，再应用时间、关键词和分页。空范围不查全表。以近期 UID 去重，保留两条内容相同但 UID 不同的输出。
- [ ] C3 新增 `S/configs/clickhouse.yaml`，通过 `K/apps/{configmap-env,cloudrun-service}.yaml` 提供日志库配置。在 `S/cmd/server/{main,wire}.go`、`I/data/data.go` 注入现有 ClickHouse 连接和 Reader。统一配置保留期及表 TTL，已有表也须验证。按 [设计 §6](design.md#6-留存迁移与清理) 将硬删除和登记清理任务放进同一事务。
- [ ] **复核 C**　用真实 Collector 和隔离库写入两个项目的可辨识输出。核实跨项目不可见、归属迟到后能回查、同名重建不继承、查询过期记录为空。验证已回收版本只读，清理暂不可用时删除仍能完成且新服务数据不受影响。

### D. 接通查询、追踪和授权（依赖 B、C，AC6 至 AC10、AC14、AC16、AC17）

- [ ] D1 在 `I/data/` 新增 `revision_logs.go`，从持久归属解析容器范围。按版本追踪时刷新范围，按实例追踪时锁定 UID。把记录映射成 `LogEntry`，把已确认的缺口与普通正文分开。
  - [ ] D1a 在 `revision_logs.go` 为 `has_previous` 和 `previous=true` 复用同一组目标。AC6 覆盖应用重启两次但尚无新输出、首次重启查序号零、上次缺失或过期、不同 Pod 次数不同。核对 `has_previous` 与真实可读记录一致。
  - [ ] D1b 使用 V2 的静默实例验证 C1b → `infra/logging` → CloudRun。历史正文为空时仍返回 `ListRevisionLogsResponse.gaps`，已连接的 `include_gaps=true` 订阅无需新正文也收到 `LogEntry.gap`。验证旧客户端无空行、其他项目不可见、未知数量不填零、正文及下载没有控制记录。
- [ ] D2 依照[调用方迁移](contracts.md#5-调用方迁移与验证) 更新 `I/biz/revision.go` 和 `I/service/revision.go`，对外应用日志读取统一走 Reader。移除旧的多 Pod 直连合流和仅为旧路径使用的参数，保留内部诊断所需的代理尾读。完成装配后运行 G3。
- [ ] D3 更新 `I/server/integration_test.go`、`I/data/service_test.go` 和相关调用方。覆盖未认证、跨项目、切换实例、缩零后唤醒、归档、删除、取消和旧版客户端。核实 `K/gateway/traffic-policy.yaml` 原流式规则仍覆盖 Watch。
- [ ] **复核 D**　运行 G4。HTTP、gRPC 和 SSE 的权限一致。订阅取消后停止读库。服务不可达、日志查询失败和筛选为空可分别辨认。

### E. 交付独立日志页和原始输出（依赖 A、D，AC1 至 AC7、AC9 至 AC12、AC17）

- [ ] E1 在 `W/routes/_console/projects/$projectId/cloudrun/$locationId/services/$serviceId/` 新增 `logs.tsx`，复用 `route.tsx` 的服务身份，更新 `index.tsx` 和 `C/components/service-detail.tsx`。旧 `?tab=logs&revision=...` 跳转保留版本。同步列表、详情、版本抽屉入口和 [R5 文案](prd.md#r5-单概念精简导航与独立容器日志页)。
- [ ] E2 修改 `C/{api,service-model,traffic}.ts` 和 `C/components/{service-list,status-badges,revisions,service-events,traffic-drawer}.tsx`。服务与版本状态分别展示。事件切换筛选重置翻页。历史列表与流量候选分开缓存。旧版仍接流量时，日志深链也能看到选中版本原因、当前流量、上一就绪端口及修复入口。
  - [ ] E2a 在 `C/components/service-events.tsx` 用 `event.diagnostic` 生成中文原因和建议，把脱敏的 `event.message` 移入默认折叠的技术详情。覆盖无诊断时的简述。`C/service-model.test.ts` 以 AC4 的内网地址断言摘要不含代理地址、不误报端口拒绝。
  - [ ] E2b 将 `重新部署` 接到 `C/components/{deploy-service,service-form}.tsx` 的现有编辑流程。复用当前配置和权限检查，定位诊断关联字段。按 AC1 验证打开表单不会提交，修正端口后新版本接管流量，旧版诊断仍可从原链接查看。
- [ ] E3 修改 `C/log-buffer.ts`，分开处理单行元数据和允许 Tab、LF 的应用正文。在 `C/log-buffer.test.ts` 复用 AC5 样本，验证逐条输入和含内嵌换行的消息、空正文、CRLF、ANSI/OSC 及双向控制符。检查筛选、超缓存批次、易读与原文切换。按行比较复制内容与下载文本，原文不得带平台前缀。
- [ ] E4 在 `C/components/log-terminal-view.tsx` 的筛选框旁加入 `易读` / `原始输出`。复用 `C/components/revision-log-terminal.tsx` 和 `C/revision-log-stream.ts` 的订阅与缓存，视图切换只重绘。版本或查询范围变化、离开页面时关闭旧流。原文复制和下载仅包含已加载且匹配的应用消息。
- [ ] **复核 E**　运行 G5。按 [AC5](prd.md#acceptance-criteria) 在真实浏览器检查两种视图、暂停、筛选和下载。在网络面板核实切换视图不新增查询或 SSE，切换版本后旧连接关闭。独立日志页、历史与追踪均适用。

### F. 集成复核（依赖 A 至 E）

- [ ] F1 在授权的隔离项目执行 [AC1 至 AC6](prd.md#acceptance-criteria)。先部署监听 `9898` 的版本，再将容器端口设为 `9847`。不打开页面，等部署超时后从旧链接首次访问。对照流量、脱敏故障与原始输出，再修复端口验证新版接管。另测仅超时、启动前失败及可核实的其余故障分类。
  - [ ] 按 AC4 在浏览器核对同一 `192.168.194.61:8012` 的两处展示。事件默认只给中文原因和排查建议，展开后可查脱敏事件。应用日志的回看、追踪、复制和下载都保留该地址，单独打印地址不改变部署状态。
- [ ] F1a 用真实采集路径重放 AC5 样本。锁定原版本、实例和时间范围，清空关键词。对照 C1a 的入库记录、`ListRevisionLogs` 和 `WatchRevisionLogs` 的应用正文。在浏览器切换到原始输出，复制并下载 `.log`，按下面的预期逐行核对。保存比对结果，确认 ANSI/OSC 未执行。
- [ ] F2 执行 AC7 至 AC14、AC17。复核两种日志视图共用授权，断线后保留已显示行，窗口外迟到行可从历史查回，项目隔离、事件分页、归档、过期和删除均生效。保留浏览器截图与对应请求结果，证据中不得含凭据。
- [ ] F3 先复验 AC16：先开追踪，触发丢弃后应用保持静默，页面仍收到提示；关页再按原时段回查，仍显示同一缺口。再在隔离节点执行 AC15 和其余 AC16 场景。按 [设计 §5.3](design.md#53-容量与缺口r10ac15ac16) 记录节点与负载、限流提示、缓冲占用及另一租户的请求与日志结果。区分延迟与确认丢失。
- [ ] **复核 F**　按 `check.jsonl` 逐项复查规范和跨层改动，清理重复辅助函数和旧日志路径。核对 AC1 至 AC17 的实际证据。说明未验证项及原因。交付前同步受影响的 CloudRun 和 Console 规范，特别是多实例追踪、缩零和日志来源。

### AC5 逐行样本

按 JSON 解码下列数组，每个元素向同一容器的 `stdout` 写一次，末尾另加一个 LF。第 3 行是空行，第 5 行只有三个空格。

```json
["Error: startup", "\tat load()  ", "", "\t\tat main()", "   ", "\u001b[31mfailed\u001b[0m\u001b]0;ignored\u0007\u202e"]
```

原文视图、复制和下载的前五行应与解码后的输入完全一致，第六行只剩 `failed`。比较时只统一 CRLF 和 LF，按记录分隔检查六行，末尾的分隔符不另算一行。

## 生成与验证命令

在仓库根目录执行，G0 与 G1 共用当前 shell。G0 在改 Proto 前执行一次，G1、G2、G3 各自在对应输入完成后生成。G4 和 G5 仅验证本任务涉及的服务、组件及调用方。生成产物由仓库命令维护。

```bash
# G0 保存公开契约原始描述符
export GOWORK=off
PCR_PLAN_DIR=$(mktemp -d)
buf build proto -o "$PCR_PLAN_DIR/before.binpb"

# G1 公开契约和私有配置
just fmt-proto-check
just lint-proto
buf breaking proto --against "$PCR_PLAN_DIR/before.binpb"
just api
just service::cloudrun::gen-conf service::cloudrun::openapi
just api-ts-check

# G2 历史表
just service::cloudrun::gen-ent

# G3 依赖注入
just service::cloudrun::wire

# G4 数据访问、业务与授权
GOWORK=off go test -race -count=1 ./infra/logging/... ./app/cloudrun/service/...
GOWORK=off just service::cloudrun::lint-go
just k8s::validate

# G5 日志、服务状态与路由
pnpm --filter @plateau/console-web exec node --experimental-strip-types --test 'src/features/cloudrun/*.test.ts'
pnpm --filter @plateau/console-web run typecheck
pnpm --filter @plateau/console-web run lint
```

## 复核与回退

- **契约或生成失败**。停在 A。修正 Proto 或模板后重新生成并对比 G0，保留已有字段号和旧客户端验证。验收后移除本次临时描述符与空目录。
- **数据归属、权限、敏感信息或删除检查失败**。停止开放受影响的读入口，保留原始授权限制、过期清理和删除任务。修复后重跑对应的 C、D、F 场景再开放。不得借原始输出模式绕过限制。
- **上线顺序**。先部署存储、权限、采集配置，再切换后端，最后发布 Console。前端问题可单独回退 Console。后端回退前确认旧版仍满足隔离、删除和保留要求。保留历史表和待清理记录，不能用清库回退。