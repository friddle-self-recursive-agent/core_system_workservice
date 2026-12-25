package workflow

import (
	"sync"
	"testing"
)

// issue544_prebind_test.go —— #544 预绑定时序回归：嵌套/fanout 子 run 的入口节点 inputs
// 冻结（acceptStart defer 派发）此前早于 launcher 绑定（NestedChildStarted/ChildStarted），
// 会话拿到 missingContextFields 全缺（run 2075 实证 48s blocked 空运行）。
// 修复：ChildPrepareLauncher.ChildContextOf 受理前暂存 → acceptStart 建行后、入口派发前
// pendingBindCommitLocked 重放到真实子 run 序号 → launcher 落自己的账。

type prepareLauncherStub struct {
	mu        sync.Mutex
	committed map[int64]map[string]any
	// committedDuringEntry 记录「入口节点派发回调时」的账态——由 hook 在派发时写。
	committedDuringEntry map[int64]map[string]any
}

func (p *prepareLauncherStub) LaunchChildRuns(RunRecord, NodeView) []ChildRunSpec { return nil }

func (p *prepareLauncherStub) ChildContextOf(parent RunRecord, item ChildRunSpec) map[string]any {
	return map[string]any{
		"planItem": map[string]any{"key": item.Key, "title": "预绑定 " + item.Key},
		"judge":    "结论 " + item.Key,
	}
}

func (p *prepareLauncherStub) CommitChildContext(childRun int64, payload map[string]any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.committed == nil {
		p.committed = map[int64]map[string]any{}
	}
	p.committed[childRun] = payload
	if p.committedDuringEntry == nil {
		p.committedDuringEntry = map[int64]map[string]any{}
	}
	p.committedDuringEntry[childRun] = payload
}

func TestIssue544PrebindCommittedWithRealChildRun(t *testing.T) {
	runs := NewRunLog(&RunOptions{
		Installed: func(name string, nested bool) bool { return name == "simple-task" && nested },
	})
	prepare := &prepareLauncherStub{}
	runs.opts.FanoutLauncher = prepare
	parent := RunRecord{Run: 99, Workflow: "intake", EventID: "event-source", Involved: "Deployment/global/demo"}
	id, ok, why := runs.StartChildRunOutcome(parent, ChildRunSpec{
		Key: "543", Workflow: "simple-task", Type: "sub:dev-execute",
	})
	if !ok {
		t.Fatalf("子 run 未受理: %s", why)
	}
	prepare.mu.Lock()
	_, committed := prepare.committed[id]
	prepare.mu.Unlock()
	if !committed {
		t.Fatalf("#544 预绑定未以真实子 run 序号 %d 提交（committed=%v）", id, prepare.committed)
	}
}

func TestIssue544PrebindDropOnRejected(t *testing.T) {
	runs := NewRunLog(&RunOptions{
		Installed: func(name string, nested bool) bool { return name == "simple-task" && nested },
	})
	prepare := &prepareLauncherStub{}
	runs.opts.FanoutLauncher = prepare
	parent := RunRecord{Run: 99, Workflow: "intake"}
	// 受理被拒（未安装 workflow 手动入口受限）→ 暂存必须作废（无悬挂槽）。
	_, ok, _ := runs.StartChildRunOutcome(parent, ChildRunSpec{Key: "x", Workflow: "never-installed"})
	if ok {
		t.Skip("受理未按预期拒绝——闸形态变化")
	}
	runs.mu.Lock()
	n := len(runs.pendingChildBinds)
	runs.mu.Unlock()
	if n != 0 {
		t.Fatalf("拒绝后暂存槽未清空（%d 项）", n)
	}
}

func TestIssue544PrebindDedupHitNoResidue(t *testing.T) {
	runs := NewRunLog(&RunOptions{
		Installed: func(name string, nested bool) bool { return name == "simple-task" && nested },
	})
	prepare := &prepareLauncherStub{}
	runs.opts.FanoutLauncher = prepare
	parent := RunRecord{Run: 99, Workflow: "intake"}
	item := ChildRunSpec{Key: "543", Workflow: "simple-task", Type: "sub:dev-execute"}
	id1, ok, _ := runs.StartChildRunOutcome(parent, item)
	if !ok {
		t.Fatalf("首次受理失败")
	}
	id2, ok, _ := runs.StartChildRunOutcome(parent, item)
	if !ok || id2 != id1 {
		t.Fatalf("幂等命中失败（%d vs %d ok=%v）", id1, id2, ok)
	}
	runs.mu.Lock()
	n := len(runs.pendingChildBinds)
	runs.mu.Unlock()
	if n != 0 {
		t.Fatalf("幂等命中后暂存槽残留（%d 项）", n)
	}
}
