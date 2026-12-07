// judge.go —— 页面审计的判定面（VLM 逐屏/流程级多屏判定 + 严格解析；解析不了=证据缺失，绝不编造）。
//
// 判据权威是 rule/rule_ux.md（R-UX-3 用户视角/工程黑话、R-UX-4 渲染优先、R-UX-6 首屏、
// R-UX-11 列表页布局、R-UX-15 状态一致性、R-UX-16 审批与操作动线可达性、R-UX-17 空态密度与折叠），
// 本文件只携带一份「紧凑摘要」做提示词输入——摘要与规则原文同口径，findings 一律带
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

// CrossScreenMarker 检查单中需要流程级跨屏证据的条款标注词形（#327 盲区 2）。
const CrossScreenMarker = "[需跨屏证据]"

// Checklist 缺省检查单摘要（对照 rule/rule_ux.md；params.checklist 可覆盖）。
// 带 [需跨屏证据] 标注的条目须结合流程级多屏序列核验跨页动线闭环。
var Checklist = []string{
	"R-UX-3 用户视角：界面文案是人话（无「事件面/投影面/读面/写面」等工程分面词，无 E4/E7/P-0x 里程碑词）；功能按用户心智组织，kind 名只作次级徽章",
	"R-UX-6 首屏：主信息占最大版面；无「次级固定栏占首屏一半且不可收纳」；无无出处的大字数字宫格",
	"R-UX-11 列表页：tab 分层 + 主轴左右双栏；正文不被挤成逐字换行（列宽塌陷）；孤儿 chip/换行溢出视为缺陷；教条 tips 不入页",
	"R-UX-4 渲染：文档/YAML 默认渲染成可读视图（字段卡/正文），裸 YAML 转储不作首屏",
	"R-UX-15 状态一致性：UI 展示的运行/挂起/审批态必须与服务端引擎实时事实一致（证据：stateProbe 注入值 vs 截图词形；如服务端已记录 grant-memory 或 ApprovalGranted 放行且待审批项数=0，页面不得仍显示可人工介入的 suspended 挂起态或伪待审批提示）；违反=P0",
	"R-UX-16 审批与操作动线可达性 [需跨屏证据]：待处理态（suspended/failed/waiting）页面首屏必须提供直接可达的处理入口或深链（如「去审批 →」/#/approvals/<run>/失败→重试·日志），且与「待处理」徽标联动，沿关键动线（挂起 run→审批完成；issue→消费状态）跳转后链路不断裂；主操作不可达（如无审批入口）按 P0 判定",
	"R-UX-17 功能空态密度与折叠：空态必须单行折叠为紧凑计数摘要或内联弱化提示，未达节点不得逐个占位，不得以多张大块空态卡片铺满首屏挤压主信息（「空态洪水」）；空态洪水类违反=P1，不得降级 P2",
}

