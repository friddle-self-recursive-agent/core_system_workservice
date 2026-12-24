package main

import (
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/tracebasis"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// trace_declare.go —— #189 空态可派生设计锚投影面装配（读侧；零写路径零旁路）。
//
// /v1/trace/{kind}/{scope}/{name} 三族全空时 Declared 带「据可查的声明锚」清单
// （tracebasis 单点真相——builtin workflow 权威章 / VLM 检查单词表），前端据此画
// 「未声明设计关联——[去声明]」一键预填空态，不再是 0 条假空。不在册名=零投影
// （据可查红线：不编造设计关联）。

// traceDeclareSink contextidx.DeclareSink 装配适配（tracebasis 基线投影——词表全仓唯一定义点）。
type traceDeclareSink struct{}

func (traceDeclareSink) DeclaredTraceAnchors(kind, scope, name string) []string {
	switch kind {
	case schemelib.KindWorkflow:
		d := tracebasis.BuiltinWorkflowDeclared(name)
		if d.Empty() {
			return nil
		}
		out := make([]string, 0, len(d.Verifies)+len(d.Implements))
		for _, r := range d.Verifies {
			out = append(out, traceAnchorLine("verifies", r))
		}
		for _, r := range d.Implements {
			out = append(out, traceAnchorLine("implements", r))
		}
		return out
	case schemelib.KindDoc:
		// VLM 验收报告入库形态（tracebasis.VerifyDocKey 同源键）——声明锚=检查单词表
		// （issueRef 需 run 域回查，读侧不跨域即兴；锚=词表档位，预填后由入库面补 issue 锚）。
		if scope == tracebasis.VerifyDocScope && strings.HasPrefix(name, tracebasis.VerifyDocName) {
			return []string{"verifies: " + tracebasis.ChecklistRef +
				" (sections=[" + strings.Join(tracebasis.VLMChecklistSections, ", ") + "]——VLM 检查单锚；原 issue 锚待 run 域回查补填)"}
		}
	}
	return nil
}

// traceAnchorLine 一条锚的可读行（预填形态：trace.<族>: doc@rev [sections]）。
func traceAnchorLine(word string, r tracebasis.TraceRefDecl) string {
	b := word + ": " + r.Doc
	if r.Rev != "" {
		b += "@" + r.Rev
	}
	if len(r.Sections) > 0 {
		b += " [" + strings.Join(r.Sections, ", ") + "]"
	}
	return b
}

// traceDeclaredYAML 单对象声明预填形态（一键预填数据源——tracebasis.TraceDeclYAML 同一
// 渲染单点，零第二实现漂移）；零声明=空串。
func traceDeclaredYAML(kind, scope, name string) string {
	_ = scope
	d := tracebasis.Declared{}
	switch kind {
	case schemelib.KindWorkflow:
		d = tracebasis.BuiltinWorkflowDeclared(name)
	}
	if d.Empty() {
		return "" // 零声明=空串
	}
	return tracebasis.TraceDeclYAML(d)
}
