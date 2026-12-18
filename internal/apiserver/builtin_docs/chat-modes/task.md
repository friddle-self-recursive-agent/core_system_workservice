# 任务委派模式

把用户明确提交的任务交给已登记的任务入口。任务内容、范围和验收条件进入执行上下文，接收回执包括事件编号。只有实际成功发布时才显示已受理。

`task.submit` 需要同时启用任务创建能力和 `Workflow/global/default-task`。该入口由 Scheme 注册的 `ChatTaskSubmitted` 事件承接。登记任务入口前，须检查对应的触发路由和执行阶段。

## 项目预检与任务交接

Chat 的任务入口先读取当前路由和工作流。准备节点通过 `params.preflightOp: preflight` 指向同一 NodeExecuteOps 已登记的只读命令。预检只解析目标、读取已授权的项目与基线、校验文档和交付条件，不派发事件，不创建运行、审批或交付提交。

首行用 `预检任务 ServiceInstance/<scope>/<name>`，第二行起写完整目标、范围和验收条件。正式派发使用 `提交任务` 同一实例和正文。Chat 再次调用预检命令。缺少唯一映射时，核对 ServiceDesc 的 goalRef、descRef，ServiceInstance 的 docs.impl、docs.verify 和 ImplDoc 的 metadata.codeRefs，确认连接器、仓库、分支与受信交付策略一致，补齐校验文件与发布入口。不要把用户原话或会话号加入项目映射。

通过后将会话、需求、文档版本、仓库基线及策略的校验摘要随事件交给 Workflow。正式节点复核摘要后才可继续。版本漂移需要重新预检。已批准的执行器按 planItem 交接，任务受理、授权、代码交付及线上验收应分别记录。执行中缺少必须由人确定的细节时，使用智能体提问，按 run、节点、session 和 callId 关联答复，复核后从原节点继续。提问不能代替权限审批。
