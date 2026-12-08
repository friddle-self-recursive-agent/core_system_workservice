// servicebudget.go —— service 会话预算分档 + 收割点 checkpoint 稿（issue #363）。
//
// 实证（2026-12-08）：#347/#360 两件连跑两轮均在 Executing ~55-60min 被固定预算收割→
// 重派→从头重写，每轮沉没一条链的全部 token/耗时；小件 30-40min 无此问题。修法分两段：
//
//  1. 按任务规模分档：ServiceBudgetFor 纯读声明面（scheme.RunGovernanceConfig）与计划项
//     规模字段，给大件 120m、其余 60m——判定阈值全在 scheme 声明，代码只做解释器
//     （core 设计规则「能力全在 scheme」）；
//  2. 收割点 checkpoint：CheckpointOf 只读真实证据（history 轨迹行/会话锚/重试计数）写
//     完成度与剩余的草稿，重派会话由 service 桥随 briefing 注入，从 checkpoint 续跑而非
//     从头重来。无证据=返回 nil（诚实缺席，不编造完成度）。
//
// 词形闭合：tier=default|large；checkpoint.word=checkpoint-resume。两边都是载荷词形，宿主
// 与引擎按词形路由，不猜字符串。
package workflow

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

// 预算分档词形与 checkpoint 续跑词形（载荷面与宿主 spawn 面共用词表）。
const (
	ServiceBudgetTierDefault = "default"
	ServiceBudgetTierLarge   = "large"
	CheckpointResumeWord     = "checkpoint-resume"

	// checkpointCompletedMax checkpoint 稿随载荷携带的最大轨迹行数（防大包——与 FindingLines 同口径）。
	checkpointCompletedMax = 8
)

// ServiceBudget 一条 service 会话的生效预算（受理时按计划项规模分档，随派发载荷进会话）。
type ServiceBudget struct {
	Tier    string        `json:"tier"`    // default|large
	Timeout time.Duration `json:"timeout"` // 会话预算（=引擎挂起闸/收口 sweep 同源值）
}

// ServiceBudgetFor 按计划项规模选预算档（纯函数，零 IO）：
//   - 命中大件（filesTouched 预估数 ≥ 声明阈值，或历史同类/预估耗时 ≥ 声明分钟数）→ large；
//   - 其余（含计划项缺席/字段不可读）→ default，绝不猜规模（诚实缺省）。
//
// gov 缺省值来自 scheme.RunGovernanceDefaults（60m/120m/8 文件/60 分钟），改档只改声明。
func ServiceBudgetFor(plan map[string]any, gov scheme.RunGovernanceConfig) ServiceBudget {
	b := ServiceBudget{Tier: ServiceBudgetTierDefault, Timeout: gov.ServiceBudgetDefault}
	if b.Timeout <= 0 {
		b.Timeout = scheme.RunGovernanceDefaults().ServiceBudgetDefault
	}
	if plan == nil {
		return b
	}
	large := false
	if n := gov.ServiceBudgetLargeFiles; n > 0 && planScaleFiles(plan) >= n {
		large = true
	}
	if n := gov.ServiceBudgetLargeMinutes; n > 0 && planScaleMinutes(plan) >= n {
		large = true
	}
	if large {
		b.Tier = ServiceBudgetTierLarge
		if d := gov.ServiceBudgetLarge; d > 0 {
			b.Timeout = d
		}
	}
	return b
}

// planScaleFiles 计划项改动面预估（filesTouched）：数组长度/标量数字/逗号分隔串同源解析。
func planScaleFiles(plan map[string]any) int {
	for _, key := range []string{"filesTouched", "changeSurface", "estimatedFiles"} {
		if n, ok := scaleCount(plan[key]); ok {
			return n
		}
	}
	return 0
}

// planScaleMinutes 计划项耗时规模（历史同类耗时/预估分钟，优先实际耗时再预估值）。
func planScaleMinutes(plan map[string]any) int {
	for _, key := range []string{"lastDurationMinutes", "historicalMinutes", "estimatedMinutes", "durationMinutes"} {
		if n, ok := scaleCount(plan[key]); ok {
			return n
		}
	}
	return 0
}

