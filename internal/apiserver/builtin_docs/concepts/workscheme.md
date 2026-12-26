# AgentWork规则 · 可复用工作

新工作使用 [AgentWorkScheme](agentworkscheme.md)。这里保留已有 WorkScheme 的操作说明。

[工作设计](#/agent-design?tab=work) 使用通用对象 WorkScheme（人话标题「AgentWork规则」）。当前支持 type 为 agentwork；旧对象 type=agent 仍按同一语义受理。scope 表示工作归属，同一个作用域可以定义多种工作。

| 层 | 负责 | 切换执行器时 |
| --- | --- | --- |
| Workflow NodeScheme | 相位、入口、依赖、输入传递及双引用 | 更换 agentRef，保留 agentWorkRef |
| AgentScheme | Agent 对象中的 runtime、Provider、接口和 CLI 导入、代理与机器 | 校验新执行器是否能满足工作所需能力 |
| AgentWork规则 | 工作指令、文档、规则、工具、产物、经验策略（对象 kind=WorkScheme） | 在多个工作流间共享，同一仓库可复用经验 |

在原文中直接维护指令和 `imports`。通过「Fork」新开一份方案，原有工作流继续引用原方案。

## 先定义工作

先登记 [review 规则](#/designdoc/cored-builtin/concepts%2Frulescheme.md)，再在已经存在的 cored 作用域创建工作。以下名称为示例。

```yaml
apiVersion: core/v1
kind: WorkScheme
metadata: {scope: cored, name: review}
spec:
  type: agentwork
  imports: [MemoryScheme/global/default, RuleScheme/cored/review]
  prompt: 依据规则复核触发信息，返回包含 findings 数组的 JSON。
  refDocs: [DesignDoc/cored-builtin/concepts/workflow.md]
  refRules: [DesignDoc/cored-builtin/concepts/rule.md]
  tools: []
  stages:
    s1: {action: assemble, label: 背景装配, outputs: [ContextPack]}
    s2: {action: execute, label: 工作执行, outputs: [result, findings]}
    s3: {action: record, label: 经验写回, outputs: [SessionWriteback]}
```

## 再在流程中引用

```yaml
spec:
  imports: [MemoryScheme/global/default]
  phases:
    - name: review
      phase: Reviewing
      unit: agent
      agentRef: Agent/global/reviewer
      agentWorkRef: WorkScheme/cored/review
      contextPassing: {fields: [trigger]}
```

也可把 RuleScheme 放在节点 imports，仅对该节点生效。不要同时内联 prompt、工具、文档、产物、模型、连接器或执行器。迁移旧节点时先提取工作内容，再在 Agent 上登记启动方式，最后替换节点并预检。旧式节点可以继续使用原有字段。

## 执行三段

> 三段定义由运行时按「装配 → 执行 → 写回」三阶段管线依次落地（而非硬拆为三次独立 LLM 调用），`stages` 的 `outputs` 约束会与规则校验联合生效。

1. **背景装配 · Context assembly**。启动时解析两份引用和所有 imports，固定资源版本。分发前复查版本，读取获准的资料、规则、节点输入和分区经验。尚未调用执行器，也不写入经验。
2. **工作执行 · Work execution**。根据 Agent 选择 ConnectorOps CLI。输入或启动能力不满足规则时停止。运行后验证完成状态、会话回执及规则要求的字段。输出示例为 `{"findings":[],"verdict":"done","filesTouched":[],"lessons":["先核对触发事件对应的修订号"]}`。
3. **经验写回 · Experience writeback**。成功后按记忆策略把 verdict、filesTouched 和 lessons 写入经验记录，剔除敏感信息。记录写入失败会在运行历史中说明，避免因记录失败重复执行工作。未开启写回时跳过。

[Agent 运行时](#/designdoc/cored-builtin/concepts%2Fagent.md) · [记忆隔离](#/designdoc/cored-builtin/concepts%2Fmemoryscheme.md) · [对话三段](#/designdoc/cored-builtin/concepts%2Fchatscheme.md)

## 运行上下文核对

工作声明可用 `providerRefs` 列出本作用域或全局 Provider。运行开始和分发前会核对是否登记、启用和版本一致。执行器收到的 `work.providers` 只含引用与版本号，调用授权和凭据仍由连接器单独处理。需要探测可用性的节点可另设 `requiredProviders`。

`work.capabilities` 列出本轮每个 Provider 的接入面：角色（`machine`、`model`、`http`）、连接器、`endpoint`、`baseUrl`、`defaultModel` 及非敏感配置字段。执行器按角色和字段选择目标，不依赖 Provider 名称；改名或收敛 Provider 后仍能工作。凭据和密钥引用不在其中，调用授权仍由连接器单独处理。

`work.refDocs` 与 `work.refRules` 保留引用顺序，正文在 `work.references`。默认文档总量为 500,000 个 Unicode 码点，另受模板字节预算和执行器传输限制。建议首轮只注入任务摘要和验收要求，完整资料按需读取。引用缺失或超额时会阻止派发。工作流与工作方案若都指定记忆策略，应引用同一份 MemoryScheme。

### 执行前同步文档目录

在工作设计中勾选「执行前同步只读文档目录」，或在 WorkScheme、AgentWorkScheme 中配置以下字段。默认关闭。SessionScheme 只提供共用引用，由工作方案决定是否同步。

```yaml
spec:
  contextTemplate:
    syncctx: true
    remote: true
```

已审核的 ChangePlan 派发前，cored 合并会话、工作方案和节点的有效引用，核对权限与计划版本，准备脱敏的文档和规则包。目录保留引用路径。提示词仍使用 full、summary、index、concept 四种视图。目录提供对应原文，指定 selector 时仅提供选中章节或表格行。目录不包含未引用的资料、历史会话记录、凭据或工作区副本。同步与 remote 可以独立启用或同时启用。已有 sync 字段继续兼容。资料不够时，运行 `corectl context find 关键词` 搜索获准的原文，包括索引省略的细节。根据命中行号和片段，使用 `corectl context get <ref>` 可重新读取这次派发的版本，离线查找不需要 HTTP 回调。

```sh
cat "$CORED_CONTEXT_DIR/INDEX.json"
grep -rnF -- '验收条件' "$CORED_CONTEXT_DIR"
```

执行器通过标准输入接收独立的 payload.contextDirectory，检查路径与摘要，在仓库外按执行尝试建立私有临时目录。使用 delivery-worker.py 时将 context_directory.py 一并安装。文件权限为 0400，目录为 0500，使用沙箱时以只读方式挂载。子进程只获得目录位置与原有工作输入。退出后清除目录，重新派发按新计划重建。受信任的执行器返回 contextDirectorySHA256 确认同步，缺少或不匹配时不能通过。同步回执只证明文件交付。是否阅读、如何落实要求，需核对工具记录与验收证据。

### 第三步提交功能说明

每次运行都要在第三步 S3（`contextFeedback`）检查本轮受影响的文档并提交补充提案。本轮实现补足了功能设计时，用 `descProposals` 提交同系统已引用 Desc 的修订申请（ref、feature、description、reason、codeRefs 和 metadata.tags）。代码引用列出本次 filesTouched 中的仓内相对路径 path 与函数或组件 symbol，标签用 `topic:关键词`。运行历史展示反馈状态和待审数量。审批通过后，功能说明、代码定位和主题标签才进入后续文档检索。

### 第三步提交创建提案

工作流安装或接入基础设施（例如 MySQL、PostgreSQL、Authentik）时，可在同一 `contextFeedback` 中提交待审草稿，由审批后生效：

- `secretProposals: [{name, system?, generate, length?, value?, overwrite?}]`：生成随机凭据（默认 32 字节，可配 16-64）或保存从已安装服务取得的凭据。明文只允许出现在 `secretProposals.value`，控制器在归档、快照和产物前将其剔除；同名默认复用不轮换，显式 `overwrite` 且归属一致才更新。生成或保存后以 `secret:<name>` 引用。
- `providerProposals: [{name, action: create|update, reason, spec}]`：提交 Provider 对象创建或更新草稿，附完整 `kind`、`endpoint`、`config`、`auth` 与密钥引用。Provider 引用 `secret:<name>` 时该密钥必须在账；声明不得包含明文凭据。批准后按普通 Provider 写路径入库。
- `documentProposals: [{repo?, path, docType, title, summary?, body, reason, tags?, providerRefs?, environments?}]`：在本系统 `systems/<system>/docs/` 下创建新文档草稿；已存在的文档改用 `documentIssues` 修订。`docType` 使用注册类型：设计与验收规则文档（Goal、Desc、CodeDesign、DeployDesign、InternalAcceptance、ExternalAcceptance、UIAcceptance）；技巧文档用 `SkillDoc`（可用 `providerRefs` 指向 `Provider/<scope>/<name>`）；环境文档用 `EnvironmentDoc`（可带 `environments`）；注意事项用 `NotesDoc`；开发细节用 `DevDetailsDoc`。`SkillDoc`、`EnvironmentDoc`、`NotesDoc`、`DevDetailsDoc` 是参考或辅助文档，不触发系统同步。运行时报告不是文档，不要把 Report 作为文档提案提交。

这三类提案与 `descProposals`、`documentIssues` 一样只写待审草稿（`FieldManager=work-context:proposal`），不直接改设计源或对象；审批通过后才生效。
