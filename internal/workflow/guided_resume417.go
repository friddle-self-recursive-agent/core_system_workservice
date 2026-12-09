// guided_resume417.go —— #417 引导态挂起 + 解除监听 + 自动续跑引擎（#414 验收场景的
// 授权编排件，API 口径）。
//
// 缺口收口（对照 issue 正文）：
//  1. HumanIntervention 词形扩 {kind: auth-terminal, url, hint}（trace276.go——本文件
//     DeliverAuthTerminal 投递面；connectops-codex Intervention/input-auth-terminal 同源词形）；
//  2. #406 引导态落库后等人——本文件把引导态挂到 run（GuidedState 随 SpecJSON 侧车写穿透），
//     GuidedResumeTick 监听解除条件（secretRef 探活转绿）→ 自动清态 + advance 续跑，
//     无需人工重入；
//  3. 安全口径：gotty URL 不进公开 issue/日志面——SanitizeInterventions 脱敏单点
//     （公开读面 routes_run_trace 消费；留痕只留「已投递终端」事实与 hint）。
package workflow

import (
	"fmt"
	"strings"
	"time"
)

// 引导态词形（与 #406 RequireGapActions 同词域——挂起态 kind=等待中的解决动作）。
const (
	InterventionGuidedWait    = "guided-wait"    // 引导态挂起介入点（等人解决）
	InterventionGuidedCleared = "guided-resumed" // 引导态解除自动续跑介入点
)

// GuidedGap 引导态挂起时的结构化缺口快照（#406 RequireGap 投影子集——词形同源不造新词）。
type GuidedGap struct {
	Type      string `json:"type,omitempty"`      // cli | connectOps | interface | auth
	Name      string `json:"name,omitempty"`      // 依赖名
	SecretRef string `json:"secretRef,omitempty"` // auth 型凭据引用（探活判据）
	Action    string `json:"action,omitempty"`    // input-secret | install-cli | bind-connectOps
}

// GuidedState run 引导态（挂起等待外部解决动作；解除条件=全部 secretRef 探活转绿）。
type GuidedState struct {
	Kind  string      `json:"kind"`           // input-secret | install-cli | bind-connectOps（#406 词域）
	Since string      `json:"since"`          // RFC3339Nano 挂起时刻
	Hint  string      `json:"hint,omitempty"` // 引导提示（会话面人话）
	Gaps  []GuidedGap `json:"gaps,omitempty"` // 结构化缺口快照（#406 RequireGap 投影）
	// AuthTerminal auth-terminal 干预投递随行（url 只走会话/页面投递——公开面脱敏）。
	AuthTerminal *AuthTerminalPayload `json:"authTerminal,omitempty"`
}

// AuthTerminalPayload gotty 终端子页投递词形（connectops-codex 同源——url 带 token）。
type AuthTerminalPayload struct {
	URL  string `json:"url"`
	Hint string `json:"hint,omitempty"`
}

// RedactedGotty 公开面脱敏词（URL 原文不出现——只留「已投递终端」事实）。
const RedactedGotty = "[redacted-gotty-url]"

// SanitizeInterventions 公开读面脱敏单点（#417 安全口径：gotty URL 不进 issue/公开
// 日志面）：auth-terminal/guided 态的 URL 原文替换为 RedactedGotty，hint 保留
// （hint 不含凭据——词形口径）。返回副本，不改原留痕（运行面投递仍带真 URL）。
func SanitizeInterventions(ivs []HumanIntervention) []HumanIntervention {
	out := make([]HumanIntervention, len(ivs))
	for i, iv := range ivs {
		if iv.URL != "" {
			iv.URL = RedactedGotty
		}
		out[i] = iv
	}
	return out
}

