# Agent

Agent 声明执行时使用的运行方式、默认模型 Provider 和规则引用。Workflow 节点通过 Agent 引用调用它，节点配置可以为单次任务提供更具体的要求。Provider 名和模型的实际取值应以该次运行快照为准。

Agent 对象页用于查看调用方、运行绑定和显式规则引用。Run 中的会话记录用于查看这次实际收到的上下文、模型和输出。接入特定项目时，可以复用共用规则，再通过引用补充该项目独有的边界与审批条件。

## AgentScheme 与启动配置

[Agent 配置](#/agent-design?tab=agent) 沿用 Agent 对象。Workflow 的 agentRef 指向它。工作目标、领域资料和规则放在 [AgentWorkScheme](agentworkscheme.md) 中。把下列示例替换为已登记的对象。

```yaml
spec:
  runtime: codex
  defaultProvider: Provider/global/reviewer
  startup:
    cliRef: ConnectorOps/global/connectops-codex
    operation: codex-exec
    imports: [Interface/global/context, ConnectorOps/global/review-tools]
```

cliRef 必须与 Provider 的 connector 一致。未填写时从 Provider 解析。未指定 operation 时使用运行时名加 `-exec`。切换 DSH 时可选择已配置 DSH 的另一份 Agent。它需要已接入的 CLI ConnectorOps、可用的授权类型、隔离镜像和符合会话回执约定的操作。平台不会自动安装外部命令。

在此启动 Chat 会话时使用 [对话策略](chatmodescheme.md) 和该 Agent 的对话上下文。可用 chatProvider 单独指定对话模型。执行侧只有 CLI Provider 时，对话沿用系统的 HTTP 对话模型。CLI 工作的分发由工作流节点负责。
