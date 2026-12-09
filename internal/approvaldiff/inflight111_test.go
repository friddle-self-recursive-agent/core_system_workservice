// inflight111_test.go —— issue #111 在途滤重 + 波次合并验收：
//   - 在途判据扩到 fanout 子链锚与 involved#<n> 锚，终态不拦，typed-nil 读面诚实降级；
//   - 判定层机械收敛：在途项 judge 判 fix → defer(在途)，理由固化「在途滤重」词形；
//   - 审批闸波次合并：短窗内旧波 supersedingWave 命中 → JudgeApproval 出 ApprovalRejected
//     判决（risk=low 走声明边 Failed），最新波不被拦；留痕文档可读可追溯。
package approvaldiff

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func Test111InFlightIssueAnchors(t *testing.T) {
	r := &Runner{Runs: &stubRuns40{runs: []workflow.RunRecord{
		{Run: 201, DedupKey: "fanout:182:22", Involved: "Repository/global/repo#22", Status: "running", ParentRun: 182},
		{Run: 202, Involved: "Repository/global/repo#23", Status: "suspended", ParentRun: 182}, // involved 锚（子链尚未建出/无 fanout 键）
		{Run: 203, DedupKey: "fanout:168:24", Status: "converged", ParentRun: 168},             // 终态不拦
		{Run: 284, Involved: "Repository/global/repo", Status: "running"},                      // 父波整仓 involved 不锚 issue
	}}}
	got := inFlightIssueAnchors(r.Runs)
	for _, k := range []string{"22", "23"} {
		if len(got[k]) == 0 {
			t.Fatalf("#%s 应在途（锚=%v）", k, got[k])
		}
	}
	if !strings.Contains(strings.Join(got["22"], ","), "fanout:182:22") {
		t.Fatalf("#22 fanout 锚应保留: %v", got["22"])
	}
	if !strings.Contains(strings.Join(got["23"], ","), "run202") {
		t.Fatalf("#23 involved 锚应为 run202: %v", got["23"])
	}
	if len(got["24"]) != 0 || len(got["284"]) != 0 {
		t.Fatalf("终态/整仓波不应拦: %v", got)
	}
	// 读面缺席=空集。
	var nilRuns ChildRunReader
	if len(inFlightIssueAnchors(nilRuns)) != 0 {
		t.Fatal("nil 读面应无在途锚")
	}
}

func Test111GuardInFlightFixes(t *testing.T) {
	anchors := map[string][]string{"22": {"fanout:182:22"}, "30": {"run299"}}
	items := []planItem{
		{Key: "22", Action: "fix", Reason: "值得修，且重开需 re-fix"}, // 在途优先于 re-fix 例外 → 仍 defer
		{Key: "30", Action: "fix"},
		{Key: "31", Action: "fix"}, // 无在途锚 → 不动
		{Key: "22", Action: "defer", Reason: "已在途"},
	}
	if n := guardInFlightFixes(items, anchors); n != 2 {
		t.Fatalf("应收敛 2 项，得 %d", n)
	}
	for _, it := range items[:2] {
		if it.Action != "defer" || !strings.Contains(it.Reason, "在途滤重") || !strings.Contains(it.Reason, "defer(在途)") {
			t.Fatalf("在途项应为 defer 且带滤重词形: %+v", it)
		}
	}
	if items[2].Action != "fix" || items[3].Action != "defer" {
		t.Fatalf("无锚项/已 defer 项不应被改: %+v %+v", items[2], items[3])
	}
}

func Test111SupersedingWave(t *testing.T) {
	t0 := time.Date(2026, 11, 29, 11, 43, 0, 0, time.UTC)
	base := workflow.RunRecord{Run: 284, Workflow: "gh-issue-trigger", Involved: "Repository/global/repo", StartedAt: t0, Status: "suspended"}
	runs := &stubRuns40{runs: []workflow.RunRecord{
		base,
		{Run: 285, Workflow: "gh-issue-trigger", Involved: "Repository/global/repo", StartedAt: t0.Add(2 * time.Minute), Status: "suspended"},
		{Run: 287, Workflow: "gh-issue-trigger", Involved: "Repository/global/repo", StartedAt: t0.Add(8 * time.Minute), Status: "running"},
		{Run: 288, Workflow: "gh-issue-trigger", Involved: "Repository/global/repo#107", StartedAt: t0.Add(2 * time.Minute), Status: "running", ParentRun: 285}, // 子链不参与
		{Run: 299, Workflow: "gh-issue-trigger", Involved: "Repository/global/repo", StartedAt: t0.Add(2 * time.Hour), Status: "running"},                       // 超窗
		{Run: 300, Workflow: "other-workflow", Involved: "Repository/global/repo", StartedAt: t0.Add(3 * time.Minute), Status: "running"},                       // 异 workflow
	}}
	// 旧波 284：被短窗内更新的在途波取代（取最新 287）。
	newer, ok := supersedingWave(runs, base, 15*time.Minute)
	if !ok || newer.Run != 287 {
		t.Fatalf("旧波 284 应判被 run287 取代: newer=%d ok=%v", newer.Run, ok)
	}
	// 最新波 287：窗内无更新波 → 放行扇出。
	latest := workflow.RunRecord{Run: 287, Workflow: "gh-issue-trigger", Involved: "Repository/global/repo", StartedAt: t0.Add(8 * time.Minute), Status: "running"}
	if _, ok := supersedingWave(runs, latest, 15*time.Minute); ok {
		t.Fatal("最新波 287 不应被合并")
	}
	// 起始时刻未知=不判（诚实降级，避免误收口）。
	if _, ok := supersedingWave(runs, workflow.RunRecord{Run: 284, Workflow: "gh-issue-trigger", Involved: "Repository/global/repo"}, 15*time.Minute); ok {
		t.Fatal("零起始时刻不应判波次合并")
	}
}

