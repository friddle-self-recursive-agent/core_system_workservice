# ChatScheme · 对话设计

新会话优先使用 [ChatModeScheme](chatmodescheme.md)。ChatScheme 保留旧策略的导入方式，省略共享方案时不会自动添加 SessionScheme。已有会话仍按保存的引用解析。

[Agent 设计 → Chat 设计](#/agent-design?tab=chat) 展示当前方案、生效的记忆和可用模式。在这里修改 YAML，先预检差异，再保存。通过「Fork」新建独立的方案，在原文中直接维护 imports。普通会话优先用本作用域的 default，其次用全局 default。创建会话时可以指定 `chatSchemeRef`。每一轮重新解析引用，记录使用的资源版本。

| 阶段 | 英文 | 触发、输入与产物 |
| --- | --- | --- |
| S1 背景装配 | Context assembly | 选定模式后读取 designRef、refRules、refDocs、可委派流程和允许的记忆。模型请求保留引用与修订号。 |
| S2 预更新草稿 | Draft preparation | 问答返回 Answer，修改文档时生成 DocDraft，委派产生 TaskReceipt。普通回答不需要生成草稿。 |
| S3 属性回整 | Metadata reconciliation | 设计文档成功提交且内容发生变化后，按写回开关和元数据策略生成差异及回整记录。取消、预检和版本冲突均保留草稿。 |

```yaml
apiVersion: core/v1
kind: ChatScheme
metadata: {scope: global, name: default}
spec:
  imports: [MemoryScheme/global/full]
  modes: [talk, direct, task, doc-edit]
  designApply: confirm
  stages:
    s1: {action: assemble, label: 背景装配, outputs: [ContextPack]}
    s2: {action: draft, label: 预更新草稿, outputs: [Answer, DocDraft, TaskReceipt]}
    s3: {action: reconcile, label: 属性回整, outputs: [DocDiff, SessionWriteback]}
```

**连续修订**　文档编辑器每轮都使用 `doc-edit`。S2 可沿用同一会话的完整草稿多次修订，澄清问题不会重置草稿。保存成功后使用新版正文与版本号。`designApply` 控制最后的提交确认，连续起草无须打开自动提交。

**设计文档确认策略** 仅作用于对话里的设计文档提交。默认 confirm。点击确认或在有设计稿的会话中输入 Apply 会弹出文件差异。单文件编辑的上一轮为完整改稿时，单独输入「确认」也可发起提交。助手只提出澄清问题后，「确认」作为回答发给助手。点击弹窗确认才发起提交。新草稿或正本已改变时，重新打开差异。direct 允许在明确发起 Apply 时直接提交。两种策略都保留写权限、基线版本与来源冲突校验。

**模式与阶段** ChatMode 决定单轮所用的说明、工具及引用。ChatScheme 限制可用模式并给出三个阶段的处理动作。模式详情分别显示配置和相关草稿。会话内的来源表示这一轮实际读取了哪些资料。三段卡片描述处理规则，不能用它推断文档已保存。

继续阅读 [记忆](#/designdoc/cored-builtin/concepts%2Fmemoryscheme.md) 和 [规则](#/designdoc/cored-builtin/concepts%2Frulescheme.md)。
