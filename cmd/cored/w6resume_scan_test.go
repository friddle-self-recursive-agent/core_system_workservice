// w6resume_scan_test.go —— issue #90 lazy 全局恢复扫描验收：
//  1. 死会话检测：disposed/opaque 死锚→receipt-missing Escalate（不冒充完成、不改 run 状态）；
//  2. 活锚跳过：pid 锚可证活 / 会话账本 live→reattach，零出站；
//  3. 重启重扫幂等：同账本两拍 + 重开账本再拍→零重复事件；
//  4. 不冒充完成：全链路无 ServiceSessionCompleted、无 completed=true 留痕；
//  5. 启动时间比对：本启动会话跳过、真完成回执跳过；
//  6. 候选过滤 + #82 账本键去重。
package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheduler"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func w6resumeStore(t *testing.T) runtimestore.Store {
	t.Helper()
	s, err := runtimestore.Open("memory", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// w6resumeSeed 落一条 suspended/service run + 一条在途 spawn（时刻可控）。
func w6resumeSeed(t *testing.T, store runtimestore.Store, run int64, session, spawnStatus string, spawnAt time.Time) {
	t.Helper()
	spec, _ := json.Marshal(map[string]string{"suspendWhy": workflow.SuspendService})
	if err := store.AppendRun(runtimestore.RunRow{
		Run: run, Workflow: "core-system-developer-loop", Phase: "Executing",
		Status: workflow.RunSuspended, SpecJSON: string(spec), SessionID: session,
		Involved:  "Workflow/global/core-system-developer-loop",
		StartedAt: spawnAt.UTC().Format(time.RFC3339Nano), HistoryJSON: "[]",
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.AppendServiceSpawn(runtimestore.ServiceSpawnRow{
		Seq: run, Run: run, Workflow: "core-system-developer-loop", Node: "developer-system",
		Phase: "Executing", Service: "developer-system", Op: "develop",
		Status: spawnStatus, Session: session, At: spawnAt.UTC().Format(time.RFC3339Nano),
	}); err != nil {
		t.Fatal(err)
	}
}

// w6resumeSink 捕获事件注入面载荷（httptest 零外网）。
func w6resumeSink(t *testing.T) (string, *http.Client, func() []map[string]any) {
	t.Helper()
	var mu sync.Mutex
	got := []map[string]any{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p map[string]any
		_ = json.NewDecoder(r.Body).Decode(&p)
		mu.Lock()
		got = append(got, p)
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, srv.Client(), func() []map[string]any {
		mu.Lock()
		defer mu.Unlock()
		out := make([]map[string]any, len(got))
		copy(out, got)
		return out
	}
}

// TestW6ResumeDeadSessionDetected 死会话（不可证活锚）→ receipt-missing Escalate；
// run 状态原样 suspended/service（缺口可见，交 #79 闸收口，不冒充完成）。
func TestW6ResumeDeadSessionDetected(t *testing.T) {
	store := w6resumeStore(t)
	bootAt := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	now := bootAt.Add(10 * time.Minute)
	w6resumeSeed(t, store, 253, "pid:99999999", workflow.SpawnSpawned, bootAt.Add(-30*time.Minute))
	url, hc, payloads := w6resumeSink(t)

	rep, err := W6ResumeTick(store, OpenMustW6Ledger(t, ""), W5DrainAnchorAlive, url, hc, bootAt, now)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Candidates != 1 || rep.ReceiptMissingCount() != 1 || len(rep.Published) != 1 || rep.Published[0].Status != "sent" {
		t.Fatalf("死会话应识别 1 条并成功出站: %+v", rep)
	}
	a := rep.Actions[0]
	if a.Kind != W5DrainKindReceiptMissing || !strings.Contains(a.Reason, "restart-orphan") || a.Type != "Escalate" || a.Level != "error" {
		t.Fatalf("动作应为回执缺失 Escalate（非完成）: %+v", a)
	}
	if a.DedupKey == "" || a.Involved != "Workflow/global/core-system-developer-loop" {
		t.Fatalf("dedupKey/involved 应随行: %+v", a)
	}
	got := payloads()
	if len(got) != 1 || got[0]["type"] != "Escalate" {
		t.Fatalf("出站应只发 Escalate（disposed≠done）: %+v", got)
	}
	if strings.Contains(fmt.Sprint(got), "ServiceSessionCompleted") {
		t.Fatalf("回执缺失载荷不得夹带完成事件: %+v", got)
	}
	// run 状态零翻转（本面不写 run）。
	runs, err := store.ListRuns(10, 0)
	if err != nil || len(runs) != 1 || runs[0].Status != workflow.RunSuspended {
		t.Fatalf("run 状态不应被恢复面改写: %+v err=%v", runs, err)
	}
}

// TestW6ResumeLiveAnchorSkipped pid 锚可证活 → reattach 意图零出站（等真实完成回执）。
func TestW6ResumeLiveAnchorSkipped(t *testing.T) {
	store := w6resumeStore(t)
	bootAt := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	now := bootAt.Add(10 * time.Minute)
	livePID := fmt.Sprintf("pid:%d", os.Getpid())
	w6resumeSeed(t, store, 254, livePID, workflow.SpawnSpawned, bootAt.Add(-time.Minute))
	url, hc, payloads := w6resumeSink(t)

	rep, err := W6ResumeTick(store, OpenMustW6Ledger(t, ""), W5DrainAnchorAlive, url, hc, bootAt, now)
	if err != nil {
		t.Fatal(err)
	}
	if rep.ReattachCount() != 1 || rep.ReceiptMissingCount() != 0 || len(rep.Published) != 0 {
		t.Fatalf("活锚应只记 reattach 且零出站: %+v", rep)
	}
	if len(payloads()) != 0 {
		t.Fatalf("活锚不应出站任何事件: %+v", payloads())
	}
}

// TestW6ResumeSessionLedgerLiveSkipped session 锚（opaque id）经会话心跳账本判活 → 跳过。
func TestW6ResumeSessionLedgerLiveSkipped(t *testing.T) {
	store := w6resumeStore(t)
	bootAt := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	now := bootAt.Add(2 * time.Minute)
	w6resumeSeed(t, store, 262, "sess-opaque-1161d365", workflow.SpawnSpawned, bootAt.Add(-time.Minute))
	ops, err := opslog.OpenSQLite("")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ops.Close() }()
	if err := ops.UpsertSessionHeartbeat(opslog.SessionHeartbeat{
		SessionID: "sess-opaque-1161d365", State: opslog.SessionStateLive, UpdatedAt: now.Add(-time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	alive := w6resumeLoadAlive(ops, now) // 合成 pid锚 || 会话账本观测（同一拍时钟）
	url, hc, payloads := w6resumeSink(t)

	rep, err := W6ResumeTick(store, OpenMustW6Ledger(t, ""), alive, url, hc, bootAt, now)
	if err != nil {
		t.Fatal(err)
	}
	if rep.ReattachCount() != 1 || len(payloads()) != 0 {
		t.Fatalf("opaque session 账本 live 应判活锚跳过: %+v payloads=%+v", rep, payloads())
	}
}

// TestW6ResumeRestartRescanIdempotent 同账本两拍 + 重开账本（模拟进程重启）再拍→零重复事件。
func TestW6ResumeRestartRescanIdempotent(t *testing.T) {
	store := w6resumeStore(t)
	bootAt := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	now := bootAt.Add(10 * time.Minute)
	w6resumeSeed(t, store, 253, "pid:99999999", workflow.SpawnSpawned, bootAt.Add(-30*time.Minute))
	url, hc, payloads := w6resumeSink(t)
	ledgerPath := filepath.Join(t.TempDir(), "w6resume-ledger.jsonl")
	ledger, err := OpenW5DrainLedger(ledgerPath)
	if err != nil {
		t.Fatal(err)
	}

	first, err := W6ResumeTick(store, ledger, W5DrainAnchorAlive, url, hc, bootAt, now)
	if err != nil {
		t.Fatal(err)
	}
	second, err := W6ResumeTick(store, ledger, W5DrainAnchorAlive, url, hc, bootAt, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if first.ReceiptMissingCount() != 1 || second.ReceiptMissingCount() != 0 || len(second.Actions) != 0 {
		t.Fatalf("重扫应幂等零动作: first=%+v second=%+v", first, second)
	}
	// 模拟重启：从磁盘重开账本（#82 同路径），再扫仍零重复。
	reopened, err := OpenW5DrainLedger(ledgerPath)
	if err != nil {
		t.Fatal(err)
	}
	third, err := W6ResumeTick(store, reopened, W5DrainAnchorAlive, url, hc, bootAt, now.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if len(third.Actions) != 0 || len(payloads()) != 1 {
		t.Fatalf("跨重启重扫不得重复上报: third=%+v payloads=%+v", third, payloads())
	}
}

// TestW6ResumeNoFakeCompletion 宿主通知 completed=false / disposed ≠ done；
// 真完成已回执（completed=true）则跳过——两条路都绝不发 ServiceSessionCompleted。
func TestW6ResumeNoFakeCompletion(t *testing.T) {
	store := w6resumeStore(t)
	bootAt := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	now := bootAt.Add(10 * time.Minute)
	url, hc, payloads := w6resumeSink(t)

	// ① SIGTERM/disposed 通知（completed=false）：报缺口，不带完成事实。
	ledger, err := OpenW5DrainLedger("")
	if err != nil {
		t.Fatal(err)
	}
	code := 143
	notice, err := NormalizeW5DrainNotice(W5DrainNotice{
		Kind: W5DrainKindShutdown, Workflow: "core-system-developer-loop", Run: 253,
		Node: "developer-system", Session: "pid:99999999", ExitCode: &code, Signal: "SIGTERM",
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	if notice.Completed {
		t.Fatal("SIGTERM 通知不得被归一化成 completed=true")
	}
	if _, err := ledger.Add(notice); err != nil {
		t.Fatal(err)
	}
	w6resumeSeed(t, store, 253, "pid:99999999", workflow.SpawnSpawned, bootAt.Add(-time.Minute))
	rep, err := W6ResumeTick(store, ledger, W5DrainAnchorAlive, url, hc, bootAt, now)
	if err != nil {
		t.Fatal(err)
	}
	a := rep.Actions[0]
	if a.Kind != W5DrainKindReceiptMissing || a.Reason != "shutdown-no-completion" || a.ExitCode == nil || *a.ExitCode != 143 || a.Signal != "SIGTERM" {
		t.Fatalf("未完成通知应原样带退出事实并报缺口: %+v", a)
	}
	if strings.Contains(fmt.Sprint(payloads()), "ServiceSessionCompleted") {
		t.Fatalf("disposed 不得冒充完成: %+v", payloads())
	}

	// ② 真完成已回执（completed=true）：跳过，零出站。
	store2 := w6resumeStore(t)
	w6resumeSeed(t, store2, 254, "sess-done", workflow.SpawnSpawned, bootAt.Add(-time.Minute))
	ledger2, err := OpenW5DrainLedger("")
	if err != nil {
		t.Fatal(err)
	}
	zero := 0
	done, err := NormalizeW5DrainNotice(W5DrainNotice{
		Kind: W5DrainKindShutdown, Workflow: "core-system-developer-loop", Run: 254,
		Node: "developer-system", Session: "sess-done", ExitCode: &zero, Completed: true,
	}, now)
	if err != nil || !done.Completed {
		t.Fatalf("真完成通知应成立: %+v err=%v", done, err)
	}
	if _, err := ledger2.Add(done); err != nil {
		t.Fatal(err)
	}
	rep2, err := W6ResumeTick(store2, ledger2, W5DrainAnchorAlive, url, hc, bootAt, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep2.Actions) != 1 || rep2.Actions[0].Kind != "skip-completed" || len(payloads()) != 1 {
		t.Fatalf("真完成已回执应跳过: %+v payloads=%+v", rep2, payloads())
	}
	for _, n := range ledger.List() {
		if n.Completed && n.Run == 253 {
			t.Fatalf("未完成的 disposed 行不得记 completed=true: %+v", n)
		}
	}
}

// TestW6ResumeBootTimeGate 本进程启动后新拉起的会话跳过（不由 lazy 面重复处置）。
func TestW6ResumeBootTimeGate(t *testing.T) {
	store := w6resumeStore(t)
	bootAt := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	now := bootAt.Add(time.Minute)
	w6resumeSeed(t, store, 300, "pid:99999999", workflow.SpawnSpawned, bootAt.Add(30*time.Second))
	url, hc, payloads := w6resumeSink(t)
	rep, err := W6ResumeTick(store, OpenMustW6Ledger(t, ""), W5DrainAnchorAlive, url, hc, bootAt, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Actions) != 1 || rep.Actions[0].Kind != "skip-current-boot" || len(payloads()) != 0 {
		t.Fatalf("本启动会话应跳过且零出站: %+v payloads=%+v", rep, payloads())
	}
}

// TestW6ResumeCollectFilters 候选过滤：非 suspended/service 不收；终态投影不算在途；
// 同 run 多 spawn 取最新 seq。
func TestW6ResumeCollectFilters(t *testing.T) {
	store := w6resumeStore(t)
	bootAt := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	old := bootAt.Add(-time.Hour)
	w6resumeSeed(t, store, 1, "s1", workflow.SpawnSpawned, old)
	// 非 service 挂起
	spec, _ := json.Marshal(map[string]string{"suspendWhy": workflow.SuspendSelfApprove})
	if err := store.AppendRun(runtimestore.RunRow{
		Run: 2, Workflow: "wf", Status: workflow.RunSuspended, SpecJSON: string(spec), Phase: "Executing",
		HistoryJSON: "[]", StartedAt: old.Format(time.RFC3339Nano),
	}); err != nil {
		t.Fatal(err)
	}
	// 终态投影不算在途
	if err := store.AppendServiceSpawn(runtimestore.ServiceSpawnRow{
		Seq: 3, Run: 2, Workflow: "wf", Node: "n", Status: workflow.SpawnCompleted, Session: "s2", At: old.Format(time.RFC3339Nano),
	}); err != nil {
		t.Fatal(err)
	}
	// 同 run 多 spawn 取最新 seq（旧锚 alive、新锚死 → 新锚胜）。
	if err := store.AppendServiceSpawn(runtimestore.ServiceSpawnRow{
		Seq: 10, Run: 1, Workflow: "core-system-developer-loop", Node: "new-node",
		Status: workflow.SpawnSpawned, Session: "s-new", At: old.Add(time.Minute).Format(time.RFC3339Nano),
	}); err != nil {
		t.Fatal(err)
	}
	runs, err := listW5DrainRuns(store)
	if err != nil {
		t.Fatal(err)
	}
	spawns, err := listW5DrainSpawns(store)
	if err != nil {
		t.Fatal(err)
	}
	cands := CollectW6ResumeCandidates(runs, spawns, bootAt)
	if len(cands) != 1 || cands[0].Run != 1 || cands[0].Node != "new-node" || cands[0].Session != "s-new" || !cands[0].BeforeBoot {
		t.Fatalf("候选应只 run1 且取最新 spawn 锚: %+v", cands)
	}
}

// TestW6ResumeStateSourceUnknown 状态源不可知=零动作（不把查不到冒充已恢复）。
func TestW6ResumeStateSourceUnknown(t *testing.T) {
	url, hc, payloads := w6resumeSink(t)
	rep, err := W6ResumeTick(nil, OpenMustW6Ledger(t, ""), W5DrainAnchorAlive, url, hc, time.Now(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if rep.Candidates != 0 || len(rep.Actions) != 0 || rep.Note == "" || len(payloads()) != 0 {
		t.Fatalf("无 DB 应诚实降级零动作: %+v note=%q", rep, rep.Note)
	}
}

// OpenMustW6Ledger 测试账本快捷构造（空=纯内存）。
func OpenMustW6Ledger(t *testing.T, path string) *W5DrainLedger {
	t.Helper()
	l, err := OpenW5DrainLedger(path)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// 确保 scheduler 观测面在 cored 侧按接口消费（编译期契约）。
var _ scheduler.SessionSource = (*opslog.SQLiteStore)(nil)
