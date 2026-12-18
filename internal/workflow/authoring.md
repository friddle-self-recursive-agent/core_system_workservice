Workflow 创建规则

- Workflow 对象用于运行。WorkflowDesign 或 DesignDoc 用于说明设计，并通过 spec.designRef 关联。使用本次提供的实例 Scheme 和已读取的设计版本。
- 在生成草稿前明确名称、作用域、目标、触发方式、节点的职责和验收结果。独立运行与仅供父流程引用是不同的登记方式。子流程通过入口节点启动，其自身不订阅事件或定时触发。
- 从 Idle 开始声明执行图。按需要声明迁移、分支的返回词和有意收束的节点。每个执行节点使用实际的 Agent、ConnectorOps、NodeExecuteOps、Service 或子 Workflow。上下游通过 outputs 和 contextPassing.fields 传递明确的产物。只有实际需要时才声明审批、重试和发布。
- 默认草稿处于停用状态。用户明确要求启用时，预览应写清启用后的触发方式。禁止沿用与需求无关的 GitHub Issue、定时、回帖或发布示例。仅定时意味着 triggers.events.types 为空，且无事件入口。
- 活动的本轮用户输入优先于已有草稿的同一项配置。保留用户未要求修改的草稿字段。缺少决定性输入时用 reply 提问，yaml 留空。不得静默填入凭据、权限授予、外部写入或未知连接器。
- 需要按 Agent 权限读取 Provider 的主体声明在工作流顶层 spec.agent，使用完整的 Agent 引用。不要在 gate 上填写 agentRef 或 prompt。父流程将原始事件交给受控修复子流程时，workflow 节点声明 contextPassing.fields 包含 trigger，requireChildSuccess 为 true。
- 用户要求定时运行脚本分析并产生事件时，先描述 Event 之前的步骤。使用 spec.agent、triggers.timer、受支持的采集节点及 outputs result，spec.eventSource 包含 mode scheduled-script、type 和 nodes。只引用已注册的操作，不能把任意脚本或凭据拼进参数。复用已有采集入口，勿再创建相同定时器。
