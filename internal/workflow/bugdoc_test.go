// bugdoc_test.go —— BugDoc invalidate 收尾机读锚（T-ENG-01，workflow.md BugDoc invalidate 节）：
// 缺省路径=标记失效（不是删除）；cleanTempBugDoc=false=keep；同 run 幂等。
package workflow

import (
	"testing"
	"time"
)

func bugDocSpec(t *testing.T, regression string) DocsSpecs {
	t.Helper()
	doc := `kind: Workflow
metadata: {name: circ-wf, scope: global}
spec:
  phases:
    - {name: report-archive, phase: Reporting, title: "8. 总结归档", unit: session}
  regression:
` + regression
	return DocsSpecs{Lookup: func(name string) ([]byte, bool) {
		if name == "circ-wf" {
			return []byte(doc), true
		}
		return nil, false
	}}
}

func bugDocRun(r *RunLog) {
	r.StartRun(TriggerRecord{
		Seq: 1, Route: "workflows/circ-wf", Source: "connector", Type: "BugReport",
		Involved: "BugDoc/global/bug-42", ReceivedAt: time.Now(),
	}, ExecutorBinding{})
}

// TestBugDocInvalidateDefault 缺省（无声明）→ invalidate：收束拍回调 + history 轨迹行 + 幂等。
func TestBugDocInvalidateDefault(t *testing.T) {
	ds := bugDocSpec(t, "    statusWriteback: true")
	var refs []string
	r := NewRunLog(&RunOptions{Specs: ds})
	r.opts.OnBugDocInvalidate = func(run RunRecord, ref string) { refs = append(refs, ref) }
	bugDocRun(r)
	for i := range r.ring {
		r.ring[i].Status = RunConverged
	}
	var q []CircuitBreakNote
	var ref, ref2 string
	r.mu.Lock()
	r.circuitSweepLocked(&q)
	ref = r.bugDocInvalidateLocked(&r.ring[0])
	ref2 = r.bugDocInvalidateLocked(&r.ring[0]) // 重入=幂等（轨迹行已落，零二次回调词形）
	r.mu.Unlock()
	if ref == "" || ref2 != "" {
		t.Fatalf("收束拍应返回引用且重入幂等：ref=%q ref2=%q", ref, ref2)
	}
	if ref != "BugDoc/global/bug-42" {
		t.Fatalf("引用词形不符：%q", ref)
	}
	r.opts.OnBugDocInvalidate(r.ring[0], ref) // Advance 出锁回调同形
	if len(refs) != 1 || refs[0] != "BugDoc/global/bug-42" {
		t.Fatalf("缺省路径应回调 invalidate 一次：refs=%v", refs)
	}
	found := false
	for _, h := range r.ring[0].History {
		if h.On == EdgeBugDocInvalidated {
			found = true
		}
	}
	if !found {
		t.Fatal("应落 bugdoc-invalidated 轨迹行（幂等锚+可见性）")
	}
}

// TestBugDocPolicyKeep cleanTempBugDoc=false → keep：收束零回调零轨迹行。
func TestBugDocPolicyKeep(t *testing.T) {
	ds := bugDocSpec(t, "    cleanTempBugDoc: false")
	var refs []string
	r := NewRunLog(&RunOptions{Specs: ds})
	r.opts.OnBugDocInvalidate = func(run RunRecord, ref string) { refs = append(refs, ref) }
	bugDocRun(r)
	for i := range r.ring {
		r.ring[i].Status = RunConverged
	}
	r.mu.Lock()
	r.bugDocInvalidateLocked(&r.ring[0])
	r.mu.Unlock()
	if len(refs) != 0 {
		t.Fatalf("keep 不应回调：refs=%v", refs)
	}
}

// TestBugDocPolicyMapping 投影映射：cleanTempBugDoc=true 旧词形 delete → invalidate（裁定=
// 标记失效不删除）；非 BugDoc involved=零作用。
func TestBugDocPolicyMapping(t *testing.T) {
	ds := bugDocSpec(t, "    cleanTempBugDoc: true")
	view := ds.ResolveSpec("circ-wf")
	if view.BugDocPolicy != "invalidate" {
		t.Fatalf("cleanTempBugDoc=true 应投影 invalidate（不再是 delete），实得 %q", view.BugDocPolicy)
	}
	// involved 非 BugDoc 引用：零回调。
	var refs []string
	r := NewRunLog(&RunOptions{Specs: ds})
	r.opts.OnBugDocInvalidate = func(run RunRecord, ref string) { refs = append(refs, ref) }
	r.StartRun(TriggerRecord{
		Seq: 2, Route: "workflows/circ-wf", Source: "connector", Type: "BugReport",
		Involved: "Repository/global/core_system#7", ReceivedAt: time.Now(),
	}, ExecutorBinding{})
	r.mu.Lock()
	if ref := r.bugDocInvalidateLocked(&r.ring[0]); ref != "" {
		t.Fatalf("非 BugDoc involved 应零作用，得 %q", ref)
	}
	r.mu.Unlock()
	if len(refs) != 0 {
		t.Fatalf("非 BugDoc involved 不应回调：refs=%v", refs)
	}
}
