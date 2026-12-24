package workflow

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
)

func TestAgentCLIRestartKeepsSpawnEvidence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runtime.db")
	open := func() runtimestore.Store {
		s, err := runtimestore.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	db := open()
	first := NewAgentCLISpawnLog(&AgentCLISpawnOptions{Store: db})
	prev := first.Dispatch(AgentCLISpawnRecord{Run: 31, Workflow: "release", Node: "prepare", Phase: "Preparing", Context: []string{"input"}})
	first.AttachSession(prev.Seq, "session-a", "")
	first.MarkCompleted(prev.Run, prev.Node, SpawnAgentCLIFailed)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db = open()
	defer db.Close()
	second := NewAgentCLISpawnLog(&AgentCLISpawnOptions{Store: db})
	next := second.Dispatch(AgentCLISpawnRecord{Run: 33, Workflow: "release", Node: "prepare", Phase: "Preparing"})
	rows, err := db.ListAgentCLISpawns(0, 0)
	if err != nil || next.Seq <= prev.Seq || len(rows) != 2 || rows[0].Run != 31 || rows[0].Session != "session-a" || rows[0].Status != SpawnAgentCLIFailed {
		t.Fatalf("new launch replaced prior session: seq=%d prior=%d rows=%d err=%v", next.Seq, prev.Seq, len(rows), err)
	}
	state := second.State()
	if len(state.Records) != 2 || len(state.Records[0].Context) != 1 || state.Records[0].Context[0] != "input" || !state.Records[0].At.Equal(prev.At) {
		t.Fatal("lost persisted receipt")
	}
}

func TestAgentCLIRestartProtectsActiveAcrossPages(t *testing.T) {
	db, err := runtimestore.Open("memory", "")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now().UTC()
	for i := 1; i <= restorePage+1; i++ {
		rec := AgentCLISpawnRecord{Seq: int64(i * 2), Run: int64(i), Node: "build", Workflow: "pipeline", Status: SpawnAgentCLICompleted, At: now}
		if i == 1 {
			rec.Status = SpawnAgentCLIStarted
			rec.Session = "live"
		}
		if err := db.AppendAgentCLISpawn(agentCLISpawnToRow(rec)); err != nil {
			t.Fatal(err)
		}
	}
	s := NewAgentCLISpawnLog(&AgentCLISpawnOptions{Store: db, RingSize: 2})
	records, err := s.ReviewRecords(2)
	if err != nil || len(records) != 1 || records[0].Seq != 4 || records[0].Run != 2 {
		t.Fatal("review lost archived attempt")
	}
	if s.Dispatch(AgentCLISpawnRecord{Run: 1, Node: "build"}).Seq != 0 {
		t.Fatal("duplicated active invocation")
	}
	if newRec := s.Dispatch(AgentCLISpawnRecord{Run: 999, Node: "build"}); newRec.Seq != int64((restorePage+1)*2+1) {
		t.Fatalf("wrong next sequence: %d", newRec.Seq)
	}
	if _, _, ok := s.CompleteReceipt(1, "build", SpawnAgentCLICompleted, "agent-cli:1:build:1"); ok {
		t.Fatal("late receipt accepted")
	}
	if _, session, ok := s.CompleteReceipt(1, "build", SpawnAgentCLICompleted, "agent-cli:1:build:2"); !ok || session != "live" {
		t.Fatal("missing active receipt")
	}
	if state := s.State(); len(state.Records) != 2 || state.Spawned != restorePage+2 {
		t.Fatalf("ring=%d, accepted=%d", len(state.Records), state.Spawned)
	}
}

func TestAgentCLIStoreRejectsForeignAttempt(t *testing.T) {
	for _, driver := range []string{"sqlite", "memory"} {
		t.Run(driver, func(t *testing.T) {
			db, err := runtimestore.Open(driver, "")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			r := runtimestore.AgentCLISpawnRow{Seq: 4, Run: 50, Workflow: "job", Node: "start", Phase: "Start", Status: "started", At: time.Now().UTC().Format(time.RFC3339Nano)}
			if err := db.AppendAgentCLISpawn(r); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 5; i++ {
				other := r
				switch i {
				case 0:
					other.Run++
				case 1:
					other.Node = "other"
				case 2:
					other.At = "different"
				case 3:
					other.Workflow = "other"
				case 4:
					other.Phase = "other"
				}
				if err := db.AppendAgentCLISpawn(other); err == nil {
					t.Errorf("identity conflict %d overwrote evidence", i)
				}
			}
			r.Session = "first"
			r.Status = "failed"
			if err := db.AppendAgentCLISpawn(r); err != nil {
				t.Fatal(err)
			}
			changed := r
			changed.Session = "other"
			if err := db.AppendAgentCLISpawn(changed); err == nil {
				t.Fatal("rebound terminal session")
			}
			rows, err := db.ListAgentCLISpawns(0, 0)
			if err != nil || len(rows) != 1 || rows[0].Session != "first" {
				t.Fatal("stored session lost")
			}
		})
	}
}

type failingSpawnRestore struct{ runtimestore.Store }

func (f failingSpawnRestore) ListAgentCLISpawns(limit int, since int64) ([]runtimestore.AgentCLISpawnRow, error) {
	return nil, fmt.Errorf("read failure")
}

func TestAgentCLIUnreadableSequenceDoesNotLaunch(t *testing.T) {
	db, err := runtimestore.Open("memory", "")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := NewAgentCLISpawnLog(&AgentCLISpawnOptions{Store: failingSpawnRestore{db}})
	if s.RestoreError() == nil {
		t.Fatal("missing startup error")
	}
	if s.Dispatch(AgentCLISpawnRecord{Run: 9, Node: "step"}).Seq != 0 {
		t.Fatal("launched with unverified sequence")
	}
}
