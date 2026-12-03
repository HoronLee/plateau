# TODO - plateau

## 安全与授权

- [ ] 将 `admin.service` 冷启动管理员引导（`SeedInitializer`）从 Ensure-Seed 调整为“已有管理员则跳过”。
  - 当前 `app/admin/service/internal/biz/auth_seed.go` 每次启动都会确保 `bootstrap_admin_email` 持有 `user:<id> super_admin platform:default`，交接后若撤销该账号权限但未同步清理配置，服务重启时会重新赋权。
  - 调整为写元组前先检查 OpenFGA 中 `platform:default` 的 `super_admin` 关系是否已存在任意成员：若已有至少 1 个超级管理员则跳过，仅在完全无超级管理员时按 `bootstrap_admin_email` 写入兜底。
