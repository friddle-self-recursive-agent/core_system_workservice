// service_spawn_247_test.go —— issue #247：spawn-error 的 failure_edge/error 两列落盘、
// 同 seq 演化覆写与重开恢复（端口漂移证据在重启后仍可审计）。
package runtimestore

import (
	"path/filepath"
	"testing"
)

func TestServiceSpawnErrorRoundTrip247(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runtime.db")
	s, err := Open("sqlite", path)
	if err != nil {
		t.Fatalf("打开 sqlite: %v", err)
	}
	row := ServiceSpawnRow{
		Seq: 1, Run: 7, Workflow: "gh-issue-trigger", Node: "developer-system",
		Phase: "Executing", Service: "developer-system", Op: "develop",
		Status: "spawn-error", FailureEdge: "spawn-unreachable",
		Error: "127.0.0.1:40417 connection refused", At: "2026-12-02T08:18:09Z",
	}
	if err := s.AppendServiceSpawn(row); err != nil {
		t.Fatalf("#247 追加 spawn-error 行: %v", err)
	}
	rows, err := s.ListServiceSpawns(0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].FailureEdge != "spawn-unreachable" || rows[0].Error == "" {
		t.Fatalf("#247 failure_edge/error 应往返无损，got=%+v", rows)
	}
	// 同 seq 演化：重试成功后旧失败证据被终态行覆写（可演化投影口径）。
	row.Status = "completed"
	row.Session = "session-247"
	row.FailureEdge = ""
	row.Error = ""
	if err := s.AppendServiceSpawn(row); err != nil {
		t.Fatalf("#247 同 seq 覆写: %v", err)
	}
	_ = s.Close()

	s2, err := Open("sqlite", path)
	if err != nil {
		t.Fatalf("重开 sqlite: %v", err)
	}
	defer s2.Close()
	rows, err = s2.ListServiceSpawns(0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Status != "completed" || rows[0].Session != "session-247" {
		t.Fatalf("#247 重开后终态应单行覆写，got=%+v", rows)
	}
	if rows[0].FailureEdge != "" || rows[0].Error != "" {
		t.Fatalf("#247 覆写应清空旧失败证据，got=%+v", rows[0])
	}
}
