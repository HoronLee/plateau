# Console CloudRun Service 技术设计

## 1. 架构概览与目录职责划分

遵循云控制台无 BFF 同源架构（`app/console/web` -> Envoy Gateway `console-app-route` `/v1/cloudrun` -> `cloudrun-service:20050`），从 Cloud Run 起确立 **`src/features/<product>/` 特性内聚 + 轻量文件路由壳层** 的前端模块化结构，避免早期单路由超千行（如 `service-accounts.tsx`）和全局 `src/api/queries.ts` 无限膨胀。

```mermaid
flowchart TD
    Shell["ConsoleShell + registry.ts (无服务器 -> Cloud Run)"] --> Routes["src/routes/_console/projects/$projectId/cloudrun/**"]
    Palette["CommandPalette + ProjectOverview 快捷入口"] --> Routes
    Routes --> FeatureUI["src/features/cloudrun/components/*"]
    FeatureUI --> FeatureLogic["src/features/cloudrun/{quota,form-model,log-buffer}.ts"]
    FeatureUI --> FeatureAPI["src/features/cloudrun/api.ts (TanStack Query + SSE Hook)"]
    FeatureAPI --> ProtoSDK["@plateau/api/plateau/cloudrun/v1 + location/v1"]
    ProtoSDK --> ProtoUtils["@servora/proto-utils (createTransport / buildUpdatePatch / classifyApiError)"]
    ProtoUtils -->|"同源 /v1/cloudrun + SSE :watchLogs"| Gateway["Envoy Gateway / Vite Dev Proxy (:20050)"]
```

### 1.1 新增与修改文件清单

| 路径 | 职责 |
| --- | --- |
| `app/console/web/package.json`、根 `pnpm-lock.yaml` | 按仓库发布冷静期选择最新兼容稳定版 `@wterm/dom` 与 `@wterm/react`，核对 peer 同版并锁定 |
| `app/console/web/vite.config.ts` | 新增本地独立开发代理 `/v1/cloudrun` -> `CONSOLE_CLOUDRUN_PROXY_TARGET ?? "http://127.0.0.1:20050"` |
| `app/console/web/src/styles/globals.css` | 为 `@wterm/react` 容器补充消费 Catppuccin Latte / Mocha 语义 CSS 变量的样式桥接（零硬编码 Hex） |
| `app/console/web/src/modules/registry.ts` | 在 `project` 作用域下、`概览` 与 `IAM 与管理` 之间新增 `无服务器` 分组及 `Cloud Run` 菜单项 |
| `app/console/web/src/components/shell/command-palette.tsx` | 当前项目导航组补充 `Cloud Run` 搜索跳转项 |
| `app/console/web/src/routes/_console/projects/$projectId/index.tsx` | 项目概览页快捷入口补充 `Cloud Run` 跳转行 |
| `app/console/web/src/api/errors.ts` & `errors.test.ts` | 接入 `isServiceErrorReason` 映射全部 `ServiceErrorReason` 为简明中文提示并补充单测 |
| `app/console/web/src/features/cloudrun/api.ts` | 封装 `createCloudRunApi`、`cloudRunQueryKeys`、游标分页、调谐期条件轮询、写后刷新与 `useRevisionLogStream` 生命周期 |
| `app/console/web/src/features/cloudrun/quota.ts` & `quota.test.ts` | 读取 `Location.metadata`，按地域配额过滤 CPU / 内存档位 |
| `app/console/web/src/features/cloudrun/form-model.ts` & `form-model.test.ts` | 表单模型双向映射、`.env` 多行文本解析、校验规则，以及基于 `@servora/proto-utils/crud` `buildUpdatePatch` / `makeUpdateMask` + `ServiceUpdateFields` 的差量更新构造器 |
| `app/console/web/src/features/cloudrun/log-buffer.ts` & `log-buffer.test.ts` | 双上限日志缓冲区、已观测实例、关键字过滤、安全文本与终端行格式化 |
| `app/console/web/src/features/cloudrun/components/status-badges.tsx` | `Service` / `Revision` 调谐状态（就绪 / 部署中 / 异常 / 地域集群不可达）与 `Conditions` 诊断视图 |
| `app/console/web/src/features/cloudrun/components/service-form.tsx` | 创建服务与部署新版本共用的双栏渐进式表单（含部署来源三卡片占位、示例镜像填入、私有仓凭据、扩缩容、Ingress、高级折叠四页签与右栏 Sticky「内测期间免费使用」联动摘要卡） |
| `app/console/web/src/features/cloudrun/components/traffic-drawer.tsx` | `Revision` 百分比流量分配（100% 和校验）、`0%` 流量 Tag 预览网址配置与历史版本一键回滚抽屉 |
| `app/console/web/src/features/cloudrun/components/revision-log-terminal.tsx` | 基于 `@wterm/react` 的只读日志终端、过滤工具栏与零实例提示 |
| `app/console/web/src/features/cloudrun/components/` | 按业务视图拆分服务列表、详情页签、元数据编辑与共用删除确认，路由仅负责参数、导航及装配 |
| `app/console/web/src/routes/_console/projects/$projectId/cloudrun/index.tsx` | 服务列表入口（含 `服务 / 作业 / 工作池 / 自定义域名` 顶栏子页签占位与跨地域筛选） |
| `app/console/web/src/routes/_console/projects/$projectId/cloudrun/new.tsx` | 创建服务路由页 |
| `app/console/web/src/routes/_console/projects/$projectId/cloudrun/$locationId/services/$serviceId/index.tsx` | 服务详情四页签工作台入口（`overview / revisions / logs / events`），校验深链参数 |
| `app/console/web/src/routes/_console/projects/$projectId/cloudrun/$locationId/services/$serviceId/edit.tsx` | 编辑容器配置（部署新版本）路由页 |

