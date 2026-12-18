// developer_loop_selfupdate_test.go —— #516 cored-self-update 判定分支回归锚。
//
// 背景（run 924 实证）：cored-self-update 声明判定词形 upgrade|current（Analyzing 迁移
// 表），共享判定器 judgeDeveloperLoop 缺 self-update 分支——timer run 永落缺省 close，
// close 边查表不中 → 「NodeExecute 未声明回执对应的迁移: close」挂死。本测锚定：
//
//  1. params.kind=self-update 分支真实产出 upgrade|current|close（词形与文档/对象声明
//     对齐），不再落「无修复计划」缺省 close；
//  2. 判据词形：behind=upgrade / aligned=current / 基线不可读=close 留因；
//  3. shared 读面 opsSelfUpgradeState：节点 params repo/bin 覆写优先（声明值优先）；
//  4. opsSelfUpgradeState 与 selfUpgradeProbe372 缺省探针同源（零旁路声明面）。
package main

import (
	"encoding/json"
	"strings"
	"testing"
)

// selfUpdateRaw 构造 nodeExecute 载荷（node.Params 经 bridge 摊平到 params 顶层——
// run/workflow/node/kind/repo/bin 同层并存，与 nodeexecute_bridge.go 真实词形一致）。
func selfUpdateRaw(t *testing.T, extra map[string]any) json.RawMessage {
	t.Helper()
	payload := map[string]any{
		"run": 951, "workflow": "cored-self-update", "node": "judge",
		"trigger": map[string]any{"type": "TimerTick", "source": "timer", "involved": "Workflow/global/cored-self-update"},
		"kind":    selfUpdateKind,
	}
	for k, v := range extra {
		payload[k] = v
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestSelfUpdateJudgeBranchDispatch(t *testing.T) {
	// kind=self-update 经 judgeDeveloperLoop 入口走专用分支（nil repo/judge 也不落
	// 「无修复计划」缺省 close 的必然路径——timer run 924 的病根回归锚）。
	orig := selfUpgradeProbeDefault
	selfUpgradeProbeDefault = func(string, string) selfUpgradeProbeState {
		return selfUpgradeProbeState{Repo: "r", Bin: "b", Target: "e24eaa5fffffffffffffffffffffffffffffffff", Behind: true, Checked: true}
	}
	t.Cleanup(func() { selfUpgradeProbeDefault = orig })
	judge := judgeDeveloperLoop(nil, nil, builtinDeps{})
	out, err := judge(nil, "judge", selfUpdateRaw(t, nil))
	if err != nil {
		t.Fatalf("judge 执行失败: %v", err)
	}
	var verdict struct {
		Decision string `json:"decision"`
		Reason   string `json:"reason"`
	}
	if err := json.Unmarshal(out, &verdict); err != nil {
		t.Fatalf("judge 输出非 JSON: %v (%s)", err, out)
	}
	if verdict.Decision != "upgrade" || strings.TrimSpace(verdict.Reason) == "" {
		t.Fatalf("behind 应判 upgrade 且留因，got decision=%s reason=%q", verdict.Decision, verdict.Reason)
	}
}

func TestSelfUpdateJudgeCloseBasis(t *testing.T) {
	// 非 self-update 触发零翻转：同一 judge 在无修复计划时仍落缺省 close（既有行为回归锚）。
	judge := judgeDeveloperLoop(nil, nil, builtinDeps{})
	raw, err := json.Marshal(map[string]any{
		"run": 952, "repository": "example/repo",
		"trigger": map[string]any{"type": "TimerTick", "source": "timer", "involved": "Workflow/global/other"},
	})
	if err != nil {
		t.Fatal(err)
	}
	out, err := judge(nil, "judge", raw)
	if err != nil {
		t.Fatalf("judge 执行失败: %v", err)
	}
	if !strings.Contains(string(out), `"decision":"close"`) || !strings.Contains(string(out), "没有已登记的代码修复计划") {
		t.Fatalf("非 self-update 触发应保持既有缺省 close 留因: %s", out)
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

// selfUpdateJudgeWithProbe 经可替换探针面注入状态后走分支主体（判据词形回归锚——
// 不触网不读 git，behind 判定与文档/对象声明词形对齐）。
func selfUpdateJudgeWithProbe(t *testing.T, st selfUpgradeProbeState) (string, string) {
	t.Helper()
	orig := selfUpgradeProbeDefault
	selfUpgradeProbeDefault = func(string, string) selfUpgradeProbeState { return st }
	t.Cleanup(func() { selfUpgradeProbeDefault = orig })
	params := map[string]any{"kind": selfUpdateKind, "repo": "r", "bin": "b"}
	out := judgeSelfUpdateBody(params)
	var verdict struct {
		Decision string `json:"decision"`
		Reason   string `json:"reason"`
	}
	if err := json.Unmarshal(out, &verdict); err != nil {
		t.Fatalf("judgeSelfUpdateBody 输出非 JSON: %v", err)
	}
	return verdict.Decision, verdict.Reason
}

func TestSelfUpdateParamsOverride(t *testing.T) {
	seen := struct{ repo, bin string }{}
	st := opsSelfUpgradeState(map[string]any{"kind": selfUpdateKind, "repo": "/declared/repo", "bin": "/declared/bin"},
		func(repo, bin string) selfUpgradeProbeState {
			seen.repo, seen.bin = repo, bin
			return selfUpgradeProbeState{Repo: repo, Bin: bin}
		})
	if seen.repo != "/declared/repo" || seen.bin != "/declared/bin" {
		t.Fatalf("节点声明覆写未生效（声明值优先）: %+v", seen)
	}
	if st.Repo != "/declared/repo" || st.Bin != "/declared/bin" {
		t.Fatalf("读面未透传声明值: %+v", st)
	}
}

func TestSelfUpdateProbeDefaultsHonest(t *testing.T) {
	// 缺省探针：repo 缺席 → gap 显式缺口；target 缺席 → behind=false（缺席不升级）。
	st := selfUpgradeProbe372("", "")
	if st.Gap == "" || st.Target != "" || st.Behind {
		t.Fatalf("repo 缺席应显式 gap 且不判 behind: %+v", st)
	}
}
