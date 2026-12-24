# 调试模式（debug）

用于核对记忆是否按预期装配。默认对话策略未选中 debug，需先选择允许调试的策略。每轮对话在时间线落一条 `memory/debug` 事件：命中来源锚（anchors）、缓存装配形态（cacheWhy：hit:精确键复用 / hit:相关性复用 / miss / degraded / expired / unavailable）、字数用量（chars）、经验条数（lessons）与记忆正文预览（memoryPreview，截断 600 字）。

使用方法：会话切到 debug 模式，提问一个可检索的话题（如「界面装配怎么改」），展开该轮的 memory/debug 事件逐项核对——命中的锚是否与问题相关、门槛（minRelevance）是否把零相关条目挡在装配外、字数是否在 maxChars 预算内。回答应逐条引用命中来源并说明为何命中；资料缺席时显式说明原因。

`context.find` 读取已授权的资料。调试模式没有任务提交、凭据输入或对象编辑的工具。
