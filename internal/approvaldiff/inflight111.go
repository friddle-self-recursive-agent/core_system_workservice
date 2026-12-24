// inflight111.go —— issue #111 扫描波次合并与在途滤重（2026-11-29 实际 #107-#110 四波重叠教训）：
// 同一 issue 在全系统至多一条非终态修复链；短窗内多波并发只有最新波放行派发，旧波在
// 审批闸 ApprovalRejected→Failed 如实收口（留痕可追溯，不是丢弃）。
//
// 与 #40 dedup40.go 的分工：
//   - #40 在途判据只看 fanout:<parent>:<n> 子流程锚——快速连发时子流程尚未建出（或被环挤出）
//     即漏判，且只在 judge 展示层 defer（无审批闸硬收口）；
//   - #111 把在途判据扩到「任意非终态 run 锚到该 issue」（fanout 子流程锚 + run.Involved
//     的 Repository/...#<n> 锚），并在判定层机械收敛（guardInFlightFixes）+ 在审批闸按
//     短窗合并旧波（supersedingWave → ApprovalRejected）。
//
// 判定形态（judge 文档/判决可见）：在途滤重 / defer(在途) / 波次合并 / ApprovalRejected→Failed。
package approvaldiff

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// DefaultWaveMergeWindow 波次合并短窗（缺省 15m——issue 建议值；Generator.WaveMergeWindow
// 显式非正值时用本值）。窗内仅最新波放行，旧波审批驳回收口。
const DefaultWaveMergeWindow = 15 * time.Minute

// isIssueKey issue 键形态判定（#219 单点）：仅纯数字（非空）才算 issue 号——
// involved/fanout 锚与计划项 key 共用本口径，截断/乱码形态（06-18）一律不认。
func isIssueKey(s string) bool {
	if s == "" {
		return false
	}
	for _, ch := range s {
		if ch < '0' || ch > '9' {
			return false
		}
	}
	return true
}

// issueOfInvolved 从 run.Involved 锚提取 issue 号（Repository/<scope>/<repo>#<n> 形态）。
// 仅接受纯数字后缀，避免把其它 # 载荷误判成 issue；父波 involved=整仓（无 #）→空。
func issueOfInvolved(involved string) string {
	i := strings.LastIndexByte(involved, '#')
	if i < 0 || i == len(involved)-1 {
		return ""
	}
	n := involved[i+1:]
	if !isIssueKey(n) {
		return ""
	}
	return n
}

// inFlightIssueAnchors 在途 issue 锚全集（runs 投影即时查询，零外呼）：
// 任一非终态 run 以两种方式锚到 issue —— ① fanout:<parent>:<n> 子流程 dedup 锚；
// ② run.Involved=Repository/...#<n>（子流程/直连 run 的涉及对象锚）。
// 返回 key(issue 号) → 锚词列表（briefing/判决理由可读可追溯）。
// runs 缺席（nil 或装配层 typed-nil）=空集。
func inFlightIssueAnchors(runs ChildRunReader) map[string][]string {
	return inFlightIssueAnchorsMemo(runs, nil, 0)
}

// suspendedStaleAfter 超龄 suspended 不再计在途的时效界（#459：suspended 是非终态，
// inFlightStatus 恒算在途——僵尸 suspended 派发子流程把 issue 永久锚成 handled，judge
// 每波 defer、永不重下发，收敛死锁（#439-#442 六轮监控实证：三仓零落地却连判
// 「handled，已有带 commit 落地证据」）。挂起超过该窗口的 run 视同死链，放行重判；
// 活批（sweep respawn 预算化后正常批次分钟级收敛）远小于该界，零误放行。
const suspendedStaleAfter = 4 * time.Hour

// nowFunc 可注入时钟（单测用；生产=time.Since）。
var nowFunc = time.Since

// suspendedStale 该子 run 是否为超龄死链（仅 suspended 适用——running/triggered 不设时效界，
// 它们有 sweep respawn/探活提前终态兜底；suspended 曾靠人工 DB 手术清僵尸，此处补机械闸）。
func suspendedStale(c workflow.RunRecord) bool {
	if c.Status != schemelib.RunStatusSuspended || c.StartedAt.IsZero() {
		return false
	}
	return nowFunc(c.StartedAt) > suspendedStaleAfter
}

