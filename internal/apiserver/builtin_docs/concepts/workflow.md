# Workflow

Workflow 声明触发条件、阶段、节点与状态转换。节点可以调用执行器、Agent 或子流程。分支由节点结果与 Workflow 的转换规则决定。审批条件在流程声明中配置，Run 记录审批决定及其来源。

Workflow 是定义，Run 是一次执行。排查 Run 时，先看触发事件和分支决定，再查看节点输入、输出、会话和验证证据。配置层可在 Workflow 对象编辑器查看或更新。

工作流可以通过 `spec.designRef` 关联自己的设计文档。现有工作流也可以通过 `workflow-design/<scope>/<name>.md` 关联说明。在[内置方案与版本](#/builtins)可以分别修改工作流和说明，查看变更并还原。

## Agent 节点双引用

节点保留流程编排、输入传递、agentRef 和 agentWorkRef。执行配置见 [Agent](#/designdoc/cored-builtin/concepts%2Fagent.md)，工作定义和两个流程复用一份工作的示例见 [WorkScheme](#/designdoc/cored-builtin/concepts%2Fworkscheme.md)。流程级 imports 会传给支持方案的 Agent 节点。可在流程、工作定义或节点上导入 [MemoryScheme](#/designdoc/cored-builtin/concepts%2Fmemoryscheme.md) 与 [RuleScheme](#/designdoc/cored-builtin/concepts%2Frulescheme.md)。

在 Workflow 管理的详情页展开「执行方案与工作方案」。在 Workflow 导入记忆方案，在节点选择 Agent、工作方案和附加规则。原有节点迁移前须先将提示词、业务资料、工具、产物和执行配置分别保存至对应的工作方案及 Agent。核实新方案后勾选迁移并预检，检查差异再提交。

## 运行控制

运行列表可以按状态、作用域和系统筛选。每次人工操作都保留操作者、时间和来源。列表和详情使用相同的运行编号。

| 操作 | 编号 | 执行方式 |
| --- | --- | --- |
| 暂停 | 保留 | 状态显示为 paused。停止自动推进、超时重派和新节点派发。已提交给执行器的任务允许结束，接收匹配的回执并保存下一步。 |
| 恢复暂停 | 保留 | 恢复原来的排队、运行或等待状态。已收到回执的节点不会重复执行。等待审批时仍须审批。 |
| 恢复失败 | 保留 | 根据失败记录从原阶段重新执行，创建新的派发记录。保留已完成步骤和历史证据。驳回的审批重新等待决定。 |
| Fork 重新排队 | 新建 | 记录来源 Run，复用触发输入、作用域和涉及对象。按当前工作流重新准入，状态为 queued，由调度器从入口启动。原 Run 不变，新 Run 不继承旧的回执、审批或验收结果。 |

人工暂停只控制本次运行。外部进程和已派发的子任务独立执行。恢复失败节点可能重复调用外部服务，执行前应确认副作用。无法确定失败阶段时可从入口 Fork。受变更计划约束的交付继续走计划恢复流程，未释放的工作区不能重复派发。手动操作遵循写权限和工作流作用域权限。

状态、等待原因、已选中的下一个阶段和来源编号随运行持久化。重启后，暂停中的运行等待人工恢复。工作产物仍按本次派发取用，交接约束见 [AgentWorkScheme](agentworkscheme.md)。
