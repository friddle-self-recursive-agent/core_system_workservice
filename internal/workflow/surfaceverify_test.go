// surfaceverify_test.go —— issue #197 验收机械锚：
//   - UI 类 issue → VLM 分支（executor=dsh / workflow ref=verify-vlm-frontend / 检查单=rule_ux.md）
//   - engine 类 issue → code 分支（零翻转，不冒充 VLM）
//   - VLM fail 出路=retry-develop（既有判断边词形）
//   - 验收报告 trace 逐条列 R-UX 条款 + verifies=<原 issue>（可审计）
package workflow

import (
	"strings"
	"testing"
)

func TestSurfaceOfDiscriminates(t *testing.T) {
	cases := []struct {
		text string
		want string
	}{
		{"[engine] gh-issue-trigger verify 加面判别 VLM 分支", SurfaceEngine},
		{"[ui] 登录页面布局返工，padding 丑，按钮对齐", SurfaceUI},
		{"修复按钮 tab 样式与截图视觉回归", SurfaceUI},
		{"更新 rule 文档描述与 markdown 概念", SurfaceDocs},
		{"", SurfaceEngine},
	}
	for _, c := range cases {
		if got := SurfaceOf(c.text); got != c.want {
			t.Errorf("SurfaceOf(%q)=%s, want %s", c.text, got, c.want)
		}
	}
}

func TestSelectVerifyBranchUIGoesVLM(t *testing.T) {
	b := SelectVerifyBranch(SurfaceUI, "Repository/global/core_system_workservice#197")
	if b.Kind != "vlm" {
		t.Fatalf("UI 应走 VLM 分支，得 %+v", b)
	}
	if b.Executor != "dsh" || VLMExecutor != "dsh" {
		t.Fatalf("VLM 分支 executor 应为 dsh，得 %q", b.Executor)
	}
	if b.WorkflowRef != "verify-vlm-frontend" || VLMWorkflowRef != "verify-vlm-frontend" {
		t.Fatalf("VLM 分支 workflow ref 应为 verify-vlm-frontend，得 %q", b.WorkflowRef)
	}
	if b.ChecklistRef != "rule/rule_ux.md" || VLMChecklistRef != "rule/rule_ux.md" {
		t.Fatalf("检查单 ref 应为 rule/rule_ux.md，得 %q", b.ChecklistRef)
	}
	for _, id := range []string{"R-UX-3", "R-UX-4", "R-UX-11", "R-UX-12"} {
		hit := false
		for _, c := range b.Checklist {
			if strings.Contains(c, id) {
				hit = true
			}
		}
		if !hit {
			t.Errorf("检查单缺 %s：%v", id, b.Checklist)
		}
	}
	wantIssueClause := false
	for _, c := range b.Checklist {
		if strings.Contains(c, "#197") {
			wantIssueClause = true
		}
	}
	if !wantIssueClause {
		t.Fatalf("检查单应含本次 issue 验收条款：%v", b.Checklist)
	}
	if b.OnFail != "retry-develop" || EdgeRetryDevelop != "retry-develop" {
		t.Fatalf("VLM fail 出路应为 retry-develop，得 %q", b.OnFail)
	}
}

func TestSelectVerifyBranchEngineZeroFlip(t *testing.T) {
	for _, surface := range []string{SurfaceEngine, SurfaceDocs, "", "unknown"} {
		b := SelectVerifyBranch(surface, "Repository/global/core_system_workservice#197")
		if b.Kind != "code" {
			t.Errorf("surface=%q 应走 code 分支（零翻转），得 %+v", surface, b)
		}
		if b.Executor != "" || b.WorkflowRef != "" || b.ChecklistRef != "" || len(b.Checklist) != 0 {
			t.Errorf("code 分支不得冒充 VLM 词形：%+v", b)
		}
		if b.OnFail != EdgeRetryDevelop {
			t.Errorf("code 分支 onFail 仍为 retry-develop（既有口径）：%+v", b)
		}
	}
}

func TestAcceptanceTraceTraceability(t *testing.T) {
	issue := "Repository/global/core_system_workservice#197"
	b := SelectVerifyBranch(SurfaceUI, issue)
	tr := AcceptanceTraceFor(b, issue, "42")
	if len(tr.Verifies) != 1 || tr.Verifies[0] != issue {
		t.Fatalf("trace.verifies 应声明原 issue，得 %+v", tr.Verifies)
	}
	if tr.ChecklistRef != "rule/rule_ux.md" || tr.Rev != "42" {
		t.Fatalf("trace 检查单 ref@rv 应为 rule/rule_ux.md@42，得 %+v", tr)
	}
	if len(tr.Sections) < 4 {
		t.Fatalf("trace 应逐条列 R-UX 条款，得 %+v", tr.Sections)
	}
	y := tr.YAML()
	for _, token := range []string{"verifies", issue, "checklist", "rule/rule_ux.md", "R-UX-11"} {
		if !strings.Contains(y, token) {
			t.Errorf("trace YAML 缺 token %q：\n%s", token, y)
		}
	}
}

func TestAcceptanceTraceNoVLMNoFabrication(t *testing.T) {
	tr := AcceptanceTraceFor(SelectVerifyBranch(SurfaceEngine, "Repository/global/x#1"), "Repository/global/x#1", "9")
	if len(tr.Verifies) != 0 || tr.ChecklistRef != "" || len(tr.Sections) != 0 {
		t.Fatalf("非 VLM 分支不得伪造验收 trace：%+v", tr)
	}
}
