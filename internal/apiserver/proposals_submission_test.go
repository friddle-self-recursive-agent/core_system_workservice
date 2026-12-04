// proposals_submission_test.go —— 提交审批最小字段集硬闸的 HTTP 契约（2026-12-04 用户令）：
// status=submitted 缺 summary/acceptance/impact/afterApproval/rollback 任一项 → POST /v1/apply
// 400 且错误逐项点名（不是让审批人面对空卡片）；七项齐备 → 200 落库，详情面回带新字段。
package apiserver

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/proposal"
)

const submissionProposalDoc = `apiVersion: core/v1
kind: Proposal
metadata: {name: prop-sub, scope: global}
spec:
  title: 提交字段闸验收
  summary: 审批卡必须能看出审什么
  acceptance:
    - 缺 summary 的提交返回 400 并点名
  impact: console 审批屏（只读）
  priority: high
  proposer: console-operator
  afterApproval: 批准后 Apply 落地并派单 apply-workflow
  rollback: 回指 approval_log 的 rv 回滚对象
  status: submitted
`

// TestProposalSubmissionGateHTTP apply 阶段硬闸：缺项 → 400 点名；齐备 → 200。
func TestProposalSubmissionGateHTTP(t *testing.T) {
	ts, engine := proposalServer(t)
	engine.SetSpecSemantics("Proposal", proposal.ValidateSubmission)

	// ① 缺 summary：结构必填闸即拦（400，点名 summary——验收判据）。
	noSummary := strings.Replace(submissionProposalDoc,
		"  summary: 审批卡必须能看出审什么\n", "", 1)
	code, body := postProp(t, ts, "/v1/apply", map[string]any{
		"kind": "Proposal", "scope": "global", "name": "prop-sub",
		"content": noSummary, "fieldManager": "task:global/req-approval-submission-fields",
	})
	if code != http.StatusBadRequest {
		t.Fatalf("缺 summary 提交应 400，得 %d %v", code, body)
	}
	if msg := fmt.Sprint(body["error"]); !strings.Contains(msg, "summary") {
		t.Fatalf("400 错误须点名 summary: %s", msg)
	}

	// ② summary 在、其余最小字段缺：语义闸逐项点名（acceptance/impact/afterApproval/rollback）。
	missing := strings.NewReplacer(
		"  acceptance:\n    - 缺 summary 的提交返回 400 并点名\n", "",
		"  impact: console 审批屏（只读）\n", "",
		"  afterApproval: 批准后 Apply 落地并派单 apply-workflow\n", "",
		"  rollback: 回指 approval_log 的 rv 回滚对象\n", "",
	).Replace(submissionProposalDoc)
	code, body = postProp(t, ts, "/v1/apply", map[string]any{
		"kind": "Proposal", "scope": "global", "name": "prop-sub",
		"content": missing, "fieldManager": "task:global/req-approval-submission-fields",
	})
	if code != http.StatusBadRequest {
		t.Fatalf("缺最小字段集应 400，得 %d %v", code, body)
	}
	msg := fmt.Sprint(body["error"])
	if !strings.Contains(msg, "共缺 4 项") {
		t.Fatalf("400 错误须写明缺项数（共缺 4 项）: %s", msg)
	}
	for _, want := range []string{"验收标准", "影响面", "批准后会发生什么", "失败或不满意时怎么回退"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("400 错误须点名缺项 %q: %s", want, msg)
		}
	}
	// 只报缺失项：summary 在，不应被列进缺失标签集合（后缀最小字段集说明含 summary 属正常）。
	if strings.Contains(msg, "摘要（目标 + 为什么）") {
		t.Fatalf("summary 已存在，不应被点名缺失: %s", msg)
	}

	// ③ 七项齐备：同一对象放行；详情面 spec 回带 afterApproval/rollback（展示层回填源）。
	code, body = postProp(t, ts, "/v1/apply", map[string]any{
		"kind": "Proposal", "scope": "global", "name": "prop-sub",
		"content": submissionProposalDoc, "fieldManager": "task:global/req-approval-submission-fields",
	})
	if code != http.StatusOK {
		t.Fatalf("齐备提交应 200，得 %d %v", code, body)
	}
	if code, detail := get(t, ts, "/v1/proposals/prop-sub?scope=global"); code != http.StatusOK {
		t.Fatalf("提案详情: %d", code)
	} else {
		spec, _ := detail["spec"].(map[string]any)
		if spec["afterApproval"] == "" || spec["rollback"] == "" {
			t.Fatalf("详情 spec 应回带 afterApproval/rollback: %v", detail["spec"])
		}
	}
}
