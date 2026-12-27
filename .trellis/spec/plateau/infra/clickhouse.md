# 历史资料（不适用于 framework）：ClickHouse 连接与应用日志

Framework 仅将 ClickHouse 用于[审计事件](../../audit/backend.md)。以下内容仅供追溯旧版工作负载日志。

`infra/clickhouse`（配置契约 `servora.infra.clickhouse.v1.ClickHouse`，显式 `section_key = "clickhouse"` 对应 YAML 顶层 `clickhouse:` 段）已迁入母框架独立子模块 `github.com/Servora-Kit/servora/infra/clickhouse`，详见 [Servora 独立子模块](../../servora/framework/providers.md)。

## 应用日志只读查询（`infra/logging`）

1. **适用范围**：业务微服务负责项目授权与工作负载资源归属校验；[infra/logging](https://github.com/HoronLee/plateau/blob/c6b745ca537efcd87c6372250f8e28625ea3034f/infra/logging/reader.go) 作为业务无关的只读进程内查询组件，读取独立采集组件 `deploy/k8s/otel/` 写入的标准 `otel_logs` 表，不感知 Knative 或具体云产品术语，不执行 DDL 或物理 `DELETE`。
2. **接口**：
   - `Open(ctx context.Context, cfg *clickhousepb.ClickHouse, retention time.Duration) (*Reader, func(), error)`：微服务 Wire 首选一行接入入口（内部封装连接初始化、默认 1s 轮询与关闭回调）；
   - `NewReader(conn driver.Conn, retention, pollInterval time.Duration) (*Reader, error)`：基于已有连接构造只读 `*Reader`（不定义冗余 `ReaderAPI` / `LogReader` 接口）；
   - `(*Reader).List(ctx, scope, req) (Page, error)`、`(*Reader).Exists(ctx, scope, filter) (bool, error)`、`(*Reader).Watch(ctx, resolve, req, send) error`。
3. **契约**：
   - `Scope.Binding` 绑定调用主体与不可变业务资源身份以隔离分页游标；
   - `Target` 按 `(ClusterUID, ResourceUID, Container)`（对应 `ResourceAttributes['k8s.cluster.uid']`、`ResourceAttributes['plateau.workload.uid']`、`ResourceAttributes['k8s.container.name']`）及可选 `PodUID`、`Restart *uint32` 整组元组匹配；
   - 时间为 UTC `[start, end)`，按日志产生时间受 `retention` 滚动窗口约束，正文关键词区分大小写；
   - `Watch` 每轮调用 `ScopeResolver` 复核权限与目标范围，重叠回扫最近 30 秒并通过有界 `dedupWindow` 按 `LogAttributes['log.record.uid']` 去重。
4. **异常**：空目标返回空页或等待下一次轮询；非法时间范围、缺失 `ClusterUID`/`ResourceUID`/`Container` 或跨资源复用 `page_token` 返回 `ErrInvalidArgument`；`ctx` 取消或 `ScopeResolver` 返回授权/资源失效错误时立即终止订阅。
5. **示例**：`Target{ClusterUID: clusterUID, ResourceUID: revisionUID, Container: "user-container"}` 读取整个受管工作负载版本在保留期内的全部容器日志；指定 `PodUID` 与 `Restart: new(uint32(0))` 时仅读取该实例首次运行输出。
6. **测试**：设置 `LOGGING_TEST_CLICKHOUSE_ADDR` 指向开发 ClickHouse 实例，运行 `GOWORK=off go test -race -count=1 ./infra/logging/...`。采集清单与 ClickHouse 表 TTL 运维策略见 [deploy/k8s/README.md](https://github.com/HoronLee/plateau/blob/c6b745ca537efcd87c6372250f8e28625ea3034f/deploy/k8s/README.md)。
7. **易错点**：多个 `Target` 必须按完整元组匹配，严禁拆成独立的 `IN (...)` 条件交叉组合；不得从应用输出 JSON 正文提取资源归属。
