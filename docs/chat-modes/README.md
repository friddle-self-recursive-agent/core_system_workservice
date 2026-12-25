# ChatMode 配置

每个 ChatMode 对象声明一个自己的 `designRef`。对象写入时校验文档可读性与唯一性。每个模式可追加规则和参考资料。用户可在会话的「模式设计」里查看当前作用域生效的字段和设计正文。

```yaml
apiVersion: core/v1
kind: ChatMode
metadata:
  name: chat-mode-doc-edit
  scope: global
spec:
  mode: doc-edit
  enable: true
  route: prompt
  capabilities:
    doc-edit: true
  designRef: DesignDoc/cored-builtin/chat-modes/doc-edit.md
  refRules:
    - DesignDoc/cored-builtin/concepts/rule.md
  refDocs:
    - DesignDoc/cored-builtin/concepts/workflow.md
  tools: [document.edit, workflow-authoring, context.find]
  workflows: []
  prompt: 先读目标正文与规则。保留用户未要求修改的定义，确认预览后保存。
```

`designRef` 指向一个已登记的设计文档。`refRules` 接受 `Rule/<scope>/<name>` 或设计文档引用，`refDocs` 接受 `Doc/<scope>/<name>` 或设计文档引用。模式处理会加载引用的正文和版本。

`tools` 填宿主已接线的工具。`context.find` 提供资料查询，`document.edit` 提供对象编辑入口，`workflow-authoring` 提供工作流草稿与预检，`task.submit` 对接任务事件，`credential.input` 对接运行中的凭据输入。相应操作同时遵循能力和主体权限。

`workflows` 使用 `Workflow/<scope>/<name>` 全路径。工作流创建用此列表检查可引用的子流程，任务提交通道使用其中的 `Workflow/global/default-task`。任务入口还要求 Scheme 已登记 `ChatTaskSubmitted` 并关联对应执行定义。旧对象缺少字段时继承上层或内置默认值。可用 `tools: []` 或 `workflows: []` 清除继承的列表。

## 对话入口与结果

启用 `talk` 的普通会话从对话开始。每次用户发言都可以改变意图。用户在追问弹窗中作答时，系统沿用提问时的模式和当前生效的权限。配置了固定模式的会话继续遵循该限制。文档编辑器、明确的提交指令和工作流确认保留原有校验。

模型通过结构化 `tool_calls` 或 `function_call` 选择意图。正文里的函数示例、命令引用和「确认修改」等历史文字不会触发操作。

| 调用 | 结果 |
| --- | --- |
| `switch_chat_mode` | 只允许选择当前作用域启用的模式。切换后读取该模式的规则与资料，更新工具列表，在转录中记录切换。一次发言可以多次切换，沿用工具循环的轮次上限。 |
| `open_document` | 从本轮 `context_find` 命中的设计文档中选择一份。浏览器按当前账号权限读取原文，转录只保存引用。 |
| `present_document` | 在已授权 `document.edit` 的文档模式中返回标题和完整草稿。自由对话仅保留会话内预览，正式写入仍需走原有流程。 |
| `propose_workflow` | 在允许提交任务的模式下建议工作流名称。用户可把命令填入输入框，核对并发送后才启动。 |

新回合完成时弹出文档预览。重开或刷新会话后，用户从结果卡片查看。任务、工作流或单次运行查询返回真实的工作流名和运行编号后，会话才展示运行详情链接。

### 跳过追问

`ask_user_question` 在交互式 Chat 中允许逐题跳过、撤销跳过和整组跳过。每题按 ID 提交一次。跳过题只传 `{"id":"q1","skipped":true}`，不能附带选项或补充文本。跳过后模型依据已知信息继续，当次续答不再开放追问工具。稍后回答仅收起弹窗。工作流审批和执行节点的提问保留原有协议。
