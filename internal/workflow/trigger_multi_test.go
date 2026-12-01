// trigger_multi_test.go —— dispatch 多目标路由 + 隐式子订阅行（issue #173）：
// owner 谓词分流行与 any 兜底行各路由各目标；同事件同目标去重一次；隐式行追加在显式表后。
package workflow

import (
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

// captureRuns StartRun 捕获 sink。
type captureRuns struct{ targets []string }

func (c *captureRuns) StartRun(_ TriggerRecord, b ExecutorBinding) {
	c.targets = append(c.targets, b.Target)
}

func TestMultiTargetRoutingBothRowsFire(t *testing.T) {
	b := eventbus.NewBus(nil)
	runs := &captureRuns{}
	h := NewTriggerHub(nil)
	h.BindRuns(runs)
	h.WireExecutor(ExecWorkflow)
	defer h.AttachDispatch(b, []scheme.DispatchRule{
		{On: "GhIssueEvent", For: "owner:stand-user-system", Dispatch: "workflows/sybran-stand-user-install"},
		{On: "GhIssueEvent", For: "any", Dispatch: "workflows/gh-issue-trigger"},
	})()

	pub(t, b, "GhIssueEvent", "Workflow/systems/stand-user-system/install")
	waitReceived(t, h, 1)
	if len(runs.targets) != 2 {
		t.Fatalf("owner 分流行+any 兜底行应各自路由（多目标），got targets=%v", runs.targets)
	}
	if runs.targets[0] != "sybran-stand-user-install" || runs.targets[1] != "gh-issue-trigger" {
		t.Fatalf("表序执行序不符：%v", runs.targets)
	}
}

func TestMultiTargetDedupesSameWorkflow(t *testing.T) {
	b := eventbus.NewBus(nil)
	runs := &captureRuns{}
	h := NewTriggerHub(nil)
	h.BindRuns(runs)
	h.WireExecutor(ExecWorkflow)
	// 显式表 + 隐式行同目标（gh-issue-trigger 自身声明 GhIssueEvent 子订阅的典型形态）：
	rules := []scheme.DispatchRule{
		{On: "GhIssueEvent", For: "any", Dispatch: "workflows/gh-issue-trigger"},
	}
	rules = append(rules, ImplicitDispatchRules([]WorkflowDoc{
		{Scope: "global", Name: "gh-issue-trigger", Raw: []byte(
			"metadata:\n  name: gh-issue-trigger\nspec:\n  triggers:\n    events:\n      types: [GhIssueEvent]\n")},
	})...)
	defer h.AttachDispatch(b, rules)()

	pub(t, b, "GhIssueEvent", "Workflow/global/gh-issue-trigger")
	waitReceived(t, h, 1)
	if len(runs.targets) != 1 {
		t.Fatalf("同事件同目标应去重一次（显式行占位），got=%v", runs.targets)
	}
	if runs.targets[0] != "gh-issue-trigger" {
		t.Fatalf("目标不符：%v", runs.targets)
	}
}

func TestImplicitDispatchRulesShape(t *testing.T) {
	rules := ImplicitDispatchRules([]WorkflowDoc{
		{Name: "a", Raw: []byte("spec:\n  triggers:\n    events:\n      types: [GhIssueEvent, DocApplied, GhIssueEvent]\n")},
		{Name: "b", Raw: []byte("metadata:\n  name: b\n")}, // 无 triggers 声明=零行
	})
	if len(rules) != 2 {
		t.Fatalf("隐式行数=2（去重+无声明零行），got=%v", rules)
	}
	if rules[0].On != "GhIssueEvent" || rules[0].For != "any" || rules[0].Dispatch != "workflows/a" {
		t.Fatalf("隐式行词形不符：%+v", rules[0])
	}
	if rules[1].Dispatch != "workflows/a" {
		t.Fatalf("第二条隐式行不符：%+v", rules[1])
	}
}

func TestResolveAllReturnsEveryMatch(t *testing.T) {
	b := eventbus.NewBus(nil)
	h := NewTriggerHub(nil)
	defer h.AttachDispatch(b, []scheme.DispatchRule{
		{On: "GhIssueEvent", For: "owner:stand-user-system", Dispatch: "workflows/stand"},
		{On: "Other", For: "any", Dispatch: "workflows/other"},
		{On: "GhIssueEvent", For: "any", Dispatch: "workflows/main"},
	})()

	pub(t, b, "GhIssueEvent", "Workflow/systems/stand-user-system/install")
	waitReceived(t, h, 1)
	all := h.ResolveAll("GhIssueEvent", "Workflow/systems/stand-user-system/install")
	if len(all) != 2 || all[0].Route != "workflows/stand" || all[1].Route != "workflows/main" {
		t.Fatalf("ResolveAll 应返回全命中行（表序保留），got=%+v", all)
	}
	one := h.Resolve("GhIssueEvent", "Workflow/systems/stand-user-system/install")
	if one.Route != "workflows/stand" {
		t.Fatalf("Resolve 单行投影语义不变（表序首行），got=%+v", one)
	}
}
