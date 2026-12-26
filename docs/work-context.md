# WorkScheme 上下文装配与回写

一次派发中，ChangePlan 确定获准的工作与输入版本，WorkScheme 确定怎样选取材料，ContextPack 记录本次交付的内容与依据，Worker 负责执行和补读。每个开发、部署或验证节点都各自经历三段。

## S1 · assemble

`spec.contextTemplate` 可选。下例是 WorkScheme 的 spec 片段，搭配原有的 prompt、imports 和三段 stages 使用。

```yaml
refRules:
  - DesignDoc/demo/rule/delivery.md
refDocs:
  - DesignDoc/demo/systems/site/docs/acceptance.md
  - DesignDoc/demo/systems/site/docs/design.md
  - DesignDoc/demo/systems/site/docs/ui.md
  - DesignDoc/demo/systems/site/docs/architecture.md
contextTemplate:
  budgetBytes: 8192
  remote: true
  parts:
    - name: acceptance
      slots:
        - {ref: DesignDoc/demo/systems/site/docs/acceptance.md, selector: WEB-04, view: full}
    - name: behavior
      slots:
        - {ref: DesignDoc/demo/systems/site/docs/design.md, view: summary, flexible: true}
    - name: development
      stage: development
      slots:
        - {ref: DesignDoc/demo/systems/site/docs/ui.md, selector: "## Search", view: index}
    - name: verification
      stage: verification
      slots:
        - {ref: DesignDoc/demo/systems/site/docs/ui.md, selector: "## Search", view: full}
    - name: navigation
      slots:
        - {ref: DesignDoc/demo/systems/site/docs/architecture.md, view: concept, when: "Check caching and permissions"}
```

- 按声明顺序拼接公共段与当前阶段段。交付任务取 Delivery.Stage，其他任务取节点 phase。一个生效模板中每个文档只能分配一次。未覆盖的引用与规则保留全文。引用重复、未授权、规则降级、定位不唯一或必选材料超限时拒绝派发。
- `selector` 留空选全文，带井号的标题选中该节和子节，表格首列精确值选中整行。`full` 逐字提供选中块。`summary` 从选中块抽取至多两条短内容，三列表可保留第一和第三列。`index` 给出定位符或至多八个标题。`concept` 给出查询条件、目标 ref 和定位符。摘要和导航用于帮助查找，验收条件和硬约束应固定为全文。
- 校验 ReviewedInputs 的正文 SHA-256 后再脱敏、定位、分配预算。`work.references` 保留原 map 接口。默认按发出正文合计最多 500,000 个 Unicode 码点。显式 budgetBytes 同时限制 UTF-8 字节数，最大 2,000,000。超限报错，不截断必选文档。模型窗口和连接器传输限制各自生效，使用单个命令行参数的 connectops-agent 总输入仍限 96 KiB，输入源合计上限 32 MiB。预算不包括 JSON 外壳、工具说明、模型输出与历史记忆。`work.contextPack.manifest` 区分源版本、源摘要、定位符、实际视图与发出内容摘要。Git blob 与 SHA-256 分开保存。
- 先装必选内容和各槽位下限。仅显式 `flexible: true` 的摘要可退到索引。剩余空间优先补回被报告有误的缓存所对应的原文，其次补回上轮实际展开、被引用且经独立验证的内容，最后按声明顺序恢复可选摘要。
- 经验分区使用作用域、工作方案、记忆方案和仓库。ChangePlan 额外纳入计划作用域、工作流、阶段、节点、交付单元和排序后的写目录。没有可信仓库则经验留在本次运行。模板和标签集隔离交接记录。引用版本变化时重新划分经验，清除旧交接自由文本，保留上一轮结果与文档、选中块的摘要变化。移除授权引用时隐藏旧记录。
- 通用装配器只复用候选锚，调用时重新渲染私有内容。受限检索在 TopK 之前过滤可见 ref。受限缓存不参与模糊复用。Worker 只从索引取名称，正文从固定版本装配，避免索引中的新摘要越过计划。

## S2 · execute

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

### HTTP 回读