// EnterGuidedState 把 run 挂上引导态（#406 缺口消费面）：留痕 guided-wait 介入点 +
// 随 SpecJSON 侧车写穿透（恢复取最新词形）。已有引导态=覆写（词形即口径——最新快照
// 是权威），介入点按 kind+内容去重照旧。
func (r *RunLog) EnterGuidedState(runID int64, g GuidedState) bool {
	if r == nil || runID <= 0 || g.Kind == "" {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	idx := r.indexOfRunLocked(runID)
	if idx < 0 {
		return false
	}
	run := &r.ring[idx]
	if g.Since == "" {
		g.Since = stampNano(time.Now())
	}
	run.Guided = &g
	appendInterventionLocked(run, HumanIntervention{
		Kind: InterventionGuidedWait, Phase: run.Phase, Actor: "agent:guided-resume",
		At: g.Since, Decision: "引导态挂起（" + g.Kind + "）",
		Content: guidedWaitNote(g),
	})
	if r.opts.Store != nil {
		persistAppend("run 引导态挂起", r.opts.Store.AppendRun(runToRow(*run)))
	}
	return true
}

// DeliverAuthTerminal auth-terminal 干预投递（#417 缺口 1）：intervention 落库含结构化
// gotty url/hint（词形与 connectops-codex Intervention/input-auth-terminal 同源）。
// 落库原文带真 URL（会话/页面投递面）；公开读面走 SanitizeInterventions 脱敏。
func (r *RunLog) DeliverAuthTerminal(runID int64, url, hint string) bool {
	if r == nil || runID <= 0 || strings.TrimSpace(url) == "" {
		return false
	}
	r.mu.Lock()
	idx := r.indexOfRunLocked(runID)
	if idx < 0 {
		r.mu.Unlock()
		return false
	}
	run := &r.ring[idx]
	payload := &AuthTerminalPayload{URL: url, Hint: hint}
	iv := HumanIntervention{
		Kind: InterventionAuthTerminal, Phase: run.Phase, Actor: "agent:auth-orchestrator",
		Decision: "等待终端授权（auth-terminal）", URL: url, Hint: hint,
		Content: "gotty 终端已投递（凭据/token 随 URL——公开面脱敏），完成后自动续跑",
	}
	if run.Guided == nil {
		// 未挂引导态先挂（等终端授权完成=解除条件转绿）。
		run.Guided = &GuidedState{Kind: "auth-terminal", Hint: hint, AuthTerminal: payload}
	} else {
		run.Guided.AuthTerminal = payload
	}
	appendInterventionLocked(run, iv)
	if r.opts.Store != nil {
		persistAppend("run auth-terminal 投递", r.opts.Store.AppendRun(runToRow(*run)))
	}
	r.mu.Unlock()
	return true
}

// GuidedResumeTick 引导态续跑拍（#417 缺口 2）：扫环内挂引导态的 run，逐 secretRef
// 探活（probe 注入面——secretstore.Secret 满足）；全部转绿=解除条件满足 → 清态 +
// guided-resumed 留痕 + 挂起 run 复位 running → 本拍出锁后 advance 自动续跑（无需人工
// 重入）。返回本拍解除的 run 数。
func (r *RunLog) GuidedResumeTick(probe func(ref string) error) int {
	if r == nil || probe == nil {
		return 0
	}
	var resumed []int64
	r.mu.Lock()
	for i := range r.ring {
		run := &r.ring[i]
		if run.Guided == nil || len(run.Guided.Gaps) == 0 {
			continue
		}
		if !guidedResolved(run.Guided.Gaps, probe) {
			continue
		}
		g := *run.Guided
		run.Guided = nil
		note := "引导态解除（" + g.Kind + "：全部 secretRef 探活转绿）——自动续跑"
		histAppend(run, run.Phase, run.Phase, EdgeAdvance)
		if last := len(run.History) - 1; last >= 0 {
			run.History[last].Note = truncateRunNote(note)
		}
		appendInterventionLocked(run, HumanIntervention{
			Kind: InterventionGuidedCleared, Phase: run.Phase, Actor: "agent:guided-resume",
			Decision: "引导态解除——自动续跑", Content: note,
		})
		if run.Status == RunSuspended {
			run.Status = RunRunning
			run.SuspendWhy = ""
		}
		if r.opts.Store != nil {
			persistAppend("run 引导态解除自动续跑", r.opts.Store.AppendRun(runToRow(*run)))
		}
		resumed = append(resumed, run.Run)
	}
	r.mu.Unlock()
	if len(resumed) > 0 {
		// 自动 advance：解除后立即推一拍（逐段承接口径——每 run 至多单步）。
		r.Advance()
	}
	return len(resumed)
}

// guidedResolved 解除判定：全部带 secretRef 的 gap 探活转绿（无 secretRef 的缺口=
// 人工面缺口，不冒充自动解除——跳过该 run 等人工词形消费）。
func guidedResolved(gaps []GuidedGap, probe func(ref string) error) bool {
	seen := 0
	for _, g := range gaps {
		if strings.TrimSpace(g.SecretRef) == "" {
			return false // 人工面缺口混入——不自动解除（诚实口径）
		}
		seen++
		if err := probe(g.SecretRef); err != nil {
			return false
		}
	}
	return seen > 0
}

// guidedWaitNote 引导态挂起人话因由（词形即因由——不编造）。
func guidedWaitNote(g GuidedState) string {
	parts := make([]string, 0, len(g.Gaps))
	for _, gap := range g.Gaps {
		parts = append(parts, gap.Name+"→"+gap.Action)
	}
	note := fmt.Sprintf("引导态挂起（%s）：requires 未满足 %d 项——逐项解决后探活转绿自动续跑", g.Kind, len(g.Gaps))
	if len(parts) > 0 {
		note += "（" + strings.Join(parts, "、") + "）"
	}
	if g.Hint != "" {
		note += "；" + g.Hint
	}
	return note
}
