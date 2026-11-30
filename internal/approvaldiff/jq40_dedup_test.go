// jq40_dedup_test.go —— issue #40 judge 防重扇出回归（2026-11-29 批次3）：
//   - briefing 处理状态注入：有修复链回评/在途 fanout 锚的 issue 带 handled 标记，
//     重开后状态清零（handled-reopened）；
//   - 在途扇出 dedup：runs 投影 fanout:<parent>:<n> 未收敛 → handled；已收敛 → 不拦；
//   - 防越轨收敛：judge 对 handled 项判 fix 且无 re-fix 词形 → 机械改 defer；
//     明确 re-fix 理由（重开/修没修对…）→ 放行；
//   - 回评记录 REST 判定（httptest 桩：标记词命中、reopened 晚于回评=清零）。
//
// 注：#40 的「修完自动关闭」（auto-close）部分经用户明示**不实现**（issue 保持 open）——
// 本组测试只覆盖防重半边。
package approvaldiff

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// stubRuns40 ChildRunReader 计数桩（runs 投影喂在途 fanout 锚）。
type stubRuns40 struct {
	runs []workflow.RunRecord
}

func (s *stubRuns40) State() workflow.RunState { return workflow.RunState{Runs: s.runs} }
func (s *stubRuns40) JoinSnapshotOf(parent int64) (workflow.ChildOutcomeSnapshot, bool) {
	return workflow.ChildOutcomeSnapshot{}, false
}

func Test40InFlightFanoutStatus(t *testing.T) {
	r := &Runner{Runs: &stubRuns40{runs: []workflow.RunRecord{
		{Run: 201, DedupKey: "fanout:182:22", Status: "running", ParentRun: 182},
		{Run: 202, DedupKey: "fanout:182:23", Status: "suspended", ParentRun: 182},
		{Run: 203, DedupKey: "fanout:168:24", Status: "converged", ParentRun: 168}, // 已收敛=不拦
		{Run: 204, DedupKey: "fanout:168:25", Status: "failed", ParentRun: 168},    // 终态=不拦
	}}}
	st := r.handlingStatuses(context.Background(), workflow.RunRecord{Run: 300, Involved: "Repository/global/core_system_workservice"},
		[]string{"22", "23", "24", "25", "30"})
	if !st["22"].Handled || len(st["22"].InFlight) != 1 || st["22"].InFlight[0] != "fanout:182:22" {
		t.Fatalf("#22 应标在途 fanout:182:22: %+v", st["22"])
	}
	if st["22"].suggest() != "defer" {
		t.Fatalf("#22 默认动作应为 defer: %+v", st["22"])
	}
	if !st["23"].Handled {
		t.Fatalf("suspended 也算在途: %+v", st["23"])
	}
	if st["24"].Handled || st["25"].Handled {
		t.Fatalf("收敛/失败终态不应拦重复扇出: %+v %+v", st["24"], st["25"])
	}
	if st["30"].Handled || st["30"].Status != "open" {
		t.Fatalf("无处理记录 issue 应为 open: %+v", st["30"])
	}
}

func Test40GuardHandledFixes(t *testing.T) {
	states := map[string]*issueHandlingState{
		"22": {Key: "22", Handled: true, Status: "handled"},
		"23": {Key: "23", Handled: true, Reopened: true, Status: "handled-reopened"},
		"30": {Key: "30", Status: "open"},
	}
	items := []planItem{
		{Key: "22", Action: "fix", Reason: "值得修"},                    // 无 re-fix 词形 → 收敛 defer
		{Key: "23", Action: "fix", Reason: "issue 重开后修没修对，需 re-fix"}, // 重开+re-fix 词形 → 放行
		{Key: "30", Action: "fix", Reason: "新缺口"},                    // open → 不动
		{Key: "22", Action: "defer", Reason: "已有回评"},                 // defer → 不动
	}
	n := guardHandledFixes(items, states)
	if n != 1 {
		t.Fatalf("应恰收敛 1 项，得 %d", n)
	}
	if items[0].Action != "defer" || !strings.Contains(items[0].Reason, "防重扇出") {
		t.Fatalf("#22 应机械改 defer 且理由固化防重依据: %+v", items[0])
	}
	if items[1].Action != "fix" {
		t.Fatalf("重开+明确 re-fix 理由应放行: %+v", items[1])
	}
	if items[2].Action != "fix" || items[3].Action != "defer" {
		t.Fatalf("open 项与 defer 项不应被改: %+v %+v", items[2], items[3])
	}
}

