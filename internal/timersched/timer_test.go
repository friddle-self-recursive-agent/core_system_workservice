package timersched

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// fakeRepo 内存 Workflow 文档库（Scan 读面）。
type fakeRepo struct{ objs []*repository.Object }

func (f *fakeRepo) List(_ context.Context, kind, _ string) ([]*repository.Object, error) {
	if kind != "Workflow" {
		return nil, nil
	}
	return f.objs, nil
}

type fakeRuns struct {
	runs []struct {
		rec workflow.TriggerRecord
		b   workflow.ExecutorBinding
	}
}

func (f *fakeRuns) StartRun(rec workflow.TriggerRecord, b workflow.ExecutorBinding) {
	f.runs = append(f.runs, struct {
		rec workflow.TriggerRecord
		b   workflow.ExecutorBinding
	}{rec, b})
}

func wfDoc(timer string) []byte {
	raw := "metadata:\n  name: gh-issue-trigger\nspec:\n  phases: [Idle]\n"
	if timer != "" {
		raw += "  triggers:\n    timer: " + timer + "\n"
	}
	return []byte(raw)
}

func TestParseTimerDecl(t *testing.T) {
	decl, ok := ParseTimerDecl(wfDoc("{enabled: true, interval: 10m, cron: \"*/10 * * * *\", resync: 10m}"))
	if !ok || !decl.Enabled || decl.Interval != 10*time.Minute || decl.Cron == "" || decl.Resync != 10*time.Minute {
		t.Fatalf("enabled 全词形解析不符：ok=%v decl=%+v", ok, decl)
	}
	if _, ok := ParseTimerDecl(wfDoc("{interval: 10m}")); ok {
		t.Fatal("未显式 enabled=不入账（缺省关断）")
	}
	if _, ok := ParseTimerDecl(wfDoc("{enabled: false, interval: 10m}")); ok {
		t.Fatal("enabled:false=不入账")
	}
	if _, ok := ParseTimerDecl(wfDoc("{enabled: true, interval: notaduration}")); ok {
		t.Fatal("interval 非法=不入账（诚实降级不发明缺省周期）")
	}
	if _, ok := ParseTimerDecl([]byte("metadata:\n  name: x\n")); ok {
		t.Fatal("无 triggers 声明=不入账")
	}
}

func newSched(repo ListSource, runs RunSink, now func() time.Time) *Scheduler {
	s := New(repo, runs, func(f string, a ...any) { _ = fmt.Sprintf(f, a...) })
	if now != nil {
		s.now = now
	}
	return s
}

func TestSchedulerFiresDueEntries(t *testing.T) {
	base := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	cur := base
	repo := &fakeRepo{objs: []*repository.Object{
		{Kind: "Workflow", Scope: "global", Name: "gh-issue-trigger", Content: wfDoc("{enabled: true, interval: 10m}")},
		{Kind: "Workflow", Scope: "global", Name: "no-timer", Content: wfDoc("")},
		{Kind: "Workflow", Scope: "global", Name: "off-timer", Content: wfDoc("{enabled: false, interval: 10m}")},
	}}
	runs := &fakeRuns{}
	s := newSched(repo, runs, func() time.Time { return cur })
	if n := s.Scan(); n != 1 {
		t.Fatalf("条目数=1（只有 enabled+interval 合法声明入账），got=%d", n)
	}
	s.tick(base) // 入账拍：last 零值——首个 interval 未到不拉起
	if got := len(runs.runs); got != 0 {
		t.Fatalf("首个 interval 未到不拉起，got=%d", got)
	}
	cur = base.Add(10 * time.Minute)
	s.tick(cur) // 到点：10m≥10m
	if got := len(runs.runs); got != 1 {
		t.Fatalf("到点拉起一条 timer run，got=%d", got)
	}
	r, b := runs.runs[0].rec, runs.runs[0].b
	if r.Source != Source || r.Type != TickType {
		t.Fatalf("source=timer type=TimerTick，got source=%s type=%s", r.Source, r.Type)
	}
	// issue #263：词形跨包钉住——引擎互斥闸（workflow.timerTickCandidate）按 Source=timer
	// 与 Type=TimerTick 两词判 timer 入口；这里用字面量钉住，防任一侧改名后闸静默失配。
	if r.Source != "timer" || r.Type != "TimerTick" {
		t.Fatalf("timer 入口词形漂移会让 #263 互斥闸失配：source=%q type=%q", r.Source, r.Type)
	}
	if r.Involved != "Workflow/global/gh-issue-trigger" || r.Route != "workflows/gh-issue-trigger" {
		t.Fatalf("involved/route 定向锚不符：%s / %s", r.Involved, r.Route)
	}
	if b.Executor != workflow.ExecWorkflow || b.Target != "gh-issue-trigger" || !b.Wired {
		t.Fatalf("执行绑定不符：%+v", b)
	}
	if r.DedupKey == "" {
		t.Fatal("dedup 缺席（拍点即因由口径）")
	}
	// #246：timer 直投必须显式带受理时刻，否则 run startedAt/history 落零值。
	if r.ReceivedAt.IsZero() || !r.ReceivedAt.Equal(cur) {
		t.Fatalf("#246 timer 受理应按拍点回填 ReceivedAt，got=%v want=%v", r.ReceivedAt, cur)
	}
	cur = base.Add(15 * time.Minute)
	s.tick(cur) // 5m<10m：不重复拉起
	if got := len(runs.runs); got != 1 {
		t.Fatalf("interval 内不重复拉起，got=%d", got)
	}
	cur = base.Add(25 * time.Minute)
	s.tick(cur) // 15m≥10m：第二拍
	if got := len(runs.runs); got != 2 {
		t.Fatalf("第二周期照拉，got=%d", got)
	}
}

