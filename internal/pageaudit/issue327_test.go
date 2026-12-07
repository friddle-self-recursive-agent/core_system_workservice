package pageaudit

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestIssue327_ChecklistAndPromptDimensions(t *testing.T) {
	joined := strings.Join(Checklist, "\n")
	for _, want := range []string{"R-UX-15", "R-UX-16", "R-UX-17", CrossScreenMarker, "grant-memory", "空态洪水"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("默认 Checklist 缺少 %q:\n%s", want, joined)
		}
	}
	crossCount := 0
	for _, item := range Checklist {
		if IsCrossScreenCheck(item) {
			crossCount++
		}
	}
	if crossCount == 0 {
		t.Fatal("Checklist 必须标注至少一条需跨屏证据的条款")
	}

	sys, user := JudgePrompt("#/wf/builtin-devops-core/r/28368", "服务端引擎状态:\n  待审批项数: 0\n", nil)
	for _, want := range []string{"state-consistency", "action-reachability", "主操作不可达", "空态洪水", "服务端引擎状态"} {
		if !strings.Contains(sys, want) {
			t.Fatalf("JudgePrompt system 缺少 %q:\n%s", want, sys)
		}
	}
	if !strings.Contains(user, "R-UX-15") || !strings.Contains(user, "R-UX-16") || !strings.Contains(user, "R-UX-17") {
		t.Fatalf("JudgePrompt user 应包含 R-UX-15/16/17 检查单:\n%s", user)
	}
}