### 1.2 实施与审查必读技能

实施和复核相应模块前，按名称读取可用的 `<skill>/SKILL.md`（Codex 本机目录为 `~/.codex/skills/`），并对照 Console 当前依赖、项目规范与 `DESIGN.md`。技能用于指导取舍，不替换项目的技术栈。

| 技能引用 | 应用位置与检查点 |
| --- | --- |
| `tanstack-query` | React Query v5：分层查询键、`signal` 取消、游标分页、条件轮询及精确失效。服务端数据交给 Query，表单草稿、日志与凭据留在组件内。 |
| `core-tanstack`、`table-features`（TanStack Table） | 服务与版本表：稳定的数据及列定义、以完整资源名作行标识、保留生成类型推导；分页只在一处执行，筛选与展示职责分开。当前 Console 未引入 Table，优先复用现有表格，不为使用技能新增依赖。两份技能面向 v9，`table-state` 是 Solid 适配版，不照搬其响应式 API。 |
| `vercel-react-best-practices` | 独立查询并发、按页签延迟加载终端及 CSS、派生数据不经 Effect 镜像到状态、高频日志批量写入且不触发整页重绘。使用现有 React 19 + Vite 能力，跳过 Next.js / RSC 专用做法。 |
| `vercel-composition-patterns` | 创建与编辑共享表单区块和单份草稿，按明确的操作模式组合差异；列表和详情共享流量、删除操作，避免堆叠布尔参数。 |

### 1.3 路由、资源名与传输

