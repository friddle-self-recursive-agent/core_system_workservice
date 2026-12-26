# System 的八种状态与执行规则

在「系统管理」展开[系统树](servicedesc.md#系统管理目录)，点击系统进入详情。选择动作会先显示计划、影响范围与阻塞项，只有确认同一份计划才会改变系统。确认权限属于系统管理员。工作流的运行权限、预算和审批仍各自生效。

## 系统子树并发名额

SystemLoop 按 ServiceDesc 的 parent/child 系统树和全局运行规则分配并发名额；挂在某系统上的并发限制递归覆盖其全部后代。每个已认领或运行中的工作流阶段占一个名额，包括初始化、开发、部署和验证。满额时计划显示等待名额，保留有效的审核，不启动会话、不计执行超时。空位出现后重新检查计划、权限、版本和仓库占用。等待人工恢复和退出证据的阶段保留各自的工作区保护，不占用新的派发名额。

执行机只负责工作区互斥、重复请求校验和执行证据。明确的队列拒绝应在对应尝试的失败回执上标明 `errorCode: queue_rejected`、`status: failed` 和 `decision: blocked`。控制端按尝试、节点、会话核对后显示“队列拒绝”，保留原始时间线。拒绝不证明工作区已解锁，也不授权重试。没有确定回执时仍按原来规则等待或超时。

控制端恢复旧挂起运行时，在计算超时前核验已归档的拒绝回执。若本次尝试没有冲突的执行证据，追加一次队列拒绝终态，保留原失败信号。人工暂停的运行继续等待恢复，已有终态的历史只在查询时解释。

## 状态切换表

| 当前状态 | 管理员可选的下一态 | 收到系统变更 | 新业务任务 |
| --- | --- | --- | --- |
| design 设计中 | syncing、waiting、disable、predelete | 保存声明和文档，可预览计划 | 禁止 |
| insync 已同步 | waiting、syncing、disable | 生成 ChangePlan，按策略批准 Apply | 允许 |
| syncing 同步中 | disable | 同一对象保留最新版本，等待当前运行结束再规划 | 仅允许当前计划派发 |
| waiting 等待同步中 | syncing、disable、design、outofsync | 合并待同步修订与最新版本，记录队列位置与波次，不派发阶段运行 | 禁止 |
| outofsync 未同步 | waiting、syncing、design、disable | 留存失败原因；新输入提交后按最新版本重新规划 | 禁止 |
| depending 等待协助 | syncing、disable | 记录协助依赖与版本，等待依赖版本完成 | 禁止 |
| disable 已停用 | design、syncing、predelete | 保存变更，恢复时重新规划 | 暂停 |
| predelete 待删除 | disable、delete | 冻结声明，核查外部依赖 | 禁止 |
| delete 已删除 | 无 | 保留可追溯记录，不恢复执行 | 禁止 |

只有引擎能把 syncing 归结为 insync 或 outofsync。审批等待、具体阶段和运行编号在 ChangePlan 上显示。等待审批仍是 syncing。停用会阻止新派发，已交给外部系统的任务可能继续执行。恢复和重试都按最新输入重新规划，旧回执不能继续批准。

删除采用两次独立确认。运行中的系统先停用，再进入待删除。设计中可直接进入待删除。存在跨系统引用时阻止最终删除。delete 是逻辑终态，保留登记、历史和外部资源。仓库与数据清理属于单独的管理动作。


## 确定性同步流程（waiting、队列与波次）

同步流程控制完全由 Scheme 声明与 Go 确定性代码完成，不调用 Agent 或 LLM 决定状态：谁先同步、谁等待、何时放行、波次门禁都由 `sync_flow_policy` 规则与调度器计算。

- `RuleScheme/<作用域>/sync_flow_policy`（作用域可为系统或 global，沿系统树继承）的 `spec.syncFlow` 声明：
  - `maxSyncing`：同一时间允许处于 `syncing` 的系统数，缺省 1（一次一个）。
  - `order`：`fifo`（按入队次序，缺省）或 `name`。
  - `waves`：按顺序执行的波次，每项 `{id, title, targets, system, maxSyncing, gate}`。`targets` 或 `system` 可写系统名（匹配该系统及其全部后代）或 `*`；`gate` 取 `all_insync`（前序波次全部 `insync`）或 `integration_acceptance`（还需存在通过的 `AcceptanceReport` 运行时报告）；未匹配任何波次的系统进入最后的逐系统波次（每次一个）。
- 新的文档修订、批量变更、refresh 或波次启动先进入 `waiting`：该状态保存合并后的待同步修订（`systemLoop.pending`）、最新版本、队列位置和波次（`wave`），不生成阶段也不派发运行。同一系统在等待期间收到多个修订会合并到同一等待计划，不产生并行计划。
- 调度器（由 reconcile/调度接口确定性触发）按 `maxSyncing`、波次门禁与队列顺序把 `waiting` 提升为 `syncing`，生成一份携带全部合并修订、报告引用、波次与环境标注的 ChangePlan 并按既有审批/阶段流程执行；同一系统同一时间只有一份生效计划，旧等待计划标记为 Superseded。
- 系统进入 `insync` 或 `outofsync` 时释放同步名额，等待队列继续准入。该名额与 `workflow_run_policy` 的工作流阶段并发、系统子树并发限制相互独立。

## 运行时报告（Report）与状态变更

运行时报告是 run/plan/loop 级产物（如 `DiffReport`、`BugReport`、`AssistantReport`、`PrecheckReport`、`AcceptanceReport`、`StageReport`、`StateReport`、`ConvergenceReport`，类型可扩展），只有证据与触发作用，没有文档版本/状态，也不是最终文档。每份报告记录类型、所属系统、目标、来源、run、plan、loop、阶段、修订、结果/判定、摘要、证据与差异摘要。

- 文档 apply 生成 `DiffReport`（相对原生效版本的差异、增删计数与版本锚）；文档更新/apply → DiffReport → 系统状态变化 → 工作流执行 → 预检/验收报告 → `insync` 收敛，这条链路中的每一步都有报告留证。
- 状态变更由报告驱动或留证：ChangePlan 用 `spec.reports` 引用报告，不维护第二套报告状态；工作流阶段开始/完成、失败、阻塞、复验与收敛都会写入对应报告并关联 plan/run/loop；`BugReport` 可直接驱动目标系统生成变更计划；`AssistantReport` 驱动 `depending`/恢复并关联计划；`AcceptanceReport` 可作为波次集成门禁。
- 通过 `POST /v1/system/lifecycle/report` 或 `POST /v1/apply` 写入 `kind: Report`；相同身份重复提交幂等。报告与任务、运行、计划、循环相互可追溯。报告不携带文档正文或凭据。

## 环境文档与环境状态

一个系统仍只有一套状态机；多环境信息作为系统状态与 ChangePlan 的标注（`environments`）：每项包含环境名、`status`（`synced`/`pending`）与引用文档列表。环境相关文档（如 dev/test/prod 说明、测试环境与账号密码等 devops 范围参考文档）通过 `environment`/`environments` 元数据归属环境，文档可以是 reference/disabled 等状态；ChangePlan 会引用这些环境文档。判定口径：存在与某环境匹配的可用（有效或参考）环境文档，即视为该环境同步完成（`synced`）；缺少匹配文档则该环境为 `pending`。环境文档不因环境标注而绕过权限、脱敏、参考或停用规则。

## 跨系统协助与 depending

默认对话中的 Agent 具有系统访问权。同一系统子树（共享祖先系统）内的工作流可以直接派生子代理、读取祖先与同子树系统的设计、规则、目标和验收资料并修改子树内其他系统。因此同子树或已授权范围内的跨系统修改不需要进入 `depending`。跨系统修改按以下顺序判定：

1. 当前主体对目标系统或它的任一祖先系统有 `systems/<系统名>` 写权限（祖先系统的权限递归覆盖全部后代），或工作流作用域是目标系统或其祖先系统（作用域为系统名，自动覆盖子树），视为可直接修改，不进入 `depending`，也可不提交提案。默认全访问配置（如 `global/admin`）属于此路径。
2. 目标系统在 ServiceDesc 的 `spec.directEdit: true` 显式声明框架或共享库例外时，绕过提案与协助流程，按既有对象写权限直接修改；该字段默认 `false`，只有框架/共享库类系统主动开启。
3. 其余情形没有直接修改权限：将变更作为 [Proposal](work-reports.md) 提交给目标系统的负责方，或提交 `AssistantReport` 请求协助。`POST /v1/system/lifecycle/edit-access` 用当前主体返回 `direct` 或 `proposal` 判定与原因，本身不改变状态，可用于调用前核对。

### AssistantReport 与状态联动

`AssistantReport` 对象声明 `target`（需要协助的目标系统）、`source`（上报或协助的系统）、`version`（正整数协助版本）、`status`（`pending` 或 `completed`）、`summary`，可选 `priority`、`requestRef`、`evidence` 与 `workflowScope`。推荐入口：

```json
{"target":"users","source":"sso","version":1,"summary":"单点登录联调失败，请协助修改用户系统"}
```

`POST /v1/system/lifecycle/assistant-report` 解析当前认证主体，并经与 `POST /v1/apply` 相同的 apply 引擎写入：通过对象结构与语义校验、源系统作用域写权限、乐观锁，落审计与 SystemChannel 事件。报告对象保存在 `source` 作用域（`AssistantReport/<source>/<name>`），因此只需源系统的写权限，不会要求目标系统的写权限。完整海报也可经 `POST /v1/apply` 写入 `kind: AssistantReport`，SystemChannel 事件会触发同一状态核对。

- 有直接修改权限时，`pending` 报告被拒绝并说明「无需协助」，不进入 `depending`（默认全访问配置不会产生 `depending`）。
- 无直接修改权限时，保存报告并使 `target` 进入 `depending`。状态回执的 `systemLoop.assistVersion` 记录依赖版本，`systemLoop.assistDependsOn` 列出 `{system, version, report}`，把目标系统、协助版本与原始报告关联起来，可经 `GET /v1/concepts` 与 `GET /v1/objects/AssistantReport` 追溯。系统状态、详情和变更计划页显示 `depending`、协助版本与依赖来源。
- `depending` 期间禁止新业务任务，已有在途运行保留原回执。目标依赖完成为 `syncing` 后按最新输入重新规划；`ChangePlan` 顶层与 `systemLoop` 的 `assistVersion` 标出本次运行承载的协助版本。

### 版本、上限与死锁

协助版本按 `(target, source)` 依赖边单调递增：新的 `pending` 请求版本必须大于该边已有版本。完成按累计语义计算：版本 V 完成即满足该边上所有 `version <= V` 的待决请求；较新的版本可以先完成，不需要等待低版本。版本上限由 SystemLifecycleScheme 的 `assistance.maxVersion` 给出（缺省 100），可在根 Scheme 的 `spec.runtime.assistance.maxVersion` 或 `GET/POST /v1/scheme/tunable` 的 `assistance.maxVersion` 调整。超过上限的请求直接拒绝并说明上限，不回绕、不落库。

目标系统的运行按协助版本推进；只有已完成且状态回到 `insync` 的版本化计划才计入来源系统的已完成版本。依赖树按层释放：来源系统完成所需版本后，目标从 `depending` 生成新的 `syncing` 计划；该计划携带对应 `assistVersion`，其完成再释放下一层。解析只依据已提交报告与已完成计划回执，因此重复提交、重复核对与乱序完成均得到同一结果（幂等确定）。

待决依赖构成 `target → source` 有向图。提交会形成环（如 A→B→A）时写入被拒绝并给出 `协助依赖成环：A → B → A`；状态核对发现既有环时也以相同原因阻塞，不进入 `depending`。

### 协助审批与自动通过

协助计划默认沿用 SystemScheme / ChangeScheme 的审批策略与现有流程（`auto`、`agent`、`human` 与 `authLevel`），不额外自动通过。只有显式开启 `assistance.autoApprove`（缺省 `false`，可经根 Scheme 的 `spec.runtime.assistance.autoApprove` 或 `/v1/scheme/tunable` 的 `assistance.autoApprove` 配置）后，`assistVersion > 0` 的协助计划待审阶段才会自动全部通过。自动通过沿用现有审批账与通知链：写入 `approval_log` 的 `granted` 行（`fieldManager=assistance:auto`、`judgedBy=cored:assistance`），并发布既有 `ApprovalGranted` 事件。停用、重排和失败恢复后，旧批准不续用。

## 一个变更入口

1. 已提交的文档、声明、实例、运行方案、变更策略、工作流、依赖变动或运行时报告进入 SystemChannel。保存草稿、无差异写入、预演均不触发。文档的 ref 指向 [DocApply](docapply.md)，包含原对象与版本。索引、审计、配置刷新消费同一事件。Provider 的可用性观测保留在事件流中，供运行时选择与排障使用。观测变化不会替换当前计划。修改 Provider 声明仍按配置变更规划。
2. 按提交版本的文档分类核对：提交分类同时来自正文 frontmatter（`docType`、`docScope`、`environment`/`environments`）与侧车，冲突时侧车优先；`reference`（含 `docType: ReferenceDoc` 兼容与 `docScope: devops`）与 `disabled` 的变更保留事件、索引和版本，不生成 ChangePlan，不向在途计划追加待同步版本。其余文档继续根据 systems/系统名 路径、对象归属、工作流作用域及依赖图定位受影响系统，按系统分别决策。没有登记 ServiceDesc 的设计目录只保存资料，不发起研发。
3. 读取 [SystemScheme](systemscheme.md) 和 [ChangeScheme](changescheme.md)。各阶段沿系统树复用祖先系统作用域的工作流，执行上下文和任务输入由当前系统提供。可选的“另建跟踪任务”只生成进度记录，勾选与否均可生成计划。先持久化 [ChangePlan](changeplan.md)，再按顺序批准和执行阶段。直接订阅系统变更不能启动工作流。受管文档同步不会递归生成研发计划。
4. 执行前核对最新系统回执、计划版本、上一步结果、工作流版本与可用性。审批后有新输入，未派发的旧步骤失效。运行中收到更新时，先核对本次结果，再按最新输入重排。中断、派发失败、拒绝或验证凭据不足，记录原因并进入 outofsync。
5. 纯文档策略只处理文档。代码策略按声明执行，默认顺序为文档、开发、部署、验证。验证阶段需要实际通过的检查，不能只看运行结束。实际部署前应先确认验证器与工作流均已可用。

## 审批与回执

默认 mode 为 auto，authLevel 为 1。ChangeScheme 的已填字段覆盖 SystemScheme 相应字段。平台 deny 阻止执行。对 apply 使用平台敏感度判定，取平台和方案较高的级别。普通写入在 2 至 5 级需要管理员批准。human 始终由管理员批准。agent 使用工作流的 AwaitingApproval 节点，没有节点时阻止派发。工作流内已声明的人工闸门保留。批准者、运行编号、失败原因、排队版本分别记录在 stages 与 status.systemLoop。

新建系统从 design 开始。存量系统没有初始状态与生命周期回执时，展示 insync 和「存量登记」，保持已有业务。尚未绑定方案的存量系统在收到新变更时记录阻塞计划，保留原有业务，不补跑历史变更。管理员可先停用、切回设计、完成绑定后发起同步。

## 操作契约

内置 SystemLifecycleScheme 的源文件为 internal/scheme/system-lifecycle.yaml。GET /v1/system/lifecycle/scheme 返回当前采用的动作、状态、人工路径、引擎结果、执行权限与变更规则。系统管理员可通过 GET /v1/concepts 查看系统状态、变更计划和依赖关系。

管理 API 使用 POST /v1/system/lifecycle。先提交下列请求，检查 blockers、stages、impact、systemLoop 和 digest，随后在同一请求中附加 confirm 等于 digest。状态或对象版本改变后须重新预览。手动批准时向 /v1/system/lifecycle/advance 提交当前 ref、revision 和从 0 开始的 step。

### 系统更名

`rename` 用于更改独立登记系统的身份。`ServiceDesc` 的 `metadata.name` 与系统作用域中的原名须一致；新名须有效且尚未登记。先预览 `{"operation":"rename","system":"shop","replacement":"shop-next"}`，核对 `changes`、`impact`、`blockers` 和 `digest`，再用相同请求附加 `confirm`。Chat 对应 `/rename system shop --to=shop-next --plan`，确认时改用 `--confirm=<完整摘要>`。系统仍在同步、等待或协助，或仍有在途变更计划时，预览会阻止更名。

确认会把对象仓中现行的系统对象及其子作用域从原名迁到新名，改写声明中可识别的系统引用，并同步 `metadata.name`、`metadata.scope` 等结构化身份字段。对象版本和目标占用在事务内再次检查；预览后发生变化时整批迁移失败，须重新预览。新系统继承原状态并递增状态序号；旧的计划、运行、事件和修订历史保留原身份以供追溯。旧受管同步页的现行版本会移除，后续文档同步按新名重新生成。

对象仓为 SQLite 或 MongoDB 时才能执行该原子迁移；Git 和 MariaDB 对象仓会阻止更名。外部设计仓库的文件路径不由此操作移动或改名。如果已登记的外部设计仓中存在 `systems/<原名>/` 下的文件，或结构化 `DesignDoc` 引用指向该旧系统目录，预览会阻止更名。须先在设计仓处理文件和引用，再重新预览；不能把对象仓的更名当作跨仓文件迁移。

部署侧 Secret 存储与对象仓分离。若其中仍有归属原系统的凭据，更名预览会阻止执行；须先处理凭据归属，避免新系统无法解析原有 `secret:` 引用。通过 `--code-repo` 按旧系统名绑定的代码仓映射也属于部署配置；须先将该映射改为新系统名，再重新预览。

会话方案按作用域保存的覆盖配置也在对象仓之外。若 `scopeScheme` 的键、阶段作用域或声明引用仍使用旧系统名，预览会阻止更名；须先迁移这部分配置。确认事务会再次检查，避免预览后新增的旧作用域配置静默失效。

在当前系统的「变更计划」里选择「全部审核通过」并确认阶段清单，等同于对下一待审阶段附加 `"approveAll": true`。操作只覆盖同一份计划中连续待审的剩余阶段，至少两个。平台在写入前核查系统状态、版本、工作流绑定和待合并变更。全部通过后，一次写入每个阶段的 `preapprovedBy`。SystemLoop 收到前一步通过的回执后，才将下一阶段的审批人记入 `approvedBy` 并执行。停用、重排和失败恢复均不能续用旧批准。Workflow 内的审批、恢复询问和验证证据要求保持有效。

~~~json
{"operation":"state","system":"shop","state":"syncing"}
~~~

Chat 使用 `/state system shop --state=syncing --plan`。核对后将最后一项换为 `--confirm=<完整摘要>`。初始化、导入、修改声明、反向同步文档、发布、替换依赖与删除的示例见 [ChangePlan](changeplan.md)。

### 按当前输入重新规划

`{"operation":"refresh","system":"shop"}` 是「一键重来」：作废所选系统当前的变更计划，按已提交的最新输入生成新一轮，旧的恢复询问随之关闭。`system: "*"` 覆盖全部已同步、同步中和未同步的系统，`group` 限定一个系统子树作用域（系统名，匹配该系统及全部后代）；一个摘要确认整批，但每个系统仍是独立的计划、回执和循环，并遵守同样的并发名额、审批与证据要求。预览固定被取代计划的版本，计划有任何进展都要重新预览。

默认不碰仍在等待运行回执的阶段，会提示加 `"force": true`。`force` 只用于管理员已确认执行机退出或愿意放弃该次执行的情形：原计划标记为已取代，在途运行记入历史并终态化，其后续回执不再采纳。停用、待删除、已删除和设计中（没有计划）的系统保持原状态；未绑定方案的存量系统跳过。

已核实的启动器失败（未创建会话、未执行任何步骤）按 `recovery.launchFailure` 自动重新规划：默认最多 3 次，间隔 60、300、900 秒。超过次数或人工复核过的会话失败仍由管理员选择恢复操作。
