# default-task

普通任务经分析、计划、审批、执行、验证后报告。只有目标为 default-task 且事件为 ChatTaskSubmitted 时才使用对话专用序列，跳过 AwaitingApproval。写权限和运行限制仍然生效。

## Go 基础表的相位移动

下表用于核对本次选中的定义。实例有独立版本时，按 Run 保存的表和实际回执判断。

| 当前相位 | 判断或信号 | 目标相位 |
| --- | --- | --- |
| Idle | advance | Analyzing |
| Analyzing | advance | Planning |
| Planning | advance | AwaitingApproval |
| AwaitingApproval | advance | Executing |
| Executing | advance | Verifying |
| Verifying | advance | Reporting |
| AwaitingApproval | ApprovalGranted | Executing |
| AwaitingApproval | ApprovalRejected | Failed |

## ChatTaskSubmitted 专用表

| 当前相位 | 判断或信号 | 目标相位 |
| --- | --- | --- |
| Idle | entry:ChatTaskSubmitted | Analyzing |
| Idle | advance | Analyzing |
| Analyzing | advance | Planning |
| Planning | advance | Executing |
| Executing | advance | Verifying |
| Verifying | advance | Reporting |