- `registry.ts` 中「无服务器」只是分组标题，`Cloud Run` 一级直达，子路由保持选中。项目概览、命令面板和表格行均用类型安全的 Router 导航。创建通过 `?location=<locationId>` 带入具体地域；详情校验 `tab`，未知值回到 `overview`。版本行跳转 `?tab=logs&revision=<revisionId>`，切换版本同步 URL，离开日志移除该参数，支持浏览器前进/后退。
- 从 `@plateau/api/plateau/` 下的 `resourcemanager/v1/project.crud`、`location/v1/location.crud`、`cloudrun/v1/{service,revision}.crud` 分别引入 `ProjectName`、`LocationName`、`ServiceName` / `ServiceUpdateFields`、`RevisionName`。用生成方法解析和格式化资源名，逐层校验项目、地域、服务归属，禁止手拼资源路径。`-` 仅用于 `ListServices` 的跨地域 parent，不接受为详情或写入目标。
- `@plateau/api/plateau/cloudrun/v1` 的 `createApiClient(createTransport(consoleHttpClient, { signal }))` 复用 `src/api/client.ts` 和 `@servora/proto-utils/client`。Query 的 `signal` 传到底层请求，切项目或地域不保留前一范围的数据。沿用同源 Cookie、401 的 `handleIfUnauthenticated` 与 `resolveConsoleError`，不引入 BFF 或第二个 HTTP/SSE 实现。
- 日志订阅与实例状态只在 `features/cloudrun` 中组合。沿用已发布的 `@servora/proto-utils`，不在 `plateau-utils` 复制 `client`。若后续需要通用 SSE 正常结束通知，在 Servora 单独验证，通过父级 pnpm workspace 联调，发布后再由 Plateau 升级；此任务不依赖未发布代码。
- `cloudrun/v1/service.errors` 的 `isServiceErrorReason` 区分 9 类业务错误；`SERVICE_ERROR_REASON_QUOTA_EXCEEDED` 必须先于通用 HTTP 429 处理，网关 `RATE_LIMITED` 仍显示限流，未指定或未知原因走原有兜底。主动取消不报错；真实 403 显示权限提示，失败时不展示原始请求或敏感输入。

---

## 2. 核心数据流与契约对齐

### 2.1 动态地域配额解析（`quota.ts`）

`LocationService.ListLocations({ parent: projectName })` 按 `nextPageToken` 取全地域。按 PRD R3 初始化和切换地域。地域默认值与上下限只读 `Location.metadata`（键名见 `app/cloudrun/service/internal/data/data.go`），保留合法的 `0`。未提供的默认值显示「区域默认」，创建时省略该字段，由服务端决定；不在前端复制一套配额表。

- **规格**：常用 CPU 档位按毫核、内存档位按字节与下发的上下限比较。选项包含地域默认值和已有自定义值，未改动的 `500m` 等原始字符串保持不变。只换算预设档位，不实现通用 Kubernetes Quantity 解析器。实例数、并发和超时均为整数，最小实例数允许 0，最大实例数至少为 1 且不小于最小实例数，并发和超时至少为 1。
- **端点**：仅公网且有 `run_domain` 时展示不可点击的格式示例。复制和外跳仅使用 `service.uri`、`trafficStatuses[].uri` 返回的有效 HTTP(S) URL；内部地址标明范围，无地址不提供操作。

创建请求为 `CreateService({ parent: location.name, serviceId, service: { template: { container: { image } }, … } })`，可选项未改动时可省略，由后端采用地域默认值。服务 ID 遵守 PRD R3，显示名称和描述分别最多 64、512 个字符；镜像去除两端空白后非空、无内部空白且最长 1024 字符。Ingress 默认 `INGRESS_TRAFFIC_ALL`，协议默认 `CONTAINER_PORT_PROTOCOL_HTTP1`。`command` 和 `args` 按有序字符串项编辑，保留参数内空格，不执行 Shell 拆词。

- 容器端口默认 `8080`，整数 1–65535。启动和存活探针各自可关闭；启用时 `httpGet`、`tcpSocket` 二选一。探针端口默认随容器端口，可显式指定 1–65535；HTTP 路径默认 `/`、以 `/` 开头且最多 1024 字符。可选初始延迟 0–240 秒、超时和周期各 1–240 秒、失败阈值 1–10，均为整数。
- 环境变量名匹配 `^[A-Za-z_][A-Za-z0-9_]*$`、最长 253 字符，拒绝重名和 R3 的四个保留名。`.env` 按行忽略空行、整行注释，以首个 `=` 分隔名称和普通值，允许空值及值内 `=`，不执行插值或命令。导入前一次校验并报告错误行号，禁止静默覆盖已有变量或受管值。

### 2.2 基于 CRUD 生态的 `UpdateService` 差量掩码构造（`form-model.ts`）

