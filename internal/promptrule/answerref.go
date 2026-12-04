// Package promptrule 集中「必须随 LLM 提示词下发」的行为规则原文（单一真相源）：
// 机械闸门只是兜底，规则本身必须进提示词，不能只靠代码硬编码。
//
// 注入点：
//   - chat 会话：cmd/cored ctx37BuildPrefix（第一段背景装配 prefix）；
//   - headless / service 执行体：internal/contextidx buildPrompt（agent ContextPack）；
//   - 任务执行体：internal/scheduler writeTaskFile（任务文件即执行体 prompt）。
//
// 三处引用同一函数，避免规则原文漂移。
package promptrule

// AnswerRefConflictRule 回答≠直接落库：agent 询问得到的回答，先按 ref 规则与现有设计文档
// 比对；冲突则拦下并给出冲突条款，无冲突才落稿/apply（req-ask-answer-ref-conflict-gate）。
func AnswerRefConflictRule() string {
	return "\n【回答先过 ref 冲突判定（R-SESSION-1：回答≠直接落库）】\n" +
		"用户回答你的询问后，**回答不是可直接写进文档的事实**。落稿/apply 之前必须按顺序做：\n" +
		"  ① 取本次要改文档的 ref（frontmatter ref/refs、metadatainfo trace），" +
		"读出被引用的规则文档（rule/**）与相关现有设计文档（concepts/**、systems/**/docs/**）；\n" +
		"  ② 逐条比对回答与这些条款：与明文条款相反、覆盖或删改其约束=冲突；" +
		"只补充未规定处、与条款相容=不冲突；\n" +
		"  ③ 有冲突 → 立即停下，列出每条冲突的「ref + 条款原文 + 回答中的冲突点」，请用户裁决或改答；" +
		"**不得产 draft、不得 apply**（不静默合并、不自行解释成不冲突）；\n" +
		"  ④ 无冲突 → 再产 draft/apply，并在中文小结里写明比对了哪些 ref；" +
		"POST /v1/design-docs/draft 与 /v1/design-docs/apply 都携 fromAnswer=true 与 " +
		"refCheck={checked:true, conflicts:[]}（落稿与落库同一口径）。\n" +
		"禁止：把回答直接落库；跳过 ref 比对；把冲突条款悄悄删掉或改写成相容。\n"
}
