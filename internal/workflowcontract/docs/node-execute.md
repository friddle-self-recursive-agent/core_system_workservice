# NodeExecute 节点

[NodeExecuteNode Scheme](../schemes/node-execute.yaml) · [NodeExecuteAdapter](../node_execute.go) · [Workflow](workflow.md)

执行可明确验证输入输出的动作，例如准备工作区、规则检查和构建。`nodeExecute` 指向 NodeExecuteOps，`op` 必须存在于该对象。builtin、generated、script、cli 的实现位置、容器、机器和凭据归对象定义。

适配器复用 NodeExecuteRunner，固定实现版本、动作和输入。进程结果要关联命令、退出码和结构化产物。退出非零、无法解码或输出不匹配均不能发布成功。unsupported 和 dependency-missing 只有声明了相应结果及处理边才可路由。

一个执行前检查如果只服务于单次启动，绑定同一个 attempt，下游不得观察到半成品。需要独立重试、审批或业务分支时，明确建成一个节点。迟到回执按派发身份过滤，不能用当前 Run 的相位替旧作业补身份。
