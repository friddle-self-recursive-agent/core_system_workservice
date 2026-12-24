# builtin-devops-core

开发、验证与交付的执行流程。Go 基础表描述通用相位。实例可以按授权调整节点和审批分支。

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
