// guided_resume417_test.go —— #417 auth-terminal 投递 + 引导态续跑回归：
//
//	① HumanIntervention 词形扩 {kind: auth-terminal, url, hint}——投递落库含结构化 gotty url；
//	② 引导态挂起（EnterGuidedState）→ 监听解除（secretRef 探活转绿）→ 自动 advance 续跑；
//	③ 安全口径：SanitizeInterventions 脱敏（gotty URL 不进公开读面，留痕脱敏留事实）；
//	④ 写穿透：guidedState 随 run upsert / 恢复取最新词形。
package workflow

import (
	"errors"
	"testing"
)

// grProbe 探活替身：集合内的 ref=转绿。
func grProbe(green map[string]bool, misses *int) func(string) error {
	return func(ref string) error {
		if green[ref] {
			return nil
		}
		if misses != nil {
			*misses++
		}
		return errors.New("凭据未在账")
	}
}

// TestDeliverAuthTerminal #417 缺口 1：auth-terminal 干预投递词形（url/hint 随行落库）。
func TestDeliverAuthTerminal(t *testing.T) {
	r := mcRunLog(t, &mcSpawnCapture{})
	id := mcSuspendServiceRun(t, r)
	if ok := r.DeliverAuthTerminal(id, "http://127.0.0.1:8080/?arg=token=abcd1234", "codex login SSO 授权——完成后自动续跑"); !ok {
		t.Fatal("DeliverAuthTerminal 失败")
	}
	run := r.snapshotRun(t, id)
	var at *HumanIntervention
	for i := range run.Interventions {
		if run.Interventions[i].Kind == InterventionAuthTerminal {
			at = &run.Interventions[i]
		}
	}
	if at == nil {
		t.Fatal("auth-terminal 介入点缺席")
	}
	if at.URL == "" || at.Hint == "" {
		t.Fatalf("结构化 gotty 词形缺席: %+v", at)
	}
	// 引导态随投递挂上（未挂先挂口径）。
	if run.Guided == nil || run.Guided.AuthTerminal == nil || run.Guided.AuthTerminal.URL != at.URL {
		t.Fatalf("guidedState.AuthTerminal 词形失败: %+v", run.Guided)
	}
}

// TestGuidedResumeTick #417 缺口 2：挂起→探活未转绿保持挂起→转绿自动解除+advance 续跑。
func TestGuidedResumeTick(t *testing.T) {
	r := mcRunLog(t, &mcSpawnCapture{})
	id := mcSuspendServiceRun(t, r)
	misses := 0
	probe := grProbe(map[string]bool{}, &misses)

	if ok := r.EnterGuidedState(id, GuidedState{Kind: "input-secret", Hint: "录入 gh token",
		Gaps: []GuidedGap{{Type: "auth", Name: "gh", SecretRef: "secret:gh-token", Action: "input-secret"}},
	}); !ok {
		t.Fatal("EnterGuidedState 失败")
	}
	run := r.snapshotRun(t, id)
	if run.Guided == nil || run.Guided.Kind != "input-secret" {
		t.Fatalf("引导态未挂上: %+v", run.Guided)
	}
	// guided-wait 介入点留痕。
	waitSeen := false
	for _, iv := range run.Interventions {
		if iv.Kind == InterventionGuidedWait {
			waitSeen = true
		}
	}
	if !waitSeen {
		t.Fatal("guided-wait 介入点缺席")
	}

	// 未转绿：不解除（不冒充续跑）。
	if n := r.GuidedResumeTick(probe); n != 0 {
		t.Fatalf("未转绿不应解除: resumed=%d", n)
	}
	if run2 := r.snapshotRun(t, id); run2.Guided == nil {
		t.Fatal("未转绿引导态被误清")
	}

	// 转绿：解除 + guided-resumed 留痕 + 挂起复位 running（自动续跑）。
	green := grProbe(map[string]bool{"secret:gh-token": true}, nil)
	if n := r.GuidedResumeTick(green); n != 1 {
		t.Fatalf("转绿应解除 1 条: resumed=%d", n)
	}
	run3 := r.snapshotRun(t, id)
	if run3.Guided != nil {
		t.Fatalf("解除后引导态应清空: %+v", run3.Guided)
	}
	clearedSeen := false
	for _, iv := range run3.Interventions {
		if iv.Kind == InterventionGuidedCleared {
			clearedSeen = true
		}
	}
	if !clearedSeen {
		t.Fatal("guided-resumed 介入点缺席")
	}
	if run3.Status == RunSuspended {
		t.Fatalf("解除后 run 仍挂起: status=%s suspendWhy=%s", run3.Status, run3.SuspendWhy)
	}

	// 无 secretRef 的人工面缺口：不自动解除（诚实口径）——独立 RunLog 防环内串扰。
	r2 := mcRunLog(t, &mcSpawnCapture{})
	id2 := mcSuspendServiceRun(t, r2)
	_ = r2.EnterGuidedState(id2, GuidedState{Kind: "install-cli",
		Gaps: []GuidedGap{{Type: "cli", Name: "gh", Action: "install-cli"}}})
	if n := r2.GuidedResumeTick(green); n > 0 {
		t.Fatalf("人工面缺口不应自动解除: resumed=%d", n)
	}
}

// TestSanitizeInterventions #417 安全口径：gotty URL 不进公开面（留痕脱敏留事实）。
func TestSanitizeInterventions(t *testing.T) {
	ivs := []HumanIntervention{
		{Kind: InterventionAuthTerminal, Actor: "agent:auth-orchestrator", At: "t", Decision: "等待终端授权（auth-terminal）",
			URL: "http://127.0.0.1:8080/?arg=token=abcd1234", Hint: "codex login 完成后自动续跑"},
		{Kind: InterventionApprovalGranted, Actor: "human", At: "t2", Decision: "批准"},
	}
	out := SanitizeInterventions(ivs)
	if out[0].URL != RedactedGotty {
		t.Fatalf("公开面未脱敏: %q", out[0].URL)
	}
	if out[0].Kind != InterventionAuthTerminal || out[0].Hint == "" || out[0].Decision == "" {
		t.Fatalf("脱敏应保留事实词形（kind/hint/decision）: %+v", out[0])
	}
	// 原 slice 不被改（运行面投递仍带真 URL）。
	if ivs[0].URL != "http://127.0.0.1:8080/?arg=token=abcd1234" {
		t.Fatalf("原留痕被误改: %q", ivs[0].URL)
	}
}

// TestGuidedStateWriteThrough #417 写穿透：guidedState 随 run upsert，恢复取最新词形。
func TestGuidedStateWriteThrough(t *testing.T) {
	r := mcRunLog(t, &mcSpawnCapture{})
	id := mcSuspendServiceRun(t, r)
	_ = r.EnterGuidedState(id, GuidedState{Kind: "bind-connectOps", Hint: "跳转 connector 绑定",
		Gaps: []GuidedGap{{Type: "connectOps", Name: "connectops-mail", Action: "bind-connectOps"}}})
	row := runToRow(r.snapshotRun(t, id))
	spec := specFromJSON(row.SpecJSON)
	if spec["guidedState"] == "" || spec["guidedState"] == "null" {
		t.Fatalf("guidedState 未写穿透: %v", spec["guidedState"])
	}
	rec := runFromRow(row)
	if rec.Guided == nil || rec.Guided.Kind != "bind-connectOps" || len(rec.Guided.Gaps) != 1 {
		t.Fatalf("恢复词形失败: %+v", rec.Guided)
	}
}
