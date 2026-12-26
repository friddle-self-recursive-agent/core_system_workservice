# Provider · 资源与服务提供方

Provider 记录系统实际接入的服务或资源。以日志查询为例，调用方需要的查询和聚合操作由 [Capability](capability.md) 定义，ELK 和 ClickHouse 则各自登记为 Provider。系统通过 [SystemScheme](systemscheme.md) 指定使用哪一个实现。

## 如何查看依赖

在「系统与方案」中选择具体的 Provider。「被引用」列出哪些对象通过哪个字段使用它。沿引用向上可以找到相应的运行方案和系统。`spec.capabilityRefs` 声明该提供方支持的能力，凭据和连接配置保留在受权限控制的来源中。

## 从 ELK 迁移到 ClickHouse

1. 登记新的 Provider，核对能力、协议、版本和支持的操作。再用实际查询验证时间范围、字段映射、聚合和历史数据是否一致。
2. 在「系统操作与变更预览」选择「替换 Provider」，填入原引用和目标引用。检查 [ChangePlan](changeplan.md) 中的受影响系统、阻塞原因和各系统的变更阶段。
3. 按计划完成需要的文档、开发、部署和验证工作。验证通过后，单独批准迁移绑定。再次检查依赖图，确认是否还有调用方使用原 Provider。

工作流安装或接入服务后，可在第三步 `contextFeedback` 提交 `secretProposals` 与 `providerProposals`（以及 `documentProposals`）的待审草稿；Provider 引用 `secret:<name>` 且凭据必须在账，批准后按普通写路径生效。

健康检查失败会影响可用性，绑定仍然保留。替换完成后也会保留原 Provider。仍有活动引用时，删除操作会被阻止。
