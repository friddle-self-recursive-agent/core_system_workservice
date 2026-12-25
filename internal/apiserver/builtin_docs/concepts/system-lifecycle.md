# System 的七种状态与执行规则

在「系统管理」展开[系统组](servicedesc.md#系统管理目录)，点击系统进入详情。选择动作会先显示计划、影响范围与阻塞项，只有确认同一份计划才会改变系统。确认权限属于系统管理员。工作流的运行权限、预算和审批仍各自生效。

## 系统组派发

SystemLoop 按 ServiceDesc 登记的系统组和全局运行规则分配并发名额。每个已认领或运行中的工作流阶段占一个名额，包括初始化、开发、部署和验证。满额时计划显示等待名额，保留有效的审核，不启动会话、不计执行超时。空位出现后重新检查计划、权限、版本和仓库占用。等待人工恢复和退出证据的阶段保留各自的工作区保护，不占用新的派发名额。

执行机只负责工作区互斥、重复请求校验和执行证据。明确的队列拒绝应在对应尝试的失败回执上标明 `errorCode: queue_rejected`、`status: failed` 和 `decision: blocked`。控制端按尝试、节点、会话核对后显示“队列拒绝”，保留原始时间线。拒绝不证明工作区已解锁，也不授权重试。没有确定回执时仍按原来规则等待或超时。

控制端恢复旧挂起运行时，在计算超时前核验已归档的拒绝回执。若本次尝试没有冲突的执行证据，追加一次队列拒绝终态，保留原失败信号。人工暂停的运行继续等待恢复，已有终态的历史只在查询时解释。

## 状态切换表

| 当前状态 | 管理员可选的下一态 | 收到系统变更 | 新业务任务 |
| --- | --- | --- | --- |
| design 设计中 | syncing、disable、predelete | 保存声明和文档，可预览计划 | 禁止 |
| insync 已同步 | syncing、disable | 生成 ChangePlan，按策略批准 Apply | 允许 |
| syncing 同步中 | disable | 同一对象保留最新版本，等待当前运行结束再规划 | 仅允许当前计划派发 |
| outofsync 未同步 | syncing、design、disable | 留存失败原因，修正后手动重试 | 禁止 |
| disable 已停用 | design、syncing、predelete | 保存变更，恢复时重新规划 | 暂停 |
| predelete 待删除 | disable、delete | 冻结声明，核查外部依赖 | 禁止 |
| delete 已删除 | 无 | 保留可追溯记录，不恢复执行 | 禁止 |

只有引擎能把 syncing 归结为 insync 或 outofsync。审批等待、具体阶段和运行编号在 ChangePlan 上显示。等待审批仍是 syncing。停用会阻止新派发，已交给外部系统的任务可能继续执行。恢复和重试都按最新输入重新规划，旧回执不能继续批准。

删除采用两次独立确认。运行中的系统先停用，再进入待删除。设计中可直接进入待删除。存在跨系统引用时阻止最终删除。delete 是逻辑终态，保留登记、历史和外部资源。仓库与数据清理属于单独的管理动作。

## 一个变更入口

1. 已提交的文档、声明、实例、运行方案、变更策略、工作流或依赖变动进入 SystemChannel。保存草稿、无差异写入、预演均不触发。文档的 ref 指向 [DocApply](docapply.md)，包含原对象与版本。索引、审计、配置刷新消费同一事件。Provider 的可用性观测保留在事件流中，供运行时选择与排障使用。观测变化不会替换当前计划。修改 Provider 声明仍按配置变更规划。
2. 按提交版本的 `docType` 核对 SystemLifecycleScheme 的 `referenceDocTypes`。[参考资料](system-doc-scheme.md#功能文档参考资料与上下级)的正文与标签变更保留事件、索引和版本，不生成 ChangePlan，不向在途计划追加待同步版本。其余文档继续根据 systems/系统名 路径、对象归属、工作流作用域及依赖图定位受影响系统，按系统分别决策。没有登记 ServiceDesc 的设计目录只保存资料，不发起研发。
3. 读取 [SystemScheme](systemscheme.md) 和 [ChangeScheme](changescheme.md)。各阶段按系统组复用工作流，执行上下文和任务输入由当前系统提供。可选的“另建跟踪任务”只生成进度记录，勾选与否均可生成计划。先持久化 [ChangePlan](changeplan.md)，再按顺序批准和执行阶段。直接订阅系统变更不能启动工作流。受管文档同步不会递归生成研发计划。
4. 执行前核对最新系统回执、计划版本、上一步结果、工作流版本与可用性。审批后有新输入，未派发的旧步骤失效。运行中收到更新时，先核对本次结果，再按最新输入重排。中断、派发失败、拒绝或验证凭据不足，记录原因并进入 outofsync。
5. 纯文档策略只处理文档。代码策略按声明执行，默认顺序为文档、开发、部署、验证。验证阶段需要实际通过的检查，不能只看运行结束。实际部署前应先确认验证器与工作流均已可用。

## 审批与回执

默认 mode 为 auto，authLevel 为 1。ChangeScheme 的已填字段覆盖 SystemScheme 相应字段。平台 deny 阻止执行。对 apply 使用平台敏感度判定，取平台和方案较高的级别。普通写入在 2 至 5 级需要管理员批准。human 始终由管理员批准。agent 使用工作流的 AwaitingApproval 节点，没有节点时阻止派发。工作流内已声明的人工闸门保留。批准者、运行编号、失败原因、排队版本分别记录在 stages 与 status.systemLoop。

新建系统从 design 开始。存量系统没有初始状态与生命周期回执时，展示 insync 和「存量登记」，保持已有业务。尚未绑定方案的存量系统在收到新变更时记录阻塞计划，保留原有业务，不补跑历史变更。管理员可先停用、切回设计、完成绑定后发起同步。

## 操作契约

内置 SystemLifecycleScheme 的源文件为 internal/scheme/system-lifecycle.yaml。GET /v1/system/lifecycle/scheme 返回当前采用的动作、状态、人工路径、引擎结果、执行权限与变更规则。系统管理员可通过 GET /v1/concepts 查看系统状态、变更计划和依赖关系。

管理 API 使用 POST /v1/system/lifecycle。先提交下列请求，检查 blockers、stages、impact、systemLoop 和 digest，随后在同一请求中附加 confirm 等于 digest。状态或对象版本改变后须重新预览。手动批准时向 /v1/system/lifecycle/advance 提交当前 ref、revision 和从 0 开始的 step。

在当前系统的「变更计划」里选择「全部审核通过」并确认阶段清单，等同于对下一待审阶段附加 `"approveAll": true`。操作只覆盖同一份计划中连续待审的剩余阶段，至少两个。平台在写入前核查系统状态、版本、工作流绑定和待合并变更。全部通过后，一次写入每个阶段的 `preapprovedBy`。SystemLoop 收到前一步通过的回执后，才将下一阶段的审批人记入 `approvedBy` 并执行。停用、重排和失败恢复均不能续用旧批准。Workflow 内的审批、恢复询问和验证证据要求保持有效。

~~~json
{"operation":"state","system":"shop","state":"syncing"}
~~~

Chat 使用 `/state system shop --state=syncing --plan`。核对后将最后一项换为 `--confirm=<完整摘要>`。初始化、导入、修改声明、反向同步文档、发布、替换依赖与删除的示例见 [ChangePlan](changeplan.md)。
