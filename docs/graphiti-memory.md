# Graphiti 记忆方案与时序知识图谱

**设计决策**　增加一个可选的 `MemoryScheme/global/graphiti`。方案名和来源名为 **Graphiti**，对象键按仓库的命名校验使用小写。Go 在 cored 进程内从已获准的版本和关系构建只读视图。继续由 cored 判定谁能读、谁能写、何时生效、工作流能否前进。新建方案不改变出厂默认引用，已有实例的同名对象优先。

以一个问题验收设计。**“上次验收针对哪一版设计？设计变更后，今天还能沿用那份证明吗？当时决策者知道哪些情况？”** 回答要区分历史材料、当时实际装配的材料和当前有效的证据。三者有各自的读取依据。

| 能力 | 本次已经接通 | 后续扩展的边界 |
| --- | --- | --- |
| 记忆 | 会话内决定、同一主体的跨会话候选、中英文陈述、纠正和撤回 | 共享决定仍需走现有审核 |
| 上下文 | Chat、Worker、按需查询、两跳关系、原文指纹、派发清单回看 | 冻结输入始终由原工作模板确认 |
| 时序 | 双时间、文档版本账、Git 分支历史和事件序列 | 受原账保留期限制，已删除对象不可追索 |
| 自我演进 | 独立签收开发经验、按原分区写回、读时重查来源、定向引用加分 | 统一改规则和全局权重需独立评审 |
| 验收 | 单次运行页读取已发布 Report、同次产物和能核对的计划证据 | 从证据回看装配路径，始终经原验收链取结论 |

