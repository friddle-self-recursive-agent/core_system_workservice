package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestSelfUpdateTimerNoBaseline(t *testing.T) {
	t.Setenv(SelfUpgrade372EnvRepo, t.TempDir())
	raw := json.RawMessage(`{"run":924,"kind":"self-update","trigger":{"type":"TimerTick"},"bin":"/ignored"}`)
	out, err := judgeDeveloperLoop(nil, nil)(t.Context(), "judge", raw)
	if err != nil || !strings.Contains(string(out), `"decision":"close"`) || !strings.Contains(string(out), "origin/main") {
		t.Fatalf("missing baseline: %s %v", out, err)
	}
}

func TestSelfUpdateJudgeBranches(t *testing.T) {
	cases := []struct {
		name  string
		state selfUpgradeProbeState
		want  string
	}{
		{"behind=upgrade", selfUpgradeProbeState{Repo: "r", Bin: "b", Target: "e24eaa5fffffffffffffffffffffffffffffffff", Behind: true, Checked: true}, "upgrade"},
		{"aligned=current", selfUpgradeProbeState{Repo: "r", Bin: "b", Target: "e24eaa5fffffffffffffffffffffffffffffffff", Behind: false, Checked: true}, "current"},
		{"baseline-missing=close", selfUpgradeProbeState{Repo: "r", Bin: "b", Gap: "远端基线不可读（origin/main HEAD 解析缺席）——缺席不升级"}, "close"},
		{"binary-missing=close", selfUpgradeProbeState{Target: "e24eaa5"}, "close"},
		{"repo-missing=close", selfUpgradeProbeState{Bin: "b", Gap: "repo 缺席"}, "close"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			decision, reason := selfUpdateJudgeWithProbe(t, tc.state)
			if decision != tc.want {
				t.Fatalf("判词=%s 期望=%s（reason=%s）", decision, tc.want, reason)
			}
			if strings.TrimSpace(reason) == "" {
				t.Fatalf("判定必须留因（诚实缺口），decision=%s", decision)
			}
		})
	}
}

func selfUpdateJudgeWithProbe(t *testing.T, st selfUpgradeProbeState) (string, string) {
	t.Helper()
	out, err := selfUpdateDecision(st)
	var v struct{ Decision, Reason string }
	if err != nil || json.Unmarshal(out, &v) != nil {
		t.Fatalf("judgment: %s %v", out, err)
	}
	return v.Decision, v.Reason
}
