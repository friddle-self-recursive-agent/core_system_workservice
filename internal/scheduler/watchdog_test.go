// watchdog_test.go —— 规则12 watchdog 三段接线机械锚（workservice issue #1）：
// ①rv 停更判停滞（租约超 TTL）②attempts+1 重拉并留痕「第 N/M 次拉起」③重拉耗尽
// failed + TaskStalled(error) + Escalate，诊断锚随同拍 status 落面（#/task/:id）。
package scheduler

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

// watchdogFixture 真仓库 + 真 scheme + 可控时钟（取消/会话源缺席——不走归档认领，
// 租约起点由 watchLeases 首见认领，三段判定可机械复现）。
func watchdogFixture(t *testing.T, clock *time.Time) (context.Context, *repository.SQLiteRepo, *Scheduler, *eventbus.Bus) {
	t.Helper()
	sch, err := scheme.LoadFile(coreSchemePath())
	if err != nil {
		t.Fatalf("装载 scheme: %v", err)
	}
	repo, err := repository.OpenSQLite(t.TempDir()+"/docs.db", sch, nil, "")
	if err != nil {
		t.Fatalf("打开 sqlite: %v", err)
	}
	t.Cleanup(func() { _ = repo.Close() })
	bus := eventbus.NewBus(&eventbus.Options{})
	s := New(repo, bus, sch, nil, nil, Options{Now: func() time.Time { return *clock }})
	return context.Background(), repo, s, bus
}

func collectEvents(t *testing.T, bus *eventbus.Bus, types ...string) map[string]<-chan eventbus.Event {
	t.Helper()
	out := map[string]<-chan eventbus.Event{}
	for _, typ := range types {
		ch, cancel := bus.Subscribe(typ)
		t.Cleanup(cancel)
		out[typ] = ch
	}
	return out
}

func drain(t *testing.T, ch <-chan eventbus.Event) []eventbus.Event {
	t.Helper()
	var got []eventbus.Event
	for {
		select {
		case e := <-ch:
			got = append(got, e)
		default:
			return got
		}
	}
}

// ①+②：rv 停更超租约 → ready 自动重拉，attempts+1 且 lastAction 留「第 N/M 次拉起」；
// 重拉段不产 error 事件（rule12：救活了静默继续）。
func TestWatchdogStallRepullsWithAttemptTrace(t *testing.T) {
	clock := time.Unix(1795860000, 0)
	ctx, repo, s, bus := watchdogFixture(t, &clock)
	chans := collectEvents(t, bus, eventTypeTaskStalled, eventTypeEscalate, EventTypeStateChanged)
	writeTaskObject(t, ctx, repo, "self-recursive-core", "watchdog-repull", PhaseRunning, "")
	s.Tick(ctx) // 首见认领：租约起点=clock

	ttl := ConfigOf(s.sch).LeaseTTL
	clock = clock.Add(ttl + time.Minute) // rv 停更超 TTL
	s.Tick(ctx)

	obj, err := repo.Get(ctx, "Task", "self-recursive-core", "watchdog-repull")
	if err != nil {
		t.Fatalf("读回: %v", err)
	}
	_, st, ok := Parse(obj.Content)
	if !ok {
		t.Fatalf("读回不可解析: %s", obj.Content)
	}
	if st.Phase != PhaseReady || st.Attempts != 1 {
		t.Fatalf("停滞应回收 ready 且 attempts+1，得 phase=%s attempts=%d", st.Phase, st.Attempts)
	}
	if !strings.Contains(st.LastAction, "第 1/2 次拉起") {
		t.Fatalf("lastAction 应留重拉次数，得 %q", st.LastAction)
	}
	if len(drain(t, chans[eventTypeTaskStalled])) != 0 || len(drain(t, chans[eventTypeEscalate])) != 0 {
		t.Fatal("可自愈的重拉不得产 TaskStalled/Escalate 错误事件")
	}
	states := drain(t, chans[EventTypeStateChanged])
	if len(states) == 0 || states[len(states)-1].DedupKey != "task:self-recursive-core/watchdog-repull:ready" {
		t.Fatalf("重拉应有 ready 状态变迁事件，得 %+v", states)
	}
}

// ③：重拉预算耗尽 → failed + TaskStalled(error) + Escalate，状态账带判定证据与查询锚。
func TestWatchdogRetryExhaustedFailedStalledEscalate(t *testing.T) {
	clock := time.Unix(1795860000, 0)
	ctx, repo, s, bus := watchdogFixture(t, &clock)
	chans := collectEvents(t, bus, eventTypeTaskStalled, eventTypeEscalate, EventTypeStateChanged)
	cfg := ConfigOf(s.sch)
	writeTaskObject(t, ctx, repo, "self-recursive-core", "watchdog-stalled", PhaseRunning, "")
	obj, err := repo.Get(ctx, "Task", "self-recursive-core", "watchdog-stalled")
	if err != nil {
		t.Fatalf("读回: %v", err)
	}
	// 预算已耗尽（attempts=maxAttempts）——本次停滞即终态 failed。
	patched, changed, err := WriteStatus(obj.Content, statusPatch{Attempts: &cfg.MaxAttempts})
	if err != nil || !changed {
		t.Fatalf("预置 attempts 失败: changed=%v err=%v", changed, err)
	}
	if _, _, err := repo.Write(ctx, &repository.Object{Kind: "Task", Scope: obj.Scope, Name: obj.Name,
		Content: patched, ResourceVersion: obj.ResourceVersion}, "test", ""); err != nil {
		t.Fatalf("写 attempts: %v", err)
	}
	s.Tick(ctx)

	clock = clock.Add(cfg.LeaseTTL + time.Minute)
	s.Tick(ctx)

	fresh, err := repo.Get(ctx, "Task", "self-recursive-core", "watchdog-stalled")
	if err != nil {
		t.Fatalf("读回: %v", err)
	}
	_, st, ok := Parse(fresh.Content)
	if !ok {
		t.Fatalf("读回不可解析: %s", fresh.Content)
	}
	if st.Phase != PhaseFailed {
		t.Fatalf("预算耗尽应 failed，得 %s", st.Phase)
	}
	if !strings.Contains(st.LastAction, "重拉耗尽") || !strings.Contains(st.LastAction, "#/task/self-recursive-core/watchdog-stalled") {
		t.Fatalf("failed lastAction 应带判定与查询锚，得 %q", st.LastAction)
	}
	if !strings.Contains(st.LastError, "判定证据：rv=") || !strings.Contains(st.LastError, "#/task/self-recursive-core/watchdog-stalled") {
		t.Fatalf("failed lastError 应带证据与查询锚，得 %q", st.LastError)
	}
	stalled := drain(t, chans[eventTypeTaskStalled])
	if len(stalled) != 1 || stalled[0].Level != "error" || stalled[0].Involved != "Task/self-recursive-core/watchdog-stalled" {
		t.Fatalf("应发一条 error 级 TaskStalled，得 %+v", stalled)
	}
	esc := drain(t, chans[eventTypeEscalate])
	if len(esc) != 1 || esc[0].Level != "error" {
		t.Fatalf("应发 Escalate 人工兜底，得 %+v", esc)
	}
	states := drain(t, chans[EventTypeStateChanged])
	if len(states) == 0 || states[len(states)-1].DedupKey != "task:self-recursive-core/watchdog-stalled:failed" {
		t.Fatalf("failed 状态变迁事件缺席，得 %+v", states)
	}
}
