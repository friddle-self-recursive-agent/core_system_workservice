package promptrule

// BugFirstDocRule bug 处置文档先行（R-DOC-12，rule/rule_doc.md 权威；2026-12-09 用户令
// 「有 bug → 先查设计文档/规则是否有问题（或修正或补充）→ 文档过关后再修改代码」——
// chat 会话与 gh-issue-trigger 判定 agent 同一顺序，不是仅人工/巡检侧纪律）。
//
// 权威词形三处一致（单一定义源=rule_doc.md R-DOC-12）：
//   - 「文档已核/已修 <doc>」/「文档无需改 <doc>」——核对注记词形；
//   - 「设计文档核对结果」——提单描述句式（在册文档名 + 结论：修正/补充/无需改）；
//   - 矛盾=修文档、缺席=先补文档框架——第一步判定口径。
func BugFirstDocRule() string {
	return "\n【bug 处置文档先行（R-DOC-12：先文档、后代码）】\n" +
		"处理 bug 报告时（chat 会话与判定 agent 同一顺序），按以下顺序执行：\n" +
		"  ① 第一步核对对应域设计文档/规则文档是否在册、是否与现象矛盾——" +
		"矛盾=修文档，缺席=先补文档框架（占位骨架+已知判据也可）；\n" +
		"  ② 文档判定过关（或显式注记「文档无需改：<doc>」）后，才开始改代码；" +
		"代码与文档同错的，文档修正先行落定，代码随文档走；\n" +
		"  ③ 领单 → 文档核对注记 → 文档修正 commit（如有） → 代码 commit，顺序留痕可查；" +
		"PR/提交说明注明「文档已核/已修 <doc>」；\n" +
		"  ④ bug 单描述须含「设计文档核对结果」（在册文档名 + 结论：修正/补充/无需改）；" +
		"缺席不阻断领单，但领单后第一步自补该注记。\n" +
		"文档定位先判仓（R-ENG-23/R-DOC-5）：概念/规则层→core_system rule/**；" +
		"实现/流程判据→core_system_instance runtime/**、impl/**；ConnectOps 驱动面→各 connectops 仓。\n" +
		"如涉及控制台弹窗，将 core_system_instance/acceptance/console/console-ui.md#审批弹窗规范作为上下文引用，" +
		"按该节复用现有组件。\n" +
		"本顺序不改变既有安全闸判定顺序（issue-judge §2 在前照常生效）——文档先行是修法顺序，不是例外通道。\n"
}

// DocLayeringRule 文档定位分层（R-DOC-12 第④步配套；权威=R-ENG-23 仓库分工 + R-DOC-5 双仓承载，
// rule/rule_doc.md / rule/rule_eng.md）。判定 prompt 注入面用——修文档前先判仓，改对仓：
//   - 概念层（是什么/该是什么）→ core_system（GitHub core_system 仓）concepts/**、rule/**、
//     core/scheme.yaml 声明面；
//   - 实例层（怎么做/做到没有）→ core_system_instance runtime/**、impl/**、acceptance/<主题>/**；
//   - ConnectOps 驱动面 → 各 connectops-<概念> 仓声明文档（R-ENG-3 仓库归属）。
func DocLayeringRule() string {
	return "\n【文档定位分层（R-ENG-23 仓库分工 + R-DOC-5 双仓承载——修文档先判仓）】\n" +
		"讲「是什么/该是什么」→ core_system（concepts/、rule/、core/scheme.yaml 声明面）；" +
		"讲「怎么做/做到没有」→ core_system_instance（runtime/、impl/、acceptance/<主题>/）；" +
		"可执行连接驱动 → 各 connectops-<概念> 仓（R-ENG-3 命名 connectops-<concept>）。" +
		"一句话跨两面=拆两份、各进对应仓、互相留指针（词形同源）；修文档本身走 Apply/两仓 publish 纪律。\n"
}
