# ChatBridge 接入飞书

ChatBridge 是 [CoredBridge](coredbridge.md) 的飞书适配器。一个飞书企业自建应用绑定一个 cored Agent。员工在单聊中提问，也能在指定群里 @ 机器人。Agent 负责理解请求和判断风险。cored 按发起人的真实身份检查权限，保存审批、派发和回执。机器人只向发起人私聊发送详情。

## 消息如何流转

```mermaid
flowchart TD
    F[飞书单聊或允许的群内 @] --> G[核对应用、租户、发送人、消息 ID]
    G --> I[按 open_id 唯一匹配 User]
    I -->|未绑定或无读取权| N[说明未执行的原因]
    I -->|允许| A[统一 Chat Agent 与工具循环]
    A -->|咨询或追问| C[写入发起人的 cored Chat]
    A -->|明确拒绝| N
    A -->|任务或缺陷| P{核对工具、角色和审批策略}
    P -->|允许自动运行| W
    P -->|需要审批| O[飞书私聊指定负责人]
    O -->|拒绝、超时或投递失败| N
    O -->|同意| V[复查申请人和审批人]
    V -->|失效| N
    V -->|通过| W[启动唯一目标工作流]
    W --> R[核对会话、事件、根运行和终态]
    R --> C
    N --> C
    C --> D[私聊发起人，原群只回复状态和编号]
```

未匹配到授权用户的请求不建立 Chat，也不调用模型。飞书只收到绑定提示。审批卡片的两个按钮和兼容的私聊指令共用现有 `/approve` 和 `/reject` 解析器，`cb-` 编号指向一条不可替换的原始请求。工作流自己设置的审批节点仍然有效。

| 使用方式 | 处理结果 |
| --- | --- |
| “如何报告登录失败？” | Agent 可查询有权访问的资料，直接回答或追问。 |
| `/task 汇总本周工单` | 可直接查询、汇总。需要委派时申请 `Workflow/global/simple-task`。 |
| `下发任务 修复登录失败` | 发起审批，批准后进入普通任务工作流。 |
| `/bug 保存设置后页面空白，刷新后恢复` | 提醒负责人可能创建 GitHub Issue。只进入 `Workflow/global/cored-bug-report`，避免同时启动开发流程。 |
| `/approve cb-…` | 仅接受指定负责人在私聊中的有效裁决。批准只对这一条请求生效。 |
| `/reject cb-… 已有工单跟踪` | 发起人收到未执行原因，原 Chat 保留结果。 |

## 开通机器人