func TestScanRemovesAndUpdatesEntries(t *testing.T) {
	base := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	cur := base
	repo := &fakeRepo{objs: []*repository.Object{
		{Kind: "Workflow", Scope: "global", Name: "a", Content: wfDoc("{enabled: true, interval: 10m}")},
	}}
	runs := &fakeRuns{}
	s := newSched(repo, runs, func() time.Time { return cur })
	s.Scan()
	// 声明关断 → 出账
	repo.objs[0].Content = wfDoc("{enabled: false, interval: 10m}")
	if n := s.Scan(); n != 0 {
		t.Fatalf("声明关断=出账，got=%d", n)
	}
	s.tick(base.Add(20 * time.Minute))
	if got := len(runs.runs); got != 0 {
		t.Fatalf("出账条目不拉起，got=%d", got)
	}
	// 声明改 interval → 热更新生效
	repo.objs[0].Content = wfDoc("{enabled: true, interval: 1h}")
	s.Scan()
	cur = base.Add(30 * time.Minute)
	s.tick(cur)
	if got := len(runs.runs); got != 0 {
		t.Fatalf("interval 热更新后旧周期不触发，got=%d", got)
	}
	cur = base.Add(61 * time.Minute)
	s.tick(cur)
	if got := len(runs.runs); got != 1 {
		t.Fatalf("新周期到点触发，got=%d", got)
	}
}

func TestStateProjectsNextFire(t *testing.T) {
	base := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	cur := base
	repo := &fakeRepo{objs: []*repository.Object{
		{Kind: "Workflow", Scope: "global", Name: "a", Content: wfDoc("{enabled: true, interval: 1h}")},
	}}
	s := newSched(repo, &fakeRuns{}, func() time.Time { return cur })
	s.Scan()
	st := s.State()
	if len(st) != 1 {
		t.Fatalf("state 条目数=1，got=%d", len(st))
	}
	if !st[0].Last.Equal(base) {
		t.Fatalf("入账时盖 last=入账拍（首个 interval 自入账起算），got=%v want=%v", st[0].Last, base)
	}
	if st[0].Next.Before(cur) {
		t.Fatalf("未拉起前 next=入账拍+interval 尚未越过 now，got=%v", st[0].Next)
	}
	cur = base.Add(2 * time.Hour)
	s.tick(cur)
	st = s.State()
	if !st[0].Last.Equal(cur) {
		t.Fatalf("last=最近拉起拍点，got=%v want=%v", st[0].Last, cur)
	}
	if !st[0].Next.Equal(cur.Add(time.Hour)) {
		t.Fatalf("next=last+interval，got=%v", st[0].Next)
	}
}

func TestScanRepoErrorKeepsEntries(t *testing.T) {
	base := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	errRepo := &errRepo{}
	s := newSched(errRepo, &fakeRuns{}, func() time.Time { return base })
	s.entries["global/a"] = &timerEntry{scope: "global", name: "a",
		decl: TimerDecl{Enabled: true, Interval: time.Minute}}
	if n := s.Scan(); n != 1 {
		t.Fatalf("扫描失败沿用既有条目集（不抖账），got=%d", n)
	}
}

type errRepo struct{}

func (errRepo) List(context.Context, string, string) ([]*repository.Object, error) {
	return nil, fmt.Errorf("db locked")
}

