// flow.go —— 页面审计的流程级多屏连续审计（#327 盲区 2：单屏截图照不到跨页动线）。
//
// 对关键跨页动线（如「挂起 run → 审批完成」、「issue → 消费状态」）按导航序列连续采集
// 多屏截图 + 每屏量化指标 + 服务端引擎状态，统一送判定面做单屏与跨屏闭环核验。
package pageaudit

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// FlowSpec 流程级多屏审计声明（按步骤序列导航，多屏截图与每屏指标一次送判定面）。
type FlowSpec struct {
	Name  string     `json:"name" yaml:"name"`
	Title string     `json:"title,omitempty" yaml:"title,omitempty"`
	Steps []FlowStep `json:"steps" yaml:"steps"`
}

// FlowStep 动线单步屏幕声明。
type FlowStep struct {
	Route         string `json:"route" yaml:"route"`
	Expect        string `json:"expect,omitempty" yaml:"expect,omitempty"`
	ClickSelector string `json:"clickSelector,omitempty" yaml:"clickSelector,omitempty"`
}

// FlowStepEvidence 流程级审计单步采集证据（屏序列输入元素）。
type FlowStepEvidence struct {
	Step       int     `yaml:"step"`
	Route      string  `yaml:"route"`
	Expect     string  `yaml:"expect,omitempty"`
	Screenshot string  `yaml:"screenshot,omitempty"`
	Metrics    Metrics `yaml:"-"`
	NavError   string  `yaml:"navError,omitempty"`
	ClickError string  `yaml:"clickError,omitempty"`
}

// SuspendedRunApprovalFlow 内置关键动线①：挂起 run 详情页 → 审批处理页。
func SuspendedRunApprovalFlow(workflowName string, runID int64) FlowSpec {
	wf := strings.TrimSpace(workflowName)
	if wf == "" {
		wf = "builtin-devops-core"
	}
	return FlowSpec{
		Name:  fmt.Sprintf("suspended-run-approval-%d", runID),
		Title: fmt.Sprintf("挂起 run #%d → 审批完成", runID),
		Steps: []FlowStep{
			{
				Route:  fmt.Sprintf("#/wf/%s/r/%d", url.PathEscape(wf), runID),
				Expect: "run 详情页状态与服务端实时事实一致；挂起态须提供可达审批入口或深链",
			},
			{
				Route:  fmt.Sprintf("#/approvals/%d", runID),
				Expect: "审批页可直达并展示审批依据与批准/驳回动作，形成处理闭环",
			},
		},
	}
}

// IssueConsumptionFlow 内置关键动线②：议题详情页 → 消费状态页。
func IssueConsumptionFlow(repo string, issueNo int) FlowSpec {
	r := strings.TrimSpace(repo)
	if r == "" {
		r = "core_system_workservice"
	}
	return FlowSpec{
		Name:  fmt.Sprintf("issue-consumption-%d", issueNo),
		Title: fmt.Sprintf("issue #%d → 消费状态", issueNo),
		Steps: []FlowStep{
			{
				Route:  fmt.Sprintf("#/issues/%s/%d", url.PathEscape(r), issueNo),
				Expect: "议题详情页正常渲染正文并给出消费状态/关联工作流入口",
			},
			{
				Route:  "#/wf/gh-issue-trigger",
				Expect: "消费工作流页反映该议题的实际受理/运行状态，与服务端事实一致",
			},
		},
	}
}

