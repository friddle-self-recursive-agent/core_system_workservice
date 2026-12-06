// mariadb_dual_test.go —— ops DB 双后端接口级验收（issue #268：ops.db ↔ database ops）。
// sqlite 腿恒跑；mariadb 腿经 CORE_SYSTEM_TEST_MARIADB_DSN 注入（空=跳过——本机无实例
// 不造假后端，联通验证待实例侧）。覆盖冻结 Store 签名 + rowid 序（ORDER BY rowid→id 翻译）
// + upsert（draft/heartbeat）+ 审批账 + 对账。
package opslog

import (
	"os"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sqlcompat"
)

func newDualOps(t *testing.T) map[sqlcompat.Backend]*SQLiteStore {
	t.Helper()
	out := map[sqlcompat.Backend]*SQLiteStore{}
	s, err := OpenSQLite("")
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	out[sqlcompat.SQLite] = s
	if dsn := os.Getenv("CORE_SYSTEM_TEST_MARIADB_DSN"); dsn != "" {
		ms, err := OpenMariaDB(dsn)
		if err != nil {
			t.Fatalf("OpenMariaDB: %v", err)
		}
		t.Cleanup(func() { _ = ms.Close() })
		out[sqlcompat.MariaDB] = ms
	}
	return out
}

func TestIssue268DualBackendOpsFace(t *testing.T) {
	for backend, s := range newDualOps(t) {
		t.Run(string(backend), func(t *testing.T) {
			now := time.Now()
			// apply_log 流水 + QueryApply（rowid 落库序——mariadb 自增 id 同序）。
			for i, res := range []string{"ok", "denied", "noop"} {
				if err := s.AppendApply(ApplyLog{Ts: now.Add(time.Duration(i) * time.Second), FieldManager: "fm", Subject: "user:t", Obj: "Doc/global/x", ResourceVersion: int64(i + 1), Result: res}); err != nil {
					t.Fatalf("append apply: %v", err)
				}
			}
			rows, err := s.QueryApply("ok")
			if err != nil || len(rows) != 1 || rows[0].Obj != "Doc/global/x" {
				t.Fatalf("query apply: %v rows=%d", err, len(rows))
			}
			if n, err := s.CountApply("denied"); err != nil || n != 1 {
				t.Fatalf("count apply: %d %v", n, err)
			}
			// event_log 归档 + QueryEvents 最新优先（含 run 一等锚、scope 投影）。
			if err := s.AppendEvent(EventLog{Ts: now, EventID: "e1", Type: "DocApplied", Source: "t", Involved: "systems/dev", DedupKey: "d1", Severity: "info", RoutedTo: "hub", Scope: "systems/dev", Run: 7}); err != nil {
				t.Fatalf("append event: %v", err)
			}
			evs, err := s.QueryEvents(EventQuery{Type: "DocApplied"})
			if err != nil || len(evs) != 1 || evs[0].Run != 7 || evs[0].Scope != "systems/dev" {
				t.Fatalf("query events: %v %+v", err, evs)
			}
			// 审批独立账 + 过滤翻页。
			if err := s.AppendApproval(ApprovalLog{Ts: now, ApprovalID: "draft:Doc/global/x", Obj: "Doc/global/x", Decision: DecisionGranted, JudgedBy: "agent:a1", FieldManager: "console:approve", ResourceVersion: 3}); err != nil {
				t.Fatalf("append approval: %v", err)
			}
			aps, err := s.QueryApprovals(ApprovalQuery{By: ApprovalByAgent})
			if err != nil || len(aps) != 1 || aps[0].ResourceVersion != 3 {
				t.Fatalf("query approvals: %v %+v", err, aps)
			}
			// 对账不变量（ok=1 与 DocApplied=1 差=0）。
			if diff, err := s.Reconcile(); err != nil || diff != 0 {
				t.Fatalf("reconcile: diff=%d err=%v", diff, err)
			}
			// session_heartbeat upsert（ON CONFLICT→ON DUPLICATE KEY 翻译面）。
			if err := s.UpsertSessionHeartbeat(SessionHeartbeat{SessionID: "sess-268-" + string(backend), Ts: now, Phase: "phase", LastAction: "act", TaskName: "task", LongTask: true, HealAttempts: 1, State: SessionStateLongTask, UpdatedAt: now}); err != nil {
				t.Fatalf("heartbeat: %v", err)
			}
			if err := s.UpsertSessionHeartbeat(SessionHeartbeat{SessionID: "sess-268-" + string(backend), Ts: now.Add(time.Second), Phase: "phase2", LastAction: "act2", TaskName: "task2", State: SessionStateLive, UpdatedAt: now.Add(time.Second)}); err != nil {
				t.Fatalf("heartbeat upsert: %v", err)
			}
			hbs, err := s.AllSessionHeartbeats(10)
			if err != nil || len(hbs) == 0 {
				t.Fatalf("heartbeats: n=%d err=%v", len(hbs), err)
			}
			// draft upsert + 列举（ON CONFLICT DO UPDATE SET 多列翻译面）。
			if err := s.UpsertDraft(DraftRow{Kind: "Doc", Scope: "global", Name: "d268", Content: []byte("content"), FieldManager: "fm", ReasonRef: "r", BaseRV: 1, CreatedAt: now, UpdatedAt: now}); err != nil {
				t.Fatalf("upsert draft: %v", err)
			}
			if err := s.UpsertDraft(DraftRow{Kind: "Doc", Scope: "global", Name: "d268", Content: []byte("content2"), FieldManager: "fm", ReasonRef: "r2", Summary: "s", BaseRV: 2, CreatedAt: now, UpdatedAt: now}); err != nil {
				t.Fatalf("upsert draft 2: %v", err)
			}
			if _, err := s.CountDraft(); err != nil {
				t.Fatalf("count draft: %v", err)
			}
			if err := s.DeleteDraft("Doc", "global", "d268"); err != nil {
				t.Fatalf("delete draft: %v", err)
			}
		})
	}
}
