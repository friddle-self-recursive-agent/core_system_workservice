# ConnectorOps 节点

[ConnectOpsNode Scheme](../schemes/connectops.yaml) · [ConnectOpsAdapter](../connectops.go) · [Workflow](workflow.md)

调用一个已登记的外部操作，例如发布制品。`connector` 引用 ConnectorOps，`op` 选择操作，`dispatch` 选择 interface、cli 或 http。类型实现解析 ConnectorScheme 与 Provider 权限。通道的切换不能改变产物或分支含义。

输入只由声明的端口和已核准的参数提供。执行计划复用 ConnectOpsRunner 和现有通道接口。外部系统返回操作标识、业务结果和产物。HTTP 成功、CLI 零退出码仅代表收到回执。必须有对应操作的成功记录，失败、未知决定、无结果都不能当成 advance。

发布类操作保存稳定 operationKey，网络超时先用该键查发布记录。无法确认时等待人工核对，不在新 attempt 盲目重发。举例，发布接受 SourceSnapshot@1，交付 Deployment@1。验证 A、B 连续使用同一连接器时，A 的重复回执不能完成 B。