// memState timer 条目状态内存实现（issue #264 恢复面测试）。
type memState struct {
	rows map[string]runtimestore.TimerStateRow
}

func newMemState() *memState { return &memState{rows: map[string]runtimestore.TimerStateRow{}} }

func (m *memState) AppendTimerState(r runtimestore.TimerStateRow) error {
	m.rows[r.Key] = r
	return nil
}

func (m *memState) ListTimerStates() ([]runtimestore.TimerStateRow, error) {
	out := make([]runtimestore.TimerStateRow, 0, len(m.rows))
	for _, r := range m.rows {
		out = append(out, r)
	}
	return out, nil
}

// fakeTickSink 触发留痕落点。
type fakeTickSink struct {
	notes []string
	recs  []workflow.TriggerRecord
}

func (f *fakeTickSink) RecordTimerTick(rec workflow.TriggerRecord, note string) {
	f.recs = append(f.recs, rec)
	f.notes = append(f.notes, note)
}

// fakeEscalator 逾期告警发布面。
type fakeEscalator struct{ events []*eventbus.Event }

func (f *fakeEscalator) Publish(e *eventbus.Event) error {
	f.events = append(f.events, e)
	return nil
}

// outcomeRuns 返回预设受理结果的 sink（模拟 RunLog 的 #263/刹车跳过节）。
type outcomeRuns struct {
	runs    []workflow.TriggerRecord
	outcome workflow.StartOutcome
}

func (f *outcomeRuns) StartRun(rec workflow.TriggerRecord, _ workflow.ExecutorBinding) {
	f.runs = append(f.runs, rec)
}

func (f *outcomeRuns) StartRunOutcome(rec workflow.TriggerRecord, _ workflow.ExecutorBinding) workflow.StartOutcome {
	f.runs = append(f.runs, rec)
	return f.outcome
}

// TestSchedulerRestoresPersistedNextAcrossRestart issue #264 建议 1/4：重启后按持久 last
// 续接节律，重启点不被当成新周期起点；下一次 tick 按时出现。
func TestSchedulerRestoresPersistedNextAcrossRestart(t *testing.T) {
	base := time.Date(2026, 12, 2, 18, 43, 0, 0, time.UTC)
	store := newMemState()
	repo := &fakeRepo{objs: []*repository.Object{
		{Kind: "Workflow", Scope: "global", Name: "gh-issue-trigger", Content: wfDoc("{enabled: true, interval: 1h}")},
	}}
	cur := base
	runsA := &fakeRuns{}
	a := newSched(repo, runsA, func() time.Time { return cur })
	a.SetStateStore(store)
	a.Scan()
	if n := a.Scan(); n != 1 {
		t.Fatalf("首实例条目数=1，got=%d", n)
	}
	cur = base.Add(time.Hour) // 19:43 到点
	a.tick(cur)
	if got := len(runsA.runs); got != 1 {
		t.Fatalf("到点应投递一拍，got=%d", got)
	}
	if row := store.rows["global/gh-issue-trigger"]; row.LastFire == "" || row.NextDue == "" {
		t.Fatalf("到点后 last/next 必须落库：%+v", row)
	}

	// 模拟 cored 重启：新 Scheduler 同一持久面，只过 10m（尚未到下一拍）。
	restart := base.Add(time.Hour + 10*time.Minute)
	cur = restart
	runsB := &fakeRuns{}
	b := newSched(repo, runsB, func() time.Time { return cur })
	b.SetStateStore(store)
	if n := b.Scan(); n != 1 {
		t.Fatalf("重启后条目数=1，got=%d", n)
	}
	b.tick(restart)
	if got := len(runsB.runs); got != 0 {
		t.Fatalf("重启不得把 last 重置到重启点（否则会拖后一个周期）：got=%d", got)
	}
	// 原节律下一拍=base+2h；重启后必须在该时刻按时出现，而不是 restart+1h。
	cur = base.Add(2 * time.Hour)
	b.tick(cur)
	if got := len(runsB.runs); got != 1 {
		t.Fatalf("重启后下一拍应按原 next_due 出现，got=%d", got)
	}
	st := b.State()
	if len(st) != 1 || !st[0].Last.Equal(cur) || !st[0].Next.Equal(cur.Add(time.Hour)) {
		t.Fatalf("重启后续接 last/next 不符：%+v", st)
	}
}

