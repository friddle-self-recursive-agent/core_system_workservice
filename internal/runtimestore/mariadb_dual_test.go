// mariadb_dual_test.go —— 运行态投影存储双后端接口级验收（issue #268：rt_* 表族
// ↔ database ops）。经驱动注册表 Open(driver) 跑双后端（sqlite=临时文件；mariadb=
// CORE_SYSTEM_TEST_MARIADB_DSN 注入，空=跳过——本机无实例不造假后端，联通验证待实例侧）。
// 覆盖：INSERT IGNORE/REPLACE INTO 翻译族、六类流水行写读、序号续接、timer 状态 upsert、
// 会话 upsert+rowid 游标（→AUTO_INCREMENT id）、唤醒会话回填、真删面。
package runtimestore

import (
	"os"
	"path/filepath"
	"testing"
)

func openDualRT(t *testing.T) map[string]Store {
	t.Helper()
	out := map[string]Store{}
	s, err := Open("sqlite", filepath.Join(t.TempDir(), "rt.db"))
	if err != nil {
		t.Fatalf("Open(sqlite): %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	out["sqlite"] = s
	if dsn := os.Getenv("CORE_SYSTEM_TEST_MARIADB_DSN"); dsn != "" {
		ms, err := Open(MariaDBDriverName, dsn)
		if err != nil {
			t.Fatalf("Open(mariadb): %v", err)
		}
		t.Cleanup(func() { _ = ms.Close() })
		out[MariaDBDriverName] = ms
	}
	return out
}

func TestIssue268DualBackendRuntimeFace(t *testing.T) {
	for driver, s := range openDualRT(t) {
		t.Run(driver, func(t *testing.T) {
			// 触发留痕（INSERT IGNORE 幂等——同 seq 重放 noop）+ 列举游标。
			tr := TriggerRow{Seq: 1, EventID: "e1", Type: "T", DedupKey: "d", Source: "s", Involved: "i", Level: "info", At: "at", ReceivedAt: "rat", Route: "r", CC: "", ForPred: "f", Owner: "o", ExecJSON: "{}", CCExecJSON: "{}", Scope: "global", Note: "n"}
			for i := 0; i < 2; i++ {
				if err := s.AppendTrigger(tr); err != nil {
					t.Fatalf("append trigger: %v", err)
				}
			}
			if rows, err := s.ListTriggers(10, 0); err != nil || len(rows) != 1 || rows[0].Cursor != 1 {
				t.Fatalf("list triggers: n=%d err=%v", len(rows), err)
			}
			// run 可演化投影（REPLACE upsert 翻译面 + 每版覆写取终态）。
			run := RunRow{Run: 1, Workflow: "wf", SpecSource: "spec", PhasesJSON: "[]", TransitionsJSON: "[]", Phase: "p1", Status: "running", BrakesJSON: "{}", HistoryJSON: "[]", TriggerSeq: 1, EventID: "e1", Type: "T", DedupKey: "d", Route: "r", Owner: "o", Target: "t", Involved: "i", StartedAt: "st", SessionID: "sess"}
			if err := s.AppendRun(run); err != nil {
				t.Fatalf("append run: %v", err)
			}
			run.Phase, run.Status, run.VerifyJSON, run.SpecJSON = "p2", "converged", "v", "{}"
			if err := s.AppendRun(run); err != nil {
				t.Fatalf("append run 2: %v", err)
			}
			runs, err := s.ListRuns(10, 0)
			if err != nil || len(runs) != 1 || runs[0].Status != "converged" || runs[0].SessionID != "sess" {
				t.Fatalf("list runs: n=%d err=%v", len(runs), err)
			}
			// 送达/唤醒/派单/service-spawn 四流水面。
			if err := s.AppendDelivery(DeliveryRow{Delivery: 1, Channel: "c", Origin: "o", Status: "sent", TriggerSeq: 1, EventID: "e1", Type: "T", DedupKey: "d", Level: "info", Route: "r", Owner: "o", Target: "t", At: "at", Attempts: 1, CompletedAt: "ct", Error: ""}); err != nil {
				t.Fatalf("append delivery: %v", err)
			}
			if err := s.AppendWake(WakeRow{Wake: 1, Agent: "a", Origin: "o", Status: "pending", Level: "info", TriggerSeq: 1, EventID: "e1", Type: "T", DedupKey: "d", Route: "r", Owner: "o", At: "at"}); err != nil {
				t.Fatalf("append wake: %v", err)
			}
			if err := s.AppendWakeSession(1, "loop-sess"); err != nil {
				t.Fatalf("wake session: %v", err)
			}
			wakes, err := s.ListWakes(10, 0)
			if err != nil || len(wakes) != 1 || wakes[0].SessionID != "loop-sess" {
				t.Fatalf("list wakes: n=%d err=%v", len(wakes), err)
			}
			if err := s.AppendDispatch(DispatchRow{Seq: 1, Agent: "a", Status: "ok", AutoLevel: "auto", Action: "act", Kind: "k", Workflow: "wf", Scope: "global", Connector: "c", Proposal: "p", Title: "t", Summary: "s", AcceptanceJSON: "[]", Priority: "high", Proposer: "p", RV: 1, EventID: "e1", NodesJSON: "[]", At: "at"}); err != nil {
				t.Fatalf("append dispatch: %v", err)
			}
			if err := s.AppendServiceSpawn(ServiceSpawnRow{Seq: 1, Run: 1, Workflow: "wf", Node: "n", Phase: "p", Service: "svc", Op: "op", Agent: "a", Role: "role", Context: "[]", Status: "ok", FailureEdge: "", Error: "", Session: "sess", At: "at"}); err != nil {
				t.Fatalf("append spawn: %v", err)
			}
			// timer 状态 upsert（REPLACE 翻译面；恢复面 key 升序全量）。
			if err := s.AppendTimerState(TimerStateRow{Key: "global/t1", LastFire: "lf", NextDue: "nd", UpdatedAt: "u"}); err != nil {
				t.Fatalf("timer upsert: %v", err)
			}
			if err := s.AppendTimerState(TimerStateRow{Key: "global/t1", LastFire: "lf2", NextDue: "nd2", UpdatedAt: "u2"}); err != nil {
				t.Fatalf("timer upsert 2: %v", err)
			}
			timers, err := s.ListTimerStates()
			if err != nil || len(timers) != 1 || timers[0].LastFire != "lf2" {
				t.Fatalf("list timers: n=%d err=%v", len(timers), err)
			}
			// 录入会话 upsert + rowid 游标分页（mariadb=AUTO_INCREMENT id 同序）。
			sess := IntakeSessionRow{SessionID: "i1", Kind: "k", Scope: "global", Name: "n", Proposer: "p", Turns: 1, GenVersion: 1, AskingField: "f", Ready: true, LastDryRunOk: false, FieldErrorCnt: 0, ReasonRef: "r", FieldsJSON: "{}", SourcesJSON: "{}", CreatedAt: "c", UpdatedAt: "u"}
			if err := s.AppendIntakeSession(sess); err != nil {
				t.Fatalf("append session: %v", err)
			}
			sess.Turns, sess.UpdatedAt = 2, "u2"
			if err := s.AppendIntakeSession(sess); err != nil {
				t.Fatalf("append session 2: %v", err)
			}
			s1, err := s.ListIntakeSessions(10, 0)
			if err != nil || len(s1) != 1 || !s1[0].Ready || s1[0].Turns != 2 || s1[0].Cursor <= 0 {
				t.Fatalf("list sessions: n=%d err=%v", len(s1), err)
			}
			s2, err := s.ListIntakeSessions(10, s1[0].Cursor)
			if err != nil || len(s2) != 0 {
				t.Fatalf("cursor page: n=%d err=%v", len(s2), err)
			}
			// 真删面（DELETE 词形两后端同 SQL）。
			if _, err := s.DeleteRun(1); err != nil {
				t.Fatalf("delete run: %v", err)
			}
			if rows, err := s.ListRuns(10, 0); err != nil || len(rows) != 0 {
				t.Fatalf("post-delete runs: n=%d err=%v", len(rows), err)
			}
			if _, err := s.DeleteWorkflowHistory("wf"); err != nil {
				t.Fatalf("delete history: %v", err)
			}
		})
	}
}
