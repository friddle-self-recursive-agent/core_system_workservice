// surfaceverify.go —— issue #197：verify 相位「面判别 → VLM 分支」引擎侧落点（接 #193
// surface 投影）。run 投影 surface=ui（或 ui/mixed）时，verify 相位改走 VLM 视觉验收分支
// （executor=dsh，workflow ref=verify-vlm-frontend，检查单=rule/rule_ux.md R-UX-3/4/11/12
// + 本次 issue 验收条款）；engine/docs 类走既有代码验收通路（零翻转）。
//
// 判定依据可追溯（#189 trace 写回通路）：VLM 验收报告的 metadata.trace 声明
// verifies=<原 issue> + 检查单 ref=rule/rule_ux.md@rv——逐条判定与检查单同源可审计。
// VLM fail 走既有 retry-develop 判断边（EdgeRetryDevelop / spec.verification.onFail），
// 不新增执行面；本文件只做纯投影/纯判定（无 IO），装配面读投影随载荷走。
package workflow

import (
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// 面判别形态（#193 DeriveTags 归一：ui 优先，其次 docs，缺省 engine）。
const (
	SurfaceUI     = "ui"
	SurfaceDocs   = "docs"
	SurfaceEngine = "engine"
)

// VLM 分支声明形态（verify-vlm-frontend 模具实例）。
const (
	VLMWorkflowRef  = "verify-vlm-frontend"
	VLMExecutor     = "dsh"
	VLMChecklistRef = "rule/rule_ux.md"
)

// VLMChecklistIDs VLM 逐条判定的固定检查条款（rule_ux.md R-UX-1..12 中验收相关四条；
// 本次 issue 验收条款由调用方经 AcceptanceTrace.Checklist 追加——逐条结论可审计）。
var VLMChecklistIDs = []string{"R-UX-3", "R-UX-4", "R-UX-11", "R-UX-12"}

// SurfaceOf 文本 → 面（#193 DeriveTags 形态：ui 命中优先，其次 docs，缺省 engine）。
// 空文本=engine（诚实缺省，不把判不了的 UI 谎称 engine 放行——由调用方带 issue 原文）。
func SurfaceOf(text string) string {
	tags := contextidx.DeriveTags(text)
	for _, t := range tags {
		switch t {
		case SurfaceUI:
			return SurfaceUI // ui/mixed 同归 ui 分支
		case SurfaceDocs:
			return SurfaceDocs
		}
	}
	return SurfaceEngine
}

// VerifyBranch 面判别后的 verify 分支投影（随 run/briefing 前进，装配面据此路由）。
// Kind=vlm 时 Executor/WorkflowRef/ChecklistRef/Checklist 恒在场；Kind=code 时全空=零翻转
type VerifyBranch struct {
	Surface      string   `json:"surface" yaml:"surface"`
	Kind         string   `json:"kind" yaml:"kind"` // vlm|code
	Executor     string   `json:"executor,omitempty" yaml:"executor,omitempty"`
	WorkflowRef  string   `json:"workflowRef,omitempty" yaml:"workflowRef,omitempty"`
	ChecklistRef string   `json:"checklistRef,omitempty" yaml:"checklistRef,omitempty"`
	Checklist    []string `json:"checklist,omitempty" yaml:"checklist,omitempty"`
	OnFail       string   `json:"onFail" yaml:"onFail"` // retry-develop（VLM fail 走既有回路）
}

// SelectVerifyBranch 面 → verify 分支（纯判定）。surface=ui（含 ui/mixed）→ VLM 分支；
// engine/docs/未知→code 分支（零翻转）。issueRef=验收条款追加锚（原 issue 形态，空=只固定四条）。
func SelectVerifyBranch(surface, issueRef string) VerifyBranch {
	if surface != SurfaceUI {
		return VerifyBranch{Surface: orDefault(surface, SurfaceEngine), Kind: "code", OnFail: EdgeRetryDevelop}
	}
	checklist := append([]string{}, VLMChecklistIDs...)
	if s := strings.TrimSpace(issueRef); s != "" {
		checklist = append(checklist, s+" 验收条款")
	}
	return VerifyBranch{
		Surface:      SurfaceUI,
		Kind:         "vlm",
		Executor:     VLMExecutor,
		WorkflowRef:  VLMWorkflowRef,
		ChecklistRef: VLMChecklistRef,
		Checklist:    checklist,
		OnFail:       EdgeRetryDevelop,
	}
}

// AcceptanceTrace VLM 验收报告 metadata.trace 投影（#189 trace 写回通路）。
// Verifies=原 issue（Repository/<repo>#<n>），ChecklistRef=检查单 ref，Rev=rule_ux.md rv，
// Checklist/Sections=逐条检查的 R-UX 条款与结论锚（可审计）。
type AcceptanceTrace struct {
	Verifies     []string `json:"verifies" yaml:"verifies"`
	ChecklistRef string   `json:"checklistRef" yaml:"checklistRef"`
	Rev          string   `json:"rev,omitempty" yaml:"rev,omitempty"`
	Sections     []string `json:"sections,omitempty" yaml:"sections,omitempty"`
}

// AcceptanceTraceFor 由分支与 issue 锚构造验收报告 trace。非 VLM 分支=空（不伪造 trace）。
func AcceptanceTraceFor(b VerifyBranch, issueRef, rev string) AcceptanceTrace {
	if b.Kind != "vlm" {
		return AcceptanceTrace{}
	}
	t := AcceptanceTrace{
		ChecklistRef: b.ChecklistRef,
		Rev:          strings.TrimSpace(rev),
		Sections:     append([]string{}, b.Checklist...),
	}
	if s := strings.TrimSpace(issueRef); s != "" {
		t.Verifies = []string{s}
	}
	return t
}

// YAML 渲染 metadata.trace 片段（验收报告 frontmatter 直接嵌入；verifies + checklist ref@rv）。
func (t AcceptanceTrace) YAML() string {
	b, _ := yaml.Marshal(map[string]any{"trace": map[string]any{
		"verifies": t.Verifies,
		"checklist": map[string]any{
			"ref":      t.ChecklistRef,
			"rev":      t.Rev,
			"sections": t.Sections,
		},
	}})
	return string(b)
}

func orDefault(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}

// ServiceNodeOf 相位 → service 执行单元节点（纯查投影；unit=service 才命中——verify 相位
// 面判别的 op 锚读源，#197）。同相位多节点时首者胜（确定性，opsNodeOf 同口径）。
func ServiceNodeOf(nodes []NodeView, phase string) (NodeView, bool) {
	for _, n := range nodes {
		if n.Phase == phase && n.Unit == schemelib.NodeUnitService {
			return n, true
		}
	}
	return NodeView{}, false
}