打开编辑页、抽屉或删除确认时固定完整资源名、所见 `etag` 和初始快照。刷新不重置草稿或替换 `etag`。`UpdateService({ service: { name, etag, …patch }, updateMask })` 和 `DeleteService({ name, etag })` 均需原 `etag`。写请求不自动重试，冲突提示重新载入后再确认。

将可编辑项映射到 `ServiceUpdateFields` 对应的扁平键；初始与当前快照做同样的归一化。用 `@servora/proto-utils/crud` 的 `buildUpdatePatch` 比较，再把返回的 `body` 还原为嵌套 `Service`，绝不把整个读模型或扁平键发给后端。`hasChanges=false` 不发送。清除项必须在当前快照中显式存在，并列入 `clearableFields`，请求体省略已清除的字段，保留掩码。

| 意图 | 差量与请求要求 |
| --- | --- |
| 轻量编辑 | 仅比较 `displayName`、`description`、`ingress`；清除描述保留 `description` 掩码。不带 `template`、`traffic` 或凭据。 |
| 部署配置 | 仅发送有改动的元数据、入口和模板字段，保留 `0`、`false` 及有意义的空字符串。清空 `command`、`args`、`env` 用 `[]`。不偷偷切到最新版本。 |
| 受管环境变量 | 将 `hasSecret` 归一为同名 `retainSecret: true` 用于比较。`env` 未变时整体省略；变更时发完整数组，每项仅有 `value`、非空 `secretValue`、`retainSecret: true` 之一。只允许保留同名既有密钥，新增或改名需重填，不发送 `hasSecret`。 |
| 拉取凭据 | `registryAuth` 是 `INPUT_ONLY`，初始比较值取 `service.hasRegistryAuth`，只用于差量比较。保持时当前快照省略该键；替换发完整对象，用户名去两端空白后非空且最多 256 字符，密码非空不裁剪，仓库地址可省略且最多 253 字符；清除已有凭据时显式设 `registryAuth: null` 并启用清除语义。存在标志不进入请求体。 |
| 启动/存活探针 | 以 `templateContainerStartupProbe` 或 `templateContainerLivenessProbe` 整体比较，类型切换只发新动作；移除时显式清除父字段，保留对应父掩码，不写空探针。 |

回归样例：`buildUpdatePatch` 将可清除字段的缺省值和 `null` 视为相同。已有凭据时，从 `true` 比较到 `null` 才会得到 `updateMask: "registry_auth"`、`body: {}`；与其他改动同时提交也要保留该掩码。

敏感输入只放表单临时状态和提交请求，不进入 URL、浏览器存储、Query/Mutation 缓存、日志或错误提示；避免把含明文的请求对象作为缓存的 mutation variables。成功、取消或切换资源时释放。移除或替换密钥只影响新部署，不比较不同版本的密钥名称来推断可用性。

### 2.3 流量、Tag 和回滚

- 抽屉以 `service.traffic` 为期望配置，空配置等价于跟随最新 100%。目标互斥：`latestRevision: true` 或同一服务的完整 `revision` 名称。不得用 `trafficStatuses` 反填，否则会把跟随最新意外改成固定版本。实际流量按 `trafficStatuses` 中的版本汇总，逐一展示已分配的 Tag 地址，未生效时区分期望和实际。
- 每项 `percent` 为 0–100 的整数，总和 100。非空 Tag 按 CloudRun `service_spec.go` 校验：匹配 `^[a-z0-9]([a-z0-9-]{0,13}[a-z0-9])?$`，唯一且不含 `---`。Knative 对数字开头的 Tag、完整域名长度和保留端口可能有额外限制；由 CloudRun 处理，Console 展示返回的错误或失败状态，不硬编码集群规则或拼接域名。
- 仅选择本服务 `Ready=True` 且未调谐的历史版本回滚；确认框展示目标、停止跟随最新和保留的 Tag。构造一条固定版本 100% 的无 Tag 目标，加原有带 Tag 的目标（保留指向、占比改为 0），去掉其余无 Tag 目标。回滚只切流，使用目标版本的配置和凭据，不修改当前部署模板。普通切流与回滚都用 `makeUpdateMask(ServiceUpdateFields, { traffic: true })`，仅发 `service: { name, etag, traffic }`；无变化不发请求。
- 版本表的状态列只显示状态徽标。配置快照展示版本自身的变量和受管标记，真实启动错误查看诊断事件，保留日志失败引导。

