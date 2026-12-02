# 接口适配层

service 实现生成接口，嵌入 `UnimplementedXxxServiceServer`，持有 Usecase，不直接持有 Ent client。CRUD 合同在构造期创建并逐请求复用，响应统一经过 `ResourcePlan.ToResponse`/`ToResponses`。

本层校验请求格式并用生成的 `Parse<Resource>Name` 解析资源名，由 `ResourcePlan` 统一完成 `PrepareList`、`PrepareCreate`、`PrepareUpdate` 生命周期规范化与 FieldMask 校验。allow-missing、软删除、etag 冲突及授权选择由 biz 决定。

不将原始 RPC request 或 HTTP transport 类型传入 biz/data，也不新建无职责的 `Params` 包装。错误边界见 [共同编码](coding.md)，合同消费见 [CRUD](crud.md)。
