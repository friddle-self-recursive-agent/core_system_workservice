# 子 Workflow 节点

[SubWorkflowNode Scheme](../schemes/subworkflow.yaml) · [SubWorkflowAdapter](../subworkflow.go) · [Workflow](workflow.md)

父 Workflow 通过一个节点运行独立子图。`workflow` 指定子定义，`mode` 区分 single 与 fanout，`join` 指定 allSucceeded 或 allTerminal。子图运行时有自己的相位表和 Run ID，只能输出结果，不能直接改变父图。

- 启动前校验引用环、作用域、入口和出口。先固定子项清单、itemKey、输入及预期子图版本，再创建子 Run。单实例也走同一协议。空集合须单独声明处理方式，严格模式默认停止。
- 父 Run 停在原相位。以父尝试和 itemKey 关联子 Run。汇聚器拒绝未登记子项、错误 Run 与重复计数。全部结束后按 itemKey 固定映射为集合，原始产物保留每个子 Run 的出处。
- allSucceeded 要求全成功。allTerminal 允许收齐失败项，但结果必须区分 fanout-complete 与 children-failed。任何失败均不可伪装成全绿，部分结果须走专用处理边。父取消要传播到已派发子作业。
- 实现包装 FanoutLauncher、嵌套 Run 和汇聚回调。离线示例使用已聚合的父侧计数，未模拟真实子调度。测试须区分仍有子项运行、全完成且含失败、全成功三种状态。
