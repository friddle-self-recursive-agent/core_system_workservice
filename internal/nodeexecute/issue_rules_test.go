package nodeexecute

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

func TestIssueRulesSimulation(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	t.Setenv("TEMP", dir)
	t.Setenv("TMP", dir)
	input := json.RawMessage(`{"repository":"repo","now":"2026-02-10T00:00:00Z","rules":{"retryAfter":"6h"},
 "attempts":[{"repository":"repo","key":"1","active":true},{"repository":"repo","key":"2","started":"2026-02-09T23:00:00Z"},{"repository":"repo","key":"3","started":"2026-02-09T23:00:00Z"},{"repository":"other","key":"4","active":true},{"repository":"repo","key":"5","started":"2026-02-09T18:00:00Z"}],
 "issues":[{"key":"1"},{"key":"2","updated_at":"2026-02-09T20:00:00Z"},{"key":"3","updated_at":"2026-02-09T23:30:00Z"},{"key":"4"},{"key":"5","updated_at":"2026-02-09T12:00:00Z"}]}`)
	runner := NewRunner("")
	runner.RegisterBuiltin("issue-rules", "simulate", SimulateIssueRules)
	r := runner.RunDeclared(context.Background(), NodeExecuteOps{Name: "issue-rules", Ops: []string{"simulate"}, Implementation: Implementation{Type: ImplBuiltin}}, "simulate", input)
	var got struct {
		IssueResult
		Sandbox map[string]string
	}
	if !r.OK || json.Unmarshal(r.Output, &got) != nil || got.Sandbox["fileRef"] == "" || got.Held["1"] != "in-flight" || got.Held["2"] != "unchanged-cooldown" || !reflect.DeepEqual(got.Keep, []int{2, 3, 4}) {
		t.Fatalf("%s %s", r.Error, r.Output)
	}
	if entries, e := os.ReadDir(dir); e != nil || len(entries) > 0 {
		t.Fatal(entries, e)
	}
}
