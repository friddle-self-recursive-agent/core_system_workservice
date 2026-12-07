// issue328_test.go —— #328 功能性审计规则化落地的完整锚测：
// ① auditKind / navSequence / stateProbe 声明面词形归一与过滤；
// ② 28368 functional 审计回归稳定报出两条 P0（R-UX-15 已放行仍显示挂起 + R-UX-16 无审批入口）；
// ③ 既有 visual 审计不回归（auditKind 缺省 both、visual 仅视觉判据且不抢显式 flows）。
package pageaudit

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestIssue328_AuditKindNormalization(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", AuditKindBoth},
		{"both", AuditKindBoth},
		{"visual", AuditKindVisual},
		{"functional", AuditKindFunctional},
		{"  FUNCTIONAL  ", AuditKindFunctional},
		{"garbage", AuditKindBoth},
	}
	for _, c := range cases {
		if got := normalizeAuditKind(c.in); got != c.want {
			t.Fatalf("normalizeAuditKind(%q)=%q, want %q", c.in, got, c.want)
		}
	}
}

func TestIssue328_NavSequenceToFlows(t *testing.T) {
	in := Input{NavSequence: []NavStep{
		{Route: "#/wf/builtin-devops-core/r/28368", ExpectState: "挂起态与服务端事实一致", ExpectActions: "去审批入口可达"},
		{Route: "", ExpectState: "空路由丢弃"},
		{Route: "#/approvals/28368", ExpectActions: "可批准/驳回"},
	}}
	flows := navSequenceToFlows(in)
	if len(flows) != 1 || len(flows[0].Steps) != 2 {
		t.Fatalf("navSequence 应映射为 1 条动线 2 步，实得 %+v", flows)
	}
	if !strings.Contains(flows[0].Steps[0].Expect, "挂起态与服务端事实一致") ||
		!strings.Contains(flows[0].Steps[0].Expect, "去审批入口可达") {
		t.Fatalf("expectState+expectActions 未并入 FlowStep.Expect: %+v", flows[0].Steps[0])
	}

	// 显式 flows 优先，navSequence 不覆盖（既有 visual 审计零回归）。
	explicit := Input{Flows: []FlowSpec{{Name: "explicit"}}, NavSequence: in.NavSequence}
	if got := navSequenceToFlows(explicit); len(got) != 1 || got[0].Name != "explicit" {
		t.Fatalf("显式 flows 应优先于 navSequence，实得 %+v", got)
	}
}

func TestIssue328_ChecklistAndRuleFindingsByAuditKind(t *testing.T) {
	visList := ChecklistForKind(AuditKindVisual, nil)
	funcList := ChecklistForKind(AuditKindFunctional, nil)
	bothList := ChecklistForKind(AuditKindBoth, nil)
	if len(bothList) != len(Checklist) {
		t.Fatalf("both 检查单应为全量 %d 条，实得 %d", len(Checklist), len(bothList))
	}
	for _, item := range visList {
		if strings.HasPrefix(item, "R-UX-15") || strings.HasPrefix(item, "R-UX-16") || strings.HasPrefix(item, "R-UX-17") {
			t.Fatalf("visual 检查单不应含功能专属条目: %s", item)
		}
	}
	if len(funcList) != 3 {
		t.Fatalf("functional 检查单应为 R-UX-15/16/17 共 3 条，实得 %d: %v", len(funcList), funcList)
	}

	// 同屏同时包含视觉溢出 + 功能状态矛盾 + 无审批入口。
	m := Metrics{
		VW: 1280, VH: 900, DocW: 1600, DocH: 1100, TextLen: 620, Nodes: 180,
		UISuspended: true, UIStatusLabel: "suspended", HasApprovalEntry: false,
		EmptyBlocks: 4, EmptyAreaRatio: 0.42,
		Server: &ServerState{
			RunID: 28368, Workflow: "builtin-devops-core", Phase: "AwaitingApproval", Status: "running",
			ReleaseEvents:    []ReleaseEvent{{On: "grant-remembered", Actor: "grant-memory"}},
			PendingApprovals: 0, ReachedNodes: 3,
		},
	}
	visF := RuleFindingsForKind(m, AuditKindVisual)
	for _, f := range visF {
		if f.Dimension == "state-consistency" || f.Dimension == "action-reachability" {
			t.Fatalf("visual 模式不应报出功能专属缺陷: %+v", f)
		}
	}
	if len(visF) == 0 || visF[0].Dimension != "overflow" {
		t.Fatalf("visual 模式应保留视觉溢出判定，实得 %+v", visF)
	}

	funcF := RuleFindingsForKind(m, AuditKindFunctional)
	var hasStateP0, hasActionP0 bool
	for _, f := range funcF {
		if f.Dimension == "overflow" {
			t.Fatalf("functional 模式不应报出纯视觉溢出: %+v", f)
		}
		if f.Dimension == "state-consistency" && f.Severity == "P0" {
			hasStateP0 = true
		}
		if f.Dimension == "action-reachability" && f.Severity == "P0" {
			hasActionP0 = true
		}
	}
	if !hasStateP0 || !hasActionP0 {
		t.Fatalf("functional 模式对 28368 必须报出两条 P0，实得 %+v", funcF)
	}
}

