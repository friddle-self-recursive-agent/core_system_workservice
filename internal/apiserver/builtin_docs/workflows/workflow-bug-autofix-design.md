# workflow-bug-autofix · 工作流故障自修复

收到失败或超时事件后，先检查原运行、当前阶段和已取得的证据。仅允许已经授权的幂等恢复和安全的只读重试。人工干预、权限不足或证据不足时交给负责人处理，不能重放发布。

按模板依次完成三次复核，默认每小时一次，实际间隔取决于部署的控制器。只有能说明预期、实际结果和复现条件的引擎缺陷才进入上报流程。启用前核对工作流控制接口、诊断 Agent、事件路由和问题上报配置。

## 出厂对象的相位移动

出厂状态为停用。下表用于核对本次选中的定义。实例有独立版本时，按 Run 保存的表和实际回执判断。

| 相位 | 节点 | 类型 | 读取字段 | 声明输出 |
| --- | --- | --- | --- | --- |
| Idle | event | gate | — | — |
| Analyzing | inspect | connectops | — | result |
| Executing | diagnose | agent | result | planItem |
| Repairing | repair | connectops | — | result |
| Watching1 | watch-1 | connectops | — | result |
| Watching2 | watch-2 | connectops | — | result |
| Watching3 | watch-3 | connectops | — | result |
| Reporting | report | gate | — | — |

| 当前相位 | 判断或信号 | 目标相位 |
| --- | --- | --- |
| Idle | advance | Analyzing |
| Analyzing | advance | Executing |
| Executing | advance | Repairing |
| Executing | blocked | Repairing |
| Repairing | advance | Watching1 |
| Watching1 | advance | Watching2 |
| Watching2 | advance | Watching3 |
| Watching3 | advance | Reporting |
| Watching3 | unhealthy | Failed |
