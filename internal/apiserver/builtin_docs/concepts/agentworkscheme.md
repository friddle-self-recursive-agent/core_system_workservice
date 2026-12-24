# AgentWorkScheme · 节点工作方案

[工作设计](#/agent-design?tab=work) 用 agentWorkRef 绑定工作，用 agentRef 选择执行器。可复用 [SessionScheme](sessionscheme.md)，另行导入 RuleScheme，附加 refDocs、refRules、工具和输入输出约束。旧 WorkScheme 引用继续有效。

S1 生成带来源和版本的 ContextPack。S2 执行并按声明返回产物。result 保留会话回执，报告等结构化字段独立归档。内置模型回执以 verdict 表达 done 或 blocked，阻塞优先。S3 记录 SessionWriteback 和交接。遇到缓存问题自动重新生成，源文档问题提交待审提案。

工作流边可用 `bind: {base: workspace}` 将上游声明的 workspace 传给下游 contextPassing.fields 中的 base。产物按本次派发选择，缺失时停止推进。

出厂对象 `AgentWorkScheme/global/default` 复用 `SessionScheme/global/default`。阶段动作依次为 assemble、execute、record。执行结果的键必须唯一，S3 包含 SessionWriteback。工作回执交给 [Workflow](workflow.md) 查表，S3 不负责移动相位。
