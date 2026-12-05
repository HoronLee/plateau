# TODO - plateau

## 平台管理（Admin）

- [ ] 后续按业务合规需要，评估在 `resourcemanager` + `admin` 引入限 `super_admin` 的极端合规/应急操作能力。
  - 平台管理员日常保持不常态持有客户业务数据写权限（不在 OpenFGA 中将 `super_admin` 映射为客户组织 `owner` 或 `project#admin`）。
  - 未来如出现唯一 Owner 失联恢复、涉违规 Slug 强制重置或合规强制下架等极端需求，优先增加显式、强制填写理由并全量落审计的专用应急接口，或按需引入带时效与工单号的 Break-Glass 临时授权机制。
