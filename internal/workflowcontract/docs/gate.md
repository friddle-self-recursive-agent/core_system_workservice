# Gate 节点

[GateNode Scheme](../schemes/gate.yaml) · [GateAdapter](../gate.go) · [Workflow](workflow.md)

门节点承担显式流程控制，无需创建模型会话。现有声明中 start、report 也可能是 gate。新声明按 mode 区分职责，避免见到任意 gate 就要求人工审批。

| mode | 谁能产生事件 | 合法结果 |
| --- | --- | --- |
| start | 通过准入的入口 | advance 或已声明入口 |
| approval | 经授权的人或策略裁决器 | ApprovalGranted 或 ApprovalRejected |
| success | 引擎进入成功终点 | 收敛并发布声明的出口 |
| failure | 引擎进入失败终点 | 失败，保存原因 |

审批冻结请求号、计划版本、输入摘要、策略和授权范围。不能把 Agent 的普通结果词当成签批。human、agent、auto 使用同种回执，记录主体和依据。旧批准与本次摘要不符时重新申请。批准可以原样透传已审输入，拒绝只走拒绝边，不释放制品。

示例把入口及终点也做成有类型的控制节点，Start 由引擎注入，终点无外部派发。生产可继续以控制相位或标量声明，由编译器转换为相同语义。测试覆盖普通 advance 冒充签批、摘要不一致、拒绝和批准。