设置 `remote: true` 需要已确认输入的活动 ChangePlan 和支持回调的执行器。执行机需安装新版 corectl、配置指向签发实例的 `CORED_CONTEXT_ADDR`，使用 HTTPS，明文仅限回环 IP 测试。多实例部署需按签发实例路由。当前 delivery-worker.py 从派发信封取出短期令牌，去掉子进程输入中的令牌字段，再用 `CORED_CONTEXT_TOKEN` 交给本次子进程。自定义执行器须实现同一约定。避免把环境变量转存到日志。

```sh
corectl context self
corectl context find 搜索条件
corectl context get DesignDoc/demo/systems/site/docs/ui.md
corectl context expand DesignDoc/demo/systems/site/docs/ui.md '## Search'
corectl context diff
```

`corectl context get <ref> [selector] [byte-offset]` 使用 `GET /v1/worker/context`，查询参数为 ref、selector 和 offset。凭据仅从 Authorization 头读取，其他操作使用同一路径的 POST。服务检查租约、当前运行与尝试、节点方案版本和目标引用，成功后从本轮私有快照返回脱敏正文。每页最多 64 KiB。用相同 ref、定位符和返回的 next 字节偏移继续读取。取全文时定位符传空串。连接中断只重试读取。控制端重启后旧租约失效。返回模型、归档与记忆中不需要操作员令牌。

self 给出清单，find（同 search）按不区分大小写的字面关键词搜索本包的名称、槽位、视图和获准原文。每份文档最多返回首个正文命中所在行和邻近片段，行号从所选内容的第一行算起。关键词限 512 字节，空结果可换词再搜。根据命中的 ref 使用 get 或 expand 补读。两者均限清单内已批准的章节或行，搜索不计作展开，diff 比较最近交接与本次固定输入。读取日志记录成功发出的 ref、定位符摘要、起始偏移与字节数，每次尝试保留前 64 段，另存成功展开的去重引用集。下发、成功返回、模型声明引用和独立验收是四种不同证据。

## S3 · record

每次运行在第三步 S3 检查本轮受影响的文档并提交待审补充提案（`documentIssues` / `descProposals` / `documentProposals`）。文档类型分三档约束：`rule` 规则必须（设计与验收文档，作为需求与验收依据）、`reference` 参考（`SkillDoc`、`EnvironmentDoc`、`ReferenceDoc`）、`auxiliary` 辅助（`NotesDoc`、`DevDetailsDoc` 与运行时记录）。参考与辅助文档不触发系统同步；技巧文档可用 `providerRef` 引用 Provider。运行时报告（`kind: Report`）不是文档，何时及如何处理由 ChangePlan 决定，处理步骤需要 agent。

Worker 可在原有 JSON 结果里返回以下字段。

```json
{
  "filesTouched": ["web/orders.js"],
  "contextFeedback": {
    "handoff": "搜索顺序已测，下一轮补空结果权限。",
    "citations": ["DesignDoc/demo/systems/site/docs/ui.md"],
    "cacheIssues": ["DesignDoc/demo/systems/site/docs/design.md"],
    "descProposals": [{
      "ref": "DesignDoc/demo/systems/site/docs/design.md",
      "feature": "订单筛选",
      "description": "选择日期后只显示当天订单，返回列表保留选中日期。",
      "reason": "订单筛选回归用例覆盖返回路径。",
      "codeRefs": [{"path":"web/orders.js","symbol":"OrderFilter"}],
      "metadata": {"tags":["topic:订单筛选","topic:日期范围"]}
    }],
    "documentIssues": [{
      "ref": "DesignDoc/demo/systems/site/docs/ui.md",
      "before": "原文中唯一的一段",
      "after": "建议替换的文字",
      "reason": "复验输入及可核对的证据位置"
    }],
    "documentProposals": [{
      "repo": "demo",
      "path": "systems/site/docs/providers.md",
      "docType": "SkillDoc",
      "title": "测试环境基础设施接入",
      "summary": "记录自建 MySQL/PostgreSQL/Authentik 的 Provider 与密钥引用",
      "body": "## 接入\n使用 Provider/global/site-authentik。",
      "reason": "部署阶段需要可复用的接入步骤",
      "tags": ["topic:provider", "topic:auth"],
      "providerRefs": ["Provider/global/site-authentik"],
      "environments": ["dev"]
    }],
    "providerProposals": [{
      "name": "site-authentik",
      "action": "create",
      "reason": "工作流已在开发机安装 Authentik 并创建 OIDC 应用",
      "spec": {
        "kind": "generic",
        "endpoint": "https://auth.dev.example.test",
        "auth": {"scheme": "bearer", "secret": {"source": "secret:site-authentik-client-secret"}},
        "config": {"baseUrl": "https://auth.dev.example.test"}
      }
    }],
    "secretProposals": [{
      "name": "site-authentik-client-secret",
      "generate": true,
      "length": 32
    }]
  }
}
```

