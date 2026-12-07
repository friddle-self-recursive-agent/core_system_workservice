// functional.go —— #328 功能性审计声明面词形与执行面对齐：
//   - auditKind: visual | functional | both（缺省 both，既有视觉审计零回归）
//   - navSequence: []{route, expectState, expectActions} → FlowSpec
//   - stateProbe: []string（控制注入 metrics 的引擎侧状态键：suspendWhy/grantEvents/pendingApprovals/nodeReached 等）
//   - 规则与检查单按 auditKind 精确分流（R-UX-15/16/17 判据权威=core_design/rule/rule_ux.md）
package pageaudit

import (
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	AuditKindVisual     = "visual"
	AuditKindFunctional = "functional"
	AuditKindBoth       = "both"
)

// NavStep 功能审计动线单步声明（#328 navSequence 的词形，与 FlowStep 对齐）。
type NavStep struct {
	Route         string `json:"route" yaml:"route"`
	ExpectState   string `json:"expectState,omitempty" yaml:"expectState,omitempty"`
	ExpectActions string `json:"expectActions,omitempty" yaml:"expectActions,omitempty"`
}

// normalizeAuditKind 归一 auditKind 词形（缺省/非法值一律 both，保住既有视觉审计零回归）。
func normalizeAuditKind(k string) string {
	switch strings.ToLower(strings.TrimSpace(k)) {
	case AuditKindVisual:
		return AuditKindVisual
	case AuditKindFunctional:
		return AuditKindFunctional
	default:
		return AuditKindBoth
	}
}

// navSequenceToFlows 把 #328 声明面的 navSequence 映射为执行面 FlowSpec。
// 已显式声明 Flows 时保留显式值（声明优先），仅在其缺席时按 navSequence 生成。
func navSequenceToFlows(in Input) []FlowSpec {
	if len(in.Flows) > 0 || len(in.NavSequence) == 0 {
		return in.Flows
	}
	steps := make([]FlowStep, 0, len(in.NavSequence))
	for _, s := range in.NavSequence {
		route := strings.TrimSpace(s.Route)
		if route == "" {
			continue
		}
		expect := strings.TrimSpace(s.ExpectState)
		if actions := strings.TrimSpace(s.ExpectActions); actions != "" {
			if expect != "" {
				expect += "；"
			}
			expect += "应有动作：" + actions
		}
		steps = append(steps, FlowStep{Route: route, Expect: expect})
	}
	if len(steps) == 0 {
		return in.Flows
	}
	return []FlowSpec{{Name: "nav-sequence-functional", Title: "功能审计动线（navSequence）", Steps: steps}}
}

// ChecklistForKind 按 auditKind 选择检查单子集；调用方显式传 custom 时原样透传。
func ChecklistForKind(auditKind string, custom []string) []string {
	if len(custom) > 0 {
		return custom
	}
	kind := normalizeAuditKind(auditKind)
	if kind == AuditKindBoth {
		return Checklist
	}
	out := make([]string, 0, len(Checklist))
	for _, item := range Checklist {
		isFunc := strings.HasPrefix(item, "R-UX-15") ||
			strings.HasPrefix(item, "R-UX-16") ||
			strings.HasPrefix(item, "R-UX-17")
		if kind == AuditKindFunctional && isFunc {
			out = append(out, item)
		} else if kind == AuditKindVisual && !isFunc {
			out = append(out, item)
		}
	}
	if len(out) == 0 {
		return Checklist
	}
	return out
}

func isFunctionalOnlyFinding(f JudgeFinding) bool {
	return f.Dimension == "state-consistency" ||
		f.Dimension == "action-reachability" ||
		strings.Contains(f.DesignRef, "R-UX-15") ||
		strings.Contains(f.DesignRef, "R-UX-16") ||
		strings.Contains(f.DesignRef, "R-UX-17")
}

func isVisualOnlyFinding(f JudgeFinding) bool {
	return f.Dimension == "overflow" || f.Dimension == "clip" || f.Dimension == "density"
}

