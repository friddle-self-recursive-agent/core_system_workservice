# core-system-developer-loop

按触发证据判断开发、运维或关闭。开发交给 main-codex-development，运维交给配置的处置流程。父流程传递 trigger，等待子流程满足成功条件后汇聚。单次文档保存不能证明代码已经交付。开发审批在子流程中完成。

## 出厂对象的相位移动

出厂状态为停用。下表用于核对本次选中的定义。实例有独立版本时，按 Run 保存的表和实际回执判断。

| 相位 | 节点 | 类型 | 读取字段 | 声明输出 |
| --- | --- | --- | --- | --- |
| Idle | event | gate | — | — |
| Analyzing | judge | nodeExecute | trigger | result |
| Executing | dev-flow | workflow | trigger | — |
| Upgrading | ops-flow | workflow | trigger | — |
| Reporting | complete | gate | — | — |

| 当前相位 | 判断或信号 | 目标相位 |
| --- | --- | --- |
| Idle | advance | Analyzing |
| Analyzing | development | Executing |
| Analyzing | operations | Upgrading |
| Analyzing | close | Reporting |
| Executing | fanout-complete | Reporting |
| Upgrading | fanout-complete | Reporting |
