# 初始化所有权与生命周期

- 应用专属初始化归独立启动模块，不塞入通用 data 或 server；协议静态 client（支持 `0..N` 个 `source=static` 配置项幂等对账与移除清理，保留 `source=dynamic` 记录并在静态/动态 `client_id` 冲突时拒绝启动）与密钥协调归协议模块。
- 初始管理员种子探测须包含软删除记录（`FindByEmailIncludingDeleted`）；首次创建须经 `bootstrap_user_password`（脱敏配置 / K8s Secret `IDENTITY_BOOTSTRAP_USER_PASSWORD`）注入初始密码，缺省则阻止首次建号，且全程禁止向日志输出明文密码；目标邮箱已存在时（含软删除、禁用或待验证状态）允许不配置密码并跳过创建，不覆盖现有账号状态。
- 主入口只负责 bootstrap runtime、配置扫描和运行，Wire 显式组合应用模块与通用层；不手改 `wire_gen.go`。
- 初始化须定义幂等性、错误传播和 shutdown 所有权，在服务可用前完成，不在请求路径首次触发。
