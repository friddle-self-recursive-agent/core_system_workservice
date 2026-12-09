// criteria.go —— 文档更新审批六判据（R-ENG-10）判决面接线（2026-11-29 用户裁决 / workservice #46）。
//
// 权威源=core_design/rule/rule_eng.md 的 R-ENG-10 条目；本文件只持有判据名与判定词形，
// 判决文档引用规则名、不复制六判据全文——防双源漂移（R-ENG-10 用法条）。
// agent 自批判决与人审挂起判决共用同一张逐项判定表（"agent 自批与人工批同表"）。
package approvaldiff

import "strings"

// criteriaRuleRef 判据权威源引用词（判决文档只写此名，不复制六判据释义全文）。
const criteriaRuleRef = "R-ENG-10 实现对账六判据（rule_eng）"

// sixCriteriaKeys 六判据名（键；权威释义见 criteriaRuleRef，本处只列名）。
var sixCriteriaKeys = []string{"完善", "解耦", "可自动化运行", "可用", "可扩展", "以人为本"}

// 判定词形（闭合集；判决文档逐项给词——关联规则 23 DocumentDiff 留痕）。
const (
	critMet     = "满足"
	critUnmet   = "不满足"
	critUnknown = "不确定"
	critPending = "人审待判" // 人审挂起生成时点未判——诚实占位，不冒充判定
)

// criteriaPrompt 判决 prompt 的六判据片段（只列判据名+规则引用，释义以 rule_eng 为权威源；
// 输出载体由调用方指定——自批走 JSON criteria 对象，人审走正文「判据 | 判定」行）。
func criteriaPrompt() string {
	return "按 " + criteriaRuleRef + " 六判据逐项判定：" +
		strings.Join(sixCriteriaKeys, "/") +
		"（仅判据名；权威释义见该规则，本处不复制全文）。逐项给判定词形：" +
		critMet + "|" + critUnmet + "|" + critUnknown + "。"
}

// criteriaTable 六判据逐项判定表（嵌在 DocumentDiff 的 verdict: | 块内——现读视图直接可见）。
// 缺席键填 critUnknown（诚实缺席，不冒充判定）；agent 自批/人审挂起共用同表。
func criteriaTable(m map[string]string) string {
	var b strings.Builder
	b.WriteString("六判据逐项判定（判据权威源=" + criteriaRuleRef + "；引用规则名不复制全文）：\n")
	for _, k := range sixCriteriaKeys {
		b.WriteString("  " + k + " | " + normalizeCritVerdict(m[k]) + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// pendingCriteria 人审挂起生成时点的六判据占位（未判不冒充——真实判定由人给出）。
func pendingCriteria() map[string]string {
	m := make(map[string]string, len(sixCriteriaKeys))
	for _, k := range sixCriteriaKeys {
		m[k] = critPending
	}
	return m
}

func normalizeCritVerdict(s string) string {
	switch strings.TrimSpace(s) {
	case critMet, "通过", "yes", "true":
		return critMet
	case critUnmet, "不通过", "no", "false":
		return critUnmet
	case critPending:
		return critPending
	case critUnknown:
		return critUnknown
	default:
		return critUnknown
	}
}

// normalizeCritKey 判据键归一（rule_eng 全称「界面设计以人为本」与简称「以人为本」同义）。
func normalizeCritKey(s string) string {
	s = strings.TrimSpace(s)
	if s == "界面设计以人为本" {
		return "以人为本"
	}
	return s
}

func isCritKey(s string) bool {
	k := normalizeCritKey(s)
	for _, name := range sixCriteriaKeys {
		if k == name {
			return true
		}
	}
	return false
}

// normalizeCritMap 归一化 JSON criteria 对象（只收六判据键；非法词形落 critUnknown 失败收敛）。
func normalizeCritMap(m map[string]string) map[string]string {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]string, len(sixCriteriaKeys))
	for k, v := range m {
		if !isCritKey(k) {
			continue
		}
		out[normalizeCritKey(k)] = normalizeCritVerdict(v)
	}
	return out
}

// parseCritRows 从文本行抽判定词形（「判据 | 判定」行——判决文档幂等回读与人审判决文本解析共用）。
// 只认六判据名 + 闭合词形；散文/噪声行跳过，不编造。
func parseCritRows(text string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(text, "\n") {
		p := strings.SplitN(strings.TrimSpace(line), "|", 2)
		if len(p) != 2 || !isCritKey(p[0]) {
			continue
		}
		raw := strings.TrimSpace(p[1])
		v := normalizeCritVerdict(raw)
		if v == critUnknown && raw != critUnknown {
			continue // 非闭合词形行=噪声，不冒充判定
		}
		out[normalizeCritKey(p[0])] = v
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// stripCritRows 从判决正文剔除「判据 | 判定」行——逐项判定统一由 criteriaTable 呈现，
// 正文不再重复（人审 LLM 按 prompt 可能自带逐项行）。
func stripCritRows(text string) string {
	var b strings.Builder
	for _, line := range strings.Split(text, "\n") {
		p := strings.SplitN(strings.TrimSpace(line), "|", 2)
		if len(p) == 2 && isCritKey(p[0]) {
			continue
		}
		b.WriteString(line)
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n")
}
