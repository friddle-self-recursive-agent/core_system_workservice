// nodeexecute_boot_test.go —— issue #362 启动恢复重派验收：进程重启打断 nodeExecute 执行
// goroutine 后，恢复装载（NewRunLog+Store）须对 suspended/suspendWhy=nodeExecute 的 run
// 重发一次 RunNode；无命中/Runner 缺席=零翻转。
package workflow

import (
	"sync"
	"testing"
	"time"
)

type bootRedoRunner struct {
	mu   sync.Mutex
	seen []RunRecord
}

func (f *bootRedoRunner) RunNode(run RunRecord, _ NodeView) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seen = append(f.seen, run)
}

func TestBootRedispatchSuspendedNodeExecute(t *testing.T) {
	runner := &fakeNodeExecRunner{}
	store := newTestStore(t)
	first := NewRunLog(&RunOptions{Specs: SpecFunc(func(string) SpecView { return nodeExecSpec }), NodeExecuteRunner: runner, Store: store})
	first.StartRun(nodeExecRunRec(), ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/dev-loop"})
	first.Advance()
	st := first.State()
	last := st.Runs[len(st.Runs)-1]
	if last.Status != RunSuspended || last.SuspendWhy != SuspendNodeExecute {
		t.Fatalf("前置挂起态不符：%s/%s", last.Status, last.SuspendWhy)
	}

	// 模拟重启：同 Store 重建 RunLog（执行 goroutine 已随旧进程死亡）→ 须重派 RunNode。
	redo := &bootRedoRunner{}
	NewRunLog(&RunOptions{Specs: SpecFunc(func(string) SpecView { return nodeExecSpec }), NodeExecuteRunner: redo, Store: store})
	deadline := time.Now().Add(2 * time.Second)
	for len(redo.seen) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if len(redo.seen) != 1 {
		t.Fatalf("重启后重派次数=%d，欲 1", len(redo.seen))
	}
	if redo.seen[0].Run != last.Run || redo.seen[0].Phase != "Executing" {
		t.Fatalf("重派 run 锚不符：run=%d phase=%s，欲 run=%d Executing", redo.seen[0].Run, redo.seen[0].Phase, last.Run)
	}
	// 留痕行：history 尾应含 on=nodeExecute-run（重启重派注记）。
	after := NewRunLog(&RunOptions{Specs: SpecFunc(func(string) SpecView { return nodeExecSpec }), NodeExecuteRunner: redo, Store: store}).State()
	var found bool
	for _, h := range after.Runs[len(after.Runs)-1].History {
		if h.On == EdgeNodeExecuteRun && h.Note != "" {
			found = true
		}
	}
	if !found {
		t.Fatalf("重派留痕行缺席（on=nodeExecute-run 带 Note）")
	}
}

func TestBootRedispatchNilRunnerZeroFlip(t *testing.T) {
	store := newTestStore(t)
	first := NewRunLog(&RunOptions{Specs: SpecFunc(func(string) SpecView { return nodeExecSpec }), NodeExecuteRunner: &fakeNodeExecRunner{}, Store: store})
	first.StartRun(nodeExecRunRec(), ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/dev-loop"})
	first.Advance()
	// Runner 缺席=零翻转：不 panic、run 照旧挂起（诚实降级）。
	runs := NewRunLog(&RunOptions{Specs: SpecFunc(func(string) SpecView { return nodeExecSpec }), Store: store})
	st := runs.State()
	last := st.Runs[len(st.Runs)-1]
	if last.Status != RunSuspended || last.SuspendWhy != SuspendNodeExecute {
		t.Fatalf("缺席重派后状态被改：%s/%s", last.Status, last.SuspendWhy)
	}
}
