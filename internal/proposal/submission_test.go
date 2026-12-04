// submission_test.go —— 提交审批最小字段集硬闸（2026-12-04 用户令
// 「提交审批必须写清审什么」）：status=submitted 缺任一项 = apply 拒绝并逐项点名；
// 只拦提交态（approved/rejected/landed/draft 状态写面零翻转）。
package proposal

import (
	"strings"
	"testing"
)

// submissionDoc 一份可提交的 Proposal（七项最小字段齐备）；overrides 逐字段覆盖/删除。
func submissionDoc(status string, fields map[string]string, acceptance []string) []byte {
	var b strings.Builder
	b.WriteString("apiVersion: core/v1\nkind: Proposal\nmetadata: {name: p, scope: global}\nspec:\n")
	base := map[string]string{
		"title": "最小字段集提案", "summary": "提交审批必须写清审什么",
		"impact": "console 审批面（只读投影）", "proposer": "console-operator",
		"afterApproval": "批准后 Apply 落地并派单 apply-workflow",
		"rollback":      "回指 approval_log 的 rv 回滚对象",
	}
	order := []string{"title", "summary", "impact", "proposer", "afterApproval", "rollback"}
	for _, k := range order {
		v, ok := base[k]
		if ov, given := fields[k]; given {
			ok, v = ov != "", ov
		}
		if ok {
			b.WriteString("  " + k + ": " + v + "\n")
		}
	}
	if acceptance == nil {
		acceptance = []string{"提交缺项 apply 返回 400"}
	}
	b.WriteString("  acceptance:\n")
	for _, a := range acceptance {
		b.WriteString("    - " + a + "\n")
	}
	b.WriteString("  status: " + status + "\n")
	return []byte(b.String())
}

func TestValidateSubmissionRequiresMinimalFields(t *testing.T) {
	// 齐备 = 放行。
	if err := ValidateSubmission(submissionDoc("submitted", nil, nil)); err != nil {
		t.Fatalf("七项齐备应放行: %v", err)
	}
	// 逐项缺失：缺项须点名（人话标签 + 机读键）。
	cases := []struct {
		name   string
		fields map[string]string
		acc    []string
		want   []string
	}{
		{"缺 summary", map[string]string{"summary": ""}, nil, []string{"摘要", "summary"}},
		{"缺 acceptance", nil, []string{""}, []string{"验收标准", "acceptance"}},
		{"缺 impact", map[string]string{"impact": ""}, nil, []string{"影响面", "impact"}},
		{"缺 afterApproval", map[string]string{"afterApproval": ""}, nil, []string{"批准后会发生什么", "afterApproval"}},
		{"缺 rollback", map[string]string{"rollback": "   "}, nil, []string{"回退", "rollback"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateSubmission(submissionDoc("submitted", tc.fields, tc.acc))
			if err == nil {
				t.Fatalf("%s 应拒绝提交", tc.name)
			}
			for _, w := range tc.want {
				if !strings.Contains(err.Error(), w) {
					t.Fatalf("%s 错误未点名 %q: %v", tc.name, w, err)
				}
			}
			if !strings.Contains(err.Error(), "缺") || !strings.Contains(err.Error(), "项") {
				t.Fatalf("%s 错误应写明缺项数: %v", tc.name, err)
			}
		})
	}
	// 多缺项一次点名（不是只报第一项）。
	err := ValidateSubmission(submissionDoc("submitted", map[string]string{
		"summary": "", "impact": "", "afterApproval": "", "rollback": "",
	}, nil))
	if err == nil {
		t.Fatal("多缺项应拒绝")
	}
	for _, w := range []string{"summary", "impact", "afterApproval", "rollback"} {
		if !strings.Contains(err.Error(), w) {
			t.Fatalf("多缺项应逐项点名 %q: %v", w, err)
		}
	}
}

func TestValidateSubmissionOnlyGatesSubmitted(t *testing.T) {
	for _, status := range []string{"draft", "approved", "rejected", "landed"} {
		// 非提交态（批准/驳回动作只翻转 status）不得被本闸拦。
		if err := ValidateSubmission(submissionDoc(status, map[string]string{
			"summary": "", "impact": "", "afterApproval": "", "rollback": "",
		}, []string{""})); err != nil {
			t.Fatalf("status=%s 不应被提交闸拦: %v", status, err)
		}
	}
	// 不可解析/无 status 的文档不在语义闸判（结构/存储层管辖）。
	if err := ValidateSubmission([]byte("\t\t:not yaml: [")); err != nil {
		t.Fatalf("不可解析文档应放行（他闸管辖）: %v", err)
	}
}

func TestSpecParseCarriesAfterApprovalAndRollback(t *testing.T) {
	spec, ok := Parse(submissionDoc("submitted", nil, nil))
	if !ok {
		t.Fatal("解析失败")
	}
	if spec.AfterApproval == "" || spec.Rollback == "" {
		t.Fatalf("spec 投影应携带 afterApproval/rollback: %+v", spec)
	}
}
