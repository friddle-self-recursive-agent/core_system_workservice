# SessionScheme · 共享会话方案

[会话共用](#/agent-design?tab=session) 定义记忆、规则、文档与模板。ChatModeScheme 与 AgentWorkScheme 可以引用同一个方案，分别再增加自己的规则和资料。新建两类方案时省略 sessionSchemeRef 会选用 SessionScheme/global/default。旧引用保持原有内容。

```yaml
kind: SessionScheme
metadata: {scope: global, name: default}
spec:
  type: session
  memoryModeRef: MemoryScheme/global/full
  imports: [RuleScheme/global/default]
  refDocs: [DesignDoc/cored-builtin/concepts/session-context.md]
```

memoryModeRef 支持 MemoryMode 和现有的 MemoryScheme。只能选择一份记忆。共享层禁止继续引用 SessionScheme。先合并共享层，再合并调用方与节点导入。规则文档优先且保留全文，重复引用只装配一次。contextTemplate.parts 按声明拼接，非规则文档可选择 full、summary、index 或 concept。相同阶段的同一引用只能有一个展示方式。

在 `/v1/session-policy` 中指定 scope 与 ref，检查 effective 中的引用、版本、规则和记忆。执行时读取文档正文并记录实际版本。