func TestIssue328_StateProbeFiltering(t *testing.T) {
	st := &ServerState{
		RunID: 28368, Workflow: "builtin-devops-core", Phase: "AwaitingApproval", Status: "running",
		SuspendWhy:       "approval",
		ReleaseEvents:    []ReleaseEvent{{On: "grant-remembered", Actor: "grant-memory"}},
		PendingApprovals: 0,
		ReachedNodes:     3,
	}
	m := Metrics{VW: 1280, VH: 900, DocW: 1280, DocH: 900, TextLen: 500, Nodes: 120, Server: st}

	// 只探测 suspendWhy 与 grantEvents → 不应泄露未请求的 pendingApprovals / nodeReached。
	part := metricsJSONForProbe(m, []string{"suspendWhy", "grantEvents"})
	if !strings.Contains(part, "挂起因由") || !strings.Contains(part, "已发生放行事件") || !strings.Contains(part, "grant-memory") {
		t.Fatalf("stateProbe 应注入请求的键:\n%s", part)
	}
	if strings.Contains(part, "待审批项数") || strings.Contains(part, "节点到达数") {
		t.Fatalf("stateProbe 未请求的键不应出现:\n%s", part)
	}

	// 全四键探测 → 四项全出。
	full := metricsJSONForProbe(m, []string{"suspendWhy", "grantEvents", "pendingApprovals", "nodeReached"})
	for _, want := range []string{"挂起因由", "已发生放行事件", "待审批项数", "节点到达数"} {
		if !strings.Contains(full, want) {
			t.Fatalf("stateProbe 完整探测缺少 %q:\n%s", want, full)
		}
	}
}

// TestIssue328_Run28368_TwoP0 functional 审计对 28368 必须报出两条 P0
// （R-UX-15「已放行仍显示挂起」+ R-UX-16「无审批入口」），空态洪水至少 P1。
func TestIssue328_Run28368_TwoP0(t *testing.T) {
	m := Metrics{
		VW: 1280, VH: 900, DocW: 1280, DocH: 1100, TextLen: 620, Nodes: 180,
		UISuspended: true, UIStatusLabel: "suspended", HasApprovalEntry: false,
		EmptyBlocks: 4, EmptyAreaRatio: 0.42,
		Server: &ServerState{
			RunID: 28368, Workflow: "builtin-devops-core", Phase: "AwaitingApproval", Status: "running",
			ReleaseEvents:    []ReleaseEvent{{On: "grant-remembered", Actor: "grant-memory", From: "AwaitingApproval", To: "Executing"}},
			PendingApprovals: 0, ReachedNodes: 3,
		},
	}
	fs := RuleFindingsForKind(m, AuditKindFunctional)
	p0 := map[string]bool{}
	for _, f := range fs {
		if f.Severity == "P0" {
			p0[f.Dimension] = true
		}
		if f.Dimension == "empty-state" && f.Severity == "P2" {
			t.Fatalf("空态洪水不得降级 P2: %+v", f)
		}
	}
	if !p0["state-consistency"] || !p0["action-reachability"] {
		t.Fatalf("28368 必须报出两条 P0（state-consistency + action-reachability），实得 %+v", fs)
	}
}

type capturePromptJudge struct {
	sys   string
	user  string
	calls int
}

func (c *capturePromptJudge) Judge(_ context.Context, sys, user string, _ []string) (string, error) {
	c.calls++
	c.sys = sys
	c.user = user
	return `{"verdict":"ok","findings":[]}`, nil
}

