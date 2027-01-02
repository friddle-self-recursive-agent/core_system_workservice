# Memory规则 · 记忆系统

[设置 → 记忆系统](#/system/memory) 快速编辑 `MemoryScheme/global/default`（`spec.type: memory`，旧对象省略 `type` 同样兼容；人话标题「Memory规则」）。[Agent 设计 → 记忆系统](#/agent-design?tab=memory) 可以检查同一对象或另存命名方案。没有保存过的 default 使用内置值，首次保存会创建对象。更新需要原资源版本，过期时刷新后核对新差异。

```yaml
apiVersion: core/v1
kind: MemoryScheme
metadata: {scope: global, name: default}
spec:
  type: memory
  enabled: true
  sources: [history, CtxCache, session_writeback]
  historyTurns: 6
  maxChars: 5000
  ttlMinutes: 10080
  maxLessons: 5
  writeback: true
```

| 设置 | 执行语义 |
| --- | --- |
| enabled | 关闭后不读记忆，也不写入新的经验。显式文档和规则仍会装配。 |
| history | Chat 只读本会话最近 0–50 轮，按时间筛选，超过预算保留最近的文字。 |
| CtxCache | 仅把通过引用许可的匹配条目加入上下文。缓存不可用时记录状态。 |
| session_writeback | Worker 按作用域、工作方案、仓库与记忆方案隔离。只读有效期内去重后的 0–20 条经验。 |
| maxChars / ttlMinutes | 记忆总预算 1–50000 字符，有效期 1–525600 分钟。过期不再召回，历史记录保留。 |
| writeback | 控制经验写入。对话设计稿还需要成功提交和启用元数据自动更新。 |
| mode | `basic`（缺省，配额装配）或 `full`（完全体：CtxCache 按 Relevance Score 0–100 门槛过滤取 TopK）。 |
| maxDocs / minRelevance | 完全体专属：CtxCache TopK（缺省 8，1–50）与装配门槛（0–100，缺省 0=不过滤）。 |
| injectRules / injectConcepts | 完全体专属：规则文档锚与 docType 概念锚随包装配（不占白名单）。 |
| lessonsInChat | chat 会话声明消费经验回读；chat 无 scope/work/repo 分区时仍诚实缺席。 |

## 内置方案

- `MemoryScheme/global/default`：基础方案（history + CtxCache 白名单简介 + 经验回读，配额语义）。
- `MemoryScheme/global/full`：完全体方案（mode: full，maxDocs=12、minRelevance=35、规则与概念锚随包、historyTurns=10、maxChars=12000）。默认共享方案选择 full，兼容 ChatScheme 与 WorkScheme 直接导入 full。对象缺席时以内置 full 形态兜底，创建对象后以对象为准。

- `MemoryScheme/global/graphiti` 是可选的 Graphiti 时序知识图谱方案。沿用 full 的预算与模式，增加 `Graphiti` 来源。切换前应另存一份共享 SessionScheme，把 `spec.memoryModeRef` 指向新方案，再让目标 Chat 或 Worker 引用这份共享方案。编辑记忆方案本身不会切换默认会话。

Graphiti 按当前权限和文档版本补充最多两跳的资料关系，使用记录保留路径与来源 hash。Worker 只收到已确认版本范围内的引用，正向经验写入要求独立验证。资料相关性不能证明验收已通过。需要回退时恢复原共享会话引用。

```yaml
apiVersion: core/v1
kind: MemoryScheme
metadata: {scope: global, name: full}
spec:
  type: memory
  mode: full
  enabled: true
  sources: [history, CtxCache, session_writeback]
  historyTurns: 10
  maxChars: 12000
  ttlMinutes: 43200
  maxLessons: 10
  writeback: true
  maxDocs: 12
  minRelevance: 35
  injectRules: true
  injectConcepts: true
  lessonsInChat: false
```

## 如何导入

新方案从 [SessionScheme](sessionscheme.md) 选择一份记忆，不能再次导入第二份。在兼容的 ChatScheme、WorkScheme、Workflow 或受支持的 Agent 节点（CLI 节点与双引用 `agentRef + agentWorkRef` 节点）上配置 `imports: [MemoryScheme/global/default]`。可以同时导入多个 RuleScheme。相同记忆引用去重，两个不同记忆引用会阻止启动，须明确选择一个。只允许本作用域及 global。未导入记忆的 ChatScheme 或工作方案不启用该记忆链路。

## 验证隔离

让两个流程在同一作用域对同一个 Repository 使用同一个 WorkScheme。第一次执行写入结构化 lessons，第二次可以复用。更换 Agent、模型或流程名不会改变分区。切换仓库或工作方案后不应命中。未绑定仓库时，经验只随该次运行保存。旧式节点仅从工作流导入时以流程和节点隔离。工作经验不会进入公共回整列表。

对话轮次的 memory 记录展示命中来源、历史用量、经验数和字符数。默认的 Chat 直接沿用自己的会话历史，不读取其他会话或任意仓库的经验正文。

在 Chat 设计或工作设计中展开「编辑或另存方案」。记忆下拉框和规则复选框会同步更新 YAML 中的 imports。可直接填写完整引用。移除后保存，后续装配不会再读取该方案。已经启动的工作流会保留绑定版本，版本漂移需重新发起。
