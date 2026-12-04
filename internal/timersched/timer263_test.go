// timer263_test.go —— #263 定时拍×在途批互斥判据：同 workflow 非终态 timer 批在场 /
// 在途批父（batch-incubator*）非终态 run 在场 → 本拍跳过（不 StartRun），留痕
// note=skipped:已有在途批 + info 事件 dedupKey=timer-skip:<workflow>:<tick>；
// 终态 run 在场=不拦（正常拍继续投递）。
package timersched

import (
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

type fakeRunRows struct{ rows []runtimestore.RunRow }

func (f *fakeRunRows) ListRuns(limit int, since int64) ([]runtimestore.RunRow, error) {
	return f.rows, nil
}

type fakeBus struct{ events []*eventbus.Event }

func (f *fakeBus) Publish(e *eventbus.Event) error {
	f.events = append(f.events, e)
	return nil
}

func timer263Sched(t *testing.T, runs *outcomeRuns, rows *fakeRunRows, ticks *fakeTickSink, esc *fakeBus, now func() time.Time) *Scheduler {
	t.Helper()
	repo := &fakeRepo{objs: []*repository.Object{
		{Kind: "Workflow", Scope: "global", Name: "gh-issue-trigger", Content: wfDoc("{enabled: true, interval: 10m}")},
	}}
	s := newSched(repo, runs, now)
	s.SetTriggerSink(ticks)
	s.SetEscalator(esc)
	s.SetRunStore(rows)
	if n := s.Scan(); n != 1 {
		t.Fatalf("条目数=1，got=%d", n)
	}
	return s
}

func runRow(run int64, wf, typ, status, phase string, phases []string) runtimestore.RunRow {
	return runtimestore.RunRow{Run: run, Workflow: wf, Type: typ, Status: status, Phase: phase, PhasesJSON: "[]"}
}

func TestTimerTickSkippedWhenBatchInFlight(t *testing.T) {
	base := time.Date(2026, 12, 3, 8, 0, 0, 0, time.UTC)
	cur := base
	runs := &outcomeRuns{outcome: workflow.StartOutcome{Accepted: true, RunID: 1}}
	ticks := &fakeTickSink{}
	esc := &fakeBus{}
	// 同 workflow 非终态 timer 批（running 中途）在途。
	rows := &fakeRunRows{rows: []runtimestore.RunRow{runRow(9, "gh-issue-trigger", TickType, workflow.RunRunning, "Working", nil)}}
	s := timer263Sched(t, runs, rows, ticks, esc, func() time.Time { return cur })

	cur = base.Add(10 * time.Minute)
	s.tick(cur)
	if len(runs.runs) != 0 {
		t.Fatalf("在途批在场应跳过 StartRun，got %d 次", len(runs.runs))
	}
	if len(ticks.notes) != 1 || !strings.Contains(ticks.notes[0], "skipped:已有在途批") || !strings.Contains(ticks.notes[0], "run=9") {
		t.Fatalf("跳过拍应留可见原因：%v", ticks.notes)
	}
	if len(esc.events) != 1 {
		t.Fatalf("跳过应发一条 info 事件，got=%d", len(esc.events))
	}
	e := esc.events[0]
	if e.Type != "Escalate" || e.Level != "info" || e.Involved != "Workflow/global/gh-issue-trigger" ||
		e.DedupKey != "timer-skip:global/gh-issue-trigger:"+cur.UTC().Format(time.RFC3339Nano) {
		t.Fatalf("timer-skip 事件词形不符：%+v", e)
	}
	// 终态后下一拍恢复投递。
	rows.rows = []runtimestore.RunRow{runRow(9, "gh-issue-trigger", TickType, workflow.RunConverged, "Reporting", []string{"Idle", "Reporting"})}
	cur = base.Add(20 * time.Minute)
	s.tick(cur)
	if len(runs.runs) != 1 {
		t.Fatalf("终态后应恢复投递，got=%d", len(runs.runs))
	}
	if len(ticks.notes) != 2 || ticks.notes[1] == ticks.notes[0] {
		t.Fatalf("恢复拍应正常受理留痕：%v", ticks.notes)
	}
}

func TestTimerTickSkippedByBatchParent(t *testing.T) {
	base := time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
	cur := base
	runs := &outcomeRuns{}
	ticks := &fakeTickSink{}
	esc := &fakeBus{}
	// 在途批父：batch-incubator 孵化批（suspended 等人审——非终态）。
	rows := &fakeRunRows{rows: []runtimestore.RunRow{
		runRow(3, "batch-incubator-20261203", "GhIssueEvent", workflow.RunSuspended, "Awaiting", nil),
	}}
	s := timer263Sched(t, runs, rows, ticks, esc, func() time.Time { return cur })
	cur = base.Add(10 * time.Minute)
	s.tick(cur)
	if len(runs.runs) != 0 {
		t.Fatalf("在途批父在场应跳过，got %d 次", len(runs.runs))
	}
	if len(ticks.notes) != 1 || !strings.Contains(ticks.notes[0], "batch-incubator") {
		t.Fatalf("跳过原因应点名批父：%v", ticks.notes)
	}
}

func TestRunRowTerminalShapes(t *testing.T) {
	cases := []struct {
		row  runtimestore.RunRow
		want bool
	}{
		{runtimestore.RunRow{Status: workflow.RunFailed}, true},
		{runtimestore.RunRow{Status: workflow.RunConverged}, true},
		{runtimestore.RunRow{Status: workflow.RunRunning, Phase: "Reporting", PhasesJSON: `["Working","Reporting"]`}, true},
		{runtimestore.RunRow{Status: workflow.RunRunning, Phase: "Working", PhasesJSON: `["Working","Reporting"]`}, false},
		{runtimestore.RunRow{Status: workflow.RunSuspended}, false},
		{runtimestore.RunRow{Status: workflow.RunTriggered}, false},
	}
	for i, c := range cases {
		if got := runRowTerminal(c.row); got != c.want {
			t.Fatalf("case %d terminal=%v want=%v（row=%+v）", i, got, c.want, c.row)
		}
	}
}
