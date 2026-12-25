# install-task

用于安装向导的组件安装、验证与回滚。安装保留审批节点。普通聊天任务由 [simple-task](simple-task-design.md) 承接，不能通过聊天事件进入安装流程。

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
