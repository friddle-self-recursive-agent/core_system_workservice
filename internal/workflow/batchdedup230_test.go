// batchdedup230_test.go —— issue #230 验收：批触发事件按 dedupKey 分组，不再被父 run join 误吞。
package workflow

import (
	"testing"
	"time"
)

func batch230Rec(dedup string, at time.Time) TriggerRecord {
	return TriggerRecord{
		Seq: 1, Type: "GhIssueEvent", DedupKey: dedup,
		Involved: "Repository/global/core_system_workservice", Route: "workflows/gh-issue-trigger",
		Owner: "global", ReceivedAt: at,
	}
}

func batch230Bind() ExecutorBinding {
	return ExecutorBinding{Executor: ExecWorkflow, Target: "gh-issue-trigger"}
}

// 验收句 1：连续两次发不同 dedupKey 的批事件，必须各起一个 run。
// 既有的在途父 run 也不能把「另一个批次」join 掉（17:37 零 run 的回归锚）。
func Test230DifferentBatchDedupKeysEachStartRun(t *testing.T) {
	r := NewRunLog(&RunOptions{})
	t0 := time.Date(2026, 12, 1, 17, 37, 0, 0, time.UTC)

	r.StartRun(batch230Rec("batch-incubator-1", t0), batch230Bind())
	r.StartRun(batch230Rec("batch-incubator-2", t0.Add(time.Second)), batch230Bind())

	st := r.State()
	if len(st.Runs) != 2 || st.Started != 2 {
		t.Fatalf("不同 dedupKey 的两条批事件应各起一个 run：runs=%d started=%d", len(st.Runs), st.Started)
	}
	if st.BatchJoined != 0 {
		t.Fatalf("批事件不应走父 run join（issue #230）：batchJoined=%d", st.BatchJoined)
	}
	if st.BatchDeduped != 0 {
		t.Fatalf("不同 dedupKey 不应被分组去重：batchDeduped=%d", st.BatchDeduped)
	}
}

// 验收句 2：同 dedupKey 第二次才应被吞；吞掉必须留下可见计数与最近锚。
func Test230SameBatchDedupKeySwallowedVisible(t *testing.T) {
	r := NewRunLog(&RunOptions{})
	t0 := time.Date(2026, 12, 1, 17, 37, 0, 0, time.UTC)

	r.StartRun(batch230Rec("batch-incubator-1796146700", t0), batch230Bind())
	r.StartRun(batch230Rec("batch-incubator-1796146700", t0.Add(time.Minute)), batch230Bind())

	st := r.State()
	if len(st.Runs) != 1 || st.Started != 1 {
		t.Fatalf("同 dedupKey 窗口内第二次应被吞：runs=%d started=%d", len(st.Runs), st.Started)
	}
	if st.BatchDeduped != 1 {
		t.Fatalf("被吞次数应可见：batchDeduped=%d", st.BatchDeduped)
	}
	if len(st.BatchDedups) != 1 {
		t.Fatalf("最近被吞锚应可见：%+v", st.BatchDedups)
	}
	if got := st.BatchDedups[0]; got.Key != "batch-incubator-1796146700" || got.Type != "GhIssueEvent" {
		t.Fatalf("被吞锚词形不符：%+v", got)
	}
}

// 窗口外同键=下一批（不永吞）；负值窗口=分组去重关断。
func Test230BatchDedupWindowExpiresOrDisabled(t *testing.T) {
	r := NewRunLog(&RunOptions{})
	t0 := time.Date(2026, 12, 1, 17, 37, 0, 0, time.UTC)
	r.StartRun(batch230Rec("batch-incubator-1", t0), batch230Bind())
	r.StartRun(batch230Rec("batch-incubator-1", t0.Add(11*time.Minute)), batch230Bind())
	if st := r.State(); len(st.Runs) != 2 || st.BatchDeduped != 0 {
		t.Fatalf("窗口外同键应放行下一批：runs=%d deduped=%d", len(st.Runs), st.BatchDeduped)
	}

	off := NewRunLog(&RunOptions{ParentDedupWindow: -1})
	off.StartRun(batch230Rec("batch-incubator-1", t0), batch230Bind())
	off.StartRun(batch230Rec("batch-incubator-1", t0.Add(time.Second)), batch230Bind())
	if st := off.State(); len(st.Runs) != 2 || st.BatchDeduped != 0 {
		t.Fatalf("负值窗口应关断分组去重：runs=%d deduped=%d", len(st.Runs), st.BatchDeduped)
	}
}

// 有 issue 尾段的单 issue 事件与 timer 入口保持 #227 join 口径，不被 #230 改坏。
func Test230IssueAnchoredStillJoins(t *testing.T) {
	r := NewRunLog(&RunOptions{})
	t0 := time.Date(2026, 12, 1, 17, 37, 0, 0, time.UTC)
	first := batch230Rec("gh-issue:core_system_workservice:230", t0)
	first.Involved = "Repository/global/core_system_workservice#230"
	r.StartRun(first, batch230Bind())
	second := batch230Rec("gh-issue:core_system_workservice:229", t0.Add(time.Second))
	second.Involved = "Repository/global/core_system_workservice#229"
	r.StartRun(second, batch230Bind())

	if st := r.State(); len(st.Runs) != 1 || st.BatchJoined != 1 {
		t.Fatalf("有 issue 锚仍应 join 同批父 run：runs=%d joined=%d", len(st.Runs), st.BatchJoined)
	}
}
