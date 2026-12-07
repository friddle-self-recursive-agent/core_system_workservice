// runof340_test.go —— #340 二段：RunOf 按 run 序号读投影（嵌套链锚上溯的读源）。
package workflow

import "testing"

func TestRunOf340(t *testing.T) {
	runs := NewRunLog(nil)
	rec := RunRecord{Run: 5, Involved: "Repository/global/core_system_workservice#337", ParentRun: 4}
	runs.mu.Lock()
	runs.ring = append(runs.ring, rec)
	runs.mu.Unlock()
	got, ok := runs.RunOf(5)
	if !ok || got.Run != 5 || got.Involved != rec.Involved || got.ParentRun != 4 {
		t.Fatalf("RunOf(5) 应返回环内投影，实际 ok=%v %+v", ok, got)
	}
	if _, ok := runs.RunOf(6); ok {
		t.Fatal("环外 run 应缺席（ok=false）")
	}
}
