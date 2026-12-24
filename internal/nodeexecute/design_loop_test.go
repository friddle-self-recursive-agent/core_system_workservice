package nodeexecute

import (
	"encoding/json"
	"os"
	"testing"
)

func TestDesignLoopSimulation(t *testing.T) {
	dir := t.TempDir()
	for _, key := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(key, dir)
	}
	r := NewRunner("")
	r.RegisterBuiltin(DesignLoop, "simulate", SimulateDesignLoop)
	in := DesignEvidence{Checks: []string{"login", "order"}, Passed: []string{"login"}, Failed: []string{"order"}, CanRework: true, Limit: 1}
	test := func(expected string) {
		t.Helper()
		raw, _ := json.Marshal(in)
		out := r.RunDeclared(t.Context(), NodeExecuteOps{Name: DesignLoop, Implementation: Implementation{Type: ImplBuiltin}, Ops: []string{"simulate"}}, "simulate", raw)
		var data struct {
			Result  DesignVerdict
			Sandbox map[string]string
		}
		if !out.OK || json.Unmarshal(out.Output, &data) != nil || data.Result.Action != expected || data.Sandbox["address"] != "sqlite:///verification.sqlite" || data.Sandbox["fileRef"] != "file:verification.sqlite" {
			t.Fatal(out.Error, string(out.Output))
		}
		if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
			t.Fatal(err, files)
		}
	}
	test("repair")
	in.Repairs = 1
	test("hold")
	in.Failed = nil
	in.Verified = true
	test("hold")
	in.Passed = in.Checks
	test("verified")
	in.Checks = []string{"login", "login"}
	test("hold")
}