1. 在飞书开放平台为企业自建应用启用机器人能力，设置用户可用范围。按[权限管理说明](https://open.feishu.cn/document/server-docs/application-scope/introduction)导入下方的应用身份权限，完成必要的审核与发布。
2. 在事件订阅中选择长连接，订阅 `im.message.receive_v1`。使用官方 Go SDK 连接，无需暴露公网回调 URL。飞书需要验证连接时，先启动已配置的实例。详见[消息接收说明](https://open.feishu.cn/document/uAjLw4CM/ukTMukTMukTM/reference/im-v1/guide/faq)。
3. 将应用加入需要接入的群，配置准确的群 ID 与机器人 open_id。只用单聊时，保留空的群列表和机器人 ID。

```json
{
  "scopes": {
    "tenant": [
      "im:message.p2p_msg:readonly",
      "im:message.group_at_msg:readonly",
      "im:message:send_as_bot"
    ],
    "user": []
  }
}
```

仅接收发给机器人的单聊和指定群内的 @ 消息，无需申请全群消息或代用户发消息权限。文档、邮箱或以本人身份调用飞书 API 需要单独的用户授权。ChatBridge 不读取个人 OAuth 登录态，也不会把审批人的凭据传给任务。

## 绑定实例

配置 `ConnectorOps/global/connectops-feishu` 的 `spec.config`。沿用现有秘密库引用，把真实值保留在实例秘密库。此版本使用飞书官方域名。

```yaml
mode: http
appIdRef: secret:feishu/app-id
appSecretRef: secret:feishu/app-secret
```

把下面的 JSON 保存在实例独立的配置文件中，设置环境变量 `CORE_SYSTEM_FEISHU_CHATBRIDGE` 指向它的路径。替换租户标识、Agent 引用和负责人邮箱后重启 cored。未设置这个环境变量时不会启动监听，显式启用但配置不合法时启动会报错。

```json
{
  "tenantKey": "TENANT_KEY",
  "botOpenId": "",
  "groupChats": [],
  "scope": "global",
  "agentRef": "Agent/global/setup-default",
  "ownerEmail": "owner@example.test",
  "autoTasks": true,
  "approvalMinutes": 30
}
```

- `agentRef` 必须指向已存在的 Agent，使用其 `chatProvider` 或兼容的 HTTP 对话模型。实例须启用 Chat 模式和持久化 Chat 目录。该 Agent 负责接待与判断，工作流按各自的执行器配置运行。
- `ownerEmail` 仅用于匹配 cored 内 `User/global/*` 的 `spec.contact.email`。发起人、负责人都要在同一个飞书应用下完成 `spec.feishuAccountId` 绑定，类型为 `open_id`。没有唯一匹配、关闭通知、负责人和发起人为同一人时，不会找其他管理员代批。
- `groupChats` 填允许的 `oc_…` 群 ID。非空时 `botOpenId` 必填，值是该应用机器人的 `ou_…`。群内按话题或根消息和发起人分别建会话。单聊按会话和发起人延续。
- `autoTasks` 省略时关闭。开启后，只有已确认低风险的动作与发起人的目标工作流调用权同时成立才能自动派发。只读查询直接使用有权限的工具。生产环境应另行限制工作流工具、工作区和凭据。需要逐单审批时设为 `false`。
- `approvalMinutes` 默认为 30，范围 1 至 1440。超时、拒绝、账号变化、权限复核失败均不派发。收到审批命令不会改变任何用户角色。

### cored 权限配置

| 主体 | 要求 |
| --- | --- |
| 咨询用户 | 在绑定的 `scope` 具有 `read`。 |
| 自动派发用户 | 另需对 `Workflow/global/simple-task` 具有 `call`。 |
| 审批负责人 | 在绑定范围具有 `read`，对该请求的工作流同时具有 `call` 和 `approve`。 |

通过现有 Role 或 Group 分配。例如负责人角色可使用下列权限条目。只授予业务需要的范围。

```yaml
permissions:
  - {scope: global, actions: [read]}
  - {scope: Workflow/global/simple-task, actions: [call, approve]}
  - {scope: Workflow/global/cored-bug-report, actions: [call, approve]}
```

已绑定且有读取权、缺少直接调用权的发起人可以提出申请。负责人明确授权后，只派发这一次请求。没有读取权的用户不能申请代跑。审批与执行前都重新读取角色。审批记录保留请求、发起人、负责人、裁决消息 ID 和原因。

### 工作流前提

普通任务要求启用 `ChatTaskSubmitted` 的唯一 `simple-task` 路由、有效的一次性任务策略和可执行的 Agent 连接器。报 Bug 采用可选的 `cored-bug-report` 模板。通过实例安装向导安装完整模板，包括对应的 `NodeExecuteOps`。配置 `github-issue` 节点目标仓库和 `connectops-gh` 的查询、新建 Issue 能力，再按需启用工作流。模板初始关闭。提交缺陷可能把原文传给仓库，审批前应检查披露范围。创建 Issue 和完成修复是两个独立结果。

## 运行与验证

| 代码入口 | 职责 |
| --- | --- |
| `connectors/feishu/talk.go` | 官方 SDK 长连接、过滤事件、机器人私聊和回复消息。 |
| `internal/chatbridge` | 收件去重、状态迁移、一次审批、持久化发件箱、失败重试。 |
| `internal/sessionchat/chatbridge.go` | 按会话执行统一 Chat 回合，保留工具调用与结果。 |
| `cmd/cored/chatbridge_feishu.go` | 实例配置、用户反查、权限检查、工作流调用与结果转发。 |
| `internal/workflow/chatbridge.go` | 只读取会话、去重键、工作流和事件都吻合的根运行，排除子运行和重放。 |

使用一个活跃监听实例和持久卷。收件与发件保存在 Chat 目录的 `chatbridge` 子目录中。SQLite 使用独占锁，每个应用和租户共用一份本地账本。单个工作线程按序处理，无跨副本分布式锁。消息是文本，最大 10 KiB。账本包含私聊原文和审批记录，需按实例策略控制备份、访问和保留期。

入口收到消息后先入库，重发同一个消息 ID 不会重复派发。派发前先写入 `dispatching`。中途重启只核对已有运行，避免在派发结果不确定时再次执行。五分钟内无匹配回执会告知发起人待核实，之后继续查询。运行历史已被清理或从内存窗口移出时需人工核对。投递最多尝试 10 次，最终失败保留在 `deliveries` 表中。飞书回复失败不会触发任务重跑。

上线前可用测试租户验证单聊问答、非 @ 群聊过滤、非负责人审批、过期审批、同一个消息重复投递，以及执行器停用时的失败原因。切换到真实仓库前应在隔离仓库核对一次 Issue 编号。撤销接入时移除环境变量并重启，保留账本以供核查。

## 实例目录映射与联调

设计见 core_system 的 concepts/ChatBridge.md。实例配置由 scheme_define/views.yaml 中的 FeishuChatBridge 声明生成。应用凭据可通过 CORE_SYSTEM_FEISHU_CHATBRIDGE_CREDENTIALS 指定的只读目录注入，文件名为 app-id 和 app-secret。只用于专属的飞书官方连接，目录缺少文件时禁止回退到共享凭据。

directoryEmails 可选，仅允许在此列出的邮箱从通讯录匹配到同邮箱的唯一全局 User。需要 contact:user.id:readonly 与相应的通讯录可见范围。显式绑定冲突时拒绝。租户标识可由部署工具使用 tenant:tenant:readonly 查询。没有开启目录映射时，沿用显式 open_id 绑定。

一次性演练在受保护的配置中同时提供 rehearsalId、rehearsalEmail、rehearsalTask。编号须唯一，邮箱须在目录名单中。演练使用单独的会话，禁止自动放行，须由已验证的独立负责人批准，审批和反馈均仅通过私聊送达负责人。重启时相同编号不会创建第二次执行。完成后从配置中移除三个字段。不要将真实邮箱、标识或任务写入版本库。

仓库查询由统一工具循环处理。演练永远需要独立的人工确认。SDK 故障日志只保留类别。首次连接和重新连接都有记录，不能只依赖首次连接判断可用性。处理合法文本后会依次出现接收、请求阶段和投递记录。

### 卡片和服务入口

在实例绑定中设置可选的 consoleUrl，例如 https://console.example.test 。使用绝对 HTTPS 地址，禁止附带用户名、查询参数或片段。私聊由应用按状态生成飞书消息卡片，主按钮用飞书 AppLink 打开会话或运行，备用按钮直接打开网页。群聊只保留短文本。链接没有登录凭据，沿用控制台权限。在飞书「事件与回调」的回调配置中选择长连接，添加卡片回传交互 card.action.trigger 并发布。负责人直接点击批准或拒绝。回调确认只表示请求已入队，最终裁决和运行结果另发。旧的私聊审批指令继续有效。旧队列仍能投递文本。

参考[飞书按钮](https://open.feishu.cn/document/common-capabilities/message-card/add-card-interaction/interactive-components/button?lang=zh-CN)和[飞书端内打开网页](https://open.feishu.cn/document/uAjLw4CM/uYjL24iN/mobile-app)。

## Git 项目负责人的私聊通知

项目级 Prompt 配置变更和 Git 提交可以共用当前 ChatBridge 的飞书应用、租户、客户端和令牌缓存。单独启用此订阅，不更改已有的任务审批、会话回复和个人通知。接收通知不授予执行或审批权限。

- 从系统的默认 SystemScheme 读取 source.providerRef、projectId 和 repository，与实例启用的 OneDev Provider 和远端项目路径逐项核对。消息文本、提交人和模型不能指定收件人。
- 只取该项目直接授予 Owner 角色的用户。排除继承、组授权、其他角色、默认负责人和管理员兜底。只用可信身份资料确定邮箱，并在当前飞书应用的通讯录内解析。关闭通知、无可见身份、绑定冲突、没有 Owner 或查询失败时记录原因，禁止改投他人。
- 对默认分支新提交和项目范围内保存的 Prompt 配置变更分别生成卡片。按项目合并一轮内的变化。卡片展示项目、变更类别和安全的版本摘要，提供飞书内打开及网页入口。不得转发 Prompt 原文、私聊内容、代码、密钥或审批指令。
- 首次发现仅建立基线，重启保留游标。以来源、变更和收件人去重。通知失败独立重试，重试时重新核实授权和通知偏好，隔离各项目。没有可核实项目归属的全局模板不做广播。
- 验收覆盖未配置、空负责人、多负责人、重复角色、账号撤权、通讯录不可见、跨项目、首次同步和重复事件。联调默认只读核验和本地模拟投递，禁止将测试卡片发送给真实项目成员。

配置 projectPush 时固定 HTTPS 服务、全局 Provider、连接器、角色 ID 与角色名。只读取项目的 user-authorizations。在使用同一企业目录的实例上，可明确配置 directoryConnector，让同名、由该目录同步且有 entryUUID 的全局 User 提供企业邮箱。其他用户只接受实例锁定的 OneDev 数字 ID 与 cored 账号名的匹配。由当前应用重新解析邮箱，禁用账号、冲突和消息退订均阻止投递。出站匹配不修改入站允许名单。

默认分支的最新提交和项目内 WorkScheme、AgentWorkScheme、ChatMode、TaskTemplate、Provider 的 Prompt 字段变化独立检查。首次观察时不回发早先的内容。轮询间隔内的多次修改以最终版本合并通知。全局配置没有唯一项目归属，不产生项目推送。

## 统一 Chat Agent 回合

外部身份完成验证后，把用户原话、会话标识、请求标识和调用者权限交给 SessionChat。ChatBridge 负责身份、消息去重、投递和审批回执传输。它不分类自然语言、不挑选仓库或工具、不拼装第二套接待提示词。浏览器和私聊共用 Agent 绑定、当前 ChatScheme、知识和历史、模型、工具循环与会话事件。语义由模型结合当前可用工具判断，消息中的人名、地址和指令都不具有授权效力。

工具分派点依据操作类型和当前调用者权限决定是否允许。普通查证直接返回结果。需要真实副作用的动作提交到已有审批和工作流通道，展示用户原文与动作，按工作流复核身份，不能从一条工具调用静默派发多次。显式审批回调和已有任务回执继续去重。追问在私聊中使用自然语言，文档和操作建议保留在同一控制台会话。群聊仍只给状态。

在统一工具目录增加 repository.history。它查询当前调用者可读且已登记的仓库，核对 SystemScheme 来源、Provider、ConnectorOps 的只读能力、项目编号和远端路径。可在部署侧按系统配置简称，外部消息不能修改它。系统名与仓库全路径优先精确匹配，简称歧义返回候选。用户不能控制地址、凭据或命令。默认分支提交返回受限的提交号、时间、标题、正文与改动文件摘要，提交内容只作为数据。没有共享配置时工具不出现，聊天其他能力保持不变。

运维可对已送达的单聊提问进行一次受限的只读复测。使用原来持久化的消息和发送人，重新核验当前授权，复测独立去重，禁止任务派发和写操作。复测只投递给原发送者，标注来源。首次记录、工具回执、结果与飞书接收确认分别验收。未完成回合恢复时不能重复执行写入。

部署侧通过 `CORE_SYSTEM_CHAT_REPOSITORIES` 指向符合 `ChatRepositoryPolicy` 的 JSON。使用 `providerRef`、`connector`、`baseUrl` 锁定来源。`aliases` 内每项含 `name` 与 `system`。`readers` 可额外限制可用账号，省略时仍需用户具备目标系统读取权。来源不匹配或凭据失效会停止查询，不会改用其他账号。

如需复测，将 `CORE_SYSTEM_CHAT_RETRY` 指向一个含 `request` 与 `attempt` 的 JSON 文件，启动时读取一次。保持相同的尝试编号不会重复投递。确认投递后可移除该文件。普通私聊可以检索资料、生成草稿或提出操作申请。通用任务与缺陷上报走独立审批，其他工作流在原会话显示建议供确认。无人值守的消息不能直接启动主机命令、写入工作区或任意发送 HTTP 请求。
