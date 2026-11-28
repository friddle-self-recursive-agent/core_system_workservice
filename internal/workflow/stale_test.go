// stale_test.go —— AwaitingApproval 僵尸 run 回收闸验收（issue #33）：
// rejected/invalid 超 24h 终态化（因由如实留痕）/ 无记录超 72h NeedsHuman 保持挂起且不重复 /
// 活体不误杀（pending/granted/未到阈值/非人审挂起/判定失败）/ 只读报告零改动 / 阈值可调 /
// Advance 拍自动扫面与锁外上报钩子。
package workflow

import (
	"errors"
	"testing"
	"time"
)

// seedStaleRun 种一条人审挂起 run 并回溯其 StartedAt（白盒构造僵尸前置态）。
func seedStaleRun(t *testing.T, runs *RunLog, startedAgo time.Duration, why string) {
	t.Helper()
	seedAdvance(t, runs, "workflows/core-workflow", ReconcileWorkflow, AwaitingApproval, RunSuspended)
	runs.mu.Lock()
	last := &runs.ring[len(runs.ring)-1]
	last.StartedAt = time.Now().Add(-startedAgo)
	last.SuspendWhy = why
	runs.mu.Unlock()
}

func lookupConst(s ApprovalState, err error) StaleApprovalLookup {
	return func(string) (ApprovalState, error) { return s, err }
}

// TestStaleReapRejectedFinalize 审批 rejected 且挂起 ≥24h → 终态 failed，因由如实留痕。
func TestStaleReapRejectedFinalize(t *testing.T) {
	runs := NewRunLog(nil)
	seedStaleRun(t, runs, 30*time.Hour, "")
	rep := runs.ReapStale(time.Now(), lookupConst(ApprovalRejected, nil), DefaultStaleThresholds(), true)
	if rep.Scanned != 1 || rep.Failed != 1 || rep.NeedHuman != 0 || rep.Kept != 0 {
		t.Fatalf("扫面汇总=%+v（欲 scanned=1 failed=1）", rep)
	}
	r := runAt(runs, 0)
	if r.Status != RunFailed || r.Phase != string(Failed) || r.SuspendWhy != SuspendStale {
		t.Fatalf("终态化={%s,%s,%s}（欲 failed/Failed/stale）", r.Status, r.Phase, r.SuspendWhy)
	}
	found := false
	for _, h := range r.History {
		if h.On == EdgeStaleApprovalTimeout && h.Note != "" {
			found = true
		}
	}
	if !found {
		t.Fatalf("终态化应留 stale-approval-timeout 轨迹行（如实因由）：%+v", r.History)
	}
	d := rep.Decisions[0]
	if d.Approval != ApprovalRejected || d.Action != StaleFail || !d.Applied || d.Reason == "" {
		t.Fatalf("判定行=%+v（欲 rejected/fail/applied/有因由）", d)
	}
}

// TestStaleReapInvalidFinalize 审批对象失效（invalid）同 rejected 终态化。
func TestStaleReapInvalidFinalize(t *testing.T) {
	runs := NewRunLog(nil)
	seedStaleRun(t, runs, 25*time.Hour, "")
	rep := runs.ReapStale(time.Now(), lookupConst(ApprovalInvalid, nil), DefaultStaleThresholds(), true)
	if rep.Failed != 1 || runAt(runs, 0).Status != RunFailed {
		t.Fatalf("invalid 应终态化：rep=%+v run=%+v", rep, runAt(runs, 0))
	}
}

// TestStaleReapNeedHumanOnce 无记录超 72h → NeedsHuman 保持挂起 + 一次性上报（不重复刷事件）。
func TestStaleReapNeedHumanOnce(t *testing.T) {
	runs := NewRunLog(nil)
	seedStaleRun(t, runs, 80*time.Hour, "")
	rep := runs.ReapStale(time.Now(), lookupConst(ApprovalNone, nil), DefaultStaleThresholds(), true)
	if rep.Scanned != 1 || rep.NeedHuman != 1 || rep.Failed != 0 {
		t.Fatalf("扫面汇总=%+v（欲 needHuman=1 failed=0）", rep)
	}
	r := runAt(runs, 0)
	if r.Status != RunSuspended || r.Phase != string(AwaitingApproval) || r.SuspendWhy != "" {
		t.Fatalf("NeedsHuman 应保持人审挂起原样：%+v", r)
	}
	if !rep.Decisions[0].Applied || !hasHistoryEdge(r, EdgeStaleNeedHuman) {
		t.Fatalf("首次应落上报标记：%+v", r.History)
	}
	// 第二拍：已上报过的 run 归入 keep（不再计数也不重复上报）——History 标记一次性去重。
	rep2 := runs.ReapStale(time.Now(), lookupConst(ApprovalNone, nil), DefaultStaleThresholds(), true)
	if rep2.NeedHuman != 0 || rep2.Decisions[0].Action != StaleKeep || rep2.Decisions[0].Applied {
		t.Fatalf("重复扫面不应重复上报：rep2=%+v", rep2)
	}
	marks := 0
	for _, h := range runAt(runs, 0).History {
		if h.On == EdgeStaleNeedHuman {
			marks++
		}
	}
	if marks != 1 {
		t.Fatalf("stale-need-human 标记应恰 1 行，得 %d", marks)
	}
}