// TestIssue327_Run28368Regression_RuleAndStateInjection #326 28368 回归用例：
// 服务端已通过 grant-memory 放行（待审批项数=0），但页面仍展示 suspended 且无审批入口、并伴空态洪水。
// 审计必须稳定报出「已放行仍显示挂起」（R-UX-15/P0）与「无审批入口」（R-UX-16/P0）两条 P0，且空态洪水至少 P1（R-UX-17）。
func TestIssue327_Run28368Regression_RuleAndStateInjection(t *testing.T) {
	m28368 := Metrics{
		VW:               1280,
		VH:               900,
		DocW:             1280,
		DocH:             1100,
		TextLen:          620,
		Nodes:            180,
		UISuspended:      true,
		UIStatusLabel:    "suspended",
		HasApprovalEntry: false,
		EmptyBlocks:      4,
		EmptyAreaRatio:   0.42,
		Server: &ServerState{
			RunID:      28368,
			Workflow:   "builtin-devops-core",
			Phase:      "AwaitingApproval",
			Status:     "running",
			SuspendWhy: "",
			ReleaseEvents: []ReleaseEvent{
				{
					On:    "grant-remembered",
					Actor: "grant-memory",
					From:  "AwaitingApproval",
					To:    "Executing",
					Note:  "授权记忆放行（批准者=grant-memory）",
				},
			},
			PendingApprovals: 0,
			ReachedNodes:     3,
		},
	}

	fs := RuleFindings(m28368)
	var gotState, gotApproval, gotEmptyFlood bool
	for _, f := range fs {
		switch f.Dimension {
		case "state-consistency":
			if f.Severity != "P0" {
				t.Fatalf("状态一致性矛盾必须为 P0（#328 R-UX-15 判据权威）: %+v", f)
			}
			if !strings.Contains(f.What, "已放行仍显示挂起") || !strings.Contains(f.Evidence, "grant-memory") || f.DesignRef != "rule/rule_ux.md#R-UX-15" {
				t.Fatalf("状态一致性 finding 内容不合规: %+v", f)
			}
			gotState = true
		case "action-reachability":
			if f.Severity != "P0" {
				t.Fatalf("主操作不可达（无审批入口）必须为 P0，实得 %s: %+v", f.Severity, f)
			}
			if !strings.Contains(f.What, "无审批入口") || f.DesignRef != "rule/rule_ux.md#R-UX-16" {
				t.Fatalf("审批入口缺失 finding 内容不合规: %+v", f)
			}
			gotApproval = true
		case "empty-state":
			if f.Severity == "P2" {
				t.Fatalf("空态洪水至少 P1，不得降级为 P2: %+v", f)
			}
			if !strings.Contains(f.What, "空态洪水") || f.DesignRef != "rule/rule_ux.md#R-UX-17" {
				t.Fatalf("空态洪水 finding 内容不合规: %+v", f)
			}
			gotEmptyFlood = true
		}
	}
	if !gotState {
		t.Fatalf("28368 回归未报出「已放行仍显示挂起」，实得 findings=%+v", fs)
	}
	if !gotApproval {
		t.Fatalf("28368 回归未报出「无审批入口」，实得 findings=%+v", fs)
	}
	if !gotEmptyFlood {
		t.Fatalf("28368 回归未报出「空态洪水」，实得 findings=%+v", fs)
	}

	// 验证 metricsJSON 已完整注入引擎侧四项指标。
	mj := metricsJSON(m28368)
	for _, want := range []string{"服务端引擎状态", "挂起因由", "已发生放行事件", "grant-memory", "grant-remembered", "待审批项数", "节点到达数", "UI展示挂起态", "页面含审批入口", "可见空态区块数"} {
		if !strings.Contains(mj, want) {
			t.Fatalf("metricsJSON 缺少注入字段 %q:\n%s", want, mj)
		}
	}

	// 正向对照：状态一致（UI 未挂起、有入口、空态已折叠）→ 零误报。
	okMetrics := Metrics{
		VW: 1280, VH: 900, DocW: 1280, DocH: 900, TextLen: 600, Nodes: 180,
		UISuspended: false, HasApprovalEntry: true, EmptyBlocks: 1, EmptyAreaRatio: 0.10,
		Server: m28368.Server,
	}
	if got := RuleFindings(okMetrics); len(got) != 0 {
		t.Fatalf("正常页不应误报，实得 %+v", got)
	}

	// 自动化执行单元挂起对照（SuspendWhy=service，无待审批、无放行事件）→ 不误报审批入口缺失或状态矛盾。
	workerSusp := Metrics{
		VW: 1280, VH: 900, DocW: 1280, DocH: 900, TextLen: 600, Nodes: 180,
		UISuspended: true, UIStatusLabel: "suspended", HasApprovalEntry: false, EmptyBlocks: 1,
		Server: &ServerState{RunID: 28370, Status: "suspended", SuspendWhy: "service", PendingApprovals: 0, ReachedNodes: 2},
	}
	if got := RuleFindings(workerSusp); len(got) != 0 {
		t.Fatalf("自动化 worker 挂起（suspendWhy=service）不应误报审批入口/状态矛盾，实得 %+v", got)
	}
}

func TestIssue327_SeverityFloors(t *testing.T) {
	raw := `{
		"verdict": "fail",
		"findings": [
			{"dimension": "action-reachability", "severity": "P2", "what": "挂起页无审批入口", "evidence": "无审批按钮", "designRef": "rule/rule_ux.md#R-UX-16"},
			{"dimension": "empty-state", "severity": "P2", "what": "空态洪水占满首屏", "evidence": "4 个空态框", "designRef": "rule/rule_ux.md#R-UX-17"},
			{"dimension": "state-consistency", "severity": "P2", "what": "已放行仍显示挂起", "evidence": "grant-memory", "designRef": "rule/rule_ux.md#R-UX-15"},
			{"dimension": "clip", "severity": "P2", "what": "次级标签轻微裁切", "evidence": "sh=24 ch=20", "designRef": "rule/rule_ux.md#R-UX-11"}
		]
	}`
	v, err := ParseVerdict(raw)
	if err != nil {
		t.Fatalf("ParseVerdict 失败: %v", err)
	}
	if len(v.Findings) != 4 {
		t.Fatalf("期望 4 条 finding，实得 %d", len(v.Findings))
	}
	if v.Findings[0].Severity != "P0" {
		t.Fatalf("action-reachability 应强制提升至 P0，实得 %s", v.Findings[0].Severity)
	}
	if v.Findings[1].Severity != "P1" {
		t.Fatalf("空态洪水应至少 P1，实得 %s", v.Findings[1].Severity)
	}
	if v.Findings[2].Severity != "P0" {
		t.Fatalf("状态一致性矛盾应强制提升至 P0（#328），实得 %s", v.Findings[2].Severity)
	}
	if v.Findings[3].Severity != "P2" {
		t.Fatalf("普通 clip 问题应保持 P2，实得 %s", v.Findings[3].Severity)
	}
}

