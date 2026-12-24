# ChatModeScheme · 对话策略

[对话设计](#/agent-design?tab=chat) 通过 sessionSchemeRef 引用 [SessionScheme](sessionscheme.md)。用 imports 追加 RuleScheme，用 refDocs 和 refRules 增加文档。ChatMode 决定单个模式的提示词和工具。禁用规则和模式限制在合并之后生效。

S1 汇总授权范围内的资料、近期对话与决策。S2 回答、起草或派发。明确引用上文的任务会附上本轮讨论快照和方案版本。S3 记录回执及任务版本。以“决定：”“约束：”或“验收标准：”开头的用户决定可保留至记忆过期。用“开始新任务”或“清空本轮决策”清除决定。

旧 ChatScheme 及会话中已保存的引用继续可用。

## 默认选择

默认引用为 `ChatModeScheme/global/default`，共享 `SessionScheme/global/default`。对话按 assemble → draft → reconcile 处理。designApply 为 confirm。direct 允许显式提交时省去确认弹窗，仍须通过权限与版本检查。

| 默认集合 | 单轮模式 |
| --- | --- |
| 包含 | [问答](../chat-modes/talk.md)、[直接交互](../chat-modes/direct.md)、[任务](../chat-modes/task.md)、[改文档](../chat-modes/doc-edit.md) |
| 需要额外允许 | [调试](../chat-modes/debug.md)、[安装](../chat-modes/install.md) |

以会话保存的引用为先。没有指定时先查当前作用域，再查全局。优先选择 ChatModeScheme，同时保留定制的全局 ChatScheme/default 相对出厂原值的优先级。策略允许的模式还须满足单轮启用状态和固定路由，禁用工具不能通过更换模式重新获得。