| 事件 | 默认动作 | 生效条件 |
|---|---|---|
| 缓存内容损坏或收到 cacheIssues | 自动从已校验源重建派生视图，无审批。下一轮优先给问题槽位更多空间 | 只修本包引用。晚到的旧回执无法把已刷新的条目换回旧版 |
| 收到 descProposals | 为同系统、已绑定的 Desc 生成待审功能说明，附仓内路径、符号和 metadata.tags、metadata.refs | 路径来自本轮 filesTouched，交付单元内另核对写入范围。审批前不改原文、不进入正式检索 |
| 收到 documentIssues | 核对 ref、正文摘要、Git 基版、唯一原文和理由，调用 PutIfAbsent 写 DesignDoc 待审草稿 | 走既有设计审批。禁止直接 apply。重复提交复用同稿，草稿冲突、基版漂移等计入运行历史 |
| 收到 documentProposals | 在本系统 `systems/<system>/docs/` 下创建新 DesignDoc 草稿（frontmatter 由字段生成，BaseSHA 为空=新建）；`SkillDoc` 可带 `providerRefs` 写入 `providerRef` 引用 Provider，`EnvironmentDoc` 可写 `environments` | 已有路径拒绝，修改走 documentIssues；仓库须在册；参考/辅助类型不触发系统同步；待审草稿进入审批收件箱 |
| 收到 secretProposals | 生成随机凭据或把安装服务获得的凭据写入部署侧秘密库（按系统归属），不把明文留在回执/文档/Provider 中 | 生成默认 32 字节可配置 16-64；同名默认复用不轮换，显式 overwrite 且同归属才更新；`secretProposals.value` 在归档/快照/产物前被剔除 |
| 收到 providerProposals | 由结构化 spec 构造 Provider 对象并写 Provider 待审草稿（create/update，带 baseResourceVersion） | 名称、kind、type、auth 引用式形态、密钥引用在账、无明文凭据；Provider 变更仍走人审（provider.md 规则 1） |
| 设计文档生效 | 按 ref 的反向索引找受影响模板，重新定位和计算视图。删除或失去定位符时移除旧视图 | 由现有设计索引变更事件触发。未覆盖路径和漏事件在下次使用时按源摘要校验 |
| 任务收尾 | 保存结果、交接、引用、读取和来源摘要。完成与阻塞分别记录 | 独立验证成功、确实展开、声明引用、输入未变的资料，下一轮可优先展开，已命中的相关候选在该分区内最多加 5 分。未读不会扣分 |

持久化库复用文档库连接。`work_context_views` 存派生摘要、索引、概念、配方和校验值，依据 ref 反查。`work_context_records` 以运行、节点、尝试和分区去重，保留读回证据与交接。历史查询窗口 30 天，写入时定期清理。无数据库时退回有容量限制的进程缓存。禁止把候选包、模型提议或自动总结当作已生效设计。


运行历史的 work-context 记录区分未提交、回执格式无效、无回执和已提交。同步目录只证明交付。引用、补读、待审功能提案和冲突数量分别统计。功能提案、原文修订、文档创建与 Provider 创建合计最多八条。同文档的变更请合并到一份提案中。审核人需核实文件与符号是否真实存在、功能验证是否充分。审批生效后的主题、代码定位符和功能名进入设计索引，下一次获准同步时也可在文档目录中 grep 这些词。
