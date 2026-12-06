// grant_outcome_test.go —— 授权记忆结局账机读锚（issue #293）：
// grant 放行 run 终态回写 outcome 账；同键连败 2 次→记忆自动失效+Escalate 回人审；
// 下一同键请求拒绝放行（挂起询问）；成功清账/人工再批重建；同 run 回写幂等。
package workflow

import "testing"

// grantFailTerminal 把环内 run 推落 failed 终态（grant 放行的 run 不经闸锚挂起，无法走
// 驳回边——测试接缝：引擎扫描面只看终态+grant-remembered 轨迹行，落法不影响被测语义）。
func grantFailTerminal(t *testing.T, r *RunLog, runID int64) {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.ring {
		if r.ring[i].Run == runID {
			r.ring[i].Status = RunFailed
			return
		}
	}
	t.Fatalf("run %d 不在环内", runID)
}

// grantConvergeTerminal 把环内 run 推落 converged 终态（成功结局账回写的测试接缝——
// 同 grantFailTerminal：扫描面只看终态+grant-remembered 轨迹行）。

func grantConvergeTerminal(t *testing.T, r *RunLog, runID int64) {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.ring {
		if r.ring[i].Run == runID {
			r.ring[i].Status = RunConverged
			return
		}
	}
	t.Fatalf("run %d 不在环内", runID)
}

// TestGrantOutcomeConsecutiveFailInvalidatesEscalates 连败 2 次→记忆失效+Escalate；
// 第 3 次同键请求拒绝放行（挂起询问——既有通路回人审）。
func TestGrantOutcomeConsecutiveFailInvalidatesEscalates(t *testing.T) {
	g := newStubGrants()
	g.Grant("grant-wf", "workflow.trigger:ghissueevent", 0, "human")
	var escs []escalateNote
	opts := grantOpts(g, nil)
	opts.OnEscalate = func(run RunRecord, reason, target, notify string) {
		escs = append(escs, escalateNote{run: run, reason: reason, target: target, notify: notify})
	}
	r := NewRunLog(opts)
	r.opts.Authorizations = g

	// 第 1 次 grant 放行→failed：结局账记 1 败（未达阈值）——不失效不升级。
	out1 := grantRun(t, r, 1)
	grantFailTerminal(t, r, out1.RunID)
	r.Advance()
	if len(escs) != 0 {
		t.Fatalf("1 败未达阈值不应升级，实得 %d", len(escs))
	}
	if _, ok := g.grants["grant-wf|workflow.trigger:ghissueevent"]; !ok {
		t.Fatal("1 败不应失效记忆行")
	}

	// 第 2 次 grant 放行→failed：连败达 2——记忆自动失效 + Escalate 上报。
	out2 := grantRun(t, r, 2)
	if grantSuspended(t, r, out2) {
		t.Fatal("第 2 次（阈值未到）仍应放行")
	}
	if !grantHistHas(r, out2.RunID, EdgeGrantRemembered) {
		t.Fatal("第 2 次放行应留 grant-remembered 行")
	}
	grantFailTerminal(t, r, out2.RunID)
	r.Advance()
	if len(escs) != 1 {
		t.Fatalf("连败达阈值应 Escalate 一次，实得 %d", len(escs))
	}
	if _, ok := g.grants["grant-wf|workflow.trigger:ghissueevent"]; ok {
		t.Fatal("连败达阈值应自动失效记忆行")
	}
	if !grantHistHas(r, out2.RunID, EdgeGrantOutcome) {
		t.Fatal("失效拍应落 grant-outcome 轨迹行（失效必有痕）")
	}

	// 第 3 次同键请求：Check 未命中（记忆已失效）→ 拒绝放行=挂起询问回人审。
	out3 := grantRun(t, r, 3)
	if !grantSuspended(t, r, out3) {
		t.Fatal("记忆失效后同键请求应拒绝放行（挂起询问）")
	}
}

// TestGrantOutcomeSuccessRebuilds 成功清账 + 人工再批重建：失效后人工 Grant 重建记忆、
// 后续成功回写清零连败计数（半途一败不误杀）。
func TestGrantOutcomeSuccessRebuilds(t *testing.T) {
	g := newStubGrants()
	g.Grant("grant-wf", "workflow.trigger:ghissueevent", 0, "human")
	r := NewRunLog(grantOpts(g, nil))
	r.opts.Authorizations = g

	// 1 败（阈值下）→ 成功 run：清账；再 1 败仍不失效（成功重建了连败余量）。
	out1 := grantRun(t, r, 1)
	grantFailTerminal(t, r, out1.RunID)
	r.Advance()
	out2 := grantRun(t, r, 2)
	grantConvergeTerminal(t, r, out2.RunID) // 成功终态：ok 回写清零（终态接缝同 grantFailTerminal）
	if _, ok := g.grants["grant-wf|workflow.trigger:ghissueevent"]; !ok {
		t.Fatal("成功回写不应失效记忆")
	}
	out3 := grantRun(t, r, 3)
	grantFailTerminal(t, r, out3.RunID)
	r.Advance()
	if _, ok := g.grants["grant-wf|workflow.trigger:ghissueevent"]; !ok {
		t.Fatal("成功清账后再 1 败不应失效记忆（阈值从零起算）")
	}

	// 连败 2 失效 → 人工再批（既有批准通路 Grant）→ 记忆重建，同键再触发放行。
	out4 := grantRun(t, r, 4)
	grantFailTerminal(t, r, out4.RunID)
	r.Advance()
	if _, ok := g.grants["grant-wf|workflow.trigger:ghissueevent"]; ok {
		t.Fatal("连败 2 应失效记忆")
	}
	g.Grant("grant-wf", "workflow.trigger:ghissueevent", 0, "human") // 人审再批=重建
	out5 := grantRun(t, r, 5)
	if grantSuspended(t, r, out5) {
		t.Fatal("人工再批后记忆应重建放行")
	}
}

// TestGrantOutcomeWritebackIdempotent 同 run 重复终态回写只计一次（幂等）——重复 Advance
// 不放大连败计数，不提前失效。
func TestGrantOutcomeWritebackIdempotent(t *testing.T) {
	g := newStubGrants()
	g.Grant("grant-wf", "workflow.trigger:ghissueevent", 0, "human")
	r := NewRunLog(grantOpts(g, nil))
	r.opts.Authorizations = g

	out := grantRun(t, r, 1)
	grantFailTerminal(t, r, out.RunID)
	for i := 0; i < 3; i++ {
		r.Advance() // 同一失败 run 多拍重扫（引擎终态回写幂等的真实触发面）
	}
	if _, ok := g.grants["grant-wf|workflow.trigger:ghissueevent"]; !ok {
		t.Fatal("同 run 重复回写不得放大计数提前失效记忆")
	}
	if len(g.escalated) != 0 {
		t.Fatalf("幂等回写不应触发升级，实得 %v", g.escalated)
	}
}
