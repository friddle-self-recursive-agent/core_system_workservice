# simple-shot

执行一次明确的任务，按结果报告或失败。手动 ProjectGuideSubmitted 使用 Idle → Analyzing → AwaitingApproval → Executing → Reporting 专用序列。

## 一次性任务

按 [工作流复用规则](../concepts/rulescheme.md#工作流复用) 选中本入口时，执行节点从 `trigger.request` 读取意图，从 `trigger.context` 读取本次背景。来源编号和系统只用于追溯。用户可以在提交前改写这两段文字，运行后保留当次输入。仅执行授权范围内的单次任务，交付报告，禁止修改流程定义或继承来源运行的审批。

## 出厂对象的相位移动

新安装默认启用。用户在任务模式明确提交普通任务时，由 `ChatTaskSubmitted` 进入单次执行节点并报告结果。已有实例保留已保存的规则、工作流开关与派发表。下表用于核对本次选中的定义。实例有独立版本时，按 Run 保存的表和实际回执判断。

| 相位 | 节点 | 类型 | 读取字段 | 声明输出 |
| --- | --- | --- | --- | --- |
| Idle | start | gate | — | — |
| Executing | perform | agent | trigger | result |
| Reporting | report | gate | — | — |

| 当前相位 | 判断或信号 | 目标相位 |
| --- | --- | --- |
| Idle | advance | Executing |
| Executing | advance | Reporting |
| Executing | blocked | Failed |
