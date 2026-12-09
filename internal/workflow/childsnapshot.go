// childsnapshot.go —— 扇出-join 子链终态快照投影（issue #32：merge-results 交叉汇总
// 现查子链终态 N+1 的性能修复）。
//
// 语义：join 收敛（父 run 全部 SubRuns 终态）后，把每条子 run 的
// {run,status,phase,decision/summary} 结构化快照一次性落到**父 run 投影**；merge-results
// 只读这份快照，零 Runs.State() 现查。快照承载于父 run.History 的专用标记行（Note=JSON），
// 写穿透由既有 HistoryJSON 侧车承担——重启/回放 runFromRow 恢复 History 后仍可回读。
//
// 零翻转：快照未落/不可解析/空子项=诚实缺席，merge 降级到旧 Runs.State() 现查路径；
// 本文件不新增 RunOptions 能力开关，也不改 fanout.go/run.go 的既有 join 语义。
package workflow

import (
	"encoding/json"
	"strings"
	"time"
)

const (
	// EdgeChildOutcomeSnapshot 父 run 子链终态快照标记行（On 词形=代际判别器，新载荷键）。
	// 行落在父 run.History 上；同 run 幂等覆写（读侧取最后一处标记），写穿透走 HistoryJSON。
	EdgeChildOutcomeSnapshot = "child-outcome-snapshot"

	// ChildDecisionPrefix 子链执行结论词的 history Note 前缀（InnerDone.note2Summary 词形）。
	ChildDecisionPrefix = "decision:"
)

// ChildOutcome 一条子链终态结构化快照（issue #32——merge 交叉汇总的直接消费单元，
// 不再逐条现查子 run）。status 取父 run.SubRuns 的 join 判据（converged/failed）为权威；
// phase/decision/summary 取子 run 投影末态（缺席=空串，诚实留白不编造）。
type ChildOutcome struct {
	Run      int64  `json:"run"`               // 子 run 序号
	ItemKey  string `json:"itemKey,omitempty"` // 计划项键（与父 run.SubRuns 对齐）
	Status   string `json:"status"`            // converged|failed（join 判据同词形）
	Phase    string `json:"phase,omitempty"`   // 子 run 终态相位投影
	Involved string `json:"involved,omitempty"`
	Decision string `json:"decision,omitempty"` // 执行结论词（decision:<词> 还原；空=无判断词）
	Summary  string `json:"summary,omitempty"`  // 末行执行结论注记（空=无摘要）
	Session  string `json:"session,omitempty"`  // 子 run 会话锚（若已回填）

	// InnerNoReply #127：子链因 inner LLM 无回执超时失败（History 有 inner-timeout 行）。
	// 合并报告据此把「inner 无回执」与「代码修复失败」分开计数，避免误判未完成面。
	InnerNoReply bool `json:"innerNoReply,omitempty"`
}

// ChildOutcomeSnapshot 父 run 的 join 终态快照（结构化数组，非全文拼接——供汇总与
// 后续 release 判断直接引用；重启回放后由父 run.History 还原）。
type ChildOutcomeSnapshot struct {
	ParentRun int64          `json:"parentRun"`
	Children  []ChildOutcome `json:"children"`
}

// ───────────────────────── 快照落定（join 收敛点调用） ─────────────────────────