func Test40AnnotateIssueBatch(t *testing.T) {
	batch := []byte(`[{"key":"22","title":"a"},{"key":"30","title":"b"}]`)
	states := map[string]*issueHandlingState{
		"22": {Key: "22", Handled: true, FixCommentAt: "2026-11-29T15:05:00Z", Status: "handled"},
		"30": {Key: "30", Status: "open"},
	}
	out := annotateIssueBatch(batch, states)
	var rows []map[string]any
	if err := json.Unmarshal([]byte(strings.SplitN(string(out), "\n处理状态清单", 2)[0]), &rows); err != nil {
		t.Fatalf("注入后行 JSON 不可解析: %v", err)
	}
	if rows[0]["handling"] != "handled" {
		t.Fatalf("#22 行应带 handling=handled: %v", rows[0])
	}
	if _, ok := rows[1]["handling"]; ok {
		t.Fatalf("open 项不应带 handling 字段: %v", rows[1])
	}
	if !strings.Contains(string(out), "默认 defer") || !strings.Contains(string(out), "已下发自动修复链") == false && !strings.Contains(string(out), "回评") {
		t.Fatalf("状态清单应可读呈现 defer 依据:\n%s", out)
	}
	// 不可解析词形原样透传（不冒充状态）。
	if got := annotateIssueBatch([]byte("not-json"), states); string(got) != "not-json" {
		t.Fatalf("不可解析批应原样透传: %q", got)
	}
}

// stubGH40 用 httptest 替换 REST 基址（零 GitHub 外呼；返回 200 + 给定 comments/events JSON）。
func stubGH40(t *testing.T, comments, events string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch {
		case strings.HasSuffix(req.URL.Path, "/comments"):
			fmt.Fprint(w, comments)
		case strings.HasSuffix(req.URL.Path, "/events"):
			fmt.Fprint(w, events)
		default:
			http.NotFound(w, req)
		}
	}))
	old := ghAPIBase
	ghAPIBase = srv.URL
	t.Cleanup(func() { ghAPIBase = old; srv.Close() })
}

func Test40GhIssueFixStateReopenClears(t *testing.T) {
	fixAt := "2026-11-29T15:05:00Z"
	// body 与 I/examples/workflows/gh-issue-trigger.yaml issue-feedback 节点同源——
	// 词形漂移会让 handled 判据静默失灵，故桩里直接用现行模板原文。
	// #129：现行模板已带 commit=<sha> 落地词形——带 SHA 的回评才算 handled 证据。
	fixBody := "gh-issue-trigger 自动修复链已处理该 issue（converged，commit=abc1234；执行留痕见 run 卡与 DocumentDiff）。"
	stubGH40(t, fmt.Sprintf(`[{"body":%q,"created_at":%q}]`, fixBody, fixAt),
		`[{"event":"reopened","created_at":"2026-11-29T18:00:00Z"}]`)

	g := &Generator{} // Repo 缺席 → 不补 org 前缀；URL 走 httptest 桩
	lastFix, chainFailed, reopened, ok := g.ghIssueFixState(context.Background(), "core_system_workservice", "22")
	if !ok || lastFix.IsZero() || chainFailed || !reopened {
		t.Fatalf("带 SHA 回评+重开应判 handled-reopened: ok=%v lastFix=%v chainFailed=%v reopened=%v", ok, lastFix, chainFailed, reopened)
	}
	// 经 handlingStatuses 全链：重开清零 → 默认动作放空（重开即重修）。
	r := &Runner{G: g, Runs: &stubRuns40{}}
	st := r.handlingStatuses(context.Background(), workflow.RunRecord{Run: 300, Involved: "Repository/global/core_system_workservice"}, []string{"22"})
	if st["22"].Status != "handled-reopened" || !st["22"].Handled || st["22"].suggest() != "" {
		t.Fatalf("重开清零后 judge 应正常判定: %+v", st["22"])
	}
	items := []planItem{{Key: "22", Action: "fix", Reason: "重开后修没修对，需 re-fix"}}
	if guardHandledFixes(items, st) != 0 || items[0].Action != "fix" {
		t.Fatalf("重开项不应被机械收敛: %+v", items[0])
	}
}

