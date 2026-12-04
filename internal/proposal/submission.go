// submission.go —— 提交审批的最小字段集硬闸（2026-12-04 用户令：
// 「提交审批必须写清审什么」；concepts/proposal.md §3 最小字段集）。
//
// 病根：审批项来自事件/列表瘦身投影，字段本就不全；若提交阶段再允许 summary/acceptance/
// impact/afterApproval/rollback 缺席，审批人只能面对空卡片（opt-40 活体实证）。本闸在
// apply 引擎的「声明语义准入」③b 段执行：status=submitted 的对象缺任一项即拒绝落库，
// 报错逐项点名——不让审批面出现「summary 缺席」。
//
// 边界：只拦 status=submitted。draft（未入册草稿本就不落库）、approved/rejected/landed
// （判定/终态，批准动作只翻转 status）不受影响；解析失败返回 nil——形态问题归存储层
// ErrContent 与结构准入 ③ 管辖，本闸不重复判、不放大。
package proposal

import (
	"fmt"
	"strings"
)

// SubmissionField 一项「提交审批」必填字段（Name=机读键，Label=错误信息里的人话名）。
type SubmissionField struct {
	Name  string
	Label string
}

// SubmissionFields 提交审批的最小字段集（顺序=审批人阅读顺序，与 proposal.md §3 同源）。
var SubmissionFields = []SubmissionField{
	{Name: "title", Label: "标题（要改什么）"},
	{Name: "summary", Label: "摘要（目标 + 为什么）"},
	{Name: "acceptance", Label: "验收标准（至少 1 条可机械判定的条目）"},
	{Name: "impact", Label: "影响面（系统/对象/风险）"},
	{Name: "proposer", Label: "提出人（主体标识）"},
	{Name: "afterApproval", Label: "批准后会发生什么（apply 落地/触发 run/改哪些对象）"},
	{Name: "rollback", Label: "失败或不满意时怎么回退"},
}

// MissingSubmissionFields spec 层面缺哪些最小字段（空切片=齐备或非 submitted）。
func (s Spec) MissingSubmissionFields() []string {
	if s.Status != StatusSubmitted {
		return nil
	}
	missing := make([]string, 0, len(SubmissionFields))
	for _, f := range SubmissionFields {
		if submissionFieldEmpty(s, f.Name) {
			missing = append(missing, f.Name)
		}
	}
	return missing
}

// submissionFieldEmpty 单项判空（acceptance=至少一条非空白；其余=trim 后非空）。
func submissionFieldEmpty(s Spec, name string) bool {
	switch name {
	case "title":
		return strings.TrimSpace(s.Title) == ""
	case "summary":
		return strings.TrimSpace(s.Summary) == ""
	case "acceptance":
		for _, a := range s.Acceptance {
			if strings.TrimSpace(a) != "" {
				return false
			}
		}
		return true
	case "impact":
		return strings.TrimSpace(s.Impact) == ""
	case "proposer":
		return strings.TrimSpace(s.Proposer) == ""
	case "afterApproval":
		return strings.TrimSpace(s.AfterApproval) == ""
	case "rollback":
		return strings.TrimSpace(s.Rollback) == ""
	default:
		return true
	}
}

// ValidateSubmission apply 引擎③b 语义准入（cmd/cored 装配层注册到 kind=Proposal）。
// 返回 nil=放行；缺项=错误逐项点名（apply 映射 400 ErrSpecInvalid，作者可直接改稿重提）。
func ValidateSubmission(raw []byte) error {
	spec, ok := Parse(raw)
	if !ok {
		return nil // 形态问题归存储层/结构准入，不在语义闸重复判
	}
	missing := spec.MissingSubmissionFields()
	if len(missing) == 0 {
		return nil
	}
	parts := make([]string, 0, len(missing))
	for _, f := range SubmissionFields {
		for _, m := range missing {
			if m == f.Name {
				parts = append(parts, f.Label)
			}
		}
	}
	return fmt.Errorf("Proposal 提交缺必填字段：%s（共缺 %d 项；status=submitted 必须在提交阶段写清「审什么」——最小字段集 title/summary/acceptance/impact/proposer/afterApproval/rollback，见 concepts/proposal.md §3）",
		strings.Join(parts, "、"), len(missing))
}
