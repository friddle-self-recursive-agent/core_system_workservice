# 六类节点的交付演示

[流程声明](../examples/delivery.yaml) · [相位规范](workflow.md) · [节点定义](../examples/nodes.yaml)

这是合成的一张 Workflow，用于验证跨类型交接和审批。它独立于 Feedback 的多 Run 部署方式。入口为授权启动事件，成功出口为一组独立验证的结果。示例不自动重试，不触发实际发布。

| 来源相位 | 结果 | 目标相位 | 目标输入 ← 来源输出 |
| --- | --- | --- | --- |
| Idle | advance | Preparing | — |
| Preparing | advance | Developing | base ← workspace |
| Developing | advance | AwaitingApproval | source ← source |
| Developing | blocked | Failed | — |
| AwaitingApproval | ApprovalGranted | Publishing | source ← source |
| AwaitingApproval | ApprovalRejected | Failed | — |
| Publishing | advance | Inspecting | target ← deployment |
| Inspecting | advance | Verifying | inspection ← report |
| Verifying | fanout-complete | Reporting | results ← results |
| Verifying | children-failed | Failed | — |

准备工作区用 NodeExecute，开发用 Agent。Gate 只允许原样透传本次批准的 source。ConnectorOps 发布，Service 给出检查报告，子 Workflow 对各项复验并汇聚。完成收齐前不移动，任一失败则沿失败边。未列明的技术故障和结果一律停止在原位等待处理。示例中成功终点接收 results，失败终点保留失败轨迹。
