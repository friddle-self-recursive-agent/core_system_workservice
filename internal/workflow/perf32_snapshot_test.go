// perf32_snapshot_test.go —— issue #32：join 子链终态快照落定/持久化/回放回放验收。
// 单测证明：join 收敛时结构化快照落到父 run 投影（History 侧车），重启回放仍可读，
// 未收敛不冒充落定，零翻转降级面留给 approvaldiff 侧验证。
package workflow

import (
	"fmt"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
)

// perf32Fixture 建一个父 run + N 个终态子 run，并把 SubRuns 回填父投影。
// 直接操作 ring 仅为构造测试投影（与 fanout 回填同词形，不触达 join 迁移语义）。
func perf32Fixture(t *testing.T, n int) (*RunLog, runtimestore.Store) {
	t.Helper()
	store, err := runtimestore.Open("sqlite", "")
	if err != nil {
		t.Fatalf("sqlite store 构建失败: %v", err)
	}
	runs := NewRunLog(&RunOptions{Store: store})
	runs.StartRun(TriggerRecord{Seq: 1, Type: "manual", Route: "workflows/perf32-parent", ReceivedAt: time.Now()},
		ExecutorBinding{Executor: ExecWorkflow, Target: "perf32-parent"})
	refs := make([]SubRunRef, 0, n)
	for i := 0; i < n; i++ {
		runs.StartRun(TriggerRecord{Seq: int64(i + 2), Type: "sub:plan-item", Route: "workflows/perf32-parent",
			DedupKey: fmt.Sprintf("fanout:1:k%d", i+1), ReceivedAt: time.Now(), ParentRun: 1},
			ExecutorBinding{Executor: ExecWorkflow, Target: "perf32-parent"})
		refs = append(refs, SubRunRef{Run: int64(i + 2), ItemKey: fmt.Sprintf("k%d", i+1), Status: SubRunConverged})
	}
	runs.AttachSubRuns(1, refs)
	// 子 run 终态注记（decision/summary 源，模拟 InnerDone.note2Summary 词形）。
	runs.mu.Lock()
	for i := 0; i < n; i++ {
		child := &runs.ring[i+1]
		child.Phase = "Reporting"
		child.History = append(child.History,
			HistoryRow{On: EdgeInnerResume, Note: "decision:" + map[bool]string{true: "defer", false: "fix"}[i%2 == 0]},
			HistoryRow{On: "child-note", Note: fmt.Sprintf("子链 %d 完成摘要", i+1)})
	}
	runs.mu.Unlock()
	return runs, store
}

// TestPerf32JoinSnapshotMaterializeAndReplay N 项计划 join 收敛后快照内容正确、
// 写穿透持久化、换个 RunLog 实例回放仍能读到同一份快照（零现查读面）。
func TestPerf32JoinSnapshotMaterializeAndReplay(t *testing.T) {
	const n = 13
	runs, store := perf32Fixture(t, n)
	snap, ok := runs.MaterializeJoinSnapshot(1)
	if !ok || snap.ParentRun != 1 || len(snap.Children) != n {
		t.Fatalf("join 快照应落定 %d 子项，得 ok=%v snap=%+v", n, ok, snap)
	}
	for i, c := range snap.Children {
		if c.Run != int64(i+2) || c.ItemKey != fmt.Sprintf("k%d", i+1) {
			t.Fatalf("子项序/键错位: %+v", c)
		}
		if c.Status != SubRunConverged || c.Phase != "Reporting" {
			t.Fatalf("子项终态投影错误: %+v", c)
		}
		if c.Decision == "" || c.Summary == "" {
			t.Fatalf("子项 decision/summary 应随快照落定: %+v", c)
		}
	}
	// 父 run 投影侧车行在册（HistoryJSON 写穿透——SQLite upsert 取最新词形）。
	rows, err := store.ListRuns(10, 0)
	if err != nil || len(rows) == 0 {
		t.Fatalf("Store 回读失败: rows=%d err=%v", len(rows), err)
	}
	var parentRow *runtimestore.RunRow
	for i := range rows {
		if rows[i].Run == 1 {
			parentRow = &rows[i]
		}
	}
	if parentRow == nil {
		t.Fatal("父 run 投影行未落 Store")
	}
	restored := runFromRow(*parentRow)
	if _, found := ChildOutcomeSnapshotFromHistory(restored.History); !found {
		t.Fatalf("父 run 回放 History 缺快照标记行: %+v", restored.History)
	}
	// 换实例回放：不落任何新 run，只读 Store 恢复的父投影。
	replayed := NewRunLog(&RunOptions{Store: store})
	got, found := replayed.JoinSnapshotOf(1)
	if !found || got.ParentRun != 1 || len(got.Children) != n {
		t.Fatalf("回放后快照不可读: found=%v got=%+v", found, got)
	}
	if got.Children[0].Decision != snap.Children[0].Decision || got.Children[n-1].Summary != snap.Children[n-1].Summary {
		t.Fatalf("回放快照内容漂移: snap=%+v got=%+v", snap, got)
	}
}

// TestPerf32JoinSnapshotNotConvergedNotMaterialized 有子项未终态时拒绝落快照
// （join 未收敛不冒充完成；merge 侧自然降级旧现查）。
func TestPerf32JoinSnapshotNotConvergedNotMaterialized(t *testing.T) {
	runs, _ := perf32Fixture(t, 3)
	runs.mu.Lock()
	runs.ring[0].SubRuns[1].Status = SubRunSpawned // 一条子项回退未终态
	runs.mu.Unlock()
	if _, ok := runs.MaterializeJoinSnapshot(1); ok {
		t.Fatal("未收敛的 join 不应落子链终态快照")
	}
	if _, found := runs.JoinSnapshotOf(1); found {
		t.Fatal("未落快照不应被回读命中（诚实缺席）")
	}
}

// TestPerf32JoinSnapshotIdempotent 同父 run 重复落定幂等覆写（不重复堆标记行）。
func TestPerf32JoinSnapshotIdempotent(t *testing.T) {
	runs, _ := perf32Fixture(t, 2)
	if _, ok := runs.MaterializeJoinSnapshot(1); !ok {
		t.Fatal("首次落定失败")
	}
	if _, ok := runs.MaterializeJoinSnapshot(1); !ok {
		t.Fatal("二次落定失败")
	}
	marks := 0
	runs.mu.Lock()
	for _, h := range runs.ring[0].History {
		if h.On == EdgeChildOutcomeSnapshot {
			marks++
		}
	}
	runs.mu.Unlock()
	if marks != 1 {
		t.Fatalf("快照标记行应幂等覆写为 1 处，得 %d", marks)
	}
}
