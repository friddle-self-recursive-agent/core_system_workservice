# SystemScheme · 系统运行方案

在系统的 ServiceDesc 中设置 `spec.schemeRef` 选择运行方案。依赖关系从已提交的声明反向索引，含直接和间接引用。停用的依赖不参与迁移。多个运行方案存在不同的工作流绑定时需选择具体方案。

```yaml
apiVersion: core/v1
kind: SystemScheme
metadata: {scope: shop, name: production}
spec:
  approval: {mode: auto, authLevel: 1}
  dependencies:
    - capabilityRef: Capability/global/log-query
      providerRef: Provider/global/elk
      level: must
      protocol: http
      version: v1
      operations: [query]
  workflowInputs:
    development:
      agents:
        build:
          agentRef: Agent/global/developer
          agentWorkRef: WorkScheme/shop/build
```

## 按系统子树复用工作流

SystemLoop 根据 ServiceDesc 的 parent/child 系统树和阶段类型匹配工作流。在系统作用域内启用一个 Workflow，用 `spec.planStages` 声明各配置的 `stage`；该作用域覆盖此系统及其全部后代。同一工作流可以承接开发、部署、验证三个阶段，也可以为同一阶段提供多个配置。每个系统作用域的每种阶段只需登记一次。同一作用域多个启用的工作流声明同一阶段时，自动匹配会停止，并列出冲突项；后代系统自己的作用域优先于祖先系统。

例如，祖先系统工作流的开发阶段有一个名为 `build` 的 Agent 节点，子树内系统只提供该节点的执行者和工作方案。工作方案携带本系统的提示词、上下文和任务要求。可以在工作流 `spec.planStages.<配置名>.agents` 为留空的 Agent 节点提供公共输入。例如在开发配置中写入下列内容，子树内各系统便可省略对应的 `workflowInputs`。

```yaml
agents:
  build:
    agentRef: Agent/global/developer
    agentWorkRef: WorkScheme/global/build
```

公共输入只允许使用全局引用。系统特例需要同时提供执行者与工作方案，只能引用本系统或全局对象。节点本身固定了执行者和工作方案时，继续使用固定配置。

工作流绑定到系统作用域：作用域为某系统名的工作流覆盖该系统及其全部后代。在该工作流内执行时，同一系统子树内修改其他系统属于直接修改路径，不需要 Proposal 或 `depending` 协助；跨子树或无权访问时才走提案/协助流程，见[系统状态与切换规则](system-lifecycle.md#跨系统协助与depending)。

默认采用与阶段同名的配置。没有同名配置时使用唯一匹配项，存在多个候选时通过 `workflowInputs.<阶段>.profile` 选择。文档阶段默认同步受管文档。完整同步自动继承祖先系统作用域内启用的初始化阶段。已明确绑定开发、部署、复验且未配置初始化的存量系统保留原有顺序。已有的 `SystemScheme.workflows` 与 `ChangeScheme.workflows` 显式绑定继续生效，停用或无效的显式绑定会阻止执行。每次预览固定所选工作流和系统方案的版本，恢复运行时仍核对原绑定。

可在 `spec.evidence` 中登记目标版本 `desired`、代码提交 `commit` 和部署提交 `deployed`。同步根据这三项描述差异，缺失时保持待验证。提交相同仍需要运行验收。

## 按交付单元派发

新建同步计划会固定各阶段绑定的工作流、引用版本和文档摘要。在选中的 SystemScheme 的 `spec.delivery` 声明单元和验收项。多个单元可以使用同一仓库标识。仓库名须为固定的小写逻辑名，写入范围是仓库相对目录或文件，`.` 表示整个仓库。示例中身份认证和订单使用不同的验收归属。

```yaml
delivery:
  units:
    - name: identity
      repo: shop/platform
      writePaths: [internal/identity/]
      acceptanceRefs: [AUTH-01]
    - name: orders
      repo: shop/platform
      writePaths: [internal/orders/]
      acceptanceRefs: [ORDER-01]
  acceptance:
    AUTH-01:
      owner: identity
      level: contract
      evidence: [session-roundtrip]
    ORDER-01:
      owner: orders
      level: integration
      evidence: [settlement-observed]
      participants: [orders, ledger]
```

`level` 支持 `unit`、`contract`、`integration`。每个验收项只有一个 owner。联调另列参与方。每方需要独立回执、内容摘要和同一事务关联号。

发起同步前可以在「系统操作与变更预览」核对目录、验收项、操作、方案版本和输入摘要。确认后，开发、部署、复验分别获得本单元的范围。运行中的变更列在当前计划的待处理差异中，后续计划按新版本执行。同一仓库的占用持续到该单元完成复验；冲突的计划显示正在等待的持有方。旧计划可按自己的历史版本回读。

执行器接入与复验格式见[交付执行器](delivery-worker.md)。
