// output.go —— verify 输出声明投影（issue #274：spec.runtime.verify 段的解析产物）。
//
// 本包不 import scheme（依赖方向：cored 装配层把 scheme.VerifyOutput() 解析成本结构
// 注入 Deps）——pageaudit 只认声明产物，不认声明来源。nil Deps.Out=包内缺省（现行为
// 面零翻转）；字段零值=该面未声明回退缺省词形，用 HasWord 区分「显式声明」与「未声明」。
package pageaudit

import (
	"fmt"
	"strings"
)

// OutputDecls verify 报告输出声明（scheme.VerifyOutput 解析产物；见 scheme/verifyoutput.go）。
type OutputDecls struct {
	// ReportWrite page-audit/run 是否落 VerifyReport 对象（false=只产出不落库）。
	// 零值 false 语义陷阱：声明确省=true，故此处用 *bool 承载「未声明=缺省 true」。
	ReportWrite *bool
	// ReportName 声明的 VerifyReport 名（已展开 {run}；空=未声明，用 in.ReportName > 包内缺省词形）。
	ReportName string
	// ReportTemplate 声明的形状模板引用（HasTemplate=true 才生效——显式空串=不写 template 字段）。
	ReportTemplate string
	HasTemplate    bool
	// PlanWrite triage 是否落 WorkflowPlan 对象（同 ReportWrite 的 *bool 语义）。
	PlanWrite *bool
	// PlanName 声明的 WorkflowPlan 名（已展开；空=未声明回退缺省词形）。
	PlanName string
	// Verdicts 结论词表（闭合；nil=包内缺省词表）。
	Verdicts []string
}

// ReportWriteFace 是否落 VerifyReport 对象（nil 接收者=缺省 true）。
func (o *OutputDecls) ReportWriteFace() bool {
	if o == nil || o.ReportWrite == nil {
		return true
	}
	return *o.ReportWrite
}

// PlanWriteFace 是否落 WorkflowPlan 对象（nil 接收者=缺省 true）。
func (o *OutputDecls) PlanWriteFace() bool {
	if o == nil || o.PlanWrite == nil {
		return true
	}
	return *o.PlanWrite
}

// ReportNameOr 报告名解析：params 显式 > scheme 声明 > 缺省词形（单点优先级）。nil 接收者=缺省。
func (o *OutputDecls) ReportNameOr(explicit string, run int64) string {
	if n := strings.TrimSpace(explicit); n != "" {
		return n
	}
	if o != nil && o.ReportName != "" {
		return o.ReportName
	}
	if run > 0 {
		return fmt.Sprintf("verify-report-run%d", run)
	}
	return "verify-report"
}

// PlanNameOr 计划名解析：params 显式 > scheme 声明 > 缺省词形。nil 接收者=缺省。
func (o *OutputDecls) PlanNameOr(explicit string, run int64, reportName string) string {
	if n := strings.TrimSpace(explicit); n != "" {
		return n
	}
	if o != nil && o.PlanName != "" {
		return o.PlanName
	}
	if run > 0 {
		return fmt.Sprintf("plan-run%d", run)
	}
	return "plan-" + reportName
}

// VerdictKnown 结论词是否在声明词表内（nil=缺省词表）。
func (o *OutputDecls) VerdictKnown(verdict string) bool {
	words := DefaultVerdictWords
	if o != nil && o.Verdicts != nil {
		words = o.Verdicts
	}
	for _, v := range words {
		if v == verdict {
			return true
		}
	}
	return false
}

// DefaultVerdictWords 结论词表包内缺省（与 scheme.DefaultVerdicts / scheme.yaml
// VerifyReport DocType verdict 词表同源——三处一词表，改词表先改 scheme.yaml DocType）。
var DefaultVerdictWords = []string{"ok", "fail", "evidence_missing", "design_missing"}