// IsCrossScreenCheck 判断某条检查单是否标注需要跨屏流程证据。
func IsCrossScreenCheck(item string) bool {
	return strings.Contains(item, CrossScreenMarker)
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

const judgeOutputSchema = `{"verdict":"ok|fail|evidence_missing","findings":[{"dimension":"layout|overflow|clip|empty-state|hierarchy|density|copydesk|contrast|state-consistency|action-reachability","severity":"P0|P1|P2","what":"问题是什么（人话，具体到看得见的元素或状态矛盾）","evidence":"截图与指标/服务端状态里可指认的证据（元素/位置/数值/服务端事件）","designRef":"rule/rule_ux.md#R-UX-n","acceptance":"怎样算修好（可验收的一句话）"}]}`

const judgeSeverityRules = "\n判定口径：verdict=ok 时 findings 必须为空数组；verdict=fail 时 findings 至少一条且每条都要有 evidence；" +
	"P0=页面不可用/白屏/主操作不可达（如挂起态页面缺失审批入口、审批深链断裂、关键动线目标页打不开或空壳——不只是白屏才算 P0）/UI 状态与服务端引擎事实矛盾（如服务端已放行仍显示 suspended）；" +
	"P1=信息或操作被挤坏/看不懂/空态洪水（多处未折叠空态卡片占满视区挤压主信息，空态洪水类至少 P1，不得降级为 P2）；" +
	"P2=观感微调与轻度密度问题（不含主操作不可达、状态矛盾与空态洪水）。截图看不清判据=evidence_missing。"

// JudgePrompt 组装单屏判定提示词（route + 量化指标含服务端状态 + 检查单）。
func JudgePrompt(route, metricsJSON string, checklist []string) (string, string) {
	if len(checklist) == 0 {
		checklist = Checklist
	}
	sys := "你是控制台页面的审计员（ops_core_inner_agent）。你根据给定截图、浏览器实测指标与注入的服务端引擎状态事实逐条对照检查单判定；" +
		"不臆测未提供的信息，但必须将截图展示态与已注入的服务端引擎状态交叉核对（例如截图显示 suspended/挂起，而服务端状态显示已发生 grant-memory/ApprovalGranted 放行且待审批项数=0，须明确报出状态不一致 P0；挂起态页面缺失审批入口须报出主操作不可达 P0）。" +
		"输出严格 JSON（不要 markdown 代码块、不要解释文字）：\n" +
		judgeOutputSchema +
		judgeSeverityRules
	user := "页面路由：" + route + "\n\n【检查单】\n- " + strings.Join(checklist, "\n- ") +
		"\n\n【量化指标与服务端状态】\n" + metricsJSON
	return sys, user
}

// FlowJudgePrompt 组装流程级多屏判定提示词（#327 盲区 2：输入=屏序列 + 每屏指标与服务端状态 + 标注跨屏条款的检查单）。
// 调用方须按 steps 顺序传入对应每屏的截图切片 images（第 1 张对应第 1 步，以此类推）。
func FlowJudgePrompt(flow FlowSpec, steps []FlowStepEvidence, checklist []string) (string, string) {
	return FlowJudgePromptWithProbes(flow, steps, checklist, nil)
}

// FlowJudgePromptWithProbes 按 stateProbe 过滤每屏注入的服务端状态键（probes 空=全量注入）。
func FlowJudgePromptWithProbes(flow FlowSpec, steps []FlowStepEvidence, checklist []string, probes []string) (string, string) {
	if len(checklist) == 0 {
		checklist = Checklist
	}
	sys := "你是控制台页面的流程级跨屏审计员（ops_core_inner_agent）。你收到一条关键用户动线的连续多屏截图（按步骤 1..N 顺序附带）、每屏的浏览器实测指标与注入的服务端引擎状态。" +
		"逐条对照检查单判定单屏问题与标注 " + CrossScreenMarker + " 的跨屏动线闭环问题（如挂起 run→审批页是否存在可达入口并能承接审批动作；issue→消费状态在跨页间是否一致；已放行 run 是否仍展示挂起态）。" +
		"不臆测未提供的信息，但必须交叉核对屏间衔接与服务端注入状态。" +
		"输出严格 JSON（不要 markdown 代码块、不要解释文字）：\n" +
		judgeOutputSchema +
		judgeSeverityRules

	title := strings.TrimSpace(flow.Title)
	if title == "" {
		title = strings.TrimSpace(flow.Name)
	}
	var b strings.Builder
	b.WriteString("审计动线：")
	b.WriteString(title)
	if flow.Name != "" && flow.Name != title {
		b.WriteString("（")
		b.WriteString(flow.Name)
		b.WriteString("）")
	}
	b.WriteString(fmt.Sprintf("\n总步数：%d 屏（附图顺序与步骤 1..%d 一一对应）\n", len(steps), len(steps)))
	b.WriteString("\n【检查单（含 ")
	b.WriteString(CrossScreenMarker)
	b.WriteString(" 跨屏条款）】\n- ")
	b.WriteString(strings.Join(checklist, "\n- "))
	b.WriteString("\n\n【屏序列与每屏指标】")
	for _, st := range steps {
		b.WriteString(fmt.Sprintf("\n--- 第 %d 屏：%s ---\n", st.Step, st.Route))
		if st.Expect != "" {
			b.WriteString("动线期望：" + st.Expect + "\n")
		}
		if st.NavError != "" {
			b.WriteString("导航失败：" + st.NavError + "\n")
		}
		b.WriteString(metricsJSONForProbe(st.Metrics, probes))
		if !strings.HasSuffix(b.String(), "\n") {
			b.WriteString("\n")
		}
	}
	return sys, b.String()
}

// ParseVerdict 解析 VLM 回执（容错：剥代码块、取首个 JSON 对象；词形不合规=错误；
// 强制执行严重度底线防降级：主操作不可达/状态一致性矛盾=P0、空态洪水≥P1）。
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
		f.DesignRef = strings.TrimSpace(f.DesignRef)
		f.Acceptance = strings.TrimSpace(f.Acceptance)
		if !validSeverity[f.Severity] {
			f.Severity = "P2" // 级别不合规=降到 P2，不因此丢问题（比丢证据安全）
		}
		if f.Dimension == "" {
			f.Dimension = "layout"
		}
		enforceSeverityFloor(f)
	}
	if v.Verdict == "fail" && len(v.Findings) == 0 {
		return JudgeVerdict{}, fmt.Errorf("verdict=fail 但 findings 为空（无证据的失败不接受）")
	}
	if v.Verdict == "ok" {
		v.Findings = nil
	}
	return v, nil
}

// enforceSeverityFloor 严重度底线（#327 盲区 4 + #328 R-UX-15 升 P0）：防止主操作不可达、
// 状态一致性矛盾、空态洪水被降级。
func enforceSeverityFloor(f *JudgeFinding) {
	if f == nil {
		return
	}
	dim := strings.ToLower(f.Dimension)
	ref := f.DesignRef
	what := f.What

	// 主操作不可达（如缺失审批入口/跨页动线断裂）→ 强制 P0。
	if dim == "action-reachability" ||
		strings.Contains(ref, "R-UX-16") ||
		strings.Contains(what, "主操作不可达") ||
		strings.Contains(what, "无审批入口") ||
		strings.Contains(what, "审批入口缺失") {
		f.Severity = "P0"
		return
	}
	// #328 R-UX-15 状态一致性矛盾 → P0（判据权威：违反=P0；28368 两条 P0 之一）。
	// 放在空态/动线判定之前：同一 finding 同时命中时取最高级别。
	if dim == "state-consistency" || strings.Contains(ref, "R-UX-15") {
		f.Severity = "P0"
		return
	}
	// 空态洪水 → 至少 P1，不得降级 P2。
	if f.Severity == "P2" && (strings.Contains(ref, "R-UX-17") ||
		strings.Contains(what, "空态洪水") ||
		(dim == "empty-state" && (strings.Contains(what, "空态") || strings.Contains(what, "密度") || strings.Contains(what, "折叠")))) {
		f.Severity = "P1"
		return
	}
}
