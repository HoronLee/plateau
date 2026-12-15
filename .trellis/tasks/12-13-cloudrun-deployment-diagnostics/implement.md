# Cloud Run 部署诊断与应用日志实施清单

从仓库根目录执行。先完成 V1、V2，再按 A 至 F 处理。完成条件见各阶段末尾，命令集中在「生成与验证命令」一节。缺少实例、权限或测试环境时，记录未验证项，保留对应复选框。

## 启动前检查

- [x] 复核 [PRD 验收场景](prd.md#acceptance-criteria)、[设计分工](design.md#1-已确认的分工)和 [Proto 增量](contracts.md)。从仓库根目录运行下述清单校验。按 [Trellis 1.4](../../workflow.md#L454-L466) 完成规划评审，获准后由主会话激活本任务。
- [x] 已加载 `implement.jsonl` 对应规范，核对影响范围。复用 Tilt 开发集群、现有项目与登录入口，故障注入限定在测试表和临时工作负载。
- [x] **版本选择**　按[交付约束](prd.md#交付约束)沿用仓库已有的稳定版本和明确标签，不手工追加镜像摘要。只为已证实的功能或兼容性问题升级相关组件。

```bash
uv run --no-project python .trellis/scripts/task.py validate .trellis/tasks/12-13-cloudrun-deployment-diagnostics
```

## 实施顺序

下文用 `S` 指 `app/cloudrun/service/`，`I` 指 `S/internal/`，`W` 指 `app/console/web/src/`，`C` 指 `W/features/cloudrun/`，`K` 指 `deploy/k8s/`。新文件用「新增」标出。

### 实施首项：版本核对与 AC16 采集验证

- [x] V1 Tilt 0.37.9 在本地 Kubernetes v1.36.5+orb1 隔离命名空间运行，复用 Collector Contrib 0.166.0 和 ClickHouse 26.11（实际 26.11.6.4）。验证库使用独立卷，未挂载平台现有 PVC。
  - [x] V1a 在 DaemonSet 的初始化容器执行 [`components` 及 `validate`](https://opentelemetry.io/docs/collector/configuration/)，组件清单、运维配置和节点配置均退出 0。更新镜像后重新验证。
- [x] V2 **AC16 首个技术验证**：在隔离环境使用真实 Pod，应用输出后保持运行但停止打印。按[缺口传递方案](design.md#ac16-首项验证丢弃后没有下一行)验证限流、按实例定时结算、独立投递和原生表中的可信标记。不能以模拟数据或手写 SQL 插入作为通过依据。
- [x] **复核 V**　`logging.otel_logs` 按 Pod UID 核对：48 行限 10 行，另有 1 条 `rate_limited` 记录计 38 行；另一实例唯一一行超过 1024 字节，正文 0 行、缺口 1 条计 1 行；对照实例 7 行全部保留，包含伪造事件名的普通 JSON。以上仅验证采集端，接口与页面另按 D1b、F3 验证。

### A. 先生成契约（AC3、AC5、AC12、AC13）

- [x] A1 先运行 G0 保存变更前的描述符。按 [契约 §1 至 §3](contracts.md#1-服务状态部署和诊断) 修改 `proto/plateau/cloudrun/v1/{service,revision}.proto`，一并加入 [§4](contracts.md#4-错误与私有配置) 的 `SERVICE_ERROR_REASON_LOG_UNAVAILABLE`。新增 `ListRevisionLogs`，保留 `WatchRevisionLogs` 的消息类型、旧字段号和路由。两个副本数保留 `int32`，只新增 `replica_counts_known`。
- [x] A2 按 [契约 §4](contracts.md#4-错误与私有配置) 更新 `I/conf/cloudrun.proto`、`S/configs/cloudrun.yaml` 和 `S/cmd/server/config_test.go`。验证缺省 7 天、正数覆盖、零和负数拒绝。运行 G1 后再改消费者，生成文件只由工具写入。
- [x] **复核 A**　公开契约兼容性检查通过。检查生成的 Go 和 TS 客户端、鉴权规则、错误及 OpenAPI 路由。新查询按 `parent` 解析项目，旧 Watch 默认只收到应用输出。原始输出视图无需新 RPC 或请求参数。

### B. 先打通部署诊断（依赖 A，AC1 至 AC4、AC11、AC12）

- [x] B1 在 `I/data/schema/` 新增版本快照、发布经过、实例归属和删除清理记录的 Ent 定义，保持 `services` 目录表结构。运行 G2。以不可变 UID 关联记录，保存前移除只写密钥、口令和原始代理日志。
- [x] B2 在 `I/data/` 新增 `revision_observer.go`。复用 `data.go` 的集群连接池，接入服务启动和退出。按 [设计 §3.1](design.md#31-归并发布过程r2r4r8ac3ac10-至-ac12) 观察受管对象并归并同代重试。调整 `K/apps/rbac.yaml`，只补实际观察对象所需的读取权限。
  - [x] B2a 在同一实例归属记录中保存并更新 `user-container` 的 `restartCount`，区分未知与零。用同一 Pod 内代理重启次数不同的样本，核对只读取应用容器状态。
- [x] B3 在 `I/data/{service_knative,revision}.go` 分开投影主入口、版本阶段和实际流量。就绪受阻时按 [设计 §2.1](design.md#21-就绪受阻时读取代理日志) 限量读取代理输出。确认拒绝才提示目标端口，未超时保持等待。把已核实原因写进原版本记录。
- [x] B4 更新 `I/biz/{service,revision}.go`、`I/data/{service,revision}.go` 和 `I/service/{service_crud,revision}.go`。服务事件先归并筛选再分页。历史列表显式包含归档项，切流和回滚再次校验存续状态。同步 `I/biz/service_test.go` 的仓库替身。
  - [x] B4a 在 `I/data/service_events.go` 投影 `diagnostic` 和 `internal_probe`，集群消息先脱敏。`revision_diagnostic_test.go` 区分内部超时与已确认的端口拒绝，拒绝代理原文和凭据。
- [x] **复核 B**　`revision_diagnostic_test.go`、`revision_observer_test.go` 与 `service_test.go` 覆盖未知副本、已知零、端口拒绝和单纯超时、同代重试去重及百条事件之后的筛选和分页。

### C. 建立应用日志读取路径（依赖 A、B，AC6 至 AC10、AC13 至 AC17）

- [x] C1 在 `K/infra/` 新增租户日志 DaemonSet 及 `configs/` 下的采集配置，接入 `kustomization.yaml`。按 [设计 §5.1](design.md#51-最小身份和写入路径r5-至-r7ac5ac6ac8) 采集应用输出并保留首尾空白。验证集群 UID、Pod UID、容器、重启序号、时间、流和记录 UID。与运维 OpenObserve、Audit 分开，禁止转发代理原文。
  - [x] C1a 单实例输出下方六行样本。ClickHouse `hex(Body)` 与输入逐行一致，包括第 3 行空正文、第 5 行三个空格和 Tab、行尾空格。
  - [x] C1b 将 V2 验证过的配置落入实际采集管道，覆盖[实例限流和节点容量保护](design.md#53-容量与缺口r10ac15ac16)。核对正文路径无法伪造内部缺口、独立队列不占用应用配额，积压恢复后不误报丢弃。
- [x] C2 新增 `infra/logging/{reader,query,watch}.go` 与 `reader_test.go`，按 [Go 契约](design.md#54-d4-共享-go-包的调用契约草案) 实现 `List` 和 `Watch`。先限制可信容器组合，再应用时间、关键词和分页。空范围不查全表。以近期 UID 去重，保留两条内容相同但 UID 不同的输出。
- [x] C3 新增 `S/configs/clickhouse.yaml`，通过 `K/apps/{configmap-env,cloudrun-service}.yaml` 提供日志库配置。在 `S/cmd/server/{main,wire}.go`、`I/data/data.go` 注入现有 ClickHouse 连接和 Reader。统一配置保留期及表 TTL，已有表也须验证。按 [设计 §6](design.md#6-留存迁移与清理) 将硬删除和登记清理任务放进同一事务。
- [ ] **复核 C**　用真实 Collector 和隔离库写入两个项目的可辨识输出。核实跨项目不可见、归属迟到后能回查、同名重建不继承、查询过期记录为空。验证已回收版本只读，清理暂不可用时删除仍能完成且新服务数据不受影响。

### D. 接通查询、追踪和授权（依赖 B、C，AC6 至 AC10、AC14、AC16、AC17）

- [x] D1 在 `I/data/` 新增 `revision_logs.go`，从持久归属解析容器范围。按版本追踪时刷新范围，按实例追踪时锁定 UID。把记录映射成 `LogEntry`，把已确认的缺口与普通正文分开。
  - [x] D1a 在 `revision_logs.go` 为 `has_previous` 和 `previous=true` 复用同一组目标。AC6 覆盖应用重启两次但尚无新输出、首次重启查序号零、上次缺失或过期、不同 Pod 次数不同。核对 `has_previous` 与真实可读记录一致。
  - [x] D1b 静默样本在真实 Collector 和 Reader 中验证零正文缺口。开发项目中先开 `include_gaps=true` 追踪并筛选无匹配正文，触发限流后立即停止打印，页面独立收到缺口。回查与下载结果见 F3。
- [x] D2 依照[调用方迁移](contracts.md#5-调用方迁移与验证) 更新 `I/biz/revision.go` 和 `I/service/revision.go`，对外应用日志读取统一走 Reader。移除旧的多 Pod 直连合流和仅为旧路径使用的参数，保留内部诊断所需的代理尾读。完成装配后运行 G3。
- [x] D3 在 `I/server/integration_test.go`、`I/data/revision_logs_test.go`、`I/data/revision_observer_test.go` 和 `infra/logging/reader_test.go` 覆盖未认证、跨项目、实例范围更新、归档、删除、静默流、取消与旧客户端。网关保留 Watch 的流式规则。
- [x] **复核 D**　运行 G4。HTTP、gRPC 和 SSE 的权限一致。订阅取消后停止读库。服务不可达、日志查询失败和筛选为空可分别辨认。

### E. 交付独立日志页和原始输出（依赖 A、D，AC1 至 AC7、AC9 至 AC12、AC17）

- [x] E1 在 `W/routes/_console/projects/$projectId/cloudrun/$locationId/services/$serviceId/` 新增 `logs.tsx`，复用 `route.tsx` 的服务身份，更新 `index.tsx` 和 `C/components/service-detail.tsx`。旧 `?tab=logs&revision=...` 跳转保留版本。同步列表、详情、版本抽屉入口和 [R5 文案](prd.md#r5-单概念精简导航与独立容器日志页)。
- [x] E2 修改 `C/{api,service-model,traffic}.ts` 和 `C/components/{service-list,status-badges,revisions,service-events,traffic-drawer}.tsx`。服务与版本状态分别展示。事件切换筛选重置翻页。历史列表与流量候选分开缓存。旧版仍接流量时，日志深链也能看到选中版本原因、当前流量、上一就绪端口及修复入口。
  - [x] E2a 在 `C/components/service-events.tsx` 用 `event.diagnostic` 生成中文原因和建议，把脱敏的 `event.message` 移入默认折叠的技术详情。覆盖无诊断时的简述。`C/service-model.test.ts` 以 AC4 的内网地址断言摘要不含代理地址、不误报端口拒绝。
  - [x] E2b 将 `重新部署` 接到 `C/components/{deploy-service,service-form}.tsx` 的现有编辑流程。复用当前配置和权限检查，定位诊断关联字段。按 AC1 验证打开表单不会提交，修正端口后新版本接管流量，旧版诊断仍可从原链接查看。
- [x] E3 修改 `C/log-buffer.ts`，分开处理单行元数据和允许 Tab、LF 的应用正文。在 `C/log-buffer.test.ts` 复用 AC5 样本，验证逐条输入和含内嵌换行的消息、空正文、CRLF、ANSI/OSC 及双向控制符。检查筛选、超缓存批次、易读与原文切换。按行比较复制内容与下载文本，原文不得带平台前缀。
- [x] E4 在 `C/components/log-terminal-view.tsx` 的筛选框旁加入 `易读` / `原始输出`。复用 `C/components/revision-log-terminal.tsx` 和 `C/revision-log-stream.ts` 的订阅与缓存，视图切换只重绘。版本或查询范围变化、离开页面时关闭旧流。原文复制和下载仅包含已加载且匹配的应用消息。
- [x] **复核 E**　Console 定向 60 项测试、类型、Lint 和构建通过。浏览器验证旧链接、暂停、筛选、视图切换、重新部署定位和下载。切换视图前后同一历史请求，已加载行数未增加。

### F. 集成复核（依赖 A 至 E）

- [x] F1 在 Tilt 开发项目中使用临时服务 `pcr-log-check`。`00001` 监听 `9898`，`00002` 和 `00003` 配置 `9847` 时旧版继续承接 100% 流量。最初三次尾读在 4 秒内用完，实测首条拒绝在启动 10.3 秒后出现。调整到约第 0、2、12 秒取证，新实例在未打开详情时记录了端口拒绝。`重新部署` 聚焦端口，提交前代次不变，改回 `9898` 后 `00004` 接管 100% 流量。超时后 `00002` 旧链接保留失败原因、两个端口与两条应用输出。其他故障分类由定向测试覆盖。
  - [ ] 按 AC4 在浏览器核对同一 `192.168.194.61:8012` 的两处展示。事件默认只给中文原因和排查建议，展开后可查脱敏事件。应用日志的回看、追踪、复制和下载都保留该地址，单独打印地址不改变部署状态。
- [ ] F1a 用真实采集路径重放 AC5 样本。锁定原版本、实例和时间范围，清空关键词。对照 C1a 的入库记录、`ListRevisionLogs` 和 `WatchRevisionLogs` 的应用正文。在浏览器切换到原始输出，复制并下载 `.log`，按下面的预期逐行核对。保存比对结果，确认 ANSI/OSC 未执行。
- [ ] F2 执行 AC7 至 AC14、AC17。复核两种日志视图共用授权，断线后保留已显示行，窗口外迟到行可从历史查回，项目隔离、事件分页、归档、过期和删除均生效。保留浏览器截图与对应请求结果，证据中不得含凭据。
- [ ] F3 已实测静默缺口、队列积压与溢出、同节点双实例短时负载。跨项目持续输出跨越多次真实轮转、不同租户独立追踪和回查尚未完整验证。详见下方记录。
- [x] **复核 F**　已同步 CloudRun、Console 和共享日志规范。Go 竞态检查通过 30 项顶层测试，包含真实 ClickHouse 用例。Console 定向测试通过 60 项，类型、Lint、构建通过。Proto 格式、Lint、原描述符兼容性、API TS 及本地与生产清单渲染通过。以下未完成的验收项保留空框。

### 集群验收证据

- **静默丢弃**。`00005` 在已打开的追踪页无匹配正文时突发 2,400 行后停止打印。应用表收录 1,000 行，单独记录 1,400 行限流。实时提示与重新打开后的时段、实例和数量一致。下载最近 100 条只含编号正文。
- **回查与原文**。`00001` 的下载文件前六行与下方净化后样本逐字节相同。`00003` 的应用地址 `192.168.194.61:8012` 在终端和下载中原样保留。真实浏览器剪贴板内容未单独比对。
- **队列故障**。在同一节点使用独立测试表，将测试正文队列缩到 3 批。短暂写入失败后两个实例的标记均补齐，缺口为零。持续阻塞时发送端的 9 条中 3 条入库、6 条计为采集丢失。恢复瞬间对照实例也有 1 条未入库并单独记录。队列排空后编号 4 至 19 全部可查。
- **短时负载**。OrbStack 单节点 10 核，两次分别突发 4,200、8,192 行，另发结束标记 1 条。合计 1,305 条正文和 11,088 条限流，包含结束标记。对照实例 13 次 HTTP 请求和对应日志均成功，两个实例与采集器无重启。测试队列及读取位置文件合计 2,184 KiB，节点可用空间约 44 GB，`DiskPressure=False`。这是同节点样本，不作生产容量承诺。
- **留存与删除**。在同一组真实 ClickHouse 数据上，7 天窗口能读到第 6 天的输出，不能读到第 8 天。改为 3 天后仅第 2 天可读，第 4 天不可读。历史与追踪结果一致。通过控制台删除 `pcr-log-check` 返回 HTTP 200，目录、5 个版本快照、实例归属和事件立即清空，登记 1 项日志清理任务。随后任务和测试日志行数均归零，原服务 `podinfo` 保留 4 个版本、10 条日志。
- **验证范围**。跨项目鉴权、迟到归属、归档、创建重试、事件筛选分页、清理失败与同名重建由集成或单元测试覆盖。真实多项目验收、跨副本删除时序及全程多次轮转未计入已通过项。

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