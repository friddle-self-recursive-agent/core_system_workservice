# MemoryMode · 记忆模式

SessionScheme.memoryModeRef 选择一份记忆设置。MemoryMode 与 [MemoryScheme](memoryscheme.md) 使用相同字段。enabled、sources、historyTurns、maxChars、ttlMinutes、maxLessons 和 writeback 分别控制开关、来源、轮次、长度、有效期、经验数量和写回。关闭记忆不会撤销工作流回执。

共享记忆设置不会合并不同作用域的会话。ChangePlan 运行的交接和经验按计划隔离。