// TestIssue328_FunctionalEndToEnd_Run28368 端到端回归：
// 使用 auditKind=functional + navSequence + stateProbe 跑 #326 的 28368，
// 稳定报出两条 P0（已放行仍显示挂起 + 审批入口缺失），且 visual 模式不回归。
func TestIssue328_FunctionalEndToEnd_Run28368(t *testing.T) {
	if _, err := FindChrome(); err != nil {
		t.Skipf("本机未装 chrome，跳过端到端测试: %v", err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><html><head><meta charset="utf-8"><style>
body{margin:0;font:14px/1.5 sans-serif;padding:16px}
.chip.warn{display:inline-block;padding:4px 10px;background:#fef3c7;color:#92400e}
.card{border:1px solid #ddd;padding:16px;margin:10px 0}
.empty{min-height:110px;display:flex;align-items:center;justify-content:center;border:1px dashed #ccc;margin:8px 0}
</style></head><body><div id="app"></div><script>
function render(){
  var h = location.hash || '#/wf/builtin-devops-core/r/28368';
  var app = document.getElementById('app');
  if (h.indexOf('/approvals/28368') >= 0) {
    app.innerHTML = '<h1>审批详情 #28368</h1><div class="card">已由 grant-memory 自动放行，当前无待审批操作。</div>' +
      '<div>' + new Array(80).join('<span>审批历史上下文记录 </span>') + '</div>';
    return;
  }
  app.innerHTML = '<h1>builtin-devops-core #28368</h1>' +
    '<span class="chip warn" data-status="suspended">suspended</span>' +
    '<div class="card">当前相位：AwaitingApproval（无审批入口）</div>' +
    '<div class="empty">暂无运行日志</div><div class="empty">暂无关联提交</div>' +
    '<div class="empty">暂无原始会话</div><div class="empty">暂无人工介入记录</div>' +
    '<div>' + new Array(80).join('<span>run 28368 详情摘要信息 </span>') + '</div>';
}
window.addEventListener('hashchange', render);
render();
</script></body></html>`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	state28368 := &ServerState{
		RunID: 28368, Workflow: "builtin-devops-core", Phase: "AwaitingApproval", Status: "running",
		ReleaseEvents:    []ReleaseEvent{{On: "grant-remembered", Actor: "grant-memory", From: "AwaitingApproval", To: "Executing"}},
		PendingApprovals: 0, ReachedNodes: 3,
	}

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	// ① auditKind=functional + navSequence + stateProbe → 报出 28368 两条 P0。
	judge := &capturePromptJudge{}
	res, err := Run(ctx, Input{
		BaseURL:     srv.URL,
		AuditKind:   AuditKindFunctional,
		NavSequence: []NavStep{
			{Route: "#/wf/builtin-devops-core/r/28368", ExpectState: "已放行不得显示挂起", ExpectActions: "挂起态须有审批入口"},
			{Route: "#/approvals/28368", ExpectState: "审批页可达", ExpectActions: "可查看放行事实"},
		},
		StateProbe:  []string{"suspendWhy", "grantEvents", "pendingApprovals", "nodeReached"},
		WaitMs:      200,
		EvidenceDir: t.TempDir(),
		ReportName:  "verify-report-issue328-28368-functional",
	}, Deps{
		Judge: judge,
		State: stubStateProvider{byRun: map[int64]*ServerState{28368: state28368}},
	})
	if err != nil {
		t.Fatalf("functional Run 失败: %v", err)
	}
	if res.P0 < 2 {
		t.Fatalf("functional 28368 回归必须报出至少 2 条 P0，实得 P0=%d findings=%+v", res.P0, res.Findings)
	}
	var gotStateP0, gotActionP0 bool
	for _, f := range res.Findings {
		if f.Dimension == "state-consistency" && f.Severity == "P0" && strings.Contains(f.What, "已放行仍显示挂起") {
			gotStateP0 = true
		}
		if f.Dimension == "action-reachability" && f.Severity == "P0" && strings.Contains(f.What, "无审批入口") {
			gotActionP0 = true
		}
	}
	if !gotStateP0 || !gotActionP0 {
		t.Fatalf("functional 28368 回归缺 P0（stateP0=%v actionP0=%v），findings=%+v", gotStateP0, gotActionP0, res.Findings)
	}
	for _, want := range []string{"挂起因由", "已发生放行事件", "grant-memory", "待审批项数", "节点到达数", "R-UX-15", "R-UX-16", "R-UX-17"} {
		if !strings.Contains(judge.user, want) {
			t.Fatalf("functional VLM 提示词缺 %q:\n%s", want, judge.user)
		}
	}

	// ② auditKind=visual 零回归：只跑视觉路由，不跑 navSequence，不报功能专属 P0。
	visJudge := &capturePromptJudge{}
	visRes, err := Run(ctx, Input{
		BaseURL:     srv.URL,
		AuditKind:   AuditKindVisual,
		Routes:      []string{"#/wf/builtin-devops-core/r/28368"},
		NavSequence: []NavStep{{Route: "#/approvals/28368"}},
		WaitMs:      200,
		EvidenceDir: t.TempDir(),
		ReportName:  "verify-report-issue328-visual",
	}, Deps{
		Judge: visJudge,
		State: stubStateProvider{byRun: map[int64]*ServerState{28368: state28368}},
	})
	if err != nil {
		t.Fatalf("visual Run 失败: %v", err)
	}
	if visRes.Pages != 1 {
		t.Fatalf("visual 模式不应执行 navSequence，期望 1 页，实得 %d", visRes.Pages)
	}
	for _, f := range visRes.Findings {
		if f.Dimension == "state-consistency" || f.Dimension == "action-reachability" {
			t.Fatalf("visual 模式不应报出功能专属缺陷: %+v", f)
		}
	}
}
