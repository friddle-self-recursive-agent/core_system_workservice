# simple-shot

执行一次明确的任务，按结果报告或失败。手动 ProjectGuideSubmitted 使用 Idle → Analyzing → AwaitingApproval → Executing → Reporting 专用序列。

## 出厂对象的相位移动

出厂状态为停用。下表用于核对本次选中的定义。实例有独立版本时，按 Run 保存的表和实际回执判断。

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