// RuleFindingsForKind 按 auditKind 过滤确定性规则判定结果。
// auditKind=both 返回全量（与 RuleFindings 完全等价）；visual 跳过功能专属判据；
// functional 聚焦 R-UX-15/16/17 及页面不可用/运行时错误。
func RuleFindingsForKind(m Metrics, auditKind string) []JudgeFinding {
	all := RuleFindings(m)
	kind := normalizeAuditKind(auditKind)
	if kind == AuditKindBoth {
		return all
	}
	out := make([]JudgeFinding, 0, len(all))
	for _, f := range all {
		if kind == AuditKindVisual && isFunctionalOnlyFinding(f) {
			continue
		}
		if kind == AuditKindFunctional && isVisualOnlyFinding(f) {
			continue
		}
		out = append(out, f)
	}
	return out
}

// FlowRuleFindingsForKind 按 auditKind 过滤流程级确定性规则判定结果。
func FlowRuleFindingsForKind(flow FlowSpec, steps []FlowStepEvidence, auditKind string) []JudgeFinding {
	all := FlowRuleFindings(flow, steps)
	kind := normalizeAuditKind(auditKind)
	if kind == AuditKindBoth {
		return all
	}
	out := make([]JudgeFinding, 0, len(all))
	for _, f := range all {
		if kind == AuditKindVisual && isFunctionalOnlyFinding(f) {
			continue
		}
		if kind == AuditKindFunctional && isVisualOnlyFinding(f) {
			continue
		}
		out = append(out, f)
	}
	return out
}

// ToPromptMapWithProbes 按 stateProbe 声明投影服务端引擎状态；probes 为空时返回全量（与 #327 兼容）。
// 键名支持：suspendWhy / grantEvents(releaseEvents) / pendingApprovals / nodeReached(reachedNodes) / issueConsumed。
func (s *ServerState) ToPromptMapWithProbes(probes []string) map[string]any {
	if s == nil {
		return nil
	}
	full := s.ToPromptMap()
	if len(probes) == 0 {
		return full
	}
	out := map[string]any{}
	// 始终保留对象定位上下文锚（run/workflow/phase/status），使单键探测结果可归属到具体 run。
	for _, anchor := range []string{"run", "workflow", "phase", "status"} {
		if v, ok := full[anchor]; ok {
			out[anchor] = v
		}
	}
	for _, raw := range probes {
		switch strings.ToLower(strings.TrimSpace(raw)) {
		case "suspendwhy":
			out["挂起因由"] = full["挂起因由"]
		case "grantevents", "releaseevents":
			out["已发生放行事件"] = full["已发生放行事件"]
		case "pendingapprovals":
			out["待审批项数"] = full["待审批项数"]
		case "nodereached", "reachednodes":
			out["节点到达数"] = full["节点到达数"]
		case "issueconsumed":
			if v, ok := full["议题消费状态"]; ok {
				out["议题消费状态"] = v
			}
		}
	}
	return out
}

// metricsJSONForProbe 指标 → 提示词输入，按 stateProbe 过滤服务端引擎状态键（probes 空=全量注入）。
func metricsJSONForProbe(m Metrics, probes []string) string {
	if len(probes) == 0 {
		return metricsJSON(m)
	}
	data := map[string]any{}
	if m.TextLen < 0 {
		if m.Server == nil {
			return "（指标采集失败——只按截图判）"
		}
		data["浏览器指标"] = "采集失败（仅按截图与服务端状态判）"
	} else {
		data["视口"] = fmt.Sprintf("%dx%d", m.VW, m.VH)
		data["文档尺寸"] = fmt.Sprintf("%dx%d", m.DocW, m.DocH)
		data["可见文本字符"] = m.TextLen
		data["DOM节点"] = m.Nodes
		data["横向溢出元素"] = m.OverflowX
		data["被裁切文本"] = m.Clipped
		data["小于10px文本"] = m.TinyText
		data["运行时报错"] = m.Errors
		data["UI展示挂起态"] = m.UISuspended
		if m.UIStatusLabel != "" {
			data["UI状态标签"] = m.UIStatusLabel
		}
		data["页面含审批入口"] = m.HasApprovalEntry
		data["可见空态区块数"] = m.EmptyBlocks
		if m.EmptyBlocks > 0 {
			data["空态视口占比"] = fmt.Sprintf("%.1f%%", m.EmptyAreaRatio*100)
		}
	}
	if m.Server != nil {
		data["服务端引擎状态"] = m.Server.ToPromptMapWithProbes(probes)
	}
	buf, _ := yaml.Marshal(data)
	return string(buf)
}
