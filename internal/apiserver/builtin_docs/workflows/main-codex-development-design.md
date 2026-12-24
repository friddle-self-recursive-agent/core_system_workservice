# main-codex-development · 核心代码开发

[查看版本与编辑](#/builtins?ref=Workflow%2Fglobal%2Fmain-codex-development)

改文档模式引用这份定义供讨论和起草。保存文档不会自动发起开发。模板默认停用，启用前须核实仓库、基线分支、开发身份、权限和连接器。

1. 接收经判断的任务，核实计划、修改范围与验收条件。
2. 按审批策略确认范围。超出低风险范围的操作转人工，拒绝后结束。
3. 开发节点在独立检出分支修复和验证，记录变更、提交及测试结果。缺少权限或依赖时返回阻塞原因。
4. 归档回执。合并和发布须按目标系统的交付配置独立核实。

## 出厂对象的相位移动

出厂状态为停用。下表用于核对本次选中的定义。实例有独立版本时，按 Run 保存的表和实际回执判断。

| 相位 | 节点 | 类型 | 读取字段 | 声明输出 |
| --- | --- | --- | --- | --- |
| Idle | event-bind | gate | — | — |
| AwaitingApproval | approval-gate | gate | — | — |
| Executing | developer-system | agent | trigger, planItem | result |
| Reporting | complete | gate | — | — |

| 当前相位 | 判断或信号 | 目标相位 |
| --- | --- | --- |
| Idle | advance | AwaitingApproval |
| AwaitingApproval | ApprovalGranted | Executing |
| AwaitingApproval | advance | Executing |
| AwaitingApproval | ApprovalRejected | Failed |
| Executing | advance | Reporting |
| Executing | blocked | Failed |
