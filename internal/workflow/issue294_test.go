// issue294_test.go —— #294 验收锚定测试：
//  1. fanout 零子行 join 超时闸：fanout-spawn 后零子行落库超阈值 → 父 run failed 收口 +
//     Escalate（不冒充在途——run 26751-26780 世代 21 run 卡 53min 实证回归）；
//  2. blocked 因由持久账：同 (involved, 词形) 窗口内重复升级收敛为一条 Escalate；
//     重启（NewRunLog 同 Store）后账仍在；
//  3. avoidRepeatFix 缺省翻 false（声明与行为一致——执行面无消费点不再声明真值）；
//  4. inner 重派幂等：迟到/跨代回执按 requestId 丢弃，不接管重派后的执行窗口。
package workflow

import (
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
)

// Test294FanoutZeroSubJoinTimeout 零子行 join 超时闸收口。
func Test294FanoutZeroSubJoinTimeout(t *testing.T) {
	var escalated []string
	runs := NewRunLog(&RunOptions{OnEscalate: func(_ RunRecord, reason, _, _ string) {
		escalated = append(escalated, reason)
	}})
	now := time.Now()
	parent := RunRecord{ // run 26751 词形：fanout-spawn 已落、零 SubRuns、零子行零升级留痕
		Run: 26751, Workflow: "gh-issue-trigger", Phase: "Executing",
		Status: RunSuspended, SuspendWhy: SuspendFanout,
		History: []HistoryRow{{From: "Planning", To: "Executing", On: EdgeFanoutSpawn,
			At: stampNano(now.Add(-53 * time.Minute)), Note: "nested:builtin-devops-core"}},
	}
	runs.mu.Lock()
	runs.ring = []RunRecord{parent}
	runs.mu.Unlock()

	runs.Advance()
	st := runs.State()
	got := st.Runs[len(st.Runs)-1]
	if got.Status != RunFailed {
		t.Fatalf("零子行 join 超时应失败终态收口，得 %s/%s", got.Status, got.SuspendWhy)
	}
	sawBudget := false
	for _, h := range got.History {
		if h.On == EdgeFanoutBudget && strings.Contains(h.Note, "零子行") {
			sawBudget = true
		}
	}
	if !sawBudget {
		t.Fatalf("应落 fanout-budget 留痕行（Note=零子行因由），得 %+v", got.History)
	}
	if len(escalated) != 1 {
		t.Fatalf("应 Escalate 一条（不静默不冒充在途），得 %d", len(escalated))
	}
	if st.FanoutZeroJoinTimedOut != 1 {
		t.Fatalf("FanoutZeroJoinTimedOut 计数应=1，得 %d", st.FanoutZeroJoinTimedOut)
	}

	// 阈值内不误杀：新 run 刚落 fanout-spawn（<10min）→ 不收口不升级。
	fresh := parent
	fresh.Run = 26800
	fresh.Status = RunSuspended
	fresh.History = []HistoryRow{{From: "Planning", To: "Executing", On: EdgeFanoutSpawn, At: stampNano(now.Add(-time.Minute))}}
	runs.mu.Lock()
	runs.ring = []RunRecord{fresh}
	runs.mu.Unlock()
	runs.Advance()
	if got := runs.State().Runs[len(runs.State().Runs)-1]; got.Status != RunSuspended || got.SuspendWhy != SuspendFanout {
		t.Fatalf("阈值内零子行 run 不应收口，得 %s/%s", got.Status, got.SuspendWhy)
	}
}

