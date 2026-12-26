# 项目文档需求与对齐修复

在[设计文档](#/designdoc)选择[文档对齐修复](#/document-alignment)，指定系统和设计仓。也可以从「系统与方案」进入。检查范围是所选仓库的 `systems/<系统>/docs/`。同名的其他仓库、实例目录和内置文档各自独立。文件声明的系统与路径矛盾时先核对归属，不能将它改成当前项目。

## 每个项目使用哪份规则

[内置规则方案](#/builtins?ref=RuleScheme%2Fglobal%2Fsystem_doc_scheme)为 `RuleScheme/global/system_doc_scheme`。未配置的系统始终读取当前全局版本。在「文档需求与规则」直接编辑当前生效的规则。保存内置版本会影响所有继承它的项目，保存已有项目版本只影响当前系统。需要独立维护时，可另用「Fork」创建 `RuleScheme/<系统>/system_doc_scheme`。要恢复继承，将项目方案的 `docValidate` 改为 `{inherit: true}`。规则停用后暂停修复。读取出错或配置无效时显示原因，保留现有文档。修改全局版本影响所有继承该规则的项目。

在「规则正文」里逐段写项目要求，例如「退款的对外验收需要让支付方和订单系统用同一个退款编号核账」。正文保存到 `spec.docValidate.instructions`，由「AI 复核与补全」结合项目文档逐条核对。规则正文不能授权写入、部署或签署验收。仅运行结构检查时保留这些要求供人工复核。

展开「方案原文」可直接编辑结构化声明。正文和声明一起预检、保存和回读。`spec.docValidate.types` 为每类文档声明类型、默认文件、标题、职责边界、检查要点、标签及关联类型。项目可将任一类型改为可选，或在 YAML 中增补类型。已经标注的 `docType` 优先，旧文档可通过约定文件名识别。一个文件只承担一种主类型。其他专题资料保留，参与跨文档检查。

| 类型 | 默认文件 | 约束 | 要回答的问题 |
| --- | --- | --- | --- |
| Goal | goal.md | 规则必须（rule） | 系统服务谁，要达成什么结果，哪些需求在范围外 |
| Desc | design.md | 规则必须（rule） | 使用者怎样完成功能，权限、异常和状态怎样变化 |
| CodeDesign | architecture.md | 规则必须（rule） | 模块和数据由谁负责，接口如何协作 |
| DeployDesign | deployment.md | 规则必须（rule） | 如何配置、部署、验证健康并回滚 |
| InternalAcceptance | acceptance.md | 规则必须（rule） | 在本系统边界内如何重现并验证功能 |
| ExternalAcceptance | integration-acceptance.md | 规则必须（rule） | 哪些真实参与方用同一事务核对跨系统结果 |
| UIAcceptance | ui-acceptance.md | 规则必须（rule） | 各端的页面、状态、交互与可访问性如何验收 |
| SkillDoc | skills.md | 参考（reference） | 可复用的技巧、排查顺序与工具经验（skill 概念）；可用 `providerRef` 引 Provider |
| EnvironmentDoc | environment.md | 参考（reference） | 环境依赖、接入地址、域名与资源约定；可带 environment/environments 元数据 |
| NotesDoc | notes.md | 辅助（auxiliary） | 易错点、限制条件与操作禁忌 |
| DevDetailsDoc | dev-details.md | 辅助（auxiliary） | 构建、测试、迁移和本地运行细节 |

每类文档可用 `role` 声明约束级别：`rule`（规则必须，默认 active，作为需求与验收依据，改动触发系统同步）、`reference`（参考）与 `auxiliary`（辅助）。后两类默认 reference 状态，可读可搜可被上下文引用，但不触发同步，也不作为需求或验收依据；文档对齐不会自动改写它们。

每种类型可用 `sources` 声明补充依据的文件名。例如界面验收读取 `ui.md` 的页面章节。补齐文档时用 `coverage` 中的 `{topic}` 引用实际章节，逐项生成检查条件。只读取同系统内可用的依据，缺少项目事实时明确提示需要补充。只有通用检查要点的文档在保存后仍提示待补充。后续新增了业务依据，再次对齐可补入项目核对项。自动生成的检查清单不能互相充当项目事实。

界面设计稿可以作为验收依据。功能验收分内外两份，内部成功不能代替真实联调。文档要求与执行结果分开，不能据此签署验收通过。


## 文档版本、状态与草稿

每份设计文档只有一份生效版本（Git HEAD / 线上版本）和一个统一状态。状态由后端侧车与草稿存储决定，控制台只展示后端返回值，不在正文写入状态。展示优先级为 `disabled > draft > reference > active`，`effectiveStatus` 仍标出当前生效状态。

| 状态 | 含义 | 同步与目录行为 |
| --- | --- | --- |
| active 生效 | 当前生效版本，可作为需求与验收依据 | 进入目录、索引与上下文；变更按系统状态生成 ChangePlan |
| draft 草稿 | 有待生效的唯一候选版本，来自后端草稿存储 | 目录与详情显式标记草稿；不改变线上生效版本；Apply 后成为新版本并清除草稿 |
| reference 参考 | 明确只作参考 | 可读、可检索、可供上下文与对话引用，但必须标为「仅参考，不是需求或验收依据」；不触发系统同步/ChangePlan |
| disabled 停用 | 停用文档 | 不进入目录、搜索与上下文索引，直链仍可读；可恢复 |

- **每文档唯一草稿**：同一文档同时最多一份待生效草稿；再次保存覆盖同一草稿，乐观锁使用草稿版本 `expectedUpdatedAt`；丢弃草稿恢复为线上生效版本。不同文档各自维护一份，不保留并行草稿。
- **reference 状态**：侧车 `status: reference`（顶层或 `metadata` 内）是权威；既有 `docType: ReferenceDoc` 在未显式声明状态时按 reference 处理以保持兼容。显式 `status: active` 可把旧 `ReferenceDoc` 切回生效，显式 `status: reference` 可把任意文档设为参考。reference 文档保留正文、版本、标签、引用与历史，但不会被文档对齐改写，也不进入需求或验收依据。
- **disabled 状态**：侧车 `disabled: true` 与 `status` 相互独立；停用期间保留原 `active` 或 `reference` 状态，恢复后自动还原。停用的只读文档不参与同步。
- **手动切换**：文档页与 `POST /v1/design-docs/lifecycle` 支持 `reference`、`active`（以及 `disable`、`enable`、`delete`）。每次动作都校验权限、`baseSha` 乐观锁与工作树，写审计并发布 SystemChannel 事件：切成 `reference` 或 `disable` 不触发系统同步，切回 `active` 会按系统状态重新规划；`enable` 按保存的 underlying 状态决定是否同步。
- **正文不自述状态**：文档状态只存在于侧车与后端元数据。正文不应出现「状态：待评审草稿」「状态：参考」等自述；保存时检测到只给出非阻断提示，不静默改写正文，也不批量重写存量文档。

### 文档范围与环境元数据

- `docScope`（侧车或文件头，例如 `docScope: devops`）与版本、状态正交，用于标识文档范围。`devops` 范围的文档可作为 reference 提供给有权限的系统与对话，但只按参考资料处理：不触发同步、不作为需求/验收依据；上下文与对话读取会对凭据形式脱敏，报告与回执不携带正文密钥。
- `environment` / `environments`（单个或列表，文件头或侧车均可）标识环境文档（如 dev/test/prod 环境说明、测试环境与账号密码等 devops 参考资料）。系统方案可声明环境列表；ChangePlan 会引用相关环境文档，并在系统状态上附带各环境状态。环境状态与文档一致（存在匹配的有效或参考文档）即视为该环境同步完成，不需要额外的环境状态机；一个系统仍然只有一个状态。
- 共享环境文档可在文件头声明 `system_group`（例如 `system_group: short-drama`）：该环境文档计入同组所有 ServiceDesc 系统的环境文档集合，即使文档位于另一个系统目录（如 `systems/friddle/docs/...`）。`SystemScheme.environments` 显式声明的 `docs`/`docRef` 也可引用位于其他系统目录的已扫描文档，只要文档未停用即按有效或参考文档匹配；停用文档不计入环境同步。
- apply 事件的文档分类（`docType`、`docStatus`、`docScope`、`docEnvironments`）同时读取正文 frontmatter（`docType`、`docScope`、`environment`/`environments`）与侧车；两者冲突时以侧车为准。`docScope: devops` 或 `docType: ReferenceDoc`（无侧车显式 active 覆盖时）只作参考，不触发 ChangePlan。

## 功能文档、参考资料与上下级

功能文档沿用 `docType: Desc`，描述系统要实现的行为。设计参考、技巧、环境说明、注意事项和开发细节分别使用可选的 `ReferenceDoc`、`SkillDoc`、`EnvironmentDoc`、`NotesDoc`、`DevDetailsDoc`，可单独存放，也可挂在功能文档或其他参考资料下。它们在设计文档目录中管理，可按类型、标签和系统查找，保留编辑、版本、引用和导出能力。资料中的操作示例不自动注册为可执行 Skill。`*Report` 文档类型（如 DriftReport / VerifyReport）恒为运行时文档；`kind: Report` 的运行时报告不是文档，何时与如何处理由 ChangePlan 决定，处理步骤由 agent 工作流执行。

在下级文档的 Markdown 文件头填写一个 `parentRef`。可使用当前设计仓内的路径，也可填写完整的 `DesignDoc/<仓库>/<路径>`。以下是挂在功能设计下的参考资料。

```yaml
---
title: 批量导入的排查技巧
docType: ReferenceDoc
parentRef: systems/shop/docs/design.md
tags: [topic:import, skill]
---
```

目录从下级声明反查子文档，上级无需维护列表。每份文档至多有一个上级，可以有多个下级。层级仅组织阅读。上下级各自保留类型、版本、标签、权限和同步规则。普通关联继续用 Ref。缺失或不可见的上级不影响下级单独展示。请勿自引或循环挂载。

参考资料（`reference` / `auxiliary` 类型）可以有多份，不计入七类必需文档，不参与自动对齐改写或生成验收依据。将已确认的内容写入正式功能或设计文档后，按该文档所属系统的状态执行同步规则。仅修改上级关系不会改变文档类型。

### 挂在系统组或系统下

组内共用的资料放在 `system_groups/<组名>/docs/`，或在文件头填写 `system_group`。系统专用的资料放在 `systems/<系统名>/docs/`，或填写 `system`。系统专用文档随 ServiceDesc 归组，组级资料只登记一次。目录按系统组可查组级资料与成员系统文档，按系统可查该系统自己的文档。分组和上下级关系都不授予读写权限。

目录可以搜索资料的标题、摘要、标签、路径、类型、归属与正文。上下文索引在提交后更新，支持按关键词或标签召回技巧。组级资料可用 `system_group:<组名>`，系统资料可用 `system:<系统名>`。搜索和打开文档不启动 Skill 或系统同步。

## 校验与修复

直接在 `spec.docValidate.rules` 列出需要执行的结构检查，其他文字要求写在规则正文中。

- `boundary` 明确每份文档的职责。各主题只在所属文档中展开，其他文档引用它。
- `consistency` 核对类型归属及同一事实的取值。冲突列出双方来源。对可唯一定位的同名字段，填写有依据的统一值后，先查看受影响文档的差异。未选择的冲突保留供复核。
- `concise` 去掉独立空占位和重复的无效内容，保留例子、代码和必要的限制。
- `noHistory` 清理专门的修订记录。历史版本由 cored 保存，正文只描述当前有效内容。
- `noVerdicts` 保留生效约束，移除讨论过程、个人意见与审批记录。
- `complete` 为缺少的必需类型补齐正文。以项目已有资料、职责、可执行的检查步骤为依据。缺乏事实时提示补证，不编造环境参数或测试结果。
- `tags` 按系统、文档类型、主题整理标签。关联指向同系统内有唯一落点的文档，阅读页可通过引用跳转。保留人工标签和引用。

结构检查能识别明确的记录章节和同名事实。涉及自然语言含义、跨文档职责调整或业务细节补全时，使用「AI 复核与补全」将当前项目预览交给改文档会话。该操作使用已配置的模型。核对建议和来源后再提交。模型不可用时仍可单独处理规则能确定的修改。

## 版本与提交

预览读取已提交的版本，不改草稿和原文。提交前复核方案版本、文档清单和内容。已有草稿应先在编辑器中处理。按[本批清单](docapply.md#一次允许一批文档)确认一次，全部文件通过预检后按顺序提交。中途冲突时停止并显示已保存的数量。重新检查以最新版本为准，无差异不重复提交。每批重新确认。

## 阅读文档的元数据

在设计文档目录中，点击左侧「标签」可收起标签栏，点击文档列表上方的「标签」可重新展开。浏览器按用户记住展开状态。收起标签栏会保留搜索词、筛选条件和当前页。窄屏使用顶部的标签筛选。列表中的标签按整枚换行，超长名称缩略显示，悬停可查看完整名称。

在正文末尾展开「元数据（Metadata）」，可查看标签、每个标签与本文的相关性，以及文档整体的重要度。标签颜色越深，相关性越强。选择标签可查看同标签的文档。引用（Ref）单独显示明确关联的对象。

相关性取值为 0 到 100。默认值由 `spec.conventions.context.tagRelevanceDefault` 声明，出厂为 100，显式的 0 保持有效。文档头可用 `metadata.tags` 和 `metadata.tagRelevance` 声明，在同名的 `.metadatainfo` 文件中也可为每个标签填写 `relevance`。标签按类型和名称合并，优先采用文档头明确填写的值，缺失时再使用侧车。文档重要度取 `metadata.importance` 或侧车的 `importance`，未设置时显示未标注。

```yaml
metadata:
  tags: [topic:orders, topic:delivery, audience:operator]
  tagRelevance:
    topic:delivery: 60
    audience:operator: 20
  importance: 85
```

## 文档引用与预览

文档页、文档编辑页、对象和内置方案共用「引用（Ref）」。读取当前所选版本的声明，在根、metadata、spec、spec.metadata 和工作流节点上查找 Scheme 声明的字段。单个地址和地址列表都可用。相同目标只展示一次，标出来源字段。Markdown 正文中的显式引用、归属和追踪关系保持原有用途。示例代码、提示词及普通文本中的相似字段不触发结构化引用。

`spec.conventions.context.documentRefFields` 按字段名限制引用目标类型。designRef 指向设计文档，refRules 指向规则或规则文档，refDocs 指向资料文档。文档以 `DesignDoc/<仓库>/<路径>` 定位，对象以 `Kind/<作用域>/<名称>` 定位。没有仓库前缀的 Markdown 路径以当前仓库为准。拒绝越级路径，不向外部地址请求标题。文档提交预检和保存使用相同的字段约束。读取旧文档时，类型不符的引用保留可见提示，不发起请求。

前端根据完整地址读取目标标题。读取前显示文件名，完整地址可查。点击引用在当前页弹窗只读预览，关闭后保留原来的滚动位置、筛选和版本。「查看详情」打开目标详情页。读取失败时保留地址和详情链接。读取遵循现有文档与对象权限，引用只保存地址。

## 保留原引用的组级挂载

已有计划固定了文档路径时，实例可通过 `CORED_DESIGN_GROUP_MOUNTS` 将原目录挂到系统组。例如 `team/systems/old/docs/shared=retail` 将设计仓 team 的该子目录作为 retail 的组级资料。多条映射用换行分隔，嵌套目录取最长匹配，配置在启动时校验。单独声明为其他系统的文档保留其归属。

挂载只改变目录、详情和上下文索引的归属。文档键、版本、正文、父子引用和历史运行保持原样。受限用户须同时具有原系统和目标组的读取权限。新建组级资料可直接使用 `system_groups/<组名>/docs/`。
