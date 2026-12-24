# ChatModeScheme · 对话策略

[对话设计](#/agent-design?tab=chat) 通过 sessionSchemeRef 引用 [SessionScheme](sessionscheme.md)。用 imports 追加 RuleScheme，用 refDocs 和 refRules 增加文档。ChatMode 决定单个模式的提示词和工具。禁用规则和模式限制在合并之后生效。

S1 汇总授权范围内的资料、近期对话与决策。S2 回答、起草或派发。明确引用上文的任务会附上本轮讨论快照和方案版本。S3 记录回执及任务版本。以“决定：”“约束：”或“验收标准：”开头的用户决定可保留至记忆过期。用“开始新任务”或“清空本轮决策”清除决定。

旧 ChatScheme 及会话中已保存的引用继续可用。
