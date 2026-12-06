// verifyoutput.go —— spec.runtime.verify 验收/审计输出声明段（issue #274）。
//
// 用户裁决（2026-12-05）：verify 报告的输出此前是**文档面事实**（page-audit/triage
// 固定落 VerifyReport/global/verify-report-run<N> + WorkflowPlan/plan-run<N>，docs DB），
// 「何时写/写什么形状/落到哪类面」散在代码里改不了。本文件把输出**声明**迁 scheme：
//
//	verify:
//	  report:
//	    write: true                        # false=page-audit/run 只产出不落库（产物 YAML 仍在回执）
//	    name: "verify-report-run{run}"     # 幂等命名词形（{run} 展开为 run 号）
//	    template: "VerifyReport/global/builtin-verify-report"   # 形状模板引用
//	  plan:
//	    write: true                        # false=triage 只出 decision 不落 WorkflowPlan
//	    name: "plan-run{run}"
//	  verdicts: [ok, fail, evidence_missing, design_missing]    # 结论词表（闭合——triage 按此归类，未知词=证据缺失不计合规）
//
// 纪律（对齐 #270 迁移模式）：
//   - 缺省=现行为面同值零翻转（write=true、词形/词表与 pageaudit 包内常量同源）。
//   - 取值优先级单点：节点 params 显式 > scheme 声明 > 包内缺省（params 是节点级显式
//     声明，全局 scheme 声明不覆盖显式——本函数是唯一解析函数，pageaudit 只收解析产物）。
//   - 热刷新：run/triage 每次执行现读——sch.Replace 后下一次审计即生效零重启。
//   - 文档面降为产物非声明：VerifyReport/WorkflowPlan 对象继续落库留痕（投影），但
//     「写不写、叫什么、什么形状」由本段说了算——改声明免改代码（R-ENG-4）。
//
// 无 env 兜底：verify 输出此前没有 env 词形（文档面事实直达），声明面即第一声明形态。
package scheme

import (
	"fmt"
	"strings"
)

// VerifyOutputConfig verify 输出生效声明（scheme 声明 > 包内缺省；无 env 词形）。
type VerifyOutputConfig struct {
	// ReportWrite page-audit/run 是否落 VerifyReport 对象（缺省 true=留痕投影照旧；
	// false=只产出不落库——产物 YAML 仍随节点回执可见）。
	ReportWrite bool
	// ReportNameWord VerifyReport 幂等命名词形（缺省 "verify-report-run{run}"；{run} 占位）。
	ReportNameWord string
	// ReportTemplate VerifyReport 形状模板引用（缺省 builtin-verify-report；空串=不写 template 字段）。
	ReportTemplate string
	// PlanWrite triage 是否落 WorkflowPlan 对象（缺省 true；false=只回 decision 词）。
	PlanWrite bool
	// PlanNameWord WorkflowPlan 幂等命名词形（缺省 "plan-run{run}"）。
	PlanNameWord string
	// Verdicts 结论词表（闭合声明；空=缺省词表。triage 按词表归类，表外词=证据缺失口径）。
	Verdicts []string
}

// DefaultVerdicts 结论词表缺省（与 scheme.yaml VerifyReport DocType spec.pages[].verdict
// 词表同源——词表改这里必须同步改 DocType，否则 apply 闸先拒）。
func DefaultVerdicts() []string {
	return []string{"ok", "fail", "evidence_missing", "design_missing"}
}

// VerifyOutputDefaults scheme 缺省（缺键=本值不发明——与现行为面同值零翻转）。
func VerifyOutputDefaults() VerifyOutputConfig {
	return VerifyOutputConfig{
		ReportWrite:    true,
		ReportNameWord: "verify-report-run{run}",
		ReportTemplate: "VerifyReport/global/builtin-verify-report",
		PlanWrite:      true,
		PlanNameWord:   "plan-run{run}",
		Verdicts:       DefaultVerdicts(),
	}
}

// VerifyOutput 从 spec.runtime.verify 热读输出声明（nil scheme=纯缺省——现行为面）。
func (s *Scheme) VerifyOutput() VerifyOutputConfig {
	c := VerifyOutputDefaults()
	if s == nil || s.Spec.Runtime == nil {
		return c
	}
	v, _ := s.Spec.Runtime["verify"].(map[string]any)
	if m, ok := v["report"].(map[string]any); ok {
		if b, ok := m["write"].(bool); ok {
			c.ReportWrite = b
		}
		if w := verifyWord(m["name"]); w != "" {
			c.ReportNameWord = w
		}
		if w, ok := m["template"].(string); ok {
			c.ReportTemplate = strings.TrimSpace(w) // 显式空串=声明不写 template 字段
		}
	}
	if m, ok := v["plan"].(map[string]any); ok {
		if b, ok := m["write"].(bool); ok {
			c.PlanWrite = b
		}
		if w := verifyWord(m["name"]); w != "" {
			c.PlanNameWord = w
		}
	}
	if list, ok := v["verdicts"].([]any); ok && len(list) > 0 {
		var words []string
		for _, it := range list {
			if w := verifyWord(it); w != "" {
				words = append(words, w)
			}
		}
		if len(words) > 0 {
			c.Verdicts = words
		}
	}
	return c
}

// verifyWord 词形归一（非空串 TrimSpace；空=未声明）。
func verifyWord(v any) string {
	s, ok := v.(string)
	if !ok {
		return ""
	}
	return strings.TrimSpace(s)
}

// ExpandReportName 命名词形展开（{run} → run 号；无 run 号=词形原样+回退后缀由调用方定）。
func (c VerifyOutputConfig) ExpandReportName(run int64) string {
	return verifyExpandName(c.ReportNameWord, run, "verify-report")
}

// ExpandPlanName WorkflowPlan 命名词形展开。
func (c VerifyOutputConfig) ExpandPlanName(run int64) string {
	return verifyExpandName(c.PlanNameWord, run, "plan")
}

func verifyExpandName(word string, run int64, prefix string) string {
	if run > 0 {
		return strings.ReplaceAll(word, "{run}", fmt.Sprint(run))
	}
	// 无 run 号：去掉占位段（"verify-report-run{run}" → "verify-report"），保幂等词根。
	return strings.TrimSuffix(strings.ReplaceAll(word, "-run{run}", ""), "{run}")
}

// VerdictKnown 结论词是否在声明词表内（词表闭合——表外词调用方按证据缺失口径归类）。
func (c VerifyOutputConfig) VerdictKnown(verdict string) bool {
	for _, v := range c.Verdicts {
		if v == verdict {
			return true
		}
	}
	return false
}