func Test40GhIssueFixStateMarkerAndReopenOrder(t *testing.T) {
	fixAt := "2026-11-29T15:05:00Z"
	// #129：现行词形带 commit=<sha> 落地证据（handled 判据须看 commit/push 落地）。
	mark := fmt.Sprintf(`[{"body":%q,"created_at":%q}]`, fixCommentMarker+"（converged，commit=abc1234）", fixAt)
	cases := []struct {
		name     string
		comments string
		events   string
		wantFix  bool
		wantFail bool
		wantReop bool
	}{
		{name: "回评后重开", comments: mark, events: `[{"event":"reopened","created_at":"2026-11-29T18:00:00Z"}]`, wantFix: true, wantFail: false, wantReop: true},
		{name: "重开在回评前", comments: mark, events: `[{"event":"reopened","created_at":"2026-11-29T12:00:00Z"}]`, wantFix: true, wantFail: false, wantReop: false},
		{name: "无标记回评", comments: `[{"body":"普通讨论","created_at":"2026-11-29T15:05:00Z"}]`, events: `[]`, wantFix: false, wantFail: false, wantReop: false},
		{name: "早期词形兼容", comments: fmt.Sprintf(`[{"body":"已下发自动修复链（converged，commit=abc1234）","created_at":%q}]`, fixAt), events: `[]`, wantFix: true, wantFail: false, wantReop: false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			stubGH40(t, c.comments, c.events)
			g := &Generator{}
			lastFix, chainFailed, reopened, ok := g.ghIssueFixState(context.Background(), "repo", "22")
			if !ok {
				t.Fatal("桩应返回 ok=true")
			}
			if lastFix.IsZero() != !c.wantFix || chainFailed != c.wantFail || reopened != c.wantReop {
				t.Fatalf("判据漂移: lastFix=%v chainFailed=%v reopened=%v（wantFix=%v wantFail=%v wantReop=%v）", lastFix, chainFailed, reopened, c.wantFix, c.wantFail, c.wantReop)
			}
		})
	}
}

// Test129FailedChainFeedbackNotHandled #129 核心：失败链回评（终态 failed/零提交）不得
// 判 handled——run379 教训（#108/#112/#114 失败链回评反成已处理证据，issue 永久锁死）。
func Test129FailedChainFeedbackNotHandled(t *testing.T) {
	fixAt := "2026-11-30T04:47:00Z"
	cases := []struct {
		name string
		body string
	}{
		{"零提交词形", "gh-issue-trigger **已下发修复链（终态 failed，零提交）**: 本链未能完成修复（无 commit 落地，不构成已处理依据）。"},
		{"旧词形无SHA", "gh-issue-trigger 自动修复链已处理该 issue（执行留痕见 run 卡与 DocumentDiff）。"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			stubGH40(t, fmt.Sprintf(`[{"body":%q,"created_at":%q}]`, c.body, fixAt), `[]`)
			g := &Generator{}
			lastFix, chainFailed, reopened, ok := g.ghIssueFixState(context.Background(), "repo", "108")
			if !ok || lastFix.IsZero() || !chainFailed || reopened {
				t.Fatalf("失败链回评应判 chainFailed: ok=%v lastFix=%v chainFailed=%v reopened=%v", ok, lastFix, chainFailed, reopened)
			}
			// 全链：失败链 → failed-chain 状态（非 handled），suggest 放空可正常下发。
			r := &Runner{G: g, Runs: &stubRuns40{}}
			st := r.handlingStatuses(context.Background(), workflow.RunRecord{Run: 379, Involved: "Repository/global/core_system_workservice"}, []string{"108"})
			if st["108"].Handled || st["108"].Status != "failed-chain" || !st["108"].FailedChain || st["108"].suggest() != "" {
				t.Fatalf("失败链不得进 handled 集合: %+v", st["108"])
			}
			// judge 判 fix 不应被 #40 防越轨闸收敛（失败链自动重新可下发）。
			items := []planItem{{Key: "108", Action: "fix", Reason: "失败链零提交，需重新下发修复"}}
			if n := guardHandledFixes(items, st); n != 0 || items[0].Action != "fix" {
				t.Fatalf("failed-chain 项 fix 不应被收敛: n=%d item=%+v", n, items[0])
			}
		})
	}
}

// Test129FailedChainBriefingAnnotated 失败链在 briefing 呈现层明示「不算已处理，可正常下发」。
func Test129FailedChainBriefingAnnotated(t *testing.T) {
	batch := []byte(`[{"key":"108","title":"a"},{"key":"112","title":"b"}]`)
	states := map[string]*issueHandlingState{
		"108": {Key: "108", FailedChain: true, FixCommentAt: "2026-11-30T04:47:00Z", Status: "failed-chain"},
		"112": {Key: "112", Status: "open"},
	}
	out := string(annotateIssueBatch(batch, states))
	if !strings.Contains(out, "failed-chain") || !strings.Contains(out, "不算已处理") || !strings.Contains(out, "零提交") {
		t.Fatalf("failed-chain 应明示重新可下发:\n%s", out)
	}
	if strings.Contains(out, "默认 defer（在途滤重") {
		t.Fatalf("failed-chain 不得套用 handled defer 词面:\n%s", out)
	}
	if strings.Contains(out, "#112") {
		t.Fatalf("open 项不进状态清单:\n%s", out)
	}
}

