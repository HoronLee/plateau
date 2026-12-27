# 初始化所有权与生命周期

- 应用专属初始化归独立启动模块，不塞入通用 data 或 server；协议静态 client（支持 `0..N` 个 `source=static` 配置项幂等对账与移除清理，保留 `source=dynamic` 记录并在静态/动态 `client_id` 冲突时拒绝启动）与密钥协调归协议模块。
- 初始管理员按 `IDENTITY_BOOTSTRAP_USER_EMAIL` 查找，包括软删除记录（`FindByEmailIncludingDeleted`）。首次创建缺 `IDENTITY_BOOTSTRAP_USER_PASSWORD` 时失败；账号已存在时跳过，不覆盖密码或状态，不输出明文。生产 Compose 始终要求独立的 `PROD_ADMIN_EMAIL` 和 `PROD_ADMIN_PASSWORD`。Identity 只建用户，管理员资格由 [Admin](../admin/backend.md) 协调。
- 主入口只负责 bootstrap runtime、配置扫描和运行，Wire 显式组合应用模块与通用层；不手改 `wire_gen.go`。
- 初始化须定义幂等性、错误传播和 shutdown 所有权，在服务可用前完成，不在请求路径首次触发。
