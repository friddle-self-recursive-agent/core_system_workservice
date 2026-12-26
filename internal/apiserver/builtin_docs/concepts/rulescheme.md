# Rule规则 · 可导入规则

`RuleScheme/<系统作用域>/sync_flow_policy` 用 `spec.syncFlow` 控制确定性同步流程：`maxSyncing`（缺省 1）、`order`（`fifo`/`name`）与 `waves`（`{id, title, targets, system, maxSyncing, gate}`；`gate` 可为 `all_insync` 或 `integration_acceptance`，后者要求已通过验收报告）。系统作用域规则沿系统树向上继承并可覆盖全局规则。流程控制全部由 Scheme 与 Go 调度器计算，不调用 Agent/LLM；`workflow_run_policy` 的工作流阶段并发限制仍独立生效。

- **sync_flow_policy**：`RuleScheme/<系统|global>/sync_flow_policy` 的 `spec.syncFlow` 声明同步准入与波次门禁。`maxSyncing` 限制同时同步的系统数（缺省 1）；`waves` 按顺序定义目标、系统子树作用域、并发和门禁，未匹配的系统进入最后逐系统波次。等待中的系统合并待同步修订，不派发阶段；满足门禁与名额后提升为 `syncing`。

`RuleScheme/global/workflow_run_policy` 可用 `spec.systemLimits` 按系统子树限制 SystemLoop 并发。每项填一个唯一的 `system` 和正整数 `maxConcurrent`。例如 `[{system: team, maxConcurrent: 5}]` 使 team 及其全部后代最多同时执行五个阶段。挂在祖先系统上的限制递归覆盖后代；未列出的系统沿用现有调度规则。降低上限时已派发的工作继续，空位恢复后再受理新阶段。普通一次性任务和其他子树不占该名额。

[规则设计](#/agent-design?tab=rule) 使用对象 `RuleScheme`（`spec.type: rule`，旧对象省略 `type` 同样兼容；人话标题「Rule规则」），把多份说明和机器可检查的约束保存为一个版本化对象。只需要解释背景时，在工作方案的 refRules 直接引用文档。需要复用限制时，通过 imports 导入规则方案，两者可以同时使用。

```yaml
apiVersion: core/v1
kind: RuleScheme
metadata: {scope: cored, name: review}
spec:
  type: rule
  refRules: [DesignDoc/cored-builtin/concepts/rule.md]
  requiredInputs: [trigger]
  requiredOutputs: [result, findings]
  deniedTools: [publish]
```

1. 解析 Workflow、节点及 AgentWorkScheme 或兼容 WorkScheme 的 imports。拒绝不存在、越域或类型错误的引用。相同方案只加载一次。
2. 将规则文档并入工作引用。规则的输入和输出要求取并集。任意规则禁止的工具都不能作为工作所需工具，启动导入中的同名操作也会移除。声明限制不能授予系统权限。
3. 分发前检查 trigger 等输入是否实际存在，缺失时不调用模型。返回后检查指定产物。result 表示连接器会话回执，其他字段来自最后一条结构化回答。
4. Chat 可以导入仅含规则文档或工具限制的方案。包含 Worker 输入输出约束的规则不能用于 Chat。

工具筛选作用于交给适配器的能力清单。独立 CLI 的系统权限仍由运行环境、角色和连接器控制。

[项目文档需求与对齐修复](system-doc-scheme.md)使用同一类对象。内置的 `system_doc_scheme` 通过 `spec.docValidate` 声明文档类型、检查规则、标签和关联。项目可以继承全局值，也可以保存自己的要求。

## 文档版本差异

Worker 可用 `documentDiffRefs` 指定需要查阅相邻版本差异的 Doc 或 DesignDoc。默认也检查直接交付的普通全文文档。任一已导入规则设置 `includeDocumentDiffs: false` 会禁用补丁。仅引用差异的文档不会加入全文列表，压缩过或限定了定位符的文档不会附带全文补丁。历史不可用时标为 unavailable，截断时保留 truncated。变更计划会固定这些引用的当前内容版本。

## 工作流复用

内置 `RuleScheme/global/workflow_run_policy` 通过 `spec.oneShotRef` 选择已登记的 Workflow。默认沿系统树依次查找目标系统、各级祖先系统和全局的同名规则，只有未配置时才查下一层。系统规则可以指向自身、祖先系统作用域或全局；祖先系统规则可以指向自身、更上级祖先或全局；全局只能指向全局。停用规则会关闭对应入口。具体流程的启用状态、系统准入、角色权限和工作区检查仍然生效。新安装的普通任务默认直接进入 `Workflow/global/simple-task`。已有实例保留已保存的版本，停用时不另找执行器。

全局规则的 `spec.sharedWorkflowsOnly` 默认为 `false`，未填写时保留系统级 Workflow 和初始化模板。实例显式设置为 `true` 才将新建、编辑和初始化限制到 global 和已登记的系统作用域（作用域为系统名，自动覆盖其子树），普通任务沿系统树向祖先和全局选择入口。系统名按 ServiceDesc 登记核对。只有实例的全局运行规则能设置此项。切换归属限制不改变普通任务的出厂入口，也不改写历史和已有计划。

全局规则的 `legacyBindings` 保存已核对的存量对应关系。每项包含 `sourceRef`、`sourceRevision`、`system` 和 `family`。来源引用必须唯一，`system` 为空表示全局。目录和运行查询按系统作用域与用途归并。引用、版本或作用域不符时仍显示原始条目。归入 `simple-task` 只影响历史查询，新任务仍要重新核对一次性入口。这里不能授权运行、替换审批、修改执行节点或删除历史。恢复上一版规则可撤回本次整理。

可选的 `designSections` 仅配置设计目录。每项填写 `scope`（`system` 或 `global`）、`key`、`title` 和可选的 `description`。系统作用域栏目按已登记系统逐系统展示。`legacyBindings[].designKey` 指向相同作用域类型的栏目，独立于运行查询的 `family`。未设置栏目时保留逐份定义的视图。目录和归属限制可分别启用。

在运行页填写意图和上下文。提交时核对预览的规则和工作流版本。申请只产生一条排队的 Run，不写 Workflow、AgentWorkScheme 或审批记录。来自历史运行的材料按来源编号查阅，不复制会话、授权、产物和验收结论。完整条件见 [工作流选择](workflow.md#先选流程再写本次意图)。
