# cored-bug-report

这是标准版附带的可选 Workflow，初始状态为停用。显式启用后可消费 cored 自身上报的 `FioRuntimeFault`。

## 判断与上报

`judge` 读取触发事件并给出判断。需要上报时进入 `github-issue` 节点，使用当前声明的目标和授权提交缺陷记录。无需上报时直接进入报告阶段。

| 判断 | 后续 |
| --- | --- |
| `report` | 执行缺陷上报，记录 Connector 的回执 |
| `ignore` | 汇总后结束 |

启用前可在对象编辑器核对目标、连接器和权限。运行页保留原始事件、判断及上报节点的结果。

## 出厂对象的相位移动

出厂状态为停用。下表用于核对本次选中的定义。实例有独立版本时，按 Run 保存的表和实际回执判断。

| 相位 | 节点 | 类型 | 读取字段 | 声明输出 |
| --- | --- | --- | --- | --- |
| Idle | event | gate | — | — |
| Analyzing | judge | nodeExecute | trigger | result |
| Executing | github-issue | nodeExecute | result | result |
| Reporting | report | gate | — | — |

| 当前相位 | 判断或信号 | 目标相位 |
| --- | --- | --- |
| Idle | advance | Analyzing |
| Analyzing | report | Executing |
| Analyzing | ignore | Reporting |
| Executing | advance | Reporting |