// Test294BlockedLedgerDedupAndRestart blocked 因由持久账：窗口内收敛 + 重启续账。
func Test294BlockedLedgerDedupAndRestart(t *testing.T) {
	store, err0 := runtimestore.Open("sqlite", "")
	if err0 != nil {
		t.Fatalf("打开内存 sqlite: %v", err0)
	} // sqlite 进程内库（持久面同接口，重启=新 RunLog 同 store 续账）
	var escalated int
	build := func() *RunLog {
		esc := 0
		_ = esc
		return NewRunLog(&RunOptions{Store: store, OnEscalate: func(_ RunRecord, _, _, _ string) {
			escalated++
		}})
	}
	runs := build()
	// 第一条：放行并记账。
	if !runs.escalateAllowed("Repository/global/repo", "blocked：无 worktree 可审（run 123）", time.Now()) {
		t.Fatal("首条升级应放行")
	}
	// 同 involved 同词形（数字差异归一后同键）：收敛。
	if runs.escalateAllowed("Repository/global/repo", "blocked：无 worktree 可审（run 456）", time.Now().Add(time.Minute)) {
		t.Fatal("窗口内同词形升级应收敛")
	}
	// 不同 involved：放行。
	if !runs.escalateAllowed("Repository/global/other", "blocked：无 worktree 可审（run 456）", time.Now().Add(time.Minute)) {
		t.Fatal("不同 involved 不互踩，应放行")
	}
	if escalated != 0 {
		t.Fatalf("escalateAllowed 是过滤点，直接计数应为 0（回调面测试见 advance 路径），得 %d", escalated)
	}
	// 重启（同 Store 新 RunLog）：账在——窗口内同词形仍收敛。
	reborn := build()
	if reborn.escalateAllowed("Repository/global/repo", "blocked：无 worktree 可审（run 789）", time.Now().Add(2*time.Minute)) {
		t.Fatal("重启后窗口内同词形仍应收敛（持久账续账）")
	}
	// 窗口外：放行并推进锚。
	if !reborn.escalateAllowed("Repository/global/repo", "blocked：无 worktree 可审（run 999）", time.Now().Add(31*time.Minute)) {
		t.Fatal("窗口外同词形应放行（新升级代次）")
	}
	rows, err := store.(interface {
		ListBlocked() ([]runtimestore.BlockedRow, error)
	}).ListBlocked()
	if err != nil || len(rows) == 0 {
		t.Fatalf("持久账应落行，rows=%d err=%v", len(rows), err)
	}
	found := false
	for _, row := range rows {
		if row.Involved == "Repository/global/repo" && row.Count >= 3 {
			found = true
		}
	}
	if !found {
		t.Fatalf("同键计数应累计（含收敛重复），得 %+v", rows)
	}
}

// Test294AvoidRepeatFixDefaultFalse 声明与行为一致（执行面无消费点=缺省 false）。
func Test294AvoidRepeatFixDefaultFalse(t *testing.T) {
	if DefaultBrakes.AvoidRepeatFix {
		t.Fatal("avoidRepeatFix 执行面无消费点，缺省应为 false（#294-3 声明与行为一致）")
	}
}

// Test294InnerDoneKeyedStaleReceipt 迟到/跨代回执按 requestId 丢弃。
func Test294InnerDoneKeyedStaleReceipt(t *testing.T) {
	runs := NewRunLog(&RunOptions{})
	now := time.Now()
	run := RunRecord{
		Run: 9001, Workflow: "gh-issue-trigger", Phase: "Analyzing",
		Status: RunSuspended, SuspendWhy: SuspendInner,
		History: []HistoryRow{{From: "Analyzing", To: "Analyzing", On: EdgeInnerSpawn,
			At: stampNano(now.Add(-20 * time.Minute)), Evidence: InnerRequestID(run0(9001, "batch-judge"), node0("batch-judge"))}},
	}
	runs.mu.Lock()
	runs.ring = []RunRecord{run}
	runs.mu.Unlock()

	// 跨代键（重派后的新键域）=迟到回执，丢弃。
	if runs.InnerDoneKeyed(9001, "inner:9001:other-node", "", "decision:proceed") {
		t.Fatal("键不符的迟到回执应零作用")
	}
	if got := runs.State().Runs[0]; got.Status != RunSuspended || got.SuspendWhy != SuspendInner {
		t.Fatalf("迟到回执不得接管执行窗口，得 %s/%s", got.Status, got.SuspendWhy)
	}
	// 同键回执=正常续行。
	if !runs.InnerDoneKeyed(9001, lastInnerDispatchKey(runs.State().Runs[0].History), "", "decision:proceed") {
		t.Fatal("同键回执应续行")
	}
	if got := runs.State().Runs[0]; got.Status != RunRunning {
		t.Fatalf("同键回执后续行 running，得 %s", got.Status)
	}
	// 无键（旧词形）=既有行为面零翻转：再次回执非挂起态=幂等 noop。
	if runs.InnerDoneKeyed(9001, "", "", "") {
		t.Fatal("非挂起态回执应幂等 noop")
	}
}

// run0/node0 测试辅助（InnerRequestID 需要 RunRecord/NodeView 词形）。
func run0(id int64, name string) RunRecord { return RunRecord{Run: id, Workflow: name} }
func node0(name string) NodeView           { return NodeView{Name: name} }
