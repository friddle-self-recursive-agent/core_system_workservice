# Agent 节点

[AgentNode Scheme](../schemes/agent.yaml) · [AgentAdapter](../agent.go) · [Workflow](workflow.md)

适合需要模型或 Agent 会话的工作。以 prepare 和 develop 为例，两者均使用 Agent 节点，分别引用自己的工作定义，允许使用不同 Agent。

- `agentRef` 指向 Agent 的执行配置，包括 Provider、机器和能力。`agentWorkRef` 指向 AgentWorkScheme 的指令、模板、资料、工具和 S1/S2/S3。旧 WorkScheme 引用作为兼容入口保留，按原对象读取，不能仅靠替换名称跳到不同版本。节点不复制提示词、模型、Provider 密钥或正文。
- S1 先拿到已冻结的入边输入，再按本次批准版本装配上下文。S2 只读本次许可的资料，返回具名业务产物、session、执行状态、判断词和证据。S3 在提交后用相同结论写回。写经验失败不能重做 S2。
- 端口表是 AgentWorkScheme S2 产物的编译投影。示例显式附投影以便离线运行。生产接入时从已固定的 AgentWorkScheme 与规则生成，冲突拒绝。输入和历史记忆分开。
- `completed + verdict=done + decision=advance` 才可提出成功。显式 blocked 沿受阻边。冲突、缺 session、缺产物、截断或会话失败不得提交成功。独立验证仍由相应执行器出证。

既有通路可包装 AgentCLISpawner、InnerAgentRunner、PlanSessionSpawner。通道变化只改变 Agent 侧。测试应覆盖同一个 Agent 连续做两次工作、失败回报、重发与跨轮隔离。

## 与 SessionScheme 和 ChatModeScheme 对齐

按关联讨论中的新命名，ChatModeScheme 描述对话的整理、决策与委派。AgentWorkScheme 描述一次执行。二者可通过 sessionSchemeRef 引用同一份 SessionScheme，共享 MemoryMode、RuleScheme 和公共文档。两边各自也可引用专属规则和文档。计划固定共同引用与各自引用的版本，同一引用被要求使用两个不相容版本时退回计划处理。

共享 SessionScheme 只共享装配规则。对话的任务版本、当前节点的必需输入、上轮恢复线索和可选记忆仍然分开存取。关闭记忆不能影响工作交接。工作确认成功、失败或受阻时，S3 将同一份裁决和证据链接反馈给关联工作项。工作项展示进度，Workflow 继续独占相位写权。

离线检查器只验证 Agent 和工作定义的引用形态，未运行真实 SessionScheme 解析和上下文装配。
