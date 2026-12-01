// delivery_test.go —— 交付证据闸验收（issue #222：repo-push 回归——子链 commit 停 Local
// 未 push、父链仍 converged 的第 N 次复发）。
//
// 三个锚：①父链停在 repo-push 节点相位而 history 无成功回执 → 不落 converged，显式
// failed/[delivery-gap]；②成功回执在册 → 正常 converged 且 deliveryStatus 不降级；
// ③默认跳过发版（Reporting 收束，未到 repo-push 相位）→ 零翻转。
package workflow

import (
	"strings"
	"testing"
)

// seedDeliveryRun 白盒种一条父 run（Phase/Status/Nodes/SubRuns/History 直接落环）。
func seedDeliveryRun(runs *RunLog, run RunRecord) {
	runs.mu.Lock()
	defer runs.mu.Unlock()
	if run.Phases == nil {
		run.Phases = []string{"Reporting", "Releasing"}
	}
	runs.ring = append(runs.ring, run)
}

func deliveryRepoPushRun() RunRecord {
	return RunRecord{
		Run: 845, Workflow: "gh-issue-trigger", SpecSource: SpecObject,
		Phases: []string{"Idle", "Analyzing", "Planning", "Reporting", "Releasing"},
		Phase:  "Releasing", Status: RunRunning,
		SubRuns: []SubRunRef{
			{Run: 846, ItemKey: "212", Status: SubRunConverged},
			{Run: 847, ItemKey: "214", Status: SubRunConverged},
		},
		Nodes: []NodeView{
			{Name: "repo-push", Phase: "Releasing", Unit: "connectops", Op: "repo-push", Connector: "connectops-gh"},
		},
	}
}

// 父链 Releasing 收束但 repo-push 从未执行（ConnectOpsRunner 缺席/节点静默 no-op）——
// 不得冒充 converged：显式 failed + [delivery-gap] 行，deliveryStatus=none。
func TestDeliveryGapBlocksConverged(t *testing.T) {
	runs := NewRunLog(nil)
	seedDeliveryRun(runs, deliveryRepoPushRun())
	if n := runs.Advance(); n != 0 {
		t.Fatalf("交付缺口收束拍应零迁移计数，得 %d", n)
	}
	r := runAt(runs, 0)
	if r.Status != RunFailed || r.Phase != "Releasing" {
		t.Fatalf("无 repo-push 回执应显式 failed（不 converged），得 {phase=%s,status=%s}", r.Phase, r.Status)
	}
	if r.DeliveryStatus != DeliveryNone {
		t.Fatalf("无交付证据应投影 none，得 %q", r.DeliveryStatus)
	}
	last := r.History[len(r.History)-1]
	if last.On != "delivery-gap" || !strings.Contains(last.Note, "[delivery-gap]") {
		t.Fatalf("应落 delivery-gap 轨迹行，得 %+v", last)
	}
	if strings.Contains(strings.Join(runHistoryOn(r), ","), "converged") {
		t.Fatalf("交付缺口不得落 converged 行: %v", runHistoryOn(r))
	}
}

// repo-push 成功回执在册 → 正常 converged；旧代 run 状态空时按回执兜底投影 pushed。
func TestDeliveryEvidenceAllowsConverged(t *testing.T) {
	runs := NewRunLog(nil)
	run := deliveryRepoPushRun()
	run.History = []HistoryRow{{From: "Releasing", To: "Releasing", On: EdgeOpsResume, Note: "repo-push 分诊：合并 2 支（pushed）"}}
	seedDeliveryRun(runs, run)
	if n := runs.Advance(); n != 0 {
		t.Fatalf("收束拍应零迁移计数，得 %d", n)
	}
	r := runAt(runs, 0)
	if r.Status != RunConverged || r.Phase != "Releasing" {
		t.Fatalf("有交付证据应正常 converged，得 {phase=%s,status=%s}", r.Phase, r.Status)
	}
	if r.DeliveryStatus != DeliveryPushed {
		t.Fatalf("已落地状态不得降级，得 %q", r.DeliveryStatus)
	}
	if last := r.History[len(r.History)-1]; last.On != "converged" {
		t.Fatalf("正常收束应落 converged 行，得 %+v", last)
	}
}

