# 运行时边界和节点复用

## 哪一层负责什么

| 层次 | 保存或执行的内容 | 修改方式 |
| --- | --- | --- |
| cored | 校验、权限、编排、派发、状态与回执、通用初始内容 | 一套源码构建同一版本 |
| 实例 | 文档、范围、角色、Provider、密钥、工作流、规则、缓存和运行历史 | 通过实例的编辑、版本与审批机制维护 |
| ConnectorOps | 外部工具协议、工作目录、隔离、执行与证据采集 | 实例绑定支持所需操作的实现，能力不足时明确报缺 |

新实例先写入缺失的内置首版，再按对象引用初始化当前版本。已有同名定义保留。内置文档编辑和工作流编辑可独立演进。用内置历史查看差异，恢复需要按当前版本显式提交。新增模板不会改变已编辑的工作流。每个实例拥有自己的持久化卷和密钥库。共享模板只携带引用。

共用的 SessionScheme 引用 MemoryMode、RuleScheme 与文档。ChatModeScheme 和 AgentWorkScheme 引用会话方案并叠加各自的规则与文档。旧 WorkScheme 仍可读取。上下文按任务、依据、此前结果和待查入口拼装。结束时允许更新隔离的派生缓存。源文档存在问题时提交 Proposal，保留原件与引用版本。

## 从聊天交接任务

“创建 task，核对清单”等明确委派直接进入任务通道。“修复导出超时并跑回归测试”等变更要求先核对系统和执行权限。对于含验收步骤但意图不明确的复合请求，已配置的决策服务可根据本轮原文辅助判断。提问、引用示例和只分析的请求保留在聊天中。

普通任务仍使用 `ChatTaskSubmitted`。要从聊天交接系统变更，管理员需要在目标系统的有效 `workflow_run_policy` 中配置经审核的 `oneShotRef`，并在当前 `ChatMode.spec.workflows` 中声明同一个引用。该入口必须启用、支持接收任务意图和上下文，并具备所需的执行能力。普通一次性任务入口无法替代变更入口。含 `planStages` 的工作流仍通过系统计划发起。会话对系统的选择不授予访问、调用或写入权限。

找不到明确目标或入口未通过准入时，会话会保存待处理的请求并说明缺口。选择目标系统并满足授权后，可在原会话说“按刚才说的做”。续办需要可用的近期历史，已受理的任务是历史边界。运行编号只表示已受理，交付结果仍需核对运行状态和证据。

## 工作流 Agent 的上下文压缩

Agent 的 `spec.contextCompactTokens` 为可选正整数，留空默认 800,000。cored 在创建会话时将其作为 `runtime.contextCompactTokens` 传给 ConnectorOps。支持自动压缩的执行器按模型窗口换算阈值，并为输出和必要开销留出空间。实际触发点可能提前。未实现该能力的执行器仍沿用自身行为。修改只影响新会话。

`output-limit` 表示单次生成达到上限，可分段交付或调整模型允许的输出长度。`context-limit` 表示上下文超限，可减少输入或调低压缩阈值。这两种回执均不改变账号可用状态。

## 复用节点

在普通 Workflow 的 spec.phases 引用另一个已保存 Workflow 的具名节点。以下片段假定来源的检查节点声明了 advance 与 blocked 两个出口。

```yaml
spec:
  designRef: example/release.md
  phases:
    - name: audit
      phase: Checking
      nodeRef: Workflow/global/library#check
      nodeRevision: 3
    - Reporting
    - Halted
  transitions:
    - {from: Checking, on: advance, to: Reporting}
    - {from: Checking, on: blocked, to: Halted}
```

写入、草稿发布和预览都走同一套准入。来源仅限当前作用域或 global，要求有读取权限和设计依据，版本必须匹配当前资源版本。引用处可改名、指定相位，必须逐个接线并显式绑定需要传递的输出。引擎将节点展开为快照，保留 originNodeRef、originNodeRevision 和 originDesignRef。来源改变后，已保存快照保持原样。要跟进新版本，重新提交引用和版本。整个子流程用 workflow 单元，执行层级的循环引用仍由原有校验拒绝。

