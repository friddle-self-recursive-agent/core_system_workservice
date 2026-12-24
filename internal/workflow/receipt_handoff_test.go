package workflow

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

type inertOps struct{}

func (inertOps) RunOp(RunRecord, NodeView) {}

func TestReceiptHandoff(t *testing.T) {
	const doc = `
spec:
  phases:
    - {name: start, phase: Idle, unit: gate}
    - {name: prepare, phase: A, unit: connectops, connector: fixture, op: prepare}
    - {name: build, phase: B, unit: connectops, connector: fixture, op: build}
    - {name: report, phase: Reporting, unit: gate}
  transitions:
    - {from: Idle, on: advance, to: A}
    - {from: A, on: advance, to: B}
    - {from: B, on: advance, to: Reporting}
`

	start := func(t *testing.T, declaration string) (*RunLog, int64) {
		t.Helper()
		if err := ValidateDecl([]byte(declaration), nil); err != nil {
			t.Fatal(err)
		}
		r := NewRunLog(&RunOptions{Specs: DocsSpecs{Lookup: func(string) ([]byte, bool) { return []byte(declaration), true }}, ConnectOpsRunner: inertOps{}})
		now := time.Now()
		out := r.StartRunOutcome(TriggerRecord{Type: "ManualRun", Route: "workflows/fixture", Source: "manual", At: now, ReceivedAt: now, EventID: "event-x", DedupKey: "key-x"}, ExecutorBinding{Executor: ExecWorkflow, Target: "fixture"})
		if !out.Accepted {
			t.Fatal(out)
		}
		return r, out.RunID
	}
	check := func(t *testing.T, r *RunLog, id int64, step, want string) {
		t.Helper()
		rec, ok := r.RunOf(id)
		if !ok {
			t.Fatal("no run")
		}
		got := fmt.Sprintf("%s/%s", rec.Phase, rec.Status)
		t.Logf("%s => %s (wait=%q)", step, got, rec.SuspendWhy)
		if got != want {
			t.Errorf("expected %s", want)
		}
	}
	t.Run("unknown", func(t *testing.T) {
		r, id := start(t, doc)
		check(t, r, id, "start", "A/suspended")
		r.OpsSignal(id, "fixture", "unregistered decision", true, "typo")
		check(t, r, id, "ok=true decision=typo", "A/suspended")
		r.Advance()
		check(t, r, id, "advance tick", "A/suspended")
	})
	t.Run("replaced attempt", func(t *testing.T) {
		r, id := start(t, doc)
		old, _ := r.RunOf(id)
		r.mu.Lock()
		live := &r.ring[r.indexOfRunLocked(id)]
		histAppend(live, "A", "A", EdgeOpsRetry)
		r.mu.Unlock()
		r.CompleteOps(old, "stale", "", true, "advance", nil)
		check(t, r, id, "prior attempt", "A/suspended")
		latest, _ := r.RunOf(id)
		r.CompleteOps(latest, "ok", "", true, "advance", nil)
		check(t, r, id, "active attempt", "B/suspended")
	})
	t.Run("duplicate", func(t *testing.T) {
		r, id := start(t, doc)
		r.OpsSignal(id, "fixture", "A complete", true, "advance")
		check(t, r, id, "A receipt", "B/suspended")
		r.OpsSignal(id, "fixture", "A complete", true, "advance")
		check(t, r, id, "same A receipt again, B never replied", "B/suspended")
	})
	t.Run("twoEdges", func(t *testing.T) {
		if ValidateDecl([]byte(doc+"    - {from: A, on: advance, to: Failed}\n"), nil) == nil {
			t.Fatal("duplicate edge accepted")
		}
	})
	t.Run("binding", func(t *testing.T) {
		d := strings.ReplaceAll(doc, "op: prepare}", "op: prepare, outputs: [workspace]}")
		d = strings.ReplaceAll(d, "op: build}", "op: build, contextPassing: {fields: [base]}}")
		d = strings.ReplaceAll(d, "to: B}", "to: B, bind: {base: workspace}}")
		if ValidateDecl([]byte(strings.Replace(d, "base: workspace", "base: other", 1)), nil) == nil {
			t.Fatal("undeclared port")
		}
		r, id := start(t, d)
		a, _ := r.RunOf(id)
		r.CompleteOps(a, "missing", "", true, "advance", nil)
		check(t, r, id, "missing", "A/suspended")
		out := NodeArtifact{Kind: "NodeResult", Node: "prepare", Phase: "A", Role: "workspace", Name: "prepare:workspace", Summary: `{"rev":1}`}
		r.CompleteOps(a, "prepared", "", true, "advance", []NodeArtifact{out})
		check(t, r, id, "prepared", "B/suspended")
		out.Summary = `{"rev":2}`
		r.CompleteOps(a, "late", "", true, "advance", []NodeArtifact{out})
		r.FailOps(a, "late", "")
		check(t, r, id, "late A", "B/suspended")
		current, _ := r.RunOf(id)
		if value, ok := current.BoundInput("base"); !ok || string(value) != `{"rev":1}` {
			t.Fatal("lost binding", current.History, string(value))
		}
		r.CompleteOps(current, "prepared", "", true, "advance", nil)
		check(t, r, id, "distinct dispatch, same payload", "Reporting/running")
	})
	t.Run("entry", func(t *testing.T) {
		r, id := start(t, doc+"  entryPoints: [{node: prepare, events: [ManualRun]}]\n")
		check(t, r, id, "entry:ManualRun targets A", "A/suspended")
	})
}