### 2.4 分页、调谐与缓存（`api.ts`）

- **分页**：地域和服务首屏并行读取。`ListServices` 和 `ListRevisions` 各按完整 `parent` 隔离 Query 缓存，复用 `useInfiniteQuery` 的 `pageParam` 与 `nextPageToken` 实现「加载更多」，不另存游标栈。追加失败保留已加载项，允许重试。
- **服务**：`ListServices.filter` 不支持服务 ID 和镜像。关键字仅在已加载项中按 ID、显示名称和 `template.container.image` 做不区分大小写的包含匹配，不触发请求。无匹配且还有下一页时保留「加载更多」。配置镜像与 `latestReadyRevision` 分列展示，不逐行查版本。
- **版本与事件**：版本沿用服务端倒序，日志选择器和流量抽屉共享版本列表，不丢弃已配置但未加载的流量目标。指定版本未加载时按当前服务构造版本名并 `GetRevision`，失败时不替换为其他版本。`ListServiceEvents` 按需读取最近最多 100 条，级别筛选在本地执行。

```mermaid
sequenceDiagram
    participant User as "租户用户"
    participant Query as "TanStack Query"
    participant API as "cloudrun.service (:20050)"
    User->>API: "CreateService / UpdateService"
    API-->>User: "返回 Service，可能已就绪"
    User->>Query: "更新详情并刷新受影响的数据"
    loop "仅在调谐期间且页面可见"
        Query->>API: "每 2.5s 调用 GetService"
        API-->>Query: "返回最新 Conditions / uri / trafficStatuses"
    end
    Note over Query: "调谐结束、请求失败或离开页面时停止"
```

- **状态**：列表 `Ready` 条件的 `reason` 为 `ClusterUnavailable` 或 `ServiceNotFound` 时按 R2 展示局部异常。其余使用服务端 `reconciling`，不重复比较代数。调谐结束后按 `Ready` 条件显示就绪、失败或未知。
- **刷新**：只有详情 `GetService` 在 `reconciling` 时用 Query `refetchInterval: 2500`，后台暂停，终态、请求失败或离开详情即停。列表、版本和事件不独立轮询，支持手动刷新。
- **写后同步**：用创建或更新响应写入详情缓存，让受影响的服务列表失效；部署或切流结束后刷新相关版本和事件。删除成功后关闭日志、清除该服务及子资源缓存并刷新列表。

### 2.5 实时日志与只读终端（`revision-log-terminal.tsx`）

**请求与状态**

1. 仅在 `logs` 页签订阅所选版本。默认选版本列表首项（最新创建），显式选择不随新部署改变。复用已读取的 `Revision`，目标未加载或手动重连时才调用 `GetRevision`。普通实时模式下，版本已就绪且调谐结束、`Active` 条件明确为假、期望和实际副本均为 0 时，显示「当前 0 个实例」和重连入口，暂不建流。副本数字段省略时按 Proto 零值读取；不能仅看 `active: false`，因为冷启动的 `Active=Unknown` 也会映射为假。历史查询不受此判断限制。
2. `revisionService.WatchRevisionLogs({ name, podName, tailLines, sinceSeconds, follow, previous })`：`tailLines` 默认 100、范围 1–2000（每实例），`sinceSeconds` 不限时省略，否则 1–86400。未指定 `podName` 时仅合流建连时最新的至多 5 个候选实例；实例选择来自该版本已观测的 `podName`，并非实时实例清单。无候选实例时后端在符合条件的实时请求中最多等待约 5 秒。查询上次容器日志使用 `previous: true, follow: false`，退出后恢复普通模式。
3. `ServerStream` 只暴露 `onEvent`、`onError`、`close`。正常 EOF 没有通知；后端未发送任何记录就结束时，响应还可能缺少 `text/event-stream`，触发协议错误。两者都不能说明实例数。界面展示最近收到时间、暂停或 SDK 报告的错误，保留手动重连；不猜测连接状态，不叠加自动重试。
4. 按完整版本名和服务端参数维护一个订阅。暂停、参数变更、重连、切页、删除或卸载时在 Effect 清理中取消监听、调用 `stream.close()` 并丢弃旧回调与待写批次。暂停保留内容；重新查询时替换日志窗口，切换版本时重置实例选项。

