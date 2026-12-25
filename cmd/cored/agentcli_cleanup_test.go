package main

import (
	"errors"
	"os"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func TestAgentRunCleanupScoped(t *testing.T) {
	for _, route := range []string{"single", "space", "history", "expiry"} {
		t.Run(route, func(t *testing.T) {
			store, err := runtimestore.Open("sqlite", "")
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			for id, status := range map[int64]string{7: "failed", 8: "suspended"} {
				if err := store.AppendRun(runtimestore.RunRow{Run: id, Status: status, Workflow: status, StartedAt: time.Now().Add(-48 * time.Hour).UTC().Format(time.RFC3339Nano)}); err != nil {
					t.Fatal(err)
				}
			}
			cli := workflow.NewAgentCLISpawnLog(&workflow.AgentCLISpawnOptions{Store: store})
			services := workflow.NewServiceSpawnLog(&workflow.ServiceSpawnOptions{Store: store})
			b := newAgentCLIBridge(cli, nil, "", nil)
			memo := workflow.NewRunMemo()
			release := runResourceCleanup(b, cli, services, memo)
			calls := 0
			b.runs = workflow.NewRunLog(&workflow.RunOptions{Store: store, RunsRemoved: func(ids map[int64]bool) {
				if _, ok := b.runs.RunOf(7); ok {
					t.Error("callback before removal")
				}
				calls++
				release(ids)
			}})
			a, doneA := b.trackInvocation(7)
			defer doneA()
			retry, doneB := b.trackInvocation(7)
			defer doneB()
			other, doneOther := b.trackInvocation(8)
			defer doneOther()
			home := t.TempDir()
			b.logins = map[string]*cliLogin{"7:review": {home: home, run: 7}, "8:review": {run: 8}}
			for _, id := range []int64{7, 8} {
				b.noteLoginWait(id, "review")
				memo.Set(id, "input", "x")
				if cli.Dispatch(workflow.AgentCLISpawnRecord{Run: id, Node: "review"}).Seq == 0 {
					t.Fatal("missing agent")
				}
				if services.Dispatch(workflow.ServiceSpawnRecord{Run: id, Node: "review"}).Seq == 0 {
					t.Fatal("missing service")
				}
			}
			if _, err = b.runs.DeleteRunChecked(8); !errors.Is(err, runtimestore.ErrHistoryInFlight) || calls != 0 {
				t.Fatal("active task released", err)
			}
			for _, ttl := range []time.Duration{0, -time.Hour} {
				if n, err := b.runs.ArchiveTerminalRuns(ttl); err != nil || n != 0 || calls != 0 || a.Err() != nil || memo.GetString(7, "input") != "x" {
					t.Fatalf("default archive touched reusable run: %v %v", n, err)
				}
			}
			switch route {
			case "single":
				_, err = b.runs.DeleteRunChecked(7)
			case "space":
				_, err = b.runs.DeleteEndedRunRecords([]int64{7})
			case "history":
				_, err = b.runs.PurgeWorkflowHistory("failed", 7)
			case "expiry":
				_, err = b.runs.ArchiveTerminalRuns(24 * time.Hour)
			}
			if err != nil {
				t.Fatal(err)
			}
			if a.Err() == nil || retry.Err() == nil || other.Err() != nil || calls != 1 {
				t.Fatal("incorrect cancellation")
			}
			if _, ok := memo.Get(7, "input"); ok || memo.GetString(8, "input") != "x" || len(b.calls) != 1 || len(b.logins) != 1 || len(b.loginWaits) != 1 {
				t.Fatal("task resources leaked")
			}
			if rows := cli.State().Records; len(rows) != 1 || rows[0].Run != 8 {
				t.Fatal(rows)
			}
			if rows := services.State().Records; len(rows) != 1 || rows[0].Run != 8 {
				t.Fatal(rows)
			}
			if _, err = b.runs.DeleteRunChecked(7); err != nil || calls != 1 {
				t.Fatal("repeat delete", err)
			}
			deadline := time.Now().Add(2 * time.Second)
			for {
				if _, err := os.Stat(home); os.IsNotExist(err) {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("profile left behind")
				}
				time.Sleep(10 * time.Millisecond)
			}
		})
	}
}