func Test111JudgeApprovalWaveMergeRejectsOldWave(t *testing.T) {
	t0 := time.Date(2026, 11, 29, 11, 43, 0, 0, time.UTC)
	repo := newPlanRepoStub()
	g := &Generator{
		Repo: repo,
		Runs: &stubRuns40{runs: []workflow.RunRecord{
			{Run: 284, Workflow: "gh-issue-trigger", Involved: "Repository/global/repo", StartedAt: t0, Status: "suspended", Phase: "AwaitingApproval"},
			{Run: 287, Workflow: "gh-issue-trigger", Involved: "Repository/global/repo", StartedAt: t0.Add(6 * time.Minute), Status: "running"},
		}},
		WaveMergeWindow: 15 * time.Minute,
		Logf:            func(string, ...any) {},
	}
	old := g.Runs.State().Runs[0]
	v, err := g.JudgeApproval(old, workflow.ApprovalPolicy{MaxRiskLevel: "low"}, "Repository/global/repo")
	if err != nil {
		t.Fatalf("波次合并判决不应报错: %v", err)
	}
	if v.Granted || v.Risk != "low" {
		t.Fatalf("旧波应 low 风险驳回（走 ApprovalRejected→Failed）: %+v", v)
	}
	if !strings.Contains(v.Reason, "波次合并") || !strings.Contains(v.Reason, "287") || !strings.Contains(v.Reason, "ApprovalRejected") {
		t.Fatalf("驳回理由应呈现合并词形与更新波锚: %q", v.Reason)
	}
	if v.DocName != "inneragent-approval-run284" {
		t.Fatalf("判决文档锚错: %q", v.DocName)
	}
	// 判决 DocumentDiff 落库留痕（可追溯；无 LLM 调用——provider 缺席也能判）。
	obj, err := repo.Get(context.Background(), "DocumentDiff", "global", v.DocName)
	if err != nil || !strings.Contains(string(obj.Content), "波次合并") {
		t.Fatalf("波次合并判决应落库留痕: err=%v", err)
	}
	// 最新波无更新兄弟波 → 不拦（本桩仅验证判据，判决走正常 provider 面）。
	if _, merged := supersedingWave(g.Runs, g.Runs.State().Runs[1], 15*time.Minute); merged {
		t.Fatal("最新波不应被波次合并拦")
	}
}

// Test459StaleSuspendedNotInFlight 超龄 suspended 不再算在途——僵尸 suspended 扇出子链
// 曾把 issue 永久锚成 handled，judge 每波 defer 永不重下发（#439-#442 收敛死锁实证）。
// 新鲜 suspended / StartedAt 缺席（旧代 run）仍拦，零翻转。
func Test459StaleSuspendedNotInFlight(t *testing.T) {
	stale := time.Now().Add(-suspendedStaleAfter - time.Hour)
	fresh := time.Now().Add(-time.Minute)
	r := &Runner{Runs: &stubRuns40{runs: []workflow.RunRecord{
		{Run: 301, Involved: "Repository/global/repo#39", Status: "suspended", StartedAt: stale},  // 超龄 → 放行
		{Run: 302, Involved: "Repository/global/repo#40", Status: "suspended", StartedAt: fresh},  // 新鲜 → 仍拦
		{Run: 303, Involved: "Repository/global/repo#41", Status: "suspended"},                    // 无 StartedAt（旧代）→ 仍拦
	}}}
	got := inFlightIssueAnchors(r.Runs)
	if len(got["39"]) != 0 {
		t.Fatalf("超龄 suspended 不应在途: %v", got["39"])
	}
	if len(got["40"]) == 0 || len(got["41"]) == 0 {
		t.Fatalf("新鲜/旧代 suspended 应仍在途: %v", got)
	}
}