// inFlightIssueAnchorsMemo #216 聚类兼容版：除 dedup/involved 锚外，非终态簇子 run 的
// 全部簇员也各自算在途（否则同簇 #215 在 #216 子 run 执行期间会被下一波再下发一次）。
// selfRun=#544 本波父 run 序号（>0=排除自身——manual 直触发波 involved 恰落 issue 锚，
// 不排除=judge 把本波当在途链，主题恒 defer 的自指死锁；0=旧口径零翻转）。
func inFlightIssueAnchorsMemo(runs ChildRunReader, memo *workflow.RunMemo, selfRun int64) map[string][]string {
	out := map[string][]string{}
	if !runsReadable(runs) {
		return out
	}
	for _, c := range runsBoundedOrEmpty(runs).Runs {
		if selfRun > 0 && c.Run == selfRun {
			continue
		}
		if !inFlightStatus(c.Status) || suspendedStale(c) { // #459：超龄 suspended 不算在途
			continue
		}
		added := false
		if strings.HasPrefix(c.DedupKey, "fanout:") {
			if k := c.DedupKey[strings.LastIndexByte(c.DedupKey, ':')+1:]; isIssueKey(k) {
				out[k] = append(out[k], c.DedupKey)
				added = true
			}
		}
		if !added {
			if k := issueOfInvolved(c.Involved); k != "" {
				out[k] = append(out[k], fmt.Sprintf("run%d", c.Run))
			}
		}
		if memo == nil {
			continue
		}
		if m := memo.GetMap(c.Run, "planItem"); m != nil {
			anchor := fmt.Sprintf("run%d", c.Run)
			for _, k := range planClusterKeys(m) {
				if !containsString(out[k], anchor) {
					out[k] = append(out[k], anchor)
				}
			}
		}
	}
	return out
}

// planClusterKeys planItem 载荷 → 簇员 issue 号（cluster 形态兼容由 planItem.UnmarshalJSON 承担）。
func planClusterKeys(plan map[string]any) []string {
	raw, ok := plan["cluster"]
	if !ok || raw == nil {
		return nil
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var members []planMember
	if json.Unmarshal(b, &members) != nil {
		return nil
	}
	out := make([]string, 0, len(members))
	for _, m := range members {
		if isIssueKey(m.Key) {
			out = append(out, m.Key)
		}
	}
	return out
}

// containsString 字面量存在判定（在途锚去重用）。
func containsString(xs []string, want string) bool {
	for _, x := range xs {
		if x == want {
			return true
		}
	}
	return false
}

// inFlightDeferReason defer(在途) 判定形态（plan 项 reason 固化——审批 judge 与回帖可见）。
func inFlightDeferReason(key string, anchors []string) string {
	return fmt.Sprintf("judge 在途滤重：issue #%s 已有非终态修复链（%s），本波 defer(在途) 不重复下发",
		key, strings.Join(anchors, ", "))
}

// guardInFlightFixes 判定层机械收敛：judge 仍把已在途 issue 判 fix 时强制改 defer（不依赖
// LLM 自觉），理由固化在途滤重依据。不改 defer/open 项；返回改写数。
// 与 #40 的 re-fix 例外不同：已有在途链时重开/修没修对都应由该链承接，不再另起一条。
func guardInFlightFixes(items []planItem, anchors map[string][]string) int {
	n := 0
	for i := range items {
		if items[i].Action != "fix" {
			continue
		}
		a := anchors[items[i].Key]
		if len(a) == 0 {
			continue
		}
		items[i].Action = "defer"
		items[i].Reason = inFlightDeferReason(items[i].Key, a) + mergeReason(items[i].Reason)
		n++
	}
	return n
}

// supersedingWave 短窗合并判据：本波 run 是否有「更新的、非终态的、同 workflow 同 involved
// 的父波」在窗内——命中=本波为旧波，应在审批闸 ApprovalRejected→Failed 收口；最新波
// （无更新兄弟波）返回 false=正常放行。只比父波（ParentRun=0），子流程不参与波次判定；
// 起始时刻零值（桩/恢复早期 run）=不判，避免误收口。
func supersedingWave(runs ChildRunReader, run workflow.RunRecord, window time.Duration) (workflow.RunRecord, bool) {
	if window <= 0 || run.StartedAt.IsZero() || !runsReadable(runs) {
		return workflow.RunRecord{}, false
	}
	var latest workflow.RunRecord
	for _, c := range runsBoundedOrEmpty(runs).Runs {
		if c.Run <= run.Run || c.ParentRun != 0 || c.Workflow != run.Workflow || c.Involved != run.Involved {
			continue
		}
		if !inFlightStatus(c.Status) || c.StartedAt.IsZero() {
			continue
		}
		delta := c.StartedAt.Sub(run.StartedAt)
		if delta < 0 || delta > window {
			continue
		}
		if latest.Run == 0 || c.Run > latest.Run {
			latest = c
		}
	}
	return latest, latest.Run > 0
}

// waveRejectReason 波次合并驳回形态（审批 DocumentDiff + ApprovalRejected 留痕同源）。
func waveRejectReason(runID, newer int64, window time.Duration) string {
	return fmt.Sprintf("波次合并（在途滤重）：run %d 为短窗 %s 内的旧波，已被更新的在途波 run %d 取代；"+
		"本波 ApprovalRejected→Failed 如实收口，不重复派发（同一 issue 至多一条非终态修复链）",
		runID, window, newer)
}

// waveMergeWindow Generator 上生效的合并窗（显式非正值=缺省 15m）。
func waveMergeWindow(g *Generator) time.Duration {
	if g != nil && g.WaveMergeWindow > 0 {
		return g.WaveMergeWindow
	}
	return DefaultWaveMergeWindow
}