// TestStaleReapDryRun 只读报告（fail=false）不修改任何 run。
func TestStaleReapDryRun(t *testing.T) {
	runs := NewRunLog(nil)
	seedStaleRun(t, runs, 30*time.Hour, "")
	before := runAt(runs, 0)
	rep := runs.ReapStale(time.Now(), lookupConst(ApprovalRejected, nil), DefaultStaleThresholds(), false)
	if rep.Failed != 0 || rep.Decisions[0].Applied || rep.Decisions[0].Action != StaleFail {
		t.Fatalf("只读报告应只判定不落地：rep=%+v", rep)
	}
	after := runAt(runs, 0)
	if after.Status != before.Status || after.Phase != before.Phase || len(after.History) != len(before.History) {
		t.Fatalf("只读报告不应改写 run：before=%+v after=%+v", before, after)
	}
}

// TestStaleReapNoFalsePositive 活体/非管辖面一律 keep（不误杀）。
func TestStaleReapNoFalsePositive(t *testing.T) {
	cases := []struct {
		name  string
		ago   time.Duration
		why   string
		state ApprovalState
		err   error
		want  string // 空=不进入扫描面
	}{
		{"pending 不到裁决期", 80 * time.Hour, "", ApprovalPending, nil, StaleKeep},
		{"granted 待批准信号续行", 80 * time.Hour, "", ApprovalGranted, nil, StaleKeep},
		{"rejected 未到 24h", 2 * time.Hour, "", ApprovalRejected, nil, StaleKeep},
		{"无记录未到 72h", 48 * time.Hour, "", ApprovalNone, nil, StaleKeep},
		{"判定失败保守（按无记录→只报 NeedsHuman 不终态）", 80 * time.Hour, "", ApprovalNone, errors.New("db down"), "need-human"},
		{"非人审挂起（自审批）", 80 * time.Hour, SuspendSelfApprove, ApprovalRejected, nil, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			runs := NewRunLog(nil)
			seedStaleRun(t, runs, c.ago, c.why)
			rep := runs.ReapStale(time.Now(), lookupConst(c.state, c.err), DefaultStaleThresholds(), true)
			if c.want == "" {
				if rep.Scanned != 0 || rep.Failed != 0 || rep.NeedHuman != 0 {
					t.Fatalf("非管辖面应零扫描：rep=%+v", rep)
				}
				return
			}
			if c.want == StaleKeep && (rep.Kept != 1 || rep.NeedHuman != 0) {
				t.Fatalf("应 keep：rep=%+v", rep)
			}
			if c.want == StaleNeedHuman && rep.NeedHuman != 1 {
				t.Fatalf("应 need-human：rep=%+v", rep)
			}
			if rep.Failed != 0 || rep.Decisions[0].Action != c.want {
				t.Fatalf("动作/终态不符欲 %s：rep=%+v", c.want, rep)
			}
			if runAt(runs, 0).Status != RunSuspended {
				t.Fatalf("keep 不应翻转状态：%+v", runAt(runs, 0))
			}
		})
	}
}

// TestStaleReapCustomThresholds 阈值可覆盖（部署侧可宽可严）。
func TestStaleReapCustomThresholds(t *testing.T) {
	runs := NewRunLog(nil)
	seedStaleRun(t, runs, 5*time.Hour, "")
	rep := runs.ReapStale(time.Now(), lookupConst(ApprovalRejected, nil),
		StaleThresholds{RejectAfter: time.Hour}, true)
	if rep.Failed != 1 {
		t.Fatalf("自定义 1h 阈值应终态化：rep=%+v", rep)
	}
}

// TestStaleReapAdvanceHook Advance 拍自动扫面并在锁外触发 NeedsHuman 上报钩子（一次性）。
func TestStaleReapAdvanceHook(t *testing.T) {
	runs := NewRunLog(&RunOptions{
		StaleApproval: StaleApprovalOptions{Get: lookupConst(ApprovalNone, nil)},
	})
	var got []StaleDecision
	runs.opts.OnStaleNeedHuman = func(d StaleDecision) { got = append(got, d) }
	seedStaleRun(t, runs, 80*time.Hour, "")
	runs.Advance()
	runs.Advance()
	if len(got) != 1 || got[0].Action != StaleNeedHuman || got[0].Run != 1 {
		t.Fatalf("应只上报一次 NeedsHuman：got=%+v", got)
	}
	if runAt(runs, 0).Status != RunSuspended {
		t.Fatalf("NeedsHuman 保持挂起：%+v", runAt(runs, 0))
	}
}
