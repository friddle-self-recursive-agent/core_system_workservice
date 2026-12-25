package runtimestore

import (
	"errors"
	"slices"
	"testing"
	"time"
)

func TestRunCleanupAllPaths(t *testing.T) {
	stores := openDualRT(t)
	stores["memory"] = &MemoryStore{}
	for name, s := range stores {
		t.Run(name, func(t *testing.T) {
			store := s.(interface {
				DeleteEndedRuns([]int64) ([]int64, error)
				RemovedRuns([]int64) ([]int64, error)
				RunHighWater() (int64, error)
			})
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			old := time.Now().UTC().Add(-72 * time.Hour).Format(time.RFC3339Nano)
			for id := int64(41); id <= 46; id++ {
				row := RunRow{Run: id, Status: "converged", Workflow: "shared", StartedAt: old}
				if id == 42 {
					row.Status = "suspended"
				}
				if id == 44 {
					row.Workflow = "retired"
				}
				if id == 45 {
					row.StartedAt = time.Now().UTC().Format(time.RFC3339Nano)
				}
				must(s.AppendRun(row))
				must(s.AppendServiceSpawn(ServiceSpawnRow{Run: id, Seq: id, Workflow: row.Workflow}))
				must(s.AppendAgentCLISpawn(AgentCLISpawnRow{Run: id, Seq: id, Workflow: row.Workflow, Node: "review", Status: "started"}))
			}
			if _, err := s.DeleteRun(42); !errors.Is(err, ErrHistoryInFlight) {
				t.Fatalf("live delete: %v", err)
			}
			if _, err := s.DeleteWorkflowHistory("shared"); !errors.Is(err, ErrHistoryInFlight) {
				t.Fatalf("live workflow: %v", err)
			}
			ws := s.(WorkspaceStore)
			first, err := ws.ReserveWorkspace(41, "agent", "binding")
			must(err)
			reused, err := ws.ReserveWorkspace(41, "agent", "binding")
			must(err)
			other, err := ws.ReserveWorkspace(42, "agent", "binding")
			must(err)
			if first != reused || other.Handle == first.Handle {
				t.Fatal("bad workspace scope")
			}
			one, err := s.DeleteRun(41)
			must(err)
			if one.Runs != 1 || one.Spawns != 2 {
				t.Fatal(one)
			}
			pending, err := ws.RetiredWorkspaces()
			must(err)
			if len(pending) != 1 || pending[0] != first {
				t.Fatal("incorrect workspace cleanup")
			}
			must(ws.AcknowledgeWorkspace(first))
			if _, err := ws.ReserveWorkspace(41, "agent", "binding"); err == nil {
				t.Fatal("workspace resurrected")
			}
			if pending, err = ws.RetiredWorkspaces(); err != nil || len(pending) != 0 {
				t.Fatal("release not acknowledged")
			}
			repeat, err := s.DeleteRun(41)
			must(err)
			if repeat.Runs != 0 || repeat.Spawns != 0 {
				t.Fatal(repeat)
			}
			subset, err := store.DeleteEndedRuns([]int64{42, 43, 43, 999})
			must(err)
			if !slices.Equal(subset, []int64{43}) {
				t.Fatal(subset)
			}
			hist, err := s.DeleteWorkflowHistory("retired")
			must(err)
			if hist.Runs != 1 || hist.Spawns != 2 {
				t.Fatal(hist)
			}
			n, err := s.PurgeTerminalRuns(time.Now().Add(-24 * time.Hour))
			must(err)
			if n != 1 {
				t.Fatal("archived", n)
			}
			for _, id := range []int64{41, 43, 44, 46} {
				must(s.AppendRun(RunRow{Run: id, Status: "running"}))
				if err := s.AppendServiceSpawn(ServiceSpawnRow{Run: id, Seq: 100 + id}); !errors.Is(err, ErrRunRemoved) {
					t.Fatal("late service", id, err)
				}
				if err := s.AppendAgentCLISpawn(AgentCLISpawnRow{Run: id, Seq: 100 + id}); !errors.Is(err, ErrRunRemoved) {
					t.Fatal("late agent", id, err)
				}
			}
			hi, err := store.RunHighWater()
			must(err)
			if hi != 46 {
				t.Fatal("high water", hi)
			}
			runs, err := s.ListRuns(100, 40)
			must(err)
			a, err := s.ListAgentCLISpawns(100, 40)
			must(err)
			b, err := s.ListServiceSpawns(100, 40)
			must(err)
			if len(runs) != 2 || len(a) != 2 || len(b) != 2 || a[0].Run != 42 || a[1].Run != 45 || b[0].Run != 42 || b[1].Run != 45 {
				t.Fatalf("other runs changed: runs=%v agent=%v service=%v", runs, a, b)
			}
		})
	}
}

func TestRunCleanupRollsBack(t *testing.T) {
	s, err := Open("sqlite", "")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.AppendRun(RunRow{Run: 1, Status: "failed"}); err != nil {
		t.Fatal(err)
	}
	if err = s.AppendAgentCLISpawn(AgentCLISpawnRow{Run: 1, Seq: 1}); err != nil {
		t.Fatal(err)
	}
	db := s.(*SQLiteStore)
	if _, err = db.db.Exec("DROP TABLE rt_service_spawns"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.DeleteRun(1); err == nil {
		t.Fatal("expected failed transaction")
	}
	rows, _ := s.ListRuns(10, 0)
	spawns, _ := s.ListAgentCLISpawns(10, 0)
	ids, _ := db.RemovedRuns([]int64{1})
	if len(rows) != 1 || len(spawns) != 1 || len(ids) != 0 {
		t.Fatalf("partial cleanup %v %v %v", rows, spawns, ids)
	}
}
