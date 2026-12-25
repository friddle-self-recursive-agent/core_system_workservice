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

`workflows` 使用 `Workflow/<scope>/<name>` 全路径。工作流创建用此列表检查可引用的子流程，任务提交通道使用其中的 `Workflow/global/simple-task`。任务入口还要求 Scheme 已登记 `ChatTaskSubmitted` 并关联对应执行定义。旧对象缺少字段时继承上层或内置默认值。可用 `tools: []` 或 `workflows: []` 清除继承的列表。

## 只读查证

在需要排查运行的模式中声明相应工具。宿主只向模型提供已装配的工具。系统选择和账号的读取范围同时生效。

| 工具 | 查询方式与证据范围 |
| --- | --- |
| `context.find` | 用完整系统名搜索，优先显示本系统的设计、架构和验收文档，附引用与摘要。打开原文核查具体条款。 |
| `run.read` | 按 `system`、`workflow`、`involved` 查最近运行。用 `run` 查单次运行的节点、挂起原因、执行机观察、复验结果和最近回执。 |
| `log.read` | 用 `run` 定位一次运行，可选 `node`。用 `service` 精确筛选服务调用，按系统查询用 `system`。最多检查最近 20 次匹配运行，默认返回 15 条记录。仅显示控制端保存的轨迹、启动记录和产物摘要，不读取执行机文件或原始终端。 |
| `event.read` | `involved` 接受完整对象引用或精确末段。结果中的 `matchedBy` 区分直接命中和通过运行号关联，保留原事件主体。可按 `run`、`type`、`eventId`、`dedupKey` 收窄。最多关联 50 次最近运行。空结果仅说明当前范围内未查到匹配归档。 |

不带范围的运行和日志查询默认查近 48 小时。结果标记 `truncated`、`logsTruncated` 或 `relatedRunsTruncated` 时，改用完整主体、运行号或节点名缩小范围。会话完成事件只表明收到回执，实际结果以运行状态和复验记录为准。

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

### 普通任务与安装任务

`ChatTaskSubmitted` 只进入 `Workflow/global/simple-task`。安装向导使用 `install-task` 并保留审批阶段。事件注册、唯一派发表、任务模式的工作流授权、运行策略和启用开关须一致。重复提交同一会话的相同内容返回原事件和运行编号。受理后还要查看执行节点回执，不能用运行编号代替实际交付。

公开 GitHub 仓库地址后接“帮我研究这个项目，出一份适配报告”可直接发起普通任务。单独链接、提问、否定与引用保留在对话里。执行端只在获准联网的临时目录检出，报告注明提交版本、源码位置、适用范围和未测试项。归档方按目标系统的文档权限保存 `ReferenceDoc` 并回读，拿到版本和链接后才能声明已归档。

### 从旧内置名称迁移

现有实例的数据库与启动 Scheme 需要一起核对。用一致的离线 SQLite 快照操作。以下两个命令分别预览变化和输出新副本。输出目录事先不能存在。使用内置启动 Scheme 时省略 `-scheme`。

```sh
go run ./cmd/taskmigrate -docs snapshot/docs.db -scheme snapshot/scheme.yaml -enable-simple-task
go run ./cmd/taskmigrate -docs snapshot/docs.db -scheme snapshot/scheme.yaml -enable-simple-task -out candidate
```

- `simple-shot` 改名为 `simple-task`，`default-task` 改名为 `install-task`。省略 `-enable-simple-task` 将保留原开关。旧名称退出活动目录，历史版本及原始内置基线保留。命名冲突、缺少基线、自定义路由冲突和过期的绑定须人工复核。
- 工具保留实例已有的节点、提示词与执行身份。比对新版出厂提示词，确认节点读取 `trigger.request` 和 `trigger.context`。另行检查 Agent、Provider、ConnectorOps 及工作区权限，不会在迁移时创建账号、授予权限或测试外部访问。
- 切换前核对在途运行、挂起任务、工作区锁与恢复策略，隔离验证候选配置。新程序和新配置配套切换，保留旧程序及同一时点的原快照供回退。不要改写旧运行或把历史请求重新派发。
