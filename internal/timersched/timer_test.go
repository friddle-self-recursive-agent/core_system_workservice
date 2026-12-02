package timersched

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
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