// FlowRuleFindings 流程级确定性判定（汇总每屏规则缺陷 + 跨屏动线中断判定）。
func FlowRuleFindings(flow FlowSpec, steps []FlowStepEvidence) []JudgeFinding {
	var out []JudgeFinding
	for _, st := range steps {
		prefix := fmt.Sprintf("[第 %d 屏 %s] ", st.Step, st.Route)
		if st.NavError != "" {
			out = append(out, JudgeFinding{
				Dimension:  "action-reachability",
				Severity:   "P0",
				What:       fmt.Sprintf("跨页动线第 %d 屏不可达（%s）", st.Step, st.Route),
				Evidence:   prefix + st.NavError,
				DesignRef:  "rule/rule_ux.md#R-UX-16",
				Acceptance: "动线中每一屏路由均能直达并完成渲染",
			})
			continue
		}
		if st.ClickError != "" {
			out = append(out, JudgeFinding{
				Dimension:  "action-reachability",
				Severity:   "P0",
				What:       fmt.Sprintf("跨页动线第 %d 屏主操作点击失败（入口缺失或不可点击）", st.Step),
				Evidence:   prefix + st.ClickError,
				DesignRef:  "rule/rule_ux.md#R-UX-16",
				Acceptance: "首屏存在可点击的主操作入口且能顺利进入下一步屏幕",
			})
		}
		if st.Metrics.TextLen >= 0 {
			for _, f := range RuleFindings(st.Metrics) {
				f.Evidence = prefix + f.Evidence
				out = append(out, f)
			}
		}
	}
	return out
}

func flowRouteLabel(flow FlowSpec) string {
	name := strings.TrimSpace(flow.Name)
	if name == "" {
		name = "unnamed-flow"
	}
	routes := make([]string, 0, len(flow.Steps))
	for _, s := range flow.Steps {
		if r := strings.TrimSpace(s.Route); r != "" {
			routes = append(routes, r)
		}
	}
	if len(routes) == 0 {
		return "flow:" + name
	}
	return fmt.Sprintf("flow:%s (%s)", name, strings.Join(routes, " -> "))
}

// clickElementInBrowser 在当前页查找并点击指定选择器（用于模拟跨页动线交互）。
func clickElementInBrowser(ctx context.Context, b *Browser, selector string, wait time.Duration) error {
	selJSON, _ := json.Marshal(selector)
	expr := fmt.Sprintf(`(function(){
		var el = document.querySelector(%s);
		if (!el) return {ok:false, err:"未找到元素: " + %s};
		var r = el.getBoundingClientRect();
		if (r.width <= 0 || r.height <= 0) return {ok:false, err:"元素不可见: " + %s};
		el.click();
		return {ok:true, href: location.hash || location.href};
	})()`, selJSON, selJSON, selJSON)
	var res struct {
		OK   bool   `json:"ok"`
		Err  string `json:"err"`
		Href string `json:"href"`
	}
	if err := b.EvalJSON(ctx, expr, &res); err != nil {
		return err
	}
	if !res.OK {
		return fmt.Errorf("%s", res.Err)
	}
	if wait > 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
	return nil
}