// 桥侧逐支核对后投影 local-only：即使 connectops-resume 行在册（节点执行过但 push 静默
// no-op/推送失败），converged 闸也必须拒收——执行 ≠ 交付（#222 复查主判据）。
func TestDeliveryLocalOnlyBlocksConvergedEvenWithResume(t *testing.T) {
	runs := NewRunLog(nil)
	run := deliveryRepoPushRun()
	run.DeliveryStatus = DeliveryLocalOnly
	run.History = []HistoryRow{{From: "Releasing", To: "Releasing", On: EdgeOpsResume, Note: "repo-push 回执成功（未落地）"}}
	seedDeliveryRun(runs, run)
	if n := runs.Advance(); n != 0 {
		t.Fatalf("交付缺口收束拍应零迁移计数，得 %d", n)
	}
	r := runAt(runs, 0)
	if r.Status != RunFailed || r.Phase != "Releasing" {
		t.Fatalf("local-only 即使有回执行也应显式 failed（不 converged），得 {phase=%s,status=%s}", r.Phase, r.Status)
	}
	if r.DeliveryStatus != DeliveryLocalOnly {
		t.Fatalf("既有 local-only 投影不得被收束路径降级，得 %q", r.DeliveryStatus)
	}
	last := r.History[len(r.History)-1]
	if last.On != "delivery-gap" || !strings.Contains(last.Note, "local-only") {
		t.Fatalf("应落 delivery-gap 行并点明 local-only，得 %+v", last)
	}
	if strings.Contains(strings.Join(runHistoryOn(r), ","), "converged") {
		t.Fatalf("交付缺口不得落 converged 行: %v", runHistoryOn(r))
	}
}

// 默认跳过发版（Reporting 收束、未到 repo-push 相位）——交付闸零翻转，defer-only 批次
// 不被误判交付缺口。
func TestDeliveryGateSkipsBeforeRepoPushPhase(t *testing.T) {
	runs := NewRunLog(nil)
	run := deliveryRepoPushRun()
	run.Phase = "Reporting"
	run.SubRuns = []SubRunRef{{Run: 851, ItemKey: "230", Status: SubRunConverged}}
	seedDeliveryRun(runs, run)
	if n := runs.Advance(); n != 0 {
		t.Fatalf("收束拍应零迁移计数，得 %d", n)
	}
	r := runAt(runs, 0)
	if r.Status != RunConverged {
		t.Fatalf("未到 repo-push 相位应正常 converged（零翻转），得 %+v", r)
	}
	if r.DeliveryStatus != DeliveryNone {
		t.Fatalf("无交付证据的父链收束应投影 none（不冒充 pushed），得 %q", r.DeliveryStatus)
	}
}

// SetDeliveryStatus 词形闸 + 写穿透投影（越轨词形拒绝；合法值可查）。
func TestSetDeliveryStatus(t *testing.T) {
	runs := NewRunLog(nil)
	run := deliveryRepoPushRun()
	run.Phase = "Reporting"
	seedDeliveryRun(runs, run)
	if runs.SetDeliveryStatus(845, "bogus") {
		t.Fatal("越轨词形应拒绝")
	}
	if !runs.SetDeliveryStatus(845, DeliveryLocalOnly) {
		t.Fatal("合法词形应写入")
	}
	if got := runAt(runs, 0).DeliveryStatus; got != DeliveryLocalOnly {
		t.Fatalf("deliveryStatus=%q，欲 %q", got, DeliveryLocalOnly)
	}
	if runs.SetDeliveryStatus(999, DeliveryPushed) {
		t.Fatal("环外 run 应返回 false（诚实缺席）")
	}
}

// runHistoryOn 轨迹 on 词形列表（断言辅助）。
func runHistoryOn(r RunRecord) []string {
	out := make([]string, 0, len(r.History))
	for _, h := range r.History {
		out = append(out, h.On)
	}
	return out
}
