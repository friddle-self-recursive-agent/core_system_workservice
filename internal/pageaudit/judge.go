// judge.go —— 页面审计的判定面（VLM 逐屏判定 + 严格解析；解析不了=证据缺失，绝不编造）。
//
// 判据权威是 rule/rule_ux.md（R-UX-3 用户视角/工程黑话、R-UX-11 列表页布局、R-UX-6 首屏），
// 本文件只携带一份「紧凑摘要」做提示词输入——摘要与规则原文不同源，因此 findings 一律带
// designRef 指回规则条款（可复核），不把摘要当权威复制进报告。
package pageaudit

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// Judger 多模态判定面（实现=Provider 的 vision chat；nil=判定缺席）。
type Judger interface {
	Judge(ctx context.Context, system, user string, images []string) (string, error)
}

// Checklist 缺省检查单摘要（对照 rule/rule_ux.md；params.checklist 可覆盖）。
var Checklist = []string{
	"R-UX-3 用户视角：界面文案是人话（无「事件面/投影面/读面/写面」等工程分面词，无 E4/E7/P-0x 里程碑词）；功能按用户心智组织，kind 名只作次级徽章",
	"R-UX-6 首屏：主信息占最大版面；无「次级固定栏占首屏一半且不可收纳」；无无出处的大字数字宫格",
	"R-UX-11 列表页：tab 分层 + 主轴左右双栏；正文不被挤成逐字换行（列宽塌陷）；孤儿 chip/换行溢出视为缺陷；教条 tips 不入页",
	"R-UX-4 渲染：文档/YAML 默认渲染成可读视图（字段卡/正文），裸 YAML 转储不作首屏",
}

// JudgeVerdict VLM 回执（严格词形）。
type JudgeVerdict struct {
	Verdict  string         `json:"verdict"`
	Findings []JudgeFinding `json:"findings"`
}

// JudgeFinding 单条不满足项。
type JudgeFinding struct {
	Dimension  string `json:"dimension" yaml:"dimension"`
	Severity   string `json:"severity" yaml:"severity"`
	What       string `json:"what" yaml:"what"`
	Evidence   string `json:"evidence" yaml:"evidence"`
	DesignRef  string `json:"designRef" yaml:"designRef"`
	Acceptance string `json:"acceptance" yaml:"acceptance"`
}

var (
	validVerdicts = map[string]bool{"ok": true, "fail": true, "evidence_missing": true}
	validSeverity = map[string]bool{"P0": true, "P1": true, "P2": true}
)

// JudgePrompt 组装判定提示词（route + 量化指标 + 检查单）。
func JudgePrompt(route, metricsJSON string, checklist []string) (string, string) {
	if len(checklist) == 0 {
		checklist = Checklist
	}
	sys := "你是控制台页面的视觉审计员（ops_core_inner_agent）。你只根据给定截图与量化指标判定，" +
		"不猜测截图里看不到的东西。逐条对照检查单，只报确实能从截图/指标指认的问题。" +
		"输出严格 JSON（不要 markdown 代码块、不要解释文字）：\n" +
		`{"verdict":"ok|fail|evidence_missing","findings":[{"dimension":"layout|overflow|clip|empty-state|hierarchy|density|copydesk|contrast","severity":"P0|P1|P2","what":"问题是什么（人话，具体到看得见的元素）","evidence":"截图里可指认的证据（元素/位置/数值）","designRef":"rule/rule_ux.md#R-UX-n","acceptance":"怎样算修好（可验收的一句话）"}]}` +
		"\n判定口径：verdict=ok 时 findings 必须为空数组；verdict=fail 时 findings 至少一条且每条都要有 evidence；" +
		"P0=页面不可用/白屏/主功能不可达；P1=信息或操作被挤坏/看不懂；P2=观感与密度问题。截图看不清判据=evidence_missing。"
	user := "页面路由：" + route + "\n\n【检查单】\n- " + strings.Join(checklist, "\n- ") +
		"\n\n【量化指标（浏览器实测）】\n" + metricsJSON
	return sys, user
}

// ParseVerdict 解析 VLM 回执（容错：剥代码块、取首个 JSON 对象；词形不合规=错误）。
func ParseVerdict(raw string) (JudgeVerdict, error) {
	s := strings.TrimSpace(raw)
	if i := strings.Index(s, "```"); i >= 0 { // 剥 ```json ... ```
		s = s[i+3:]
		s = strings.TrimPrefix(strings.TrimSpace(s), "json")
		if j := strings.Index(s, "```"); j >= 0 {
			s = s[:j]
		}
	}
	start := strings.Index(s, "{")
	end := strings.LastIndex(s, "}")
	if start < 0 || end <= start {
		return JudgeVerdict{}, fmt.Errorf("回执里没有 JSON 对象（长度 %d）", len(raw))
	}
	var v JudgeVerdict
	if err := json.Unmarshal([]byte(s[start:end+1]), &v); err != nil {
		return JudgeVerdict{}, fmt.Errorf("回执 JSON 解析失败: %w", err)
	}
	v.Verdict = strings.TrimSpace(v.Verdict)
	if !validVerdicts[v.Verdict] {
		return JudgeVerdict{}, fmt.Errorf("verdict=%q 不在 ok|fail|evidence_missing", v.Verdict)
	}
	for i := range v.Findings {
		f := &v.Findings[i]
		f.Severity = strings.TrimSpace(f.Severity)
		f.Dimension = strings.TrimSpace(f.Dimension)
		f.What = strings.TrimSpace(f.What)
		f.Evidence = strings.TrimSpace(f.Evidence)
		if !validSeverity[f.Severity] {
			f.Severity = "P2" // 级别不合规=降到 P2，不因此丢问题（比丢证据安全）
		}
		if f.Dimension == "" {
			f.Dimension = "layout"
		}
	}
	if v.Verdict == "fail" && len(v.Findings) == 0 {
		return JudgeVerdict{}, fmt.Errorf("verdict=fail 但 findings 为空（无证据的失败不接受）")
	}
	if v.Verdict == "ok" {
		v.Findings = nil
	}
	return v, nil
}
