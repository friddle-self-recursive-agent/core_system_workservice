# AgentWorkScheme · 节点工作方案

[工作设计](#/agent-design?tab=work) 用 agentWorkRef 绑定工作，用 agentRef 选择执行器。可复用 [SessionScheme](sessionscheme.md)，另行导入 RuleScheme，附加 refDocs、refRules、工具和输入输出约束。旧 WorkScheme 引用继续有效。

S1 生成带来源和版本的 ContextPack。S2 执行并按声明返回产物。result 保留会话回执，报告等结构化字段独立归档。内置模型回执以 verdict 表达 done 或 blocked，阻塞优先。S3 记录 SessionWriteback 和交接。遇到缓存问题自动重新生成，源文档问题提交待审提案。

工作流边可用 `bind: {base: workspace}` 将上游声明的 workspace 传给下游 contextPassing.fields 中的 base。产物按本次派发选择，缺失时停止推进。

出厂对象 `AgentWorkScheme/global/default` 复用 `SessionScheme/global/default`。阶段动作依次为 assemble、execute、record。执行结果的键必须唯一，S3 包含 SessionWriteback。工作回执交给 [Workflow](workflow.md) 查表，S3 不负责移动相位。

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