// MaterializeJoinSnapshot join 收敛后把子链终态快照落到父 run 投影（调用方=装配层
// InnerAgent 装饰器，在 merge-results 节点派发前同拍调用；调用方不在 r.mu 内）。
// 返回 (快照, true)=已落定；(零值, false)=未收敛/父 run 缺席/无终态子项，不写不冒充。
//
// 判定口径与 fanoutCompleteLocked 同源：父 run.SubRuns 非空且全为 converged/failed；
// 逐条按 run 序号从环内取子 run 现势投影（phase/involved/decision/summary），子 run
// 被环挤出=这些细节诚实留空但行仍在（join 权威=SubRuns，不依赖回查子 run）。
// 写穿透：快照 JSON 存父 run.History 标记行（同 run 幂等覆写），Store 挂接时 AppendRun。
func (r *RunLog) MaterializeJoinSnapshot(parentRun int64) (ChildOutcomeSnapshot, bool) {
	if r == nil {
		return ChildOutcomeSnapshot{}, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	idx := r.indexOfRunLocked(parentRun)
	if idx < 0 {
		return ChildOutcomeSnapshot{}, false
	}
	run := &r.ring[idx]
	if len(run.SubRuns) == 0 {
		return ChildOutcomeSnapshot{}, false
	}
	snap := ChildOutcomeSnapshot{ParentRun: parentRun, Children: make([]ChildOutcome, 0, len(run.SubRuns))}
	for _, ref := range run.SubRuns {
		status := strings.TrimSpace(ref.Status)
		if status != SubRunConverged && status != SubRunFailed {
			return ChildOutcomeSnapshot{}, false // 有子项未终态=join 未收敛，不落快照
		}
		c := ChildOutcome{Run: ref.Run, ItemKey: ref.ItemKey, Status: status, Session: ref.Session}
		if childIdx := r.indexOfRunLocked(ref.Run); childIdx >= 0 {
			child := &r.ring[childIdx]
			c.Phase, c.Involved = child.Phase, child.Involved
			c.Decision, c.Summary = childOutcomeNarrative(child.History)
			c.InnerNoReply = innerNoReply(child.History) // #127 失败分类取证（重派仍无回执=inner-timeout 行）
		}
		snap.Children = append(snap.Children, c)
	}
	setSnapshotHistoryRow(run, snap)
	if r.opts.Store != nil {
		persistAppend("run 扇出子链终态快照", r.opts.Store.AppendRun(runToRow(*run)))
	}
	return snap, true
}

// JoinSnapshotOf 按父 run 序号定向回读 join 快照（不调用 State()、不扫全环——
// 零现查口径）。缺席/不可解析=ok=false，调用方诚实降级旧路径。返回切片为拷贝，
// 调用方可安全持有。
func (r *RunLog) JoinSnapshotOf(parentRun int64) (ChildOutcomeSnapshot, bool) {
	if r == nil {
		return ChildOutcomeSnapshot{}, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	idx := r.indexOfRunLocked(parentRun)
	if idx < 0 {
		return ChildOutcomeSnapshot{}, false
	}
	return childOutcomeSnapshotFromHistory(r.ring[idx].History)
}

// ───────────────────────── 纯函数（解析/落行，便于回放与单测直验） ─────────────────────────

// setSnapshotHistoryRow 把快照写入 run.History 的标记行（同 run 幂等覆写：已有标记行
// 就地换 Note，否则追加新行——读侧取最后一处，历史重复行不累积）。
func setSnapshotHistoryRow(run *RunRecord, snap ChildOutcomeSnapshot) {
	note := mustJSON(snap)
	for i := range run.History {
		if run.History[i].On == EdgeChildOutcomeSnapshot {
			run.History[i].Note = note
			run.History[i].At = stampNano(time.Now())
			return
		}
	}
	run.History = append(run.History, HistoryRow{
		From: run.Phase, To: run.Phase, On: EdgeChildOutcomeSnapshot, At: stampNano(time.Now()), Note: note,
	})
}

// childOutcomeSnapshotFromHistory 从 run.History 解析快照（回放后可读——HistoryJSON
// 恢复即同源）。取最后一处标记行；父 run 序号不符/无子项/JSON 损坏=缺席。
func childOutcomeSnapshotFromHistory(hist []HistoryRow) (ChildOutcomeSnapshot, bool) {
	for i := len(hist) - 1; i >= 0; i-- {
		if hist[i].On != EdgeChildOutcomeSnapshot || hist[i].Note == "" {
			continue
		}
		var snap ChildOutcomeSnapshot
		if json.Unmarshal([]byte(hist[i].Note), &snap) != nil || len(snap.Children) == 0 {
			return ChildOutcomeSnapshot{}, false
		}
		return snap, true
	}
	return ChildOutcomeSnapshot{}, false
}

// ChildOutcomeSnapshotFromHistory 回放/观测面导出的快照解析（装配层与单测按 run.History
// 直接回读同一口径，不依赖 RunLog 实例）。
func ChildOutcomeSnapshotFromHistory(hist []HistoryRow) (ChildOutcomeSnapshot, bool) {
	return childOutcomeSnapshotFromHistory(hist)
}

// childOutcomeNarrative 子 run 末态注记 → (decision, summary)。decision 取最后一处
// 「decision:<词>」（InnerDone 词形）；summary 取最后一条非空且非 decision 标记的注记
// （如 inner-timeout 等缺口说明）——两条都是诚实投影，缺席=空串。
func childOutcomeNarrative(hist []HistoryRow) (string, string) {
	var decision, summary string
	for i := len(hist) - 1; i >= 0; i-- {
		note := strings.TrimSpace(hist[i].Note)
		if note == "" {
			continue
		}
		if decision == "" && strings.HasPrefix(note, ChildDecisionPrefix) {
			decision = strings.TrimSpace(strings.TrimPrefix(note, ChildDecisionPrefix))
			continue
		}
		if summary == "" {
			summary = note
		}
	}
	return decision, summary
}
