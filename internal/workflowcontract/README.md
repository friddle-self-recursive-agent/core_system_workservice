# Workflow 节点与交接

在仓库根目录可离线检查声明。命令读取本地 Scheme、文档、节点和流程，检查适配器、出口、端口类型、入口、终点、可达性和环路。不会向集群发请求。

```sh
D=internal/workflowcontract
go run ./cmd/corectl workflow check "$D" "$D/examples/nodes.yaml" "$D/examples/feedback.yaml"
go run ./cmd/corectl workflow check "$D" "$D/examples/nodes.yaml" "$D/examples/delivery.yaml"
```

[严格契约](docs/workflow.md) 支持六种节点。[交接记录](docs/handoff.md) 通过执行地址和产物引用关联回执。示例的 Agent 端口是解析后的投影。离线检查无法证明外部制品、凭证或执行器可用。严格图的执行模型仅用于进程内验证，生产流程继续使用内联节点。

内联节点在迁移边用 `bind: {base: workspace}` 把源节点的 `outputs: [workspace]` 映射给目标的 `contextPassing.fields: [base]`。由当前派发的结果提供值，跨节点同名输出不能替代它。当前可在 connectops、nodeExecute 和 ConnectorOps Agent 间使用。已有无 bind 的流程保留原输入方式。