// TestTimerTickRecordedWhetherRunCreated issue #264 建议 2：每次到点无论建 run/跳过都落
// 一条触发留痕，note 带受理结果或跳过原因。
func TestTimerTickRecordedWhetherRunCreated(t *testing.T) {
	base := time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)
	repo := &fakeRepo{objs: []*repository.Object{
		{Kind: "Workflow", Scope: "global", Name: "a", Content: wfDoc("{enabled: true, interval: 10m}")},
	}}
	cur := base
	runs := &outcomeRuns{outcome: workflow.StartOutcome{Accepted: true, RunID: 7}}
	ticks := &fakeTickSink{}
	s := newSched(repo, runs, func() time.Time { return cur })
	s.SetTriggerSink(ticks)
	s.SetStateStore(newMemState())
	if n := s.Scan(); n != 1 {
		t.Fatalf("条目数=1，got=%d", n)
	}
	cur = base.Add(10 * time.Minute)
	s.tick(cur)
	if len(ticks.notes) != 1 || ticks.notes[0] != "accepted run=7" {
		t.Fatalf("受理拍应落 accepted 留痕：%v", ticks.notes)
	}
	if rec := ticks.recs[0]; rec.Source != Source || rec.Type != TickType || rec.DedupKey == "" {
		t.Fatalf("timer 留痕词形不符：%+v", rec)
	}

	// 第二拍被引擎闸跳过（如 #263 timer-skip）→ 仍必须有一条 skipped 留痕。
	cur = base.Add(20 * time.Minute)
	runs.outcome = workflow.StartOutcome{Reason: workflow.StartReasonTimerSkip, RunID: 3}
	s.tick(cur)
	if len(ticks.notes) != 2 || ticks.notes[1] != "skipped:timer-skip run=3" {
		t.Fatalf("跳过节必须留痕且带原因：%v", ticks.notes)
	}
}

// TestOverdueEscalatesOnce issue #264 建议 3：超过 1.5×interval 未投递 → Escalate 一次；
// 到点投递后复位，下一段逾期可再报。
func TestOverdueEscalatesOnce(t *testing.T) {
	base := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	repo := &fakeRepo{objs: []*repository.Object{
		{Kind: "Workflow", Scope: "global", Name: "stalled", Content: wfDoc("{enabled: true, interval: 1h}")},
	}}
	store := newMemState()
	runs := &fakeRuns{}
	esc := &fakeEscalator{}
	cur := base
	s := newSched(repo, runs, func() time.Time { return cur })
	s.SetStateStore(store)
	s.SetEscalator(esc)
	s.Scan()
	// 模拟进程挂起：last=base，now=base+2h（>1.5h）。
	cur = base.Add(2 * time.Hour)
	s.tick(cur)
	if len(esc.events) != 1 {
		t.Fatalf("逾期应发一次 Escalate，got=%d", len(esc.events))
	}
	e := esc.events[0]
	if e.Type != "Escalate" || e.Source != Source || e.Involved != "Workflow/global/stalled" || e.Level != "error" {
		t.Fatalf("Escalate 词形不符：%+v", e)
	}
	// 同一段逾期不重复发；到点投递（本拍已投递）后 last 前移，下一段才会再报。
	s.tick(cur.Add(time.Minute))
	if len(esc.events) != 1 {
		t.Fatalf("同一段逾期不得重复 Escalate，got=%d", len(esc.events))
	}
	if got := len(runs.runs); got != 1 {
		t.Fatalf("逾期拍仍应投递 run 兜底，got=%d", got)
	}
}

// TestRunRetriesScanAfterStartupFailure issue #264 根因面：启动首扫失败/零声明不能把
// timer 入口永久判 off——Scheduler 仍在循环里，下一拍扫描恢复后条目入账。
func TestRunRetriesScanAfterStartupFailure(t *testing.T) {
	repo := &errRepo{}
	s := newSched(repo, &fakeRuns{}, func() time.Time { return time.Now() })
	if n := s.Scan(); n != 0 {
		t.Fatalf("首扫失败条目=0，got=%d", n)
	}
	// 恢复后同一 Scheduler 重扫必须能入账（装配层不再用首扫结果决定是否启动循环）。
	okRepo := &fakeRepo{objs: []*repository.Object{
		{Kind: "Workflow", Scope: "global", Name: "recovered", Content: wfDoc("{enabled: true, interval: 1h}")},
	}}
	s.repo = okRepo
	if n := s.Scan(); n != 1 {
		t.Fatalf("重扫恢复后条目应入账，got=%d", n)
	}
	if got := s.LogNext(); got != 1 {
		t.Fatalf("LogNext 返回条目数=1，got=%d", got)
	}
}