// Test129InFlightAnchorsExcludeFailed 在途判据回归（#129 建议①）：failed 终态 run 锚
// 不进在途集合（inFlightStatus 既有口径——失败链自动让位重发），converged 亦不拦。
func Test129InFlightAnchorsExcludeFailed(t *testing.T) {
	anchors := inFlightIssueAnchors(&stubRuns40{runs: []workflow.RunRecord{
		{Run: 378, DedupKey: "fanout:377:108", Status: "failed", ParentRun: 377},
		{Run: 363, Involved: "Repository/global/core_system_workservice#114", Status: "failed"},
		{Run: 380, DedupKey: "fanout:379:112", Status: "running", ParentRun: 379},
	}})
	if len(anchors["108"]) != 0 || len(anchors["114"]) != 0 {
		t.Fatalf("failed 终态不得进在途集合（自动重新可下发）: %+v", anchors)
	}
	if len(anchors["112"]) != 1 {
		t.Fatalf("running 在途仍应拦: %+v", anchors)
	}
}

// Test129FailedChainRunsProjection 建议③：runs 投影失败链扫描——failed run 按
// involved/fanout 锚归 issue，行词带失败分类（inner-timeout/service-timeout）；
// 在途/收敛 run 不入失败面；REST 缺席（r.G=nil）时 runs 失败终态同样可判 failed-chain。
func Test129FailedChainRunsProjection(t *testing.T) {
	runs := &stubRuns40{runs: []workflow.RunRecord{
		{Run: 378, Status: "failed", Involved: "Repository/global/core_system_workservice#108",
			History: []workflow.HistoryRow{{On: workflow.EdgeInnerTimeout}}},
		{Run: 299, Status: "failed", DedupKey: "fanout:298:112",
			History: []workflow.HistoryRow{{On: workflow.EdgeInnerTimeout}}},
		{Run: 314, Status: "failed", Involved: "Repository/global/core_system_workservice#114",
			History: []workflow.HistoryRow{{On: workflow.EdgeServiceTimeout}}},
		{Run: 375, Status: "converged", Involved: "Repository/global/core_system_workservice#118"}, // 收敛不入失败面
		{Run: 376, Status: "running", Involved: "Repository/global/core_system_workservice#120"},   // 在途不入失败面
		{Run: 377, Status: "failed", Involved: "Repository/global/core_system_workservice"},        // 整仓父波不入 issue 面
	}}
	failed := failedChainRuns(runs)
	if len(failed["108"]) != 1 || !strings.Contains(failed["108"][0], "run378") || !strings.Contains(failed["108"][0], "failed(inner-timeout)") {
		t.Fatalf("#108 失败链应带 run378+inner-timeout 分类: %+v", failed["108"])
	}
	if len(failed["112"]) != 1 || !strings.Contains(failed["112"][0], "failed(inner-timeout)") {
		t.Fatalf("#112 fanout 锚失败链应归并: %+v", failed["112"])
	}
	if len(failed["114"]) != 1 || !strings.Contains(failed["114"][0], "failed(service-timeout)") {
		t.Fatalf("#114 应带 service-timeout 分类: %+v", failed["114"])
	}
	if _, has := failed["118"]; has {
		t.Fatalf("收敛 run 不得入失败面: %+v", failed)
	}
	if _, has := failed["120"]; has {
		t.Fatalf("在途 run 不得入失败面: %+v", failed)
	}
	// 全链：REST 缺席（G=nil）+ runs 失败终态 → failed-chain（briefing 重新可下发）。
	r := &Runner{Runs: runs}
	st := r.handlingStatuses(context.Background(), workflow.RunRecord{Run: 400, Involved: "Repository/global/core_system_workservice"}, []string{"108"})
	if st["108"].Handled || st["108"].Status != "failed-chain" || len(st["108"].FailedRuns) != 1 {
		t.Fatalf("runs 失败终态应判 failed-chain（REST 缺席同判）: %+v", st["108"])
	}
	// 已 handled（带 SHA 回评）不被失败行翻转。
	g := &Generator{}
	stubGH40(t, fmt.Sprintf(`[{"body":"自动修复链已处理（converged，commit=abc1234）","created_at":"2026-11-30T05:00:00Z"}]`), `[]`)
	st2 := (&Runner{G: g, Runs: runs}).handlingStatuses(context.Background(),
		workflow.RunRecord{Run: 400, Involved: "Repository/global/core_system_workservice"}, []string{"108"})
	if !st2["108"].Handled || st2["108"].FailedChain {
		t.Fatalf("带 SHA 落地回评应优先 handled，不被失败行翻转: %+v", st2["108"])
	}
}

func Test40BatchRowsWordShapeUnchanged(t *testing.T) {
	// ghListIssues 的 issueRow 词形（key/title/labels/body）经 annotate 后保留原字段——
	// judge briefing 兼容面回归（2026-11-29 #40）。
	batch := []byte(`[{"key":"22","title":"t","labels":["needs-triage"],"body":"b"}]`)
	out := annotateIssueBatch(batch, map[string]*issueHandlingState{})
	if string(out) != string(batch) {
		t.Fatalf("全 open 批应原样透传（无状态清单尾注）:\n%s", out)
	}
}
