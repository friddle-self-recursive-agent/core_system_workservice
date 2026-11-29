// h46_h4_verify_evidence_test.go —— 差距 H4 验收：会话终结触发验收观察，但 done
// 必须过 Verify 通过回写证据闸（规则12）；缺证据/未通过/锚空一律诚实降级不冒充完成。
// 同文件覆盖 RuntimeVerifySource 对 workflow.VerifyVerdict 的投影（证据链可回查）。
package scheduler

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// h46Status 读回完整 status 投影（phase/agentSession/lastAction/lastError）。
func h46Status(t *testing.T, ctx context.Context, repo *repository.SQLiteRepo, scope, name string) Status {
	t.Helper()
	obj, err := repo.Get(ctx, "Task", scope, name)
	if err != nil {
		t.Fatalf("读回 Task: %v", err)
	}
	_, st, ok := Parse(obj.Content)
	if !ok {
		t.Fatalf("Task 不可解析: %s", obj.Content)
	}
	return st
}

func h46EndedHeartbeat(t *testing.T, ops *opslog.SQLiteStore, session, task string) {
	t.Helper()
	now := time.Now()
	if err := ops.UpsertSessionHeartbeat(opslog.SessionHeartbeat{
		SessionID: session, Ts: now, TaskName: task, Phase: "session-end",
		State: opslog.SessionStateEnded, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
}

// ① 证据源缺席（nil）：会话 ended 也不得 done；缺口落 status + ApprovalNeeded 人注意；
// 下拍幂等不刷第二条事件（dedup 窗口）。
func TestH46SessionEndWithoutVerifySourceDowngrades(t *testing.T) {
	ctx, repo, s, ops := newReceiptFixture(t)
	s.SetVerifySource(nil) // 显式模拟装配缺席
	ch, cancel := s.bus.Subscribe(eventTypeAsk)
	defer cancel()
	const task = "self-recursive-core/h46-no-source"
	writeTaskObject(t, ctx, repo, "self-recursive-core", "h46-no-source", PhaseVerifying, "h46-sess-nosrc")
	h46EndedHeartbeat(t, ops, "h46-sess-nosrc", task)

	s.Tick(ctx)
	st := h46Status(t, ctx, repo, "self-recursive-core", "h46-no-source")
	if st.Phase != PhaseVerifying {
		t.Fatalf("缺 Verify 证据不得 done，得 %q", st.Phase)
	}
	if !strings.Contains(st.LastAction, "不判 done") || !strings.Contains(st.LastError, "Verify") {
		t.Fatalf("缺口须人话可见：lastAction=%q lastError=%q", st.LastAction, st.LastError)
	}
	if st.AgentSession != "h46-sess-nosrc" {
		t.Fatalf("真实 sessionId 仍应回填，得 %q", st.AgentSession)
	}
	events := drain(t, ch)
	if len(events) != 1 || events[0].Type != eventTypeAsk ||
		events[0].DedupKey != "task-verify-gap:"+task {
		t.Fatalf("应发一条 ApprovalNeeded 缺证据提醒，得 %+v", events)
	}

	s.Tick(ctx) // 同缺口重复观察：写面等值免写，事件同因聚合
	if got := drain(t, ch); len(got) != 0 {
		t.Fatalf("下拍不得重复刷缺证据事件，得 %+v", got)
	}
	if st2 := h46Status(t, ctx, repo, "self-recursive-core", "h46-no-source"); st2.Phase != st.Phase {
		t.Fatalf("缺口态应稳定，得 %q", st2.Phase)
	}
}

// ② Verify 判定未通过（OK=false）：即便附带 Note，也不得冒充 done。
func TestH46VerifyFailedNotDone(t *testing.T) {
	ctx, repo, s, ops := newReceiptFixture(t)
	s.SetVerifySource(stubVerifySource{evidence: VerifyEvidence{OK: false, Note: "验收未通过：check-x"}})
	writeTaskObject(t, ctx, repo, "self-recursive-core", "h46-verify-failed", PhaseRunning, "h46-sess-fail")
	h46EndedHeartbeat(t, ops, "h46-sess-fail", "self-recursive-core/h46-verify-failed")

	s.Tick(ctx)
	st := h46Status(t, ctx, repo, "self-recursive-core", "h46-verify-failed")
	if st.Phase != PhaseRunning {
		t.Fatalf("Verify 未通过不得 done，得 %q", st.Phase)
	}
	if !strings.Contains(st.LastError, "check-x") {
		t.Fatalf("未通过理由应随缺口可见，得 %q", st.LastError)
	}
}

// ③ Verify 通过但证据锚空：同样不判 done（证据锚是回查前置，不凭一句 audit ok 放行）。
func TestH46VerifyPassedWithoutAnchorNotDone(t *testing.T) {
	ctx, repo, s, ops := newReceiptFixture(t)
	s.SetVerifySource(stubVerifySource{evidence: VerifyEvidence{OK: true, Note: "audit ok"}})
	writeTaskObject(t, ctx, repo, "self-recursive-core", "h46-no-anchor", PhaseVerifying, "h46-sess-anchor")
	h46EndedHeartbeat(t, ops, "h46-sess-anchor", "self-recursive-core/h46-no-anchor")

	s.Tick(ctx)
	st := h46Status(t, ctx, repo, "self-recursive-core", "h46-no-anchor")
	if st.Phase != PhaseVerifying || !strings.Contains(st.LastError, "证据锚缺席") {
		t.Fatalf("锚缺席应降级，得 phase=%s lastError=%q", st.Phase, st.LastError)
	}
}

// ④ 证据成立：done 且证据锚随 lastAction 落面（可回查），不发缺证据事件。
func TestH46VerifyEvidenceAnchorsDone(t *testing.T) {
	ctx, repo, s, ops := newReceiptFixture(t)
	ch, cancel := s.bus.Subscribe(eventTypeAsk)
	defer cancel()
	writeTaskObject(t, ctx, repo, "self-recursive-core", "h46-verified", PhaseRunning, "h46-sess-ok")
	h46EndedHeartbeat(t, ops, "h46-sess-ok", "self-recursive-core/h46-verified")

	s.Tick(ctx)
	st := h46Status(t, ctx, repo, "self-recursive-core", "h46-verified")
	if st.Phase != PhaseDone || st.AgentSession != "h46-sess-ok" {
		t.Fatalf("证据成立应 done + sessionId 回填，得 %+v", st)
	}
	if !strings.Contains(st.LastAction, "audit-pass-42") {
		t.Fatalf("done 注记须带 Verify 证据锚，得 %q", st.LastAction)
	}
	if got := drain(t, ch); len(got) != 0 {
		t.Fatalf("证据成立不得发缺证据事件，得 %+v", got)
	}
}

// h46RunLister 最小 run 列表桩（按序号升序，同 session 新旧判定共存）。
type h46RunLister struct {
	rows []runtimestore.RunRow
	err  error
}

func (f h46RunLister) ListRuns(int, int64) ([]runtimestore.RunRow, error) { return f.rows, f.err }

func h46VerifyJSON(t *testing.T, v workflow.VerifyVerdict) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// ⑤ RuntimeVerifySource：按 session 精确匹配取最新判定；未审行/他会话行不冒充证据。
func TestH46RuntimeVerifySourceProjection(t *testing.T) {
	ctx := context.Background()
	rows := []runtimestore.RunRow{
		{Run: 1, SessionID: "other", VerifyJSON: h46VerifyJSON(t, workflow.VerifyVerdict{OK: true, AuditID: "audit-other"})},
		{Run: 2, SessionID: "h46-sess", VerifyJSON: ""}, // 未审：不算证据
		{Run: 3, SessionID: "h46-sess", VerifyJSON: h46VerifyJSON(t, workflow.VerifyVerdict{OK: true, AuditID: "audit-latest"})},
		{Run: 4, SessionID: "h46-sess", VerifyJSON: h46VerifyJSON(t, workflow.VerifyVerdict{OK: false, Note: "卡 Verify"})},
	}
	src := RuntimeVerifySource{Store: h46RunLister{rows: rows}}
	// 最新行=卡 Verify：须如实投影未通过，不能翻成之前的通过判定。
	ev, err := src.VerifyForTask(ctx, "scope/t", "h46-sess")
	if err != nil || ev.OK || !strings.Contains(ev.Note, "卡 Verify") {
		t.Fatalf("最新判定应投影未通过，得 %+v err=%v", ev, err)
	}
	// 无该会话判定=证据缺席（零值，不猜测）。
	ev, err = src.VerifyForTask(ctx, "scope/t", "unknown-sess")
	if err != nil || ev.OK || ev.Anchor != "" {
		t.Fatalf("无判定应缺证据，得 %+v err=%v", ev, err)
	}
	// 会话锚优先：同任务旧 run 的通过判定不得盖过当前会话的未通过判定。
	src = RuntimeVerifySource{Store: h46RunLister{rows: []runtimestore.RunRow{
		{Run: 10, Involved: "Task/scope/t", VerifyJSON: h46VerifyJSON(t, workflow.VerifyVerdict{OK: true, AuditID: "audit-old"})},
		{Run: 11, SessionID: "s2", VerifyJSON: h46VerifyJSON(t, workflow.VerifyVerdict{OK: false, Note: "卡当前会话"})},
	}}}
	ev, err = src.VerifyForTask(ctx, "scope/t", "s2")
	if err != nil || ev.OK || !strings.Contains(ev.Note, "卡当前会话") {
		t.Fatalf("同会话判定应优先于任务锚旧判定，得 %+v err=%v", ev, err)
	}
	// 无 auditId 的通过判定以 run 序号合成锚（仍可回查）。
	src = RuntimeVerifySource{Store: h46RunLister{rows: []runtimestore.RunRow{
		{Run: 7, SessionID: "s", VerifyJSON: h46VerifyJSON(t, workflow.VerifyVerdict{OK: true, Note: "audit ok"})},
	}}}
	ev, err = src.VerifyForTask(ctx, "scope/t", "s")
	if err != nil || !ev.OK || ev.Anchor != "run:7" {
		t.Fatalf("无 auditId 应以 run 序号合成证据锚，得 %+v err=%v", ev, err)
	}
	// 查询失败=显式错误（调用侧降级，不静默通过）。
	if _, err := (RuntimeVerifySource{Store: h46RunLister{err: context.Canceled}}).VerifyForTask(ctx, "scope/t", "s"); err == nil {
		t.Fatal("run 存储失败应上抛供降级注记")
	}
}

// ⑥ 接线回归：watchdog 两案（#1/#2）不因 Verify 闸改动而翻转（无会话源——闸零作用）。
func TestH46WatchdogUnaffectedByVerifyGate(t *testing.T) {
	clock := time.Unix(1795860000, 0)
	ctx, repo, s, bus := watchdogFixture(t, &clock)
	chans := collectEvents(t, bus, eventTypeTaskStalled, eventTypeEscalate, EventTypeStateChanged)
	writeTaskObject(t, ctx, repo, "self-recursive-core", "watchdog-h46", PhaseRunning, "")
	s.Tick(ctx)
	clock = clock.Add(ConfigOf(s.sch).LeaseTTL + time.Minute)
	s.Tick(ctx)
	st := h46Status(t, ctx, repo, "self-recursive-core", "watchdog-h46")
	if st.Phase != PhaseReady || st.Attempts != 1 {
		t.Fatalf("Verify 闸不得改 watchdog 重拉语义，得 %+v", st)
	}
	if len(drain(t, chans[eventTypeTaskStalled])) != 0 {
		t.Fatal("可自愈重拉不得产 TaskStalled")
	}
}