节点支持 agent、connectops、nodeExecute、service、workflow、gate 六类。复用保持现有各类节点的运行语义。严格契约的离线校验与运行时的 phases 声明仍分开。按端口传值需要相应单元具备运行时产物协议，不能将子流程、服务或审批信号自动视作普通节点的输出。缺少并发、等待、路由或产物语义需要通用引擎扩展。外部操作或证据缺失才由具体连接器解决。

## 跨机器回传

调用方在标准输入信封中声明 `sessionEvents: true` 后，执行器可以先输出一条 RS 字节、仅含 sessionId 的 JSON 和换行，随后输出原有 JSON 结果。旧执行器可直接返回最终结果。会话标识只连接当前挂起的派发，不能决定通过。控制面只在收到终态后记录结果，报告与 SessionLog 可分别查看。无会话的启动或执行错误也保留错误报告。重试后拒收旧轮次的回执。

执行器启用会话通知需要更新对应的启动器和容器。运行 `CORED_TEST_SSH_TARGET=user@host go test ./connectors -run TestRemoteSessionRoundTrip -count=1 -v` 可用现有 SSH 信任和远端 Python 3 验证分段回传。测试只发送合成任务。

## Run 保留、复用与清理

Run 默认一直保留。运行结束会停止本次计算，已登记的工作区仍可复用。重试同一运行的同一 Agent 节点时，支持工作区复用的连接器取得同一个标识。新 Run 独立分配。原生终端按派发轮次分别保存，通过原会话引用续接，避免后一次重试覆盖早先的会话。

`spec.runtime.runGovernance.sweep.archiveDays` 缺省为 0。升级前未指定此项的实例从原来的 7 天改为永久保留。需要继续自动清理的实例应显式填写正整数，已有正数配置继续生效。清理按启动时间判定，只选终态运行。

单条删除、空间清理、工作流历史清理和显式开启的到期清理共用一个提交边界。存储事务记录已移除的编号，同时删除运行、Agent 和服务启动记录。提交失败保留原资源。提交成功后才取消对应调用，移除内存引用和临时登录目录，并通知执行机释放专属目录。历史回执不得重新创建已删除的 Run。原始会话记录、审计、设计文档、共享缓存和其他任务的工作区独立管理。

### 接入执行器

先更新执行器，再更新控制端。原生 `connectops-agent` 自动接入。支持此协议的自定义 CLI 在 ConnectorOps 的 `spec.config` 设置 `runWorkspace: true`，不支持的旧程序沿用原有行为。关闭时设为 false。旧 Run 未登记归属的目录保持原样。

- cored 通过私有运行信封的 `runtime.runWorkspace` 传递正整数 `run` 和随机生成的 24 位小写十六进制 `key`。持久库只记录执行目标、版本与标识。凭据和提示词不进入清理请求。
- 管理操作 `release-run` 只接收空 payload 与同一份归属信息。执行器在挂载区外核对归属并取得独占锁，只删除自身管理的目录。路径缺失视为已完成。返回的 `result.released` 必须为 true，且 `result.runWorkspace` 必须与请求一致。
- 删除后立即唤醒后台清理，约一秒后检查刚释放的锁。未确认的请求随持久库保留，重启和每分钟重试。连接器或机器版本变化会暂停该项释放，需核实原绑定。删除接口成功表示记录已清理，远端释放异步完成。

可用 `go test ./cmd/cored ./cmd/connectops-agent ./internal/runtimestore ./connectors -run 'TestAgentWorkspace|TestAgentRunCleanup|TestOwnedWorkspace|TestRunCleanup|TestRuntimeCancellation'` 验证复用、重启、在途保护、作用域、回滚和进程取消。
