# Feedback 开发流程如何交接

[流程声明](../examples/feedback.yaml) · [相位规范](workflow.md) · [节点定义](../examples/nodes.yaml)

保留 prepare、develop 两个 Agent。下列端口和严格模式是提议，示例使用离线引用。开发 Run 的成功出口是源快照。

| 来源相位 | 结果 | 目标相位 | 目标输入 ← 来源输出 |
| --- | --- | --- | --- |
| Idle | advance | Preparing | — |
| Preparing | advance | Developing | base ← workspace |
| Preparing | blocked | Failed | — |
| Developing | advance | Reporting | source ← source |
| Developing | blocked | Failed | — |

准备节点选择并核实初始工作区，提交 Workspace@1。开发节点的 S1 接收这份输入以及批准版本的文档，S2 交付 SourceSnapshot@1。两次 Agent 各有独立会话和尝试号。确认受阻则失败。缺产物或证据冲突时原地停止，核对前不派发后继。Reporting 为显式成功出口。演示图不自动重试。

## 跨阶段的同一份产物

| 所属 Run | 模板原有的主路径 | 新增的交接要求 |
| --- | --- | --- |
| development | Idle → Preparing → Developing → Reporting | 从交付单元和批准文档开始。出口固定 source |
| deployment | Idle → Publishing → Reporting | Lifecycle 确认开发阶段后，新的 Run 读上一阶段 source，输出 deployment |
| verification | Idle → Checking → Verify → Reporting | 核验本次 deployment、验收规则与独立证明，输出 verification |

后两行只说明相邻流程边界，当前设计文件只定义 development。现有模板中发布和检查都有 blocked 到 Failed 的出口。三行各有自己的 Idle。开发的 Reporting 不会沿图内边去别的 Run 的 Publishing。启动发布前继续核验原有阶段许可、工作区释放和依赖版本。未绑定的阶段不能凭上一步成功直接启动。
