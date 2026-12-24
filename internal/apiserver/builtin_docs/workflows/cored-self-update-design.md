# cored-self-update

比较运行版本与发布基线。需要升级时等待审批，版本一致或无法比较时归档。验收异常按 rollback 分支处理，只有复核版本和健康结果后才能确认恢复。

## 出厂对象的相位移动

出厂状态为停用。下表用于核对本次选中的定义。实例有独立版本时，按 Run 保存的表和实际回执判断。

| 相位 | 节点 | 类型 | 读取字段 | 声明输出 |
| --- | --- | --- | --- | --- |
| Idle | check | gate | — | — |
| Analyzing | judge | nodeExecute | — | result |
| AwaitingApproval | approval-gate | gate | — | — |
| Executing | upgrade | gate | — | — |
| Verifying | verify | gate | — | — |
| Reporting | report | gate | — | — |

| 当前相位 | 判断或信号 | 目标相位 |
| --- | --- | --- |
| Idle | advance | Analyzing |
| Analyzing | upgrade | AwaitingApproval |
| Analyzing | current | Reporting |
| Analyzing | close | Reporting |
| AwaitingApproval | advance | Executing |
| AwaitingApproval | ApprovalGranted | Executing |
| AwaitingApproval | ApprovalRejected | Reporting |
| Executing | advance | Verifying |
| Verifying | advance | Reporting |
| Verifying | rollback | Reporting |
