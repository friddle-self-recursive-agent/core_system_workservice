# cored 内置文档

打开[内置方案与版本](#/builtins)查看初始化内容和当前配置。用文档数据库启动时，系统只补齐缺失项，保留已经修改的内容。开启写入后可以编辑、对比历史、停用和还原。还原会保留此前的修改记录。

默认「编辑」从当前生效版本开始。保存修改会产生新版本，使用方读取最新版本。初始版本永久保留，恢复旧内容也会产生新版本。

需要一份独立的文档或方案时，选择「Fork」。在新页面填写目标地址，直接编辑文字。保存前能核对来源、目标和差异。系统只在新地址创建副本，原件、草稿和版本记录保持独立。[方案编辑与 Fork](concepts/scheme.md)说明如何引用新方案。

内置项不能删除。停用 Workflow 后，已有运行保留，新运行不再受理。新对话默认从 [ChatModeScheme](concepts/chatmodescheme.md) 引用 [SessionScheme](concepts/sessionscheme.md) 获取共用规则和记忆，通过 ChatMode 的 refDocs、refRules、workflows 选择上下文。改文档模式可读取核心代码开发模板，引用模板不会启动开发。

- [工作报告与提案](concepts/work-reports.md)说明如何查看实际执行结果、验收和落地状态。
- [概念目录](#/designdoc/cored-builtin/concepts%2FREADME.md)涵盖对象、运行、事件、执行、Agent 和规则。
- [默认 Scheme](#/designdoc/cored-builtin/configuration%2Fdefault-scheme.md)展示本构建实际内置的完整 YAML。
- [内置 Workflow](#/designdoc?q=workflows%2F)介绍标准版发出的各条工作流及其使用条件。

实例可在自己的设计仓维护业务文档，在对象上填写 `spec.designRef`。同一 Workflow 在各个 scope 的说明可分别放在 `workflow-design/<scope>/<name>.md`。

- [按设计持续开发和复验](#/designdoc/cored-builtin/workflows%2Fworkflow-design-loop-design.md)说明首次授权、自动启动、返工上限和验收证据。

## 从设计到执行

[会话](concepts/sessionscheme.md)负责共用资料，[对话](concepts/chatmodescheme.md)和[工作](concepts/agentworkscheme.md)分别规定产物。[Workflow](concepts/workflow.md)按回执选择下一相位。对照[开发循环](workflows/core-system-developer-loop-design.md)时，先核对出厂方案、实例当前版本和本次 Run 的来源。内置说明、策略对象和运行快照各自有版本。
