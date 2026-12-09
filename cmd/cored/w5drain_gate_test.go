package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func w5drainTestStore(t *testing.T) runtimestore.Store {
	t.Helper()
	s, err := runtimestore.Open("memory", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func w5drainSpec(suspendWhy string) string {
	b, _ := json.Marshal(map[string]string{"suspendWhy": suspendWhy})
	return string(b)
}

func w5drainSeedRun(t *testing.T, store runtimestore.Store, run int64, session string) {
	t.Helper()
	if err := store.AppendRun(runtimestore.RunRow{
		Run: run, Workflow: "core-system-developer-loop", Phase: "Executing",
		Status: workflow.RunSuspended, SpecJSON: w5drainSpec(workflow.SuspendService),
		SessionID: session, Involved: "Workflow/global/core-system-developer-loop",
		StartedAt: time.Now().UTC().Format(time.RFC3339Nano), HistoryJSON: "[]",
	}); err != nil {
		t.Fatal(err)
	}
}

func w5drainSeedSpawn(t *testing.T, store runtimestore.Store, seq, run int64, session, status string) {
	t.Helper()
	if err := store.AppendServiceSpawn(runtimestore.ServiceSpawnRow{
		Seq: seq, Run: run, Workflow: "core-system-developer-loop", Node: "developer-system",
		Phase: "Executing", Service: "developer-system", Op: "develop",
		Status: status, Session: session, At: time.Now().UTC().Format(time.RFC3339Nano),
	}); err != nil {
		t.Fatal(err)
	}
}

// TestW5DrainGateActiveRefusesSwap 有在跑 service 会话=拒绝换装；终态翻转后=静止点放行。
func TestW5DrainGateActiveRefusesSwap(t *testing.T) {
	store := w5drainTestStore(t)
	w5drainSeedSpawn(t, store, 1, 253, "pid:99999999", workflow.SpawnSpawned)
	w5drainSeedSpawn(t, store, 2, 254, "sess-finished", workflow.SpawnCompleted) // 终态不算在途

	now := time.Now()
	sessions, err := ListW5DrainSessions(store, "", now)
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 || sessions[0].Run != 253 {
		t.Fatalf("在途会话=%+v（期望只 253 一条 spawned）", sessions)
	}
	d := DecideW5Drain(sessions, false, now)
	if d.Allow || d.Active != 1 || !strings.Contains(d.Reason, "active-service-sessions") {
		t.Fatalf("有在途仍放行：%+v", d)
	}

	// 宿主收口后投影翻终态——同一 gate 立即放行（静止点）。
	w5drainSeedSpawn(t, store, 1, 253, "pid:99999999", workflow.SpawnCompleted)
	sessions, err = ListW5DrainSessions(store, "", now)
	if err != nil {
		t.Fatal(err)
	}
	d = DecideW5Drain(sessions, false, now)
	if !d.Allow || d.Active != 0 || d.QuietAt == "" {
		t.Fatalf("静止点未放行：%+v", d)
	}
}

// TestW5DrainGateQuietPointAndFailClosed 零在途=放行；状态源不可知=拒绝（不把查不到冒充静止）。
func TestW5DrainGateQuietPointAndFailClosed(t *testing.T) {
	now := time.Now()
	quiet := DecideW5Drain([]W5DrainSession{}, false, now)
	if !quiet.Allow || quiet.Reason == "" || quiet.QuietAt == "" {
		t.Fatalf("静止点判定错：%+v", quiet)
	}
	unknown := DecideW5Drain(nil, true, now)
	if unknown.Allow || !unknown.Degraded || !strings.Contains(unknown.Reason, "state-unknown") {
		t.Fatalf("不可知状态未 fail-closed：%+v", unknown)
	}
}

// TestW5DrainGateWaitUntilQuiet 延迟到静止点：轮询到在途归零才放行。
func TestW5DrainGateWaitUntilQuiet(t *testing.T) {
	calls := 0
	opts := W5DrainWaitOptions{
		Query: func() ([]W5DrainSession, bool, error) {
			calls++
			if calls < 3 {
				return []W5DrainSession{{Key: "k", Run: 253, Source: "rt_service_spawns"}}, false, nil
			}
			return nil, false, nil
		},
		Poll: 10 * time.Millisecond, Timeout: time.Second,
		Sleep: func(time.Duration) {}, // 注入口：零真实等待
	}
	d, err := WaitForW5DrainQuiet(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if !d.Allow || calls < 3 {
		t.Fatalf("未等到静止点：decision=%+v calls=%d", d, calls)
	}
}

// TestW5DrainGateWaitTimeout 超时仍在途=拒绝换装（reason 显式带超时字样）。
func TestW5DrainGateWaitTimeout(t *testing.T) {
	opts := W5DrainWaitOptions{
		Query: func() ([]W5DrainSession, bool, error) {
			return []W5DrainSession{{Key: "k", Run: 253}}, false, nil
		},
		Poll: 5 * time.Millisecond, Timeout: 20 * time.Millisecond,
	}
	d, err := WaitForW5DrainQuiet(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if d.Allow || !strings.Contains(d.Reason, "超时") {
		t.Fatalf("超时未拒绝：%+v", d)
	}
}

// TestW5DrainRecoveryReceiptMissingIdempotent 重启恢复扫描：死锚→回执缺失 Escalate（非完成回执），
// 同账重复扫描 + 重开账本再扫=零重复动作（幂等）。
func TestW5DrainRecoveryReceiptMissingIdempotent(t *testing.T) {
	store := w5drainTestStore(t)
	dead := "pid:99999999"
	w5drainSeedRun(t, store, 253, dead)
	w5drainSeedSpawn(t, store, 11, 253, dead, workflow.SpawnSpawned)

	ledgerPath := filepath.Join(t.TempDir(), "notices.jsonl")
	ledger, err := OpenW5DrainLedger(ledgerPath)
	if err != nil {
		t.Fatal(err)
	}
	cands := CollectW5DrainCandidates(w5drainCollectRuns(t, store), w5drainCollectSpawns(t, store), time.Now())
	if len(cands) != 1 || cands[0].Run != 253 || cands[0].Node != "developer-system" {
		t.Fatalf("恢复候选错：%+v", cands)
	}
	now := time.Now()
	actions, err := ScanW5DrainRecovery(cands, ledger, W5DrainAnchorAlive, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(actions) != 1 || actions[0].Kind != W5DrainKindReceiptMissing ||
		actions[0].Type != "Escalate" || actions[0].Reason != "restart-orphan" {
		t.Fatalf("恢复动作错（必须回执缺失而非完成）：%+v", actions)
	}
	for _, a := range actions {
		if a.Type == "ServiceSessionCompleted" {
			t.Fatal("红线：disposed 被冒充为完成回执")
		}
	}

	// 事件出站载荷只发 Escalate error，绝不携带完成语义。
	var got W5DrainEventPayload
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Error(err)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()
	pub := PublishW5DrainActions(actions, ts.URL, nil)
	if len(pub) != 1 || pub[0].Status != "sent" {
		t.Fatalf("回执缺失出站失败：%+v", pub)
	}
	if got.Type != "Escalate" || got.Level != "error" || got.Run != 253 {
		t.Fatalf("事件载荷错：%+v", got)
	}

	// 同进程重复扫描 + 跨重启重开账本扫描：零重复动作（幂等）。
	actions2, err := ScanW5DrainRecovery(cands, ledger, W5DrainAnchorAlive, now)
	if err != nil || len(actions2) != 0 {
		t.Fatalf("重复扫描不幂等：%+v err=%v", actions2, err)
	}
	reopened, err := OpenW5DrainLedger(ledgerPath)
	if err != nil {
		t.Fatal(err)
	}
	actions3, err := ScanW5DrainRecovery(cands, reopened, W5DrainAnchorAlive, now)
	if err != nil || len(actions3) != 0 {
		t.Fatalf("重启后恢复不幂等：%+v err=%v", actions3, err)
	}
}

// TestW5DrainRecoveryReattachLiveAnchor 锚可证活=只记 reattach 意图，零出站零完成伪造。
func TestW5DrainRecoveryReattachLiveAnchor(t *testing.T) {
	store := w5drainTestStore(t)
	live := fmt.Sprintf("pid:%d", os.Getpid())
	w5drainSeedRun(t, store, 262, live)
	w5drainSeedSpawn(t, store, 12, 262, live, workflow.SpawnSpawned)
	ledger, err := OpenW5DrainLedger("")
	if err != nil {
		t.Fatal(err)
	}
	cands := CollectW5DrainCandidates(w5drainCollectRuns(t, store), w5drainCollectSpawns(t, store), time.Now())
	actions, err := ScanW5DrainRecovery(cands, ledger, W5DrainAnchorAlive, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(actions) != 1 || actions[0].Kind != W5DrainKindReattach || actions[0].Type != "" {
		t.Fatalf("活锚应只 reattach：%+v", actions)
	}
	if pub := PublishW5DrainActions(actions, "http://127.0.0.1:1/events", nil); len(pub) != 0 {
		t.Fatalf("reattach 不得出站：%+v", pub)
	}
}

// TestW5DrainRecoveryShutdownNotice SIGTERM/disposed 通知（completed=false）=回执缺失，不冒充完成。
func TestW5DrainRecoveryShutdownNotice(t *testing.T) {
	store := w5drainTestStore(t)
	sess := "session-01874a3f"
	w5drainSeedRun(t, store, 253, sess)
	w5drainSeedSpawn(t, store, 13, 253, sess, workflow.SpawnSpawned)
	ledger, err := OpenW5DrainLedger("")
	if err != nil {
		t.Fatal(err)
	}
	// 宿主 dispose 前通知：exitCode=nil（未自然退出）+signal SIGTERM+completed=false。
	notice, err := NormalizeW5DrainNotice(W5DrainNotice{
		Workflow: "core-system-developer-loop", Run: 253, Node: "developer-system",
		Session: sess, Signal: "SIGTERM", Completed: false,
		Reason: "host-restart",
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if notice.Completed {
		t.Fatal("SIGTERM 不得被归一化成 completed=true")
	}
	if _, err := ledger.Add(notice); err != nil {
		t.Fatal(err)
	}
	cands := CollectW5DrainCandidates(w5drainCollectRuns(t, store), w5drainCollectSpawns(t, store), time.Now())
	actions, err := ScanW5DrainRecovery(cands, ledger, W5DrainAnchorAlive, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(actions) != 1 || actions[0].Reason != "shutdown-no-completion" || actions[0].Signal != "SIGTERM" {
		t.Fatalf("dispose 通知未按回执缺失收口：%+v", actions)
	}
	// 真实完成通知（exitCode=0+显式 completed）=恢复面零翻转（不重复上报）。
	ledger2, _ := OpenW5DrainLedger("")
	done, err := NormalizeW5DrainNotice(W5DrainNotice{
		Workflow: "core-system-developer-loop", Run: 253, Node: "developer-system",
		Session: sess, ExitCode: intPtr(0), Completed: true,
	}, time.Now())
	if err != nil || !done.Completed {
		t.Fatalf("真实完成通知归一化失败：%+v err=%v", done, err)
	}
	_, _ = ledger2.Add(done)
	again, err := ScanW5DrainRecovery(cands, ledger2, W5DrainAnchorAlive, time.Now())
	if err != nil || len(again) != 0 {
		t.Fatalf("真实完成回执在册仍上报：%+v err=%v", again, err)
	}
}

// TestW5DrainNoticeNormalization 防冒真：completed 只有 exitCode=0 且无信号且显式声明才为真。
func TestW5DrainNoticeNormalization(t *testing.T) {
	now := time.Now()
	withSignal, err := NormalizeW5DrainNotice(W5DrainNotice{
		Workflow: "wf", Run: 1, Node: "n", ExitCode: intPtr(0), Signal: "SIGTERM", Completed: true,
	}, now)
	if err != nil || withSignal.Completed {
		t.Fatalf("带信号不得 completed：%+v err=%v", withSignal, err)
	}
	badExit, err := NormalizeW5DrainNotice(W5DrainNotice{
		Workflow: "wf", Run: 1, Node: "n", ExitCode: intPtr(2), Completed: true,
	}, now)
	if err != nil || badExit.Completed {
		t.Fatalf("非 0 退出不得 completed：%+v err=%v", badExit, err)
	}
	if _, err := NormalizeW5DrainNotice(W5DrainNotice{Run: 1, Node: "n", ExitCode: intPtr(0)}, now); err == nil {
		t.Fatal("缺 workflow 锚未拒绝")
	}
	if _, err := NormalizeW5DrainNotice(W5DrainNotice{Workflow: "wf", Run: 1, Node: "n"}, now); err == nil {
		t.Fatal("缺退出事实载荷未拒绝")
	}
}

// TestW5DrainHTTPGateAndNotify HTTP 面：在途=409 拒绝换装；终态=200 静止点；通知幂等 201→200。
func TestW5DrainHTTPGateAndNotify(t *testing.T) {
	db := filepath.Join(t.TempDir(), "rt.db")
	t.Setenv(W5DrainEnvDB, db)
	t.Setenv("CORE_SYSTEM_RUNTIME_DB", "")
	t.Setenv("CORE_SYSTEM_OPS_DB", "")
	t.Setenv(W5DrainEnvLockDir, "")
	t.Setenv(W5DrainEnvLedger, filepath.Join(t.TempDir(), "notices.jsonl"))

	seed, err := runtimestore.Open(runtimestore.DriverName, db)
	if err != nil {
		t.Fatal(err)
	}
	w5drainSeedSpawn(t, seed, 21, 77, "pid:99999999", workflow.SpawnSpawned)
	_ = seed.Close()

	gate := func() int {
		rec := httptest.NewRecorder()
		w5drainGateHandler(rec, httptest.NewRequest(http.MethodPost, W5DrainPath+"/gate", nil))
		return rec.Code
	}
	if code := gate(); code != http.StatusConflict {
		t.Fatalf("有在途会话 gate 未拒绝：HTTP %d", code)
	}

	seed, err = runtimestore.Open(runtimestore.DriverName, db)
	if err != nil {
		t.Fatal(err)
	}
	w5drainSeedSpawn(t, seed, 21, 77, "pid:99999999", workflow.SpawnCompleted)
	_ = seed.Close()
	if code := gate(); code != http.StatusOK {
		t.Fatalf("静止点 gate 未放行：HTTP %d", code)
	}

	notifyBody := `{"workflow":"core-system-developer-loop","run":77,"node":"developer-system","signal":"SIGTERM"}`
	notify := func() (int, map[string]any) {
		rec := httptest.NewRecorder()
		w5drainNotifyHandler(rec, httptest.NewRequest(http.MethodPost, W5DrainPath+"/notify", strings.NewReader(notifyBody)))
		var body map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		return rec.Code, body
	}
	code, body := notify()
	if code != http.StatusCreated || body["completed"] != false {
		t.Fatalf("SIGTERM 通知未如实落账：HTTP %d body=%v", code, body)
	}
	code, body = notify()
	if code != http.StatusOK || body["duplicate"] != true {
		t.Fatalf("重复通知不幂等：HTTP %d body=%v", code, body)
	}
}

func w5drainCollectRuns(t *testing.T, s runtimestore.Store) []runtimestore.RunRow {
	t.Helper()
	rows, err := listW5DrainRuns(s)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func w5drainCollectSpawns(t *testing.T, s runtimestore.Store) []runtimestore.ServiceSpawnRow {
	t.Helper()
	rows, err := listW5DrainSpawns(s)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func intPtr(n int) *int { return &n }