func TestIssue327_ParseRouteTarget(t *testing.T) {
	cases := []struct {
		route string
		kind  string
		wf    string
		runID int64
		repo  string
		issue int
	}{
		{"#/wf/builtin-devops-core/r/28368", "run", "builtin-devops-core", 28368, "", 0},
		{"https://console.example.com/#/wf/gh-issue-trigger/r/28368", "run", "gh-issue-trigger", 28368, "", 0},
		{"#/approvals/28368", "run", "", 28368, "", 0},
		{"#/approvals", "approvals", "", 0, "", 0},
		{"#/issues/core_system_workservice/326", "issue", "", 0, "core_system_workservice", 326},
		{"#/wf/daily-page-audit?run=99", "run", "daily-page-audit", 99, "", 0},
	}
	for _, tc := range cases {
		got := ParseRouteTarget(tc.route)
		if got.Kind != tc.kind || got.Workflow != tc.wf || got.RunID != tc.runID || got.Repo != tc.repo || got.IssueNo != tc.issue {
			t.Fatalf("ParseRouteTarget(%q) = %+v, want kind=%q wf=%q run=%d repo=%q issue=%d",
				tc.route, got, tc.kind, tc.wf, tc.runID, tc.repo, tc.issue)
		}
	}
}

func TestIssue327_FlowJudgePromptAndRuleFindings(t *testing.T) {
	flow := SuspendedRunApprovalFlow("builtin-devops-core", 28368)
	if len(flow.Steps) != 2 {
		t.Fatalf("挂起 run→审批动线应有 2 步，实得 %d", len(flow.Steps))
	}
	issueFlow := IssueConsumptionFlow("core_system_workservice", 326)
	if len(issueFlow.Steps) != 2 {
		t.Fatalf("issue→消费状态动线应有 2 步，实得 %d", len(issueFlow.Steps))
	}

	steps := []FlowStepEvidence{
		{
			Step:   1,
			Route:  flow.Steps[0].Route,
			Expect: flow.Steps[0].Expect,
			Metrics: Metrics{
				VW: 1280, VH: 900, DocW: 1280, DocH: 900, TextLen: 500, Nodes: 120,
				UISuspended: true, UIStatusLabel: "suspended", HasApprovalEntry: false,
				Server: &ServerState{
					RunID: 28368, Workflow: "builtin-devops-core", Phase: "AwaitingApproval", Status: "running",
					ReleaseEvents:    []ReleaseEvent{{On: "grant-remembered", Actor: "grant-memory"}},
					PendingApprovals: 0, ReachedNodes: 3,
				},
			},
		},
		{
			Step:     2,
			Route:    flow.Steps[1].Route,
			Expect:   flow.Steps[1].Expect,
			NavError: "目标审批页超时未就绪",
			Metrics:  Metrics{VW: 1280, VH: 900, TextLen: -1},
		},
	}

	sys, user := FlowJudgePrompt(flow, steps, nil)
	if !strings.Contains(sys, CrossScreenMarker) || !strings.Contains(user, "第 1 屏") || !strings.Contains(user, "第 2 屏") || !strings.Contains(user, "grant-memory") {
		t.Fatalf("FlowJudgePrompt 缺少多屏序列/服务端状态/跨屏标注:\nsys=%s\nuser=%s", sys, user)
	}
	fs := FlowRuleFindings(flow, steps)
	var hasState, hasStep1NoEntry, hasStep2Broken bool
	for _, f := range fs {
		if f.Dimension == "state-consistency" {
			hasState = true
		}
		if f.Dimension == "action-reachability" && f.Severity == "P0" && strings.Contains(f.Evidence, "第 1 屏") {
			hasStep1NoEntry = true
		}
		if f.Dimension == "action-reachability" && f.Severity == "P0" && strings.Contains(f.Evidence, "第 2 屏") {
			hasStep2Broken = true
		}
	}
	if !hasState || !hasStep1NoEntry || !hasStep2Broken {
		t.Fatalf("FlowRuleFindings 漏报关键项 (state=%v step1=%v step2=%v): %+v", hasState, hasStep1NoEntry, hasStep2Broken, fs)
	}
}