**显示、过滤与资源限制**

- 按需加载 `@wterm/react` 和 `@wterm/react/css`。通过 `useTerminal()`、`<Terminal ref={ref} autoResize cursorBlink={false} onData={noop} … />` 屏蔽默认回显。`onReady` 后开始订阅，批量写入。加载或 WASM 初始化失败时提示重试，不维护第二套渲染器。
- 当前核对版本为 `0.6.1`。在日志作用域内用 Console 语义变量覆盖 `.wterm` 的 `--term-bg`、`--term-fg`、`--term-selection-bg` 和所用调色板变量；不假设存在内置 `"dark"` 主题。切换亮暗仅更新样式，不重建 SSE。
- 将容器内容作为不可信文本，转义或移除 ANSI/OSC、回车等控制字符，只有 Console 自己生成的时间与实例前缀可使用颜色控制序列。显示、筛选和导出共用一份净化文本。后端单行可达 256 KiB，仅限条数仍可能占用约 500 MiB；缓冲按接收顺序保留最近 2000 条且不超过 8 MiB（UTF-8），超限淘汰最旧项，限制终端 `scrollbackLines`。
- 关键字仅重绘本地命中项，不重连。清屏丢弃缓冲及待写批次，清空屏幕与回滚历史，不从旧缓冲重放；只清可见屏幕不足以清除历史。下载仅包含当前筛选命中的 `.log` 文本，完成后释放对象 URL。平台不回显受管输入，但无法保证容器自身输出不含敏感信息，禁止持久化或自动上报日志。

---

### 2.6 CloudRun 不可变凭据

在 `app/cloudrun/service/internal/data` 中由 `service_secret.go` 管理环境和私有仓两类独立快照，`service_knative.go` 将实际引用写入模板，`service.go` 协调创建、更新与删除。每份快照随机命名、标记所属服务 UID、`immutable: true`，不在名称或日志中暴露内容摘要。未变更则复用，`retain_secret` 仅来自当前模板指向的同名键。明文不写入 PG 或模板。切流不读取或重写凭据。

当前快照由 Knative Service 持有；替换后由仍引用它的 Revision 按 UID 持有，最后一个所有者消失时由 Kubernetes GC 回收。只按需读取已知名称和本服务版本，不扩大 Secret RBAC。处理未完成的调谐、并发冲突和提交结果不明的情况；只有确认未被引用的本次新建快照才能被补偿删除。删除按资源实例 UID 隔离。旧固定名模型不做兼容或自动迁移。

## 3. 界面与验收要求

- **设计系统门禁兼容**：不改动或仅在确有必要时按 `DESIGN.md` 规范扩展令牌；所有面板与表格保持单层 `1px` `border-border` 结构，绝不出现边框卡片套边框卡片；弹窗遵守 `DialogContent` 既有 `grid-cols-[minmax(0,1fr)]` 约束防止长镜像 URL 或日志撑破宽度。
- **冻结组织只读保护**：从当前项目所属组织查询派生一份可写状态，供操作入口与提交共用。状态未确认或 `ORGANIZATION_STATE_FROZEN` 时禁止写入，查看和排障仍可用。权限最终由服务端裁决。
- **布局与可访问性**：窄屏取消 Sticky 并将摘要放入单栏文档流，表格与终端仅在自身区域滚动。状态提供文字，图标按钮提供可访问名称和提示，弹窗支持键盘关闭及焦点恢复。校验失败自动展开并聚焦首个错误项。禁用占位不导航、不发请求。
- **变更范围**：Console、CloudRun 受管凭据生命周期及其测试、必要的依赖锁和文档。沿用已有同源路由和生成客户端；在已登录网关验证真实的事件流、权限与关闭行为，不能用 Vite 直连结果替代。
