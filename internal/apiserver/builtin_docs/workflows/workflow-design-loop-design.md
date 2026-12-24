# workflow-design-loop · 按设计持续开发和复验

在「内置方案与版本 → Workflow」启用 [workflow-design-loop](#/builtins?ref=Workflow%2Fglobal%2Fworkflow-design-loop)。需要启用 `runtime.nodeExecute.run: "on"` 并允许写入 ChangePlan。系统管理员选择一个系统，填写从验收设计中提取的检查编号，核对工作流绑定、部署范围和返工次数，确认首次同步。在同步计划里直接写 `checks: [login, order]`。需要允许返工后再次部署时另起一行写 `redeploy: true`。留空沿用普通同步。没有经过确认的项目不会因定时器启动。

1. 定时器默认每 30 分钟执行一次。启动或重启后会继续检查已登记的计划。手动运行同一工作流可提前检查。执行节点使用 Go 和当前版本的 ChangePlan，不用模型轮询。
2. 首次启动和每轮返工由定时节点放行，后续阶段由现有系统同步控制器推进。复用每个系统自己的 SystemScheme、ChangeScheme、开发、部署和复验流程。计划版本、仓库占用、运行编号和阶段回执用于防止重复派发。
3. 每个指定检查编号都要在对应复验运行中有通过证据。绑定了交付单元的项目还要通过原有输入摘要、工作区和参与方证据校验。缺证据、仅有运行成功标记或者验收节点缺失都不能签署完成。
4. 有明确失败项、原开发已成功且已确认本轮终态时，将失败运行编号和检查项带回开发，按现有流程修复再复验。返工次数受 `maxRepairs` 约束。涉及部署时还要显式同意本次计划在返工后再次部署。未知副作用、人工干预、未决审批、异常退出和预算耗尽交给原恢复流程或负责人处理。
5. 停用系统或循环会阻止继续自动派发。已有运行保留回执。设计输入变更沿用 SystemChannel 合并和重新规划，工作流自身的修改仍通过版本和审批检查。不会自动改写验收要求或放宽权限。

## 与其他入口的关系

- [工作流故障自修复](workflow-bug-autofix-design.md)由失败或超时事件触发，诊断原运行并复核恢复结果，依赖工作流控制连接器。
- [核心事件判断与处理](core-system-developer-loop-design.md)为开发和运维事件选择去向。
- `runtime.selfLoop.autoStartOnBoot` 在进程启动时唤醒根会话。
- 本循环只跟进管理员授权的系统变更计划。将项目的设计条件和检查编号放在验收文档和复验工作流中。周期检查不自动替换或签署这些文档。

## 验收

用临时 SQLite 库验证未授权项目不启动、重复触发只放行一次、验收失败返回开发、复验通过后结束、缺证据和暂停时不继续。用 `NodeExecuteOps/global/workflow-design-loop` 的 `simulate` 操作在临时 SQLite 中模拟相同判定。模拟结果标注文件引用和地址，调用结束后释放，不连接生产执行器。

## 远程验收回执

验收执行器返回 `completed` 和 `blocked` 时，可在 `verification.checks` 给出逐项结果与证据摘要。只有独立执行器明确返回 `passed: false`，且当前运行、计划、输入版本、执行尝试、退出和解锁记录均匹配，才能把该项交回开发。交付单元用验收编号选中对应的 evidence 检查。执行器异常退出、未返回结果或缺少通过证据时保留待核查状态。

## 出厂对象的相位移动

出厂状态为停用。下表用于核对本次选中的定义。实例有独立版本时，按 Run 保存的表和实际回执判断。

| 相位 | 节点 | 类型 | 读取字段 | 声明输出 |
| --- | --- | --- | --- | --- |
| Idle | tick | gate | — | — |
| Analyzing | reconcile | nodeExecute | — | result |
| Reporting | report | gate | — | — |

| 当前相位 | 判断或信号 | 目标相位 |
| --- | --- | --- |
| Idle | advance | Analyzing |
| Analyzing | advance | Reporting |
| Analyzing | blocked | Failed |