type captureJudger struct {
	calls []struct {
		sys    string
		user   string
		images int
	}
}

func (c *captureJudger) Judge(_ context.Context, sys, user string, images []string) (string, error) {
	c.calls = append(c.calls, struct {
		sys    string
		user   string
		images int
	}{sys: sys, user: user, images: len(images)})
	return `{"verdict":"ok","findings":[]}`, nil
}

type stubStateProvider struct {
	byRun map[int64]*ServerState
}

func (s stubStateProvider) StateForRoute(_ context.Context, route string) (*ServerState, error) {
	t := ParseRouteTarget(route)
	if st, ok := s.byRun[t.RunID]; ok {
		return st, nil
	}
	return nil, nil
}

// TestIssue327_Run28368EndToEndBrowserAndFlow 真实浏览器端到端回归：
// 模拟 #326 的 28368 详情页（显示 suspended、无审批入口、4 个未折叠空态框）+ 审批页，
// 验证 Run() 在单屏模式与流程级多屏模式下均能采集 DOM 指标、注入服务端状态并报出全部盲区缺陷。
func TestIssue327_Run28368EndToEndBrowserAndFlow(t *testing.T) {
	if _, err := FindChrome(); err != nil {
		t.Skip("本机无 chrome，跳过浏览器端到端回归:", err)
	}
	// 生成足够 DOM 节点（>=70）通过就绪检查的 SPA 模拟页。
	var pad strings.Builder
	for i := 0; i < 65; i++ {
		pad.WriteString(fmt.Sprintf(`<span class="step-dot" data-i="%d">•</span>`, i))
	}
	html := `<!doctype html><html><head><meta charset="utf-8"><style>
body{margin:0;padding:16px;font:14px/1.5 sans-serif;background:#fff;color:#222}
.chip{display:inline-block;padding:4px 10px;border-radius:12px;background:#fef3c7;color:#92400e}
.empty{margin:12px 0;padding:24px;height:90px;border:1px dashed #ccc;background:#fafafa}
.card{margin:12px 0;padding:16px;border:1px solid #ddd}
</style></head><body><div id="app"></div><script>
function render(){
  var h = location.hash || '#/wf/builtin-devops-core/r/28368';
  var app = document.getElementById('app');
  if (h.indexOf('/approvals/28368') >= 0) {
    app.innerHTML = '<h1>审批详情 #28368</h1><div class="card">已由授权记忆 grant-memory 自动放行，当前无待审批操作。</div>' +
      '<div class="pad">` + pad.String() + `</div>';
    return;
  }
  app.innerHTML =
    '<div class="dh"><h1>builtin-devops-core #28368</h1><span class="chip warn" data-status="suspended">suspended</span></div>' +
    '<div class="card">当前相位：AwaitingApproval（模拟 #326 走查缺陷：grant-memory 已放行但 UI 仍展示 suspended，且页面无任何审批处理入口）</div>' +
    '<div class="empty">暂无关联提交</div>' +
    '<div class="empty">暂无原始会话记录</div>' +
    '<div class="empty">暂无节点产物</div>' +
    '<div class="empty">暂无相关事件——流程推进时此处实时更新。</div>' +
    '<div class="pad">` + pad.String() + `</div>';
}
window.addEventListener('hashchange', render);
render();
</script></body></html>`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(html))
	}))
	defer srv.Close()

	state28368 := &ServerState{
		RunID:      28368,
		Workflow:   "builtin-devops-core",
		Phase:      "AwaitingApproval",
		Status:     "running",
		SuspendWhy: "",
		ReleaseEvents: []ReleaseEvent{
			{On: "grant-remembered", Actor: "grant-memory", From: "AwaitingApproval", To: "Executing"},
		},
		PendingApprovals: 0,
		ReachedNodes:     3,
	}
	judge := &captureJudger{}
	res, err := Run(context.Background(), Input{
		BaseURL:     srv.URL,
		Routes:      []string{"#/wf/builtin-devops-core/r/28368"},
		Flows:       []FlowSpec{SuspendedRunApprovalFlow("builtin-devops-core", 28368)},
		WaitMs:      300,
		EvidenceDir: t.TempDir(),
		ReportName:  "verify-report-issue327-28368",
		Run:         327,
	}, Deps{
		Judge: judge,
		State: stubStateProvider{byRun: map[int64]*ServerState{28368: state28368}},
	})
	if err != nil {
		t.Fatalf("pageaudit.Run 失败: %v", err)
	}
	if res.Pages != 2 || res.Fail != 2 {
		t.Fatalf("期望单页+流程共 2 条且均 fail，实得 pages=%d fail=%d ok=%d", res.Pages, res.Fail, res.OK)
	}

	var gotState, gotNoEntry, gotEmptyFlood bool
	for _, f := range res.Findings {
		if f.Dimension == "state-consistency" && strings.Contains(f.What, "已放行仍显示挂起") {
			gotState = true
		}
		if f.Dimension == "action-reachability" && f.Severity == "P0" && strings.Contains(f.What, "无审批入口") {
			gotNoEntry = true
		}
		if f.Dimension == "empty-state" && f.Severity == "P1" && strings.Contains(f.What, "空态洪水") {
			gotEmptyFlood = true
		}
	}
	if !gotState || !gotNoEntry || !gotEmptyFlood {
		t.Fatalf("端到端 28368 回归漏检 (state=%v noEntry=%v emptyFlood=%v)，findings=%+v",
			gotState, gotNoEntry, gotEmptyFlood, res.Findings)
	}

	// 验证 Judger 收到 2 次调用：第 1 次单屏（1 张图+服务端状态），第 2 次流程级（2 张图+两屏指标）。
	if len(judge.calls) != 2 {
		t.Fatalf("期望 Judger 调 2 次（单屏+流程），实得 %d", len(judge.calls))
	}
	if judge.calls[0].images != 1 || !strings.Contains(judge.calls[0].user, "grant-memory") || !strings.Contains(judge.calls[0].user, "待审批项数") {
		t.Fatalf("单屏 Judger 调用缺少服务端状态或截图: images=%d user=%s", judge.calls[0].images, judge.calls[0].user)
	}
	if judge.calls[1].images != 2 || !strings.Contains(judge.calls[1].user, "第 1 屏") || !strings.Contains(judge.calls[1].user, "第 2 屏") {
		t.Fatalf("流程级 Judger 调用应带 2 张屏序列截图与两屏指标: images=%d user=%s", judge.calls[1].images, judge.calls[1].user)
	}
	yamlStr := string(res.YAML)
	for _, tok := range []string{"rule/rule_ux.md#R-UX-15", "rule/rule_ux.md#R-UX-16", "rule/rule_ux.md#R-UX-17", "screenshots:"} {
		if !strings.Contains(yamlStr, tok) {
			t.Fatalf("VerifyReport YAML 缺少 %q:\n%s", tok, yamlStr)
		}
	}
}