// runFlow 执行一条流程级多屏审计：按导航序列逐屏采指标+注入服务端状态+截图 → 统一规则与 VLM 跨屏判定。
func runFlow(ctx context.Context, b *Browser, flow FlowSpec, idx int, dir string, in Input, deps Deps, logf func(string, ...any)) ReportPage {
	flowName := strings.TrimSpace(flow.Name)
	if flowName == "" {
		flowName = fmt.Sprintf("flow-%d", idx+1)
		flow.Name = flowName
	}
	steps := make([]FlowStepEvidence, 0, len(flow.Steps))
	stepRoutes := make([]string, 0, len(flow.Steps))
	flowRoutes := make([]string, 0, len(flow.Steps))
	screenshots := make([]string, 0, len(flow.Steps))
	images := make([]string, 0, len(flow.Steps))
	shotErrors := make([]string, 0)

	for j, st := range flow.Steps {
		route := strings.TrimSpace(st.Route)
		stepRoutes = append(stepRoutes, route)
		flowRoutes = append(flowRoutes, route)
		ev := FlowStepEvidence{Step: j + 1, Route: route, Expect: strings.TrimSpace(st.Expect)}

		if route != "" {
			if err := b.Navigate(ctx, absURL(in.BaseURL, route), time.Duration(in.WaitMs)*time.Millisecond); err != nil {
				ev.NavError = err.Error()
				ev.Metrics = Metrics{VW: in.Width, VH: in.Height, TextLen: -1, Server: resolveServerState(ctx, route, in, deps, logf)}
				steps = append(steps, ev)
				logf("page-audit 动线 %s 第 %d/%d 屏导航失败 %s: %v", flowName, j+1, len(flow.Steps), route, err)
				continue
			}
		}
		if sel := strings.TrimSpace(st.ClickSelector); sel != "" {
			if err := clickElementInBrowser(ctx, b, sel, time.Duration(in.WaitMs)*time.Millisecond); err != nil {
				ev.ClickError = err.Error()
				logf("page-audit 动线 %s 第 %d/%d 屏点击失败（%s）: %v", flowName, j+1, len(flow.Steps), sel, err)
			}
		}

		var m Metrics
		if err := b.EvalJSON(ctx, metricsJS, &m); err != nil {
			logf("page-audit 动线 %s 第 %d/%d 屏指标采集失败 %s: %v", flowName, j+1, len(flow.Steps), route, err)
			m = Metrics{VW: in.Width, VH: in.Height, TextLen: -1}
		}
		m.Server = resolveServerState(ctx, route, in, deps, logf)
		ev.Metrics = m

		name := fmt.Sprintf("flow-%02d-%s-step%02d-%s.png", idx+1, slug(flowName), j+1, slug(route))
		png, shotPath, shotErr := saveScreenshot(ctx, b, dir, name, in)
		if shotErr == nil {
			ev.Screenshot = shotPath
			screenshots = append(screenshots, shotPath)
			images = append(images, base64.StdEncoding.EncodeToString(png))
		} else {
			logf("page-audit 动线 %s 第 %d/%d 屏截图失败 %s: %v", flowName, j+1, len(flow.Steps), route, shotErr)
			shotErrors = append(shotErrors, fmt.Sprintf("%s：%v", route, shotErr))
		}
		steps = append(steps, ev)
	}

	ruleF := FlowRuleFindingsForKind(flow, steps, in.AuditKind)
	if len(shotErrors) > 0 {
		ruleF = append(ruleF, missingScreenshotFinding(strings.Join(flowRoutes, " → "), fmt.Errorf("%s", strings.Join(shotErrors, "；"))))
	}
	vlmVerdict := "evidence_missing"
	var vlmF []JudgeFinding
	if !in.NoVLM && deps.Judge != nil && len(images) > 0 {
		sys, user := FlowJudgePromptWithProbes(flow, steps, ChecklistForKind(in.AuditKind, in.Checklist), in.StateProbe)
		jctx, jcancel := context.WithTimeout(ctx, JudgeCallTimeout)
		out, jerr := deps.Judge.Judge(jctx, sys, user, images)
		jcancel()
		if jerr != nil {
			logf("page-audit 动线 %s VLM 判定失败: %v", flowName, jerr)
		} else if v, perr := ParseVerdict(out); perr != nil {
			logf("page-audit 动线 %s VLM 回执不合规: %v", flowName, perr)
		} else {
			vlmVerdict = v.Verdict
			vlmF = v.Findings
		}
	}

	page := ReportPage{
		Route:       flowRouteLabel(flow),
		Flow:        flowName,
		Steps:       stepRoutes,
		Screenshots: screenshots,
		Findings:    append(ruleF, vlmF...),
	}
	if len(screenshots) > 0 {
		page.Screenshot = screenshots[0]
	}
	switch {
	case len(page.Findings) > 0:
		page.Verdict = "fail"
	case vlmVerdict == "ok":
		page.Verdict = "ok"
	default:
		page.Verdict = "evidence_missing"
	}
	logf("page-audit 动线 %s（%d 屏）→ %s（规则 %d 条 / VLM %d 条）", flowName, len(steps), page.Verdict, len(ruleF), len(vlmF))
	return page
}