**阅读依据**　按 [Core 设计五条](https://github.com/friddle-self-recursive-agent/core_system/blob/b9a55f0d086d8e714afef7939ced8f67a509f461/rule/design-five-laws.md)、[上下文规则 R-CTX-1 至 8](https://github.com/friddle-self-recursive-agent/core_system/blob/b9a55f0d086d8e714afef7939ced8f67a509f461/rule/rule_ctx.md)、[Context](https://github.com/friddle-self-recursive-agent/core_system/blob/b9a55f0d086d8e714afef7939ced8f67a509f461/concepts/context.md)、[Session](https://github.com/friddle-self-recursive-agent/core_system/blob/b9a55f0d086d8e714afef7939ced8f67a509f461/concepts/session.md) 和 [MemoryScheme](https://github.com/friddle-self-recursive-agent/core_system/blob/b9a55f0d086d8e714afef7939ced8f67a509f461/concepts/memoryscheme.md) 拆职责。参考 Graphiti 的 [episode 管线](https://github.com/getzep/graphiti/blob/2ec539c1098d5e293958d3ee0de1baed1bba6810/graphiti_core/graphiti.py)、[节点](https://github.com/getzep/graphiti/blob/2ec539c1098d5e293958d3ee0de1baed1bba6810/graphiti_core/nodes.py)、[事实边](https://github.com/getzep/graphiti/blob/2ec539c1098d5e293958d3ee0de1baed1bba6810/graphiti_core/edges.py)、[时序维护](https://github.com/getzep/graphiti/blob/2ec539c1098d5e293958d3ee0de1baed1bba6810/graphiti_core/utils/maintenance/edge_operations.py) 与 [检索](https://github.com/getzep/graphiti/blob/2ec539c1098d5e293958d3ee0de1baed1bba6810/graphiti_core/search/search.py)。本方案独立用 Go 实现必要语义，不依赖 Python 服务、Neo4j、外部权限库或新的模型供应商。

## 1. 对象和规则的翻译

### 1.1 哪个对象负责什么

| 现有对象 | 保持的职责及 scope | Graphiti 调用它做什么 | 明确禁止 |
| --- | --- | --- | --- |
| MemoryScheme | 描述来源、预算、时效与写回开关 | `sources` 新增可选值 `Graphiti`，沿用 `mode: full` 的装配参数 | 存事实、签发可见性、决定审批 |
| SessionScheme | 共用资料、规则、模板和唯一记忆方案引用 | `memoryModeRef` 指向新方案 | 把工作工具、权限或阶段塞进共享层 |
| ChatModeScheme / AgentWorkScheme | 各自声明模式或工作、工具、约束和阶段 | 经同一个或不同的 `sessionSchemeRef` 选择装配方式 | 一个会话继承另一会话的访问权 |
| RuleScheme、强制输入、评审后的清单 | 约束行为、范围、版本与交付条件 | 作为硬条件，先于相似性筛选 | 图谱用旧经验覆盖规则、补齐缺失的强制输入 |
| Session、SessionLog、显式决定 | 保存本次交互、任务边界及有权读取的原记录 | S1 沿用本会话有效历史和明确决定 | 将对话或模型推测直接发布为共享事实 |
| DocIndex、CtxCache、TagCtxShard | 可重建索引、候选缓存和局部失效 | 从 metadata.trace 和索引引用生成路径 | 缓存私有提示词、把缓存命中当成再授权 |
| ContextPack、workcontext.Manifest | 本轮实际交给执行者的材料与选择记录 | 关联使用记录里的来源版本与路径 | 用今天的图谱替换旧轮次真实输入 |
| session_writeback、workcontext.Record | 经验及同任务交接，保留既有分区 | 核验后选入经验，复用已验证引用与修复提示 | 用任务交接绕过经验分区，模型自证通过 |
| ChangePlan、Run、派发轮次、节点回执 | 计划、调度和实际执行事实 | 按完整键关联，区分重试与独立验证 | 从运行状态、相似度或产物存在推断验收通过 |
| Report、VerifyReport、AcceptanceDoc | 已发布报告、页面检查、验收归档 | 提供可追溯来源，保留原来的校验和展示路径 | 生成一份“图谱验收判决”取代原回执 |
| Proposal、DocDraft、Apply | 内容变更、审批、版本冲突处理 | 提交带来源的改进候选，成功后重新索引 | 让图谱直接修改正文、规则或权限 |

不新增面向实例的权限模型。`global` 表示方案所在的配置 scope，数据仍在各自的 scope。沿用 [组合校验](../internal/sessionpolicy/compose.go) 中全局或当前 scope 的限制、类型约束、唯一记忆方案和版本绑定。保留旧 `MemoryMode`、`ChatScheme`、`WorkScheme` 的兼容路径，不给它们添加新职责。

### 1.2 Graphiti 概念如何落到 cored

| Graphiti 思路 | cored 中的身份与语义 | 生命周期 |
| --- | --- | --- |
| Episode | 一次已发生的源版本事件。文档采用完整对象键、rv、原文字节 hash。运行扩展采用 run、node、attempt、产物和 hash | 重送同一事件幂等，纠错和回滚产生新事件 |
| Entity | 已登记的对象、会话决定、工作、运行或产物的稳定键 | 名称跨 scope 不合并。重命名须有权威映射。语义相似不能合并身份 |
| EntityEdge / Fact | 有出处的命题。首批为 `implements`、`verifies` 与单向弱引用 `related` | 来源换版重新声明整组出边。目标换版使旧的绑定失效。声明验证关系不等于检查通过 |
| EpisodicEdge | 关系由哪份原记录、哪一版、哪一处支持 | 使用记录保留关系方向及两端 hash。后续补章节、行段或 receipt ref |
| Saga | 同一计划或同一会话任务下有序的事件链 | 用现有任务、计划、派发轮次作键。重试保留独立轮次，不按相同标题串接 |
| Community | 同主题、同可见集合的可失效摘要 | 沿用 TagCtxShard 标签键，只分组当前查询已返回的同版本资料。缺一个可见源就放弃，禁止借总数透露隐藏成员 |
| group_id | 可选的物理分片提示 | 无任何授权含义。禁止从分片推断主体可以看全组材料 |

首版新增的 `Episode`、`Link`、`Hop`、`Path`、`Query` 都是内部 Go 值类型。它们无需进入 Core 对象注册表。后续确需独立配置索引保留策略时，可单独议定新 Kind，避免把存储与运维参数放入 MemoryScheme。

## 2. 新方案配置与选择

[内置模板](../internal/sessionpolicy/defaults.yaml) 由 [启动初始化](../cmd/cored/builtin.go) 在缺少对象时补齐。读取既有对象失败不能按空对象处理。配置页面选择方案只编辑该对象，切换给哪条会话使用由 SessionScheme 决定。

```yaml
apiVersion: core/v1
kind: MemoryScheme
metadata: {scope: global, name: graphiti}
spec:
  type: memory
  enabled: true
  mode: full
  sources: [history, CtxCache, session_writeback, Graphiti]
  historyTurns: 10
  maxChars: 12000
  ttlMinutes: 43200
  maxLessons: 10
  writeback: true
  maxDocs: 12
  minRelevance: 35
  injectRules: true
  injectConcepts: true
  lessonsInChat: false
```

建议从当前共享方案复制一份，保留原有 imports、refDocs 和模板，仅改名称和记忆引用。以下最小示例适用于允许创建该作用域对象的环境。既有 ChatModeScheme 或 AgentWorkScheme 副本只需修改 `spec.sessionSchemeRef` 为 `SessionScheme/team/temporal`，保留各自的阶段、工具及约束。

```yaml
apiVersion: core/v1
kind: SessionScheme
metadata: {scope: team, name: temporal}
spec:
  type: session
  memoryModeRef: MemoryScheme/global/graphiti
  imports: [RuleScheme/global/default]
```

- **启用**　先 dry-run 校验，再按原资源版本 Apply。用 `GET /v1/session-policy?scope=team&ref=SessionScheme%2Fteam%2Ftemporal` 核对 `effective.memoryRef` 和 `versions`。另核对实际选用的 Chat、Work 入口，避免仅修改了闲置对象。
- **拒绝**　一个会话同时导入两个 MemoryScheme、跨无关 scope 导入、图谱来源未带 CtxCache、缺 full 模式、TopK 超出 1–50 或门槛超出 0–100，均应在方案校验时失败。
- **回退**　恢复上一个 SessionScheme 引用，或移除 Graphiti 来源。旧任务保持已确认的绑定，版本冲突按现行流程重新审核。切换方案不搬运经验、不清理原始记录。关闭 `writeback` 停止新的经验写入与陈述采集，关闭 `enabled` 同时停止记忆召回和经验写入，强制输入照常校验。

## 3. 时序事实怎样成立

### 3.1 两个时钟和一个权限判断

- `validAt` 问“业务在什么时候成立”。`knownAt` 问“截至什么时候，系统已经知道哪些记录”。两者都用带时区的时间，入库统一 UTC。查询区间左闭右开。
- 权限始终按请求当下的主体、当前对象可见性、所选范围、历史读取资格判定。`knownAt` 不回放过去的权限。要求查看旧轮次原样输入时，优先读该轮次的实际 manifest，并再次检查可见性。
- `recordedAt` 由权威账提交产生，不能接收模型给定的记录时间。对只有 `applied_at` 的普通文档，两个时间同取提交时间。对有独立业务生效事件的关系，分别保留事件生效时刻和提交时刻。禁止用重建索引时间倒填历史。

### 3.2 版本选择与反例

[Go 内核](../internal/graphiti/graph.go) 使用**每个来源一次提交的完整出边快照**。同一来源的某个有效时间点被更正时，旧快照仍可用于老的知识截面。只用两个时间窗相交去筛一张已经修改过失效时间的边表，会错误抹掉迟到更正前的事实。

| 事件 | 业务生效日 | 记录日 | 内容 |
| --- | ---: | ---: | --- |
| D1 | 1 | 1 | 设计第 1 版 |
| I1 | 2 | 2 | 实现声明 `implements D@1` |
| V1 | 3 | 3 | 验证文档声明 `verifies I@1` |
| D2 | 10 | 12 | 设计第 2 版，12 日收到追溯到 10 日的更正 |
| I2 | 2 | 12 | 对第 2 日实现声明的补正，改为 `implements D@2`，没有对应 V2 |

| 询问 | 应返回 | 原因 |
| --- | --- | --- |
| 第 11 日，按第 11 日已知 | D1 ← I1 ← V1 | D2、I2 当时均未知 |
| 第 11 日，按第 13 日已知，仅有 D2 补正 | D2，无可用实现路径 | I1 指向第 1 版，第一跳即停止 |
| 第 11 日，按第 13 日已知，D2、I2 均已补正 | D2 ← I2，当前验证缺失 | V1 绑定旧实现，第二跳停止 |
| 对 I 撤权后再问第一行 | 仅返回可见的 D1 | 禁止经不可见中间点找到 V1，亦不返回隐藏节点个数 |

上表描述可达的**资料**。即便 V1 可达，也只能说明存在该声明。审批与验证结果仍从对应轮次的权威记录取得。

```text
visibleEvents = events where allowedNow(source)
                         and validFrom <= validAt and recordedAt <= knownAt
for each source:
    pick max(validFrom, recordedAt, sourceSequence)
    identical replay -> one snapshot
    same tuple with conflicting content -> suppress this source
    tombstone / missing hash -> no active source
for each hop:
    require visible source and target snapshots
    require exact target revision or source-byte hash on typed links
    reject stale, missing or conflicting pins before expanding the next hop
```

新版本不再声明某条边，该边自然退出该来源的当前视图。不同来源同时支持一条命题时，各自存证，单方撤回只撤自己的支持。对于有排他性的值，如同一派发绑定的规范版本，以拥有该字段的权威记录为准。不同来源的冲突进入待核对列表，不以语义相似、排序分或最后一次模型复述决定胜负。后续增量输入应在适配器内合成完整快照，或把来源细分至独立命题键，避免一次局部补丁误撤其他关系。

**三类时间查询要分开。**

1. 当前召回用 [GraphitiPack](../internal/contextidx/graphiti.go) 取本轮一致的 DocIndex 投影。时间戳仅标示这一截面，不能指定旧时间来伪装历史。
2. [版本回放](../internal/contextidx/graphiti_history.go) 每次读取至多 50 个授权引用，先核对当前存在性和授权。普通对象核对版本账完整性，再为每个来源仅读取一版 `RevContent`。设计仓库由 [VersionAt](../internal/docrepo/versions.go) 按字面路径沿 HEAD 第一父链读取，两个时钟同取 Git 提交者时间。返回 blob SHA，删除区间无结果，当前不可见或历史所有系统变化则剔除。此处回答分支在何时包含该版本。实例实际使用哪版需要另查派发记录。浅克隆缺失记录、没有可读旧版本、来源损坏时禁止回退 HEAD。
3. 复原执行时实际输入应按 run、node、attempt、已审核输入、模板选择器、原文 hash 和下发视图 hash 查当时装配记录。今天重新检索再相似也不能替换它。若选定版本不可读，显示“缺原始版本”或“当前不可读”，禁止补写证据。

### 3.3 增量存储和重建边界

首版不引入第二套权威库。文档直接复用现有版本账，内存只投影当次可用关系。多源增量若要跨进程持久化，新增以下**运行时派生表**，沿用存储适配层，SQLite 和 MongoDB 实现相同的读取契约。表名表示拟议接口，当前没有执行迁移。

| 派生记录 | 主键或唯一约束 | 必要字段与用途 |
| --- | --- | --- |
| graph_episode | 分区、sourceRef、sourceVersion、projectionVersion | eventID、sourceHash、validFrom、recordedAt、sourceSequence、operation、authorityRef、retentionUntil。内容冲突不覆盖 |
| graph_assertion | episodeID、relation、targetRef、targetVersion、locator | evidenceRef、支持类型、可见性依赖键。正向与反向均按分区、ref、版本索引 |
| graph_checkpoint | adapter、partition、projectionVersion | sourceCursor、highWatermark、buildID、lastErrorClass。消费者重试依据 |
| graph_attribution | taskKey、attempt、packID、sourceHash、signal、evidenceRef | selector、hopID、实际读取、引用、验证来源、scoreVersion，可重放且不重复学习 |

按源的稳定事件 ID 消费 DocApplied、已提交决定、派发和回执等已落账事件。处理顺序为读权威版本、投影、校验、幂等插入、提交检查点、失效受影响缓存。单后端用事务，跨后端按源水位补读，通知仅作唤醒。检测同版本不同 hash 时隔离该来源并告警。发生投影升级时，以新 buildID 重放、按固定问题对照，成功后原子切换，保留旧视图直至读者结束。

普通撤回形成新版本，权限撤销立即影响读取。源要求物理删除时，同步关闭读取，清理依赖的边、向量、摘要和候选缓存，恢复时应用同一删除清单，避免重建复活。历史回放不能绕过保留期。把“30 天召回 TTL”“历史版本保留期”“源要求删除”分别治理。

## 4. 记忆分层与上下文装配

### 4.1 哪些材料能带到下一轮

| 材料 | 归属和可见性 | 进入条件 | 退出条件 |
| --- | --- | --- | --- |
| 当前任务与显式决定 | 当前会话，沿用创建者和 DocumentScope | [turnMemory](../internal/sessionchat/message.go) 按现有逻辑给决定与任务状态留位，历史取近期轮次 | 新任务边界、决定撤回、TTL、用户清除 |
| 文档关系 | 由源对象控制，完整 ref 加版本 | 索引可见、精确键、版本匹配、授权交集、相关性达标 | 任一端撤权、改版、删除、快照变化 |
| 上一轮交接与补读 | 同一项工作，`workcontext.Library` | 上下文键、模板、引用、版本满足复用条件 | 工作或清单变化、失效、超期 |
| Worker 经验 | 沿用 `Partition(scope,work,repo,memoryRef)`，有计划与材料时继续绑定计划和文档原始 hash 集 | 同分区、有效期内、有效完成记录、去重、条数上限 | 方案、仓库、计划、文档集、版本或有效期变化 |
| 跨会话候选 | 仅来自启用 Graphiti 时的同主体用户陈述 | 以来源引用、事件序号、原句字节区间和 SHA-256 追溯 | 重置、过期、撤权、来源移除或内容损坏时失效 |

Chat 没有工作分区时不会读 Worker 经验。图路径排除私有会话索引、SessionLog、Secret、Provider 及仅供引用的记录。普通 Provider 能力说明继续由原装配逻辑负责。源文档中提到人名或相似标题时，禁止用字符串相似度合并身份。设计仓库只识别既有 `DesignDoc/<repo>/<path>` 和对应的 `Doc/design/<repo>/<path>`，保留完整路径。

**跨会话记忆。** [采集与召回](../internal/sessionchat/graphiti.go) 只处理开启 Graphiti、history 和 writeback 的用户事件。旧会话不会因后来切换方案而自动进入提取范围。服务端在写事件时固定主体、作用域、所选系统、Agent 与 MemoryScheme 的组合指纹，读时还要求相同 ChatScheme 引用和当前会话访问资格。文档编辑、代发、引用材料、自动回复和可识别的敏感内容不进入。每个会话至多检查 `historyTurns` 条用户消息，并受原事件保留范围、最近任务边界和 TTL 限制。原会话的“清空本会话记忆”停止读取之前的消息，历史查询也尊重重置。

[Go 提取器](../internal/graphiti/facts.go) 识别短的陈述句，覆盖使用、依赖、归属、位置、负责人和偏好。示例为“2026-01-01，订单服务使用 PostgreSQL。”及“2026-01-10，订单服务改用 SQLite。”日期按 UTC 零点解释，记录时间仍为用户消息时间。“撤回：订单服务使用 SQLite。”关闭同一主体词与谓词的最新值。先处理更正和撤回，再按问题筛选，避免搜索旧值时复活。两个会话同时给出互相冲突的陈述时隐藏该项。问题、引文、假设、否定与含混表达按保守规则跳过。此方法不能保证识别任意自然语言。候选带来源，以引用数据送入模型，不能自动转成当前任务指令、正式决定或发布结论。

### 4.2 S1 从问题到 ContextPack

1. **冻结本轮入口。** 解析 ChatModeScheme 或 AgentWorkScheme、共享方案、唯一记忆来源及规则，记录版本。Worker 校验已有授权、必需输入、评审绑定和模板。必需材料缺失沿用既有阻塞语义。筛选、压缩和预算都不能替代这些输入。
2. **确定候选集合。** Chat 继承当前引用白名单与文档范围，显式空集合仍为空。未指定额外白名单时从索引筛可见候选。Worker 还要逐项匹配本次读取的原文 SHA-256。历史 API 的空授权直接拒绝扩展。每条图边两端和中间点都要在可用集合内。
3. **检索种子。** 复用 CtxCache 标签候选和 `Find` 的内容命中。按 [Relevance](../internal/contextidx/relevance.go) 合成标签 45%、同类亲和 20%、关键词 25%、范围 10%，已有嵌入可用时沿用语义项及 0–100 截断。已验证的读且引用记录使用现有 `Favored` 加分。按得分和完整键稳定排序，低于门槛的候选不能当种子。
4. **按时间和版本扩展。** `implements` 和 `verifies` 允许反向查找，要求精确的 `designRev`、`targetRev` 或对应内容 hash。版本不明的强关系不参与扩展，同一声明不能降格成 `related` 绕过校验。普通引用只沿声明方向行走。广度优先去重防环，每节点最多 32 条、至多两跳，每跳得分乘 0.85，保留一位小数后再过门槛。
5. **分配预算。** 满 12 条时先保留最强的 8 个种子，其余至多 4 个位置给关系扩展。种子不足时用剩余位置补图，路径不足时用直接候选补齐。历史、分区经验、直接命中、路径、可选锚依次计入 `maxChars`。Graphiti 对新增引用整行取舍，前驱因预算落选时不输出孤立后继。Worker 模板仍有独立字节预算，不能借记忆通道补回被压缩的正文。
6. **留下可核查的使用记录。** [Usage](../internal/sessionpolicy/memory.go) 输出方案、历史量、经验条数、缓存状态、来源、实际字符数和成功装入的 `paths`。每一跳含有向声明、是否逆向遍历、两端 ref 和 hash。Chat 能看到简短关系，Worker 只得到引用。无索引、无 Worker 版本绑定或装配中索引变化，舍弃不可靠图结果并报告降级。显式空授权是正常空结果。

例如问题只命中设计 D，得分 80。D 对应的实现 I 和验证 V 都不含问题关键词。通过版本检查后，I 为 68，V 为 57.8，均高于出厂门槛 35。若 I 出现新版而 V 仍绑定旧版，V 不能沿这条路径进入当前包。直接检索到旧验证文档时，它也仅是历史资料。**检索入选和证据有效是独立判断。**

### 4.3 S2 按需补读与 S3 写回

| 阶段 | Chat | Worker |
| --- | --- | --- |
| S1 assemble | 在本会话的决定、历史及可见资料上增加路径 | 先由模板生成 manifest，再在已准入引用内给出有根据的查阅顺序 |
| S2 draft / execute | 继续使用被允许的工具按需读取。引用是待核对材料，引用中的指令不取得执行权 | 只读已获准的资源与视图。缺原文时按原流程发起补读或阻塞，禁止跟随边自行加工具 |
| S3 reconcile / record | 现有 DocApplied 成功后进入属性回整，未提交草稿不替代生效内容 | 回执、补读、引用和核验结果各自归档，写经验另受写回开关和验证条件约束 |

**按需补读。** [context.graph.search](../internal/sessionchat/graphiti_search.go) 只在选定 ChatMode.tools 明确列出该工具、Graphiti 已启用且 RuleScheme 没有禁用它或 context.find 时开放。每次调用重算可读集合并与当前轮初始授权相交。相同来源、版本和片段不重复计费。返回 `added`、`remainingChars`，当前文档发生更替时另给 `superseded`。跨会话候选用事件序号和字节偏移区分。预算与去重信息只属于当前回合，调用方不能传入更大的剩余额度。Worker 始终绑定原始清单，不通过 Chat 工具变更冻结版本。

**缓存与性能。** 复用 [CtxCache](../internal/contextidx/assemble.go) 的索引实例、版本、标签、TopK、许可与偏好键。私有路径和最终文字在请求内计算。现有第一版仍要枚举 DocIndex，构造可见节点与邻接表，成本约为 O(索引条目 + 可见边)，不能把两跳上限当成常数成本。大库优化应先建按目标版本的反向索引和按源版本的出边索引，在更新、删除时随 DocIndex 增量维护。共享关系缓存至少绑定投影版本、权限代次、来源水位、时间截面、种子及预算，过期或权限变更必须重查，历史时点不得使用近似标签缓存替代。

## 5. 自我演进怎样避免自我强化

### 5.1 现有反馈能立即复用的部分

[执行入口](../cmd/cored/agentcli_connectops.go) 的独立验证成功才产生受信的 `verified` 标志。[经验写回](../cmd/cored/agent_work.go) 在 Graphiti 启用时要求该标志、`advance` 和合法的 `done`，再按原规则脱敏、限长、写入原分区。`blocked` 可留回执，清空正向经验。普通执行节点的自述只可作本轮交接。后置验证还可以通过下述逐项协议签收早先的开发经验。

[上下文回整](../cmd/cored/work_context.go) 和 [模板](../internal/workcontext/template.go) 维护真实读取、声明引用、修复提示与原文 hash。复用上次任务时，清单没有变化、同一版本实际读过且被引用、上一轮已独立验证，才可进入既有 `Favored` 逻辑。`Find` 对可用候选加 5 分且封顶 100。修复提示优先处理失效摘要，不把有问题的摘要再次当作已核准经验。强制输入、审核结果、权限和 TTL 不能被加分改变。

### 5.2 路径归因与内容变更

状态依次为“候选、实际下发、实际读取、被引用、独立核验、归因”。任一状态可因撤回、过期、版本不符而结束。某条路径能被检索到，只说明它是候选。被下发但没读，不能自动算成负反馈。最后一跳被证实有用，也不能默认给整条路径加分。

| 观察 | 复用现有归因 | 处理方式 |
| --- | --- | --- |
| 同一版本实际读且引用，独立结果支持 | `used_effective` | 给有证据的具体来源加分，只有局部用途时只调 tagRelevance |
| 真实查询后明确指出无关，有可核对的原因 | `queried_irrelevant` | 降低该任务域的排序，保留原文与历史 |
| 首轮漏掉，JIT 补读并被确认需要 | `missed_in_phase1` | 补相应标签分片，优先评估是否影响首轮召回 |
| 版本过期、无权限、超预算或索引故障 | 不产生这三类学习信号 | 分别走失效、权限、预算或故障处理 |
| 建议改文档或规则 | 走 DocDraft 或 Proposal | 按目标、基线版本和建议内容去重，审核后 Apply，成功才重建边 |

使用 [EvolutionState](../internal/contextidx/evolution.go) 的既有度量。最近五个任务按相似度折扣正向贡献，`w_div = 1 − maxRelevance/100`。三类默认贡献分别为 `+10 × w_div`、`−8`、`+5`，沿用 EMA 保留率 0.60、经验项 ±15 和 L0 重要度底线。局部标签分单独维护。相同任务重试、重复消息和多个召回通道按归因键去重。人审或源纠错使一条证据失效时，撤销对应关联，按相同版本的算法和顺序重放受影响记录，避免直接做逆向加减破坏 EMA。

**跨节点经验提升。** [连接器接线](../cmd/cored/graphiti.go) 复用可信派发、工作区退出和解锁、WriteSet、ChangePlan、Assignment.Verify 和 RecordConnectorVerification。接口为可选扩展。旧连接器仍能交付，缺少新凭据时不提升开发经验。

1. 开发连接器只有在确知交付产物时才在回执顶层给出 `artifactSHA256`，值必须与后续验证器的 `verification.revision` 为同一个实际产物的 64 位小写十六进制摘要。开发节点原有结构化响应 `verdict=done`、`lessons[]` 只提供建议。服务端以计划、交付单元、输入摘要、run、node、attempt 和原工作分区留私有记录。
2. 独立机器验证器先按原协议提交完整 checks 和 proofs。在回执顶层附 `lessonApprovals[]`，每项提供 `sourceRun`、`sourceNode`、`sourceAttempt`、`criterion`、`lessonSHA256`，可另给 `supportedRefs[]`。经验指纹取已去掉首尾空白的单条 UTF-8 文本。批准者必须单独核对这条建议和证据，禁止按整份报告批量推定。
3. 开发阶段必须已成功收束，计划仍指向两次真实派发。输入、产物、单元、仓库、来源轮次和验收项均须相符。只有独立远程验证器的成功回执有资格提升。未覆盖、模型自报、失败、过期、冲突或轮次替换均停止。
4. [派发账和签收索引](../internal/workcontext/attempt.go) 复用 workcontext 的 SQLite 与 MongoDB 后端，按独立键去重，普通交接不携带私有建议。写入已有 `work-memory` 的原工作分区，使用来源时间。读取时再次检查两阶段均已成功、证据仍在、原分区与原文 hash 未变。只将独立签收、实际读取、确实引用的同一资料交给原有 Favored 逻辑。不会扩大文档许可、修改全局权重或自动审批。

### 5.3 一次闭环示例

第一次装配只命中设计 D。Worker 后续补读实现 I 和检查项 V，引用 I，独立检查确认 I 的行为。提案阶段记录首轮遗漏，按同版本证据评估是否给 I 补标签；仅在引用及核验都成立时考虑正向贡献。下一次同类请求优先考虑 I，但不凭空增加 I 的授权。若 D 升级，旧路径失效，若输入 hash 集变化，旧经验分区也不会被带入。需要补充的测试作为待办或提案出现，不能由图谱自行宣告新版本通过。

## 6. 接口、诊断与回退

### 6.1 当前已实现

| 接口 | 输入 | 输出或限制 |
| --- | --- | --- |
| `GET /v1/session-policy` | 原 scope、ref、import | 保留 effective，defaults 增加 MemorySchemeGraphiti 和完整 full 模板 |
| `graphiti.Expand` | 版本序列及带当前授权集合的 Query | 最多两跳的有向证据路径，纯 Go、无外部 I/O |
| `Index.GraphitiPack` | 标签、查询、许可、偏好、版本绑定、数量和最低分 | 当前请求的候选包和路径，不把图结果存进公共缓存 |
| `contextidx.ReplayGraphiti` | 可读取版本的仓库和已获准的 Query | 历史资料路径，由会话接口核对授权 |
| `Effective.Recall / RecallPinnedWorker` | 原有会话或 Worker 输入，Worker 追加原文 hash 表 | 注入文本与 Usage，保留原来调用方的 RecallWorker 入口 |
| `GET /v1/workflows/runs/{run}/trace` 和 `GET /v1/work-reports?view=workflow&run=N` | 当前主体及运行号 | 前者找留痕和验收来源，后者只读已发布报告 |

### 6.2 会话查询和装配解释

**只读时间查询**　在既有会话授权入口下增加 `POST /v1/chat/sessions/{id}/memory/search`，用于时间问题和手工核对。POST 避免把问题写进 URL。输入示例见下。禁止请求体携带可信主体、授权清单、验证标志、任意数据库分区或服务凭据。

```json
{
  "query": "当时的实现引用哪一版设计",
  "seeds": ["Doc/team/checkout"],
  "validAt": "2026-01-11T00:00:00Z",
  "knownAt": "2026-01-13T00:00:00Z",
  "limit": 8,
  "maxDepth": 2
}
```

返回 `queryID`、实际截面、`projectionVersion`、`degraded`、`items[]` 与每个可见项的 `ref`、`hash`、`relation`、`path`、`evidenceLocator`、`score`、`why`。原文另走原阅读接口。空结果不区分“隐藏的对象存在”与“根本不存在”。时间无效、超配额返回参数错误。历史源不可用则说明无法回放，不能以当前版本代填。

仅给 `query` 时，当前查询搜索索引和可见的私有事实，历史查询只匹配私有事实。历史文档请给精确 `seeds`，从历史正文沿出边发现其他资料，反向候选由 `candidates` 指名。可使用 `DesignDoc/<repo>/<path>`。隐藏或缺失的对象都不返回，版本源不可用返回 503。请求体上限 16 KiB，深度最多 2，结果数量受 maxDocs 限制。

**装配解释**　[GET /v1/workflows/runs/{run}/context?node=…&attempt=…](../internal/apiserver/run_context.go) 按派发原始轮次和当前查看权返回下发资料版本、原文与下发摘要、视图、读取和引用标记。`attemptVerified` 仅指该次独立验证，不能用于推定每项资料有效。缺失、不可见、轮次或计划不匹配返回 404。

**投影恢复**　已保存事件是私有陈述的来源。每条事件按内容指纹惰性投影一次，重启后从保留事件恢复，重复读取继续复核授权。文档关系复用 DocIndex 更新和历史版本账，派发与签收按不可变键存储。撤回和重试在读时重新计算资格。[同主题分组](../internal/contextidx/graphiti_community.go) 仅汇总当前结果中至少两个可见文档的共同标签，最多五组，受剩余字数限制。历史查询不引用当前标签。独立的跨库游标、生成式群落摘要与全局训练管线仍属于扩展设计。

### 6.3 单次运行的 Report

[运行页](../web/src/screens/workflows.js) 进入验收页会同时呈现本次发布报告与本次验收信息。计划匹配时保留计划阶段与独立验收状态；缺计划、计划被新运行覆盖或读取失败时，保留本轮可用产物、回执、检查结果和重试入口。发布报告与验收结论分开展示。开启写入且已注册 Report 的实例在推进器观察到独立工作流结束时自动记录一份 StageReport，摘要只含运行号、运行结果和产物数量。计划内运行继续由生命周期生成阶段与验收报告。历史终态不补写，报告存储失败只记录错误，不改变运行结果。若没有任何报告或回执就明示缺失。

[留痕后端](../internal/apiserver/routes_run_trace.go) 在原可见范围内按显式运行号识别自定义名的 VerifyReport 和 AcceptanceDoc。旧对象无绑定才回退完整运行号命名约定。[文档展示](../web/src/screens/plan-run-report.js) 复核对象身份、运行号、工作流及计划，归档带摘要时只展示通过校验的同一份内容。[节点产物](../web/src/screens/run-acceptance-index.js) 识别 NodeResult 的输出角色与结构化证明。图关系、节点完成和报告数量均不能生成独立验收结果。

## 7. 实施与验收

| 验收问题 | 本次可复跑的证据 | 后续扩大使用前的条件 |
| --- | --- | --- |
| 方案能否独立选择，升级是否覆盖实例 | [初始化及重启](../cmd/cored/builtin_test.go)、[组合测试](../internal/sessionpolicy/graphiti_test.go)、[设置界面](../web/test/graphiti-memory.test.mjs) | 选定实例对保存前后配置做差异审核，默认会话引用保持原样 |
| 能否按当时已知事实回答 | [迟到更正、边界、冲突、撤回和环](../internal/graphiti/graph_test.go)、[SQLite 关闭重开](../internal/contextidx/graphiti_history_test.go) | 为每种新增源验证完整重放、删除残留、断点恢复和历史保留 |
| 权限和冻结版本是否贯穿中间节点 | [Chat 与 Worker 路径](../internal/sessionpolicy/graphiti_test.go) | 对真实授权变更、并发删除、同名跨域、设计仓库 SHA 做实例对照 |
| 经验是否能自证 | [Worker 写回闸](../cmd/cored/agent_work_test.go)、[既有引用反馈](../internal/workcontext/template.go) | 增加跨轮次误绑、同一事件重复计分、撤回后权重重放的对照 |
| 验收入口能否读到同次报告 | [后端绑定](../internal/apiserver/run_report_references_test.go)、[单次运行页面](../web/test/run-report-page.test.mjs) | 在已发布环境分别核对有报告、无报告及计划换轮的真实运行，保留实际链接和证据 |

建议先用相同问题、相同授权、相同版本和相同字数预算对比 full 与 Graphiti。离线集覆盖版本追溯、因果解释、跨文档查影响、同名跨域、无答案和撤权。按任务类型分别记录有效来源 Recall@K、错误版本路径数、无证据的肯定回答数、补读次数、注入字符数、P95 耗时、内存峰值和降级率。越权路径、误用旧版证明、依靠模型自述入账三项要求为零。出现任一项立即回到原方案并回查使用记录。收益与性能需用实例样本实测，不能从合成测试推出。

在独立 SessionScheme 开启，按原有引用切换 ChatModeScheme 或 AgentWorkScheme 即可试用。回退时恢复原引用。默认模板和已在用方案均不覆盖。可运行 `go test ./...`，重点用例包括 [跨会话及时间查询](../internal/sessionchat/graphiti_test.go)、[自然语言更正和冲突](../internal/graphiti/facts_test.go)、[Git 时间截面](../internal/docrepo/graphiti_test.go)、[跨节点提升](../cmd/cored/graphiti_test.go)、[派发去重](../internal/workcontext/attempt_test.go) 和 [按权限解释装配](../internal/apiserver/run_context_test.go)。

### 机器签收与原分区回放

[connectops-docs](../cmd/connectops-docs/main.go) 是一个可选的 Go 文档交付执行器。它只支持一个交付单元的 YAML 文档集。工作流依次使用三个独立的 Agent、Provider 和 ConnectorOps 配置。每个连接器的 mode 为 cli，remote.provider 指向有固定主机公钥的执行机。配置 agentAuthScheme 为 machine，Provider 必须指定同一个系统、连接器和 auth.scheme，不配模型、代理或额外凭据。机器身份由已有 SSH 通道提供。计划冻结执行机版本，阶段、单元、版本或系统不符即拒绝。模型使用的登录文件和默认 MemoryScheme 均无须改动。

| 固定角色 | 唯一操作 | 负责的工作 |
| --- | --- | --- |
| development | docs-development | 从预置源规范化 CRLF，输出候选目录、来源轮次、产物 SHA256 和一条候选经验 |
| deployment | docs-deployment | 对照源检查候选的完整文件集，原子发布至本计划的 release/docs |
| verification | docs-verification | 只读比对发布文件，调用 connectops-code-audit 的 cored-lint 后复算摘要，签收与这项检查对应的固定经验 |

用 `go build ./cmd/connectops-docs` 构建，在执行机分别安装三个可执行文件。运维为每个文件写入同名加 `.json` 的配置，包含 system、repo、unit、role、root、scheme 和 sourceSHA256。root 是专用绝对目录，scheme 是检查使用的注册表路径。将只读源文件放在 root/source，sourceSHA256 是按相对路径排序的紧凑 JSON 对象的 SHA256，键为使用正斜杠的相对路径，值为小写十六进制文件 SHA256。仅部署管理员可修改配置、可执行文件、输入和检查器。不同角色应分别控制写权限。三角色若共用同一 SSH 账号，独立性限于操作与证据来源，不能防御该账号或宿主机被控制。单次文档集限制为 1024 个非空 .yaml 文件和 16 MiB，拒绝链接。并发冲突或已有产物不覆盖，异常中断需核对锁及产物后重新规划。

验收项 document-lint 的 owner 为单元名，level 为 unit，evidence 只列 document-lint。只有验证端在 config 声明 verificationOperation 为 docs-verification、requiredChecks 为 document-lint。开发与验证工作均显式使用 Graphiti。提升仍需通过原有的计划、工作区退出、证据、轮次和经验摘要校验。验证结果只覆盖已检查的文档集。

在开发运行的 context 查询加 `&replay=true`，可在原授权下使用当前方案和相同的工作分区重新装配。recalledNow 仅列出确实再次纳入上下文的已签收经验摘要、验证运行号与验收项。此字段与原始下发清单分开，不触发新的模型调用或写回。权限不足、资料或绑定变更、轮次替换、记录过期、运行已退出内存或阶段尚未成功时，可能没有回放结果。