// scaleCount 声明面数字词形统一读点（int/int64/float64/数字串/切片长度/逗号串项数）。
func scaleCount(v any) (int, bool) {
	switch t := v.(type) {
	case int:
		return t, true
	case int64:
		return int(t), true
	case float64:
		return int(t), true
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(t)); err == nil {
			return n, true
		}
		parts := strings.Split(t, ",")
		n := 0
		for _, p := range parts {
			if strings.TrimSpace(p) != "" {
				n++
			}
		}
		if n > 0 {
			return len(parts), true
		}
	case []any:
		return len(t), true
	case []string:
		return len(t), true
	}
	return 0, false
}

// CheckpointOf 收割点 checkpoint 稿（纯证据投影，调用方持 run 快照与在途投影）：
//   - completed=末次起跑锚之后的真实轨迹行（on + 截断 note；无行则空数组不编造）；
//   - session=该 run+落点节点的最近会话锚（缺席留空，不冒充已拉起）；
//   - remaining=诚实词形（未见完成回执即剩余未收口部分，按工作树/会话日志核对）；
//   - 无任何证据（无轨迹行、无会话锚、无重试）=nil（零翻转，不产空稿）。
//
// 轨迹行是引擎账本事实；「完成度」只陈述账上可见的迁移，不猜会话内部进度。
func CheckpointOf(run RunRecord, records []ServiceSpawnRecord, node string, budget ServiceBudget) map[string]any {
	if node == "" {
		node = serviceNodeNameOf(run.Nodes, run.Phase)
	}
	session := ""
	at := time.Time{}
	for i := len(records) - 1; i >= 0; i-- {
		r := records[i]
		if r.Run != run.Run || r.Node != node {
			continue
		}
		if r.At.After(at) {
			at = r.At
		}
		if strings.TrimSpace(r.Session) != "" {
			session = r.Session
			break
		}
	}
	completed, tail := checkpointCompleted(run.History)
	retries := serviceRetryCount(run.History)
	if len(completed) == 0 && session == "" && retries == 0 {
		return nil
	}
	return map[string]any{
		"word":        CheckpointResumeWord,
		"run":         run.Run,
		"node":        node,
		"phase":       run.Phase,
		"budgetTier":  budget.Tier,
		"budget":      budget.Timeout.String(),
		"session":     session,
		"completed":   completed,
		"completedAt": tail,
		"retryCount":  retries,
		"remaining":   "未见 ServiceSessionCompleted 完成回执——剩余=未收口部分（按工作树/会话日志核对后续跑），不从头重做",
		"noteAt":      stampNano(time.Now()),
	}
}

// checkpointCompleted 末次起跑锚之后的轨迹行（锚本身也记——它是本轮会话的起跑事实）。
func checkpointCompleted(hist []HistoryRow) ([]string, string) {
	start := 0
	for i := len(hist) - 1; i >= 0; i-- {
		if hist[i].On == EdgeServiceSpawn || hist[i].On == EdgeServiceRetry || hist[i].On == EdgeRetryDevelop {
			start = i
			break
		}
	}
	rows := hist[start:]
	if len(rows) > checkpointCompletedMax {
		rows = rows[len(rows)-checkpointCompletedMax:]
	}
	out := make([]string, 0, len(rows))
	tail := ""
	for _, h := range rows {
		line := h.On
		if h.Note != "" {
			line += ": " + h.Note
		}
		if len([]rune(line)) > 160 {
			line = string([]rune(line)[:160]) + "…"
		}
		out = append(out, line)
		tail = h.At
	}
	return out, tail
}

// CheckpointBriefText checkpoint 稿的人话词形（briefing 注入用——会话一眼看懂续跑边界）。
func CheckpointBriefText(cp map[string]any) string {
	if cp == nil {
		return ""
	}
	word, _ := cp["word"].(string)
	node, _ := cp["node"].(string)
	remaining, _ := cp["remaining"].(string)
	completed, _ := cp["completed"].([]string)
	if raw, ok := cp["completed"].([]any); ok {
		for _, v := range raw {
			if s, ok2 := v.(string); ok2 {
				completed = append(completed, s)
			}
		}
	}
	parts := []string{fmt.Sprintf("checkpoint 续跑（%s，节点 %s）：从已完成处继续，不从头重做", word, node)}
	if len(completed) > 0 {
		parts = append(parts, "已完成轨迹："+strings.Join(completed, "；"))
	}
	if remaining != "" {
		parts = append(parts, "剩余："+remaining)
	}
	return strings.Join(parts, "。")
}
