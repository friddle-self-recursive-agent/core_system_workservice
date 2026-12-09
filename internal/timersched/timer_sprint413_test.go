// timer_sprint413_test.go —— issue #413 第 7 项回归：冲刺模式拍间隔收窄。
//   - sprint 开启 ∧ 批父 workflow（gh-issue-trigger/batch-incubator*）→ 声明 interval 收窄到冲刺间隔；
//   - 非批父 workflow / 冲刺关断 / 声明已更短 → 声明 interval 原样（不破坏现有 30min 缺省）。
package timersched

import (
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

func sprintEntries(t *testing.T, lookup func() (time.Duration, bool), objs []*repository.Object) map[string]timerEntry {
	t.Helper()
	s := New(&fakeRepo{objs: objs}, &fakeRuns{}, func(string, ...any) {})
	if lookup != nil {
		s.SetSprintLookup(lookup)
	}
	s.Scan()
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]timerEntry{}
	for k, e := range s.entries {
		out[k] = *e
	}
	return out
}

func TestSprintNarrowsBatchParentTick(t *testing.T) {
	sprint := func() (time.Duration, bool) { return 5 * time.Minute, true }
	entries := sprintEntries(t, sprint, []*repository.Object{
		{Kind: "Workflow", Scope: "global", Name: "gh-issue-trigger", Content: wfDoc("{enabled: true, interval: 30m}")},
		{Kind: "Workflow", Scope: "global", Name: "batch-incubator-x", Content: wfDoc("{enabled: true, interval: 30m}")},
		{Kind: "Workflow", Scope: "global", Name: "other-wf", Content: wfDoc("{enabled: true, interval: 30m}")},
	})
	if e := entries["global/gh-issue-trigger"]; e.decl.Interval != 5*time.Minute {
		t.Fatalf("冲刺期 gh-issue-trigger 拍应收窄 5m，得 %s", e.decl.Interval)
	}
	if e := entries["global/batch-incubator-x"]; e.decl.Interval != 5*time.Minute {
		t.Fatalf("冲刺期批孵化 workflow 拍应收窄 5m，得 %s", e.decl.Interval)
	}
	if e := entries["global/other-wf"]; e.decl.Interval != 30*time.Minute {
		t.Fatalf("非批父 workflow 不收窄，得 %s", e.decl.Interval)
	}
}

func TestSprintOffOrLongerDeclZeroFlip(t *testing.T) {
	objs := []*repository.Object{
		{Kind: "Workflow", Scope: "global", Name: "gh-issue-trigger", Content: wfDoc("{enabled: true, interval: 30m}")},
	}
	// 冲刺关断=声明原样（不破坏现有 30min 缺省）。
	entries := sprintEntries(t, func() (time.Duration, bool) { return 5 * time.Minute, false }, objs)
	if e := entries["global/gh-issue-trigger"]; e.decl.Interval != 30*time.Minute {
		t.Fatalf("冲刺关断应保持声明 30m，得 %s", e.decl.Interval)
	}
	// 冲刺间隔比声明更长=只收窄不放大，声明原样。
	entries = sprintEntries(t, func() (time.Duration, bool) { return 45 * time.Minute, true }, objs)
	if e := entries["global/gh-issue-trigger"]; e.decl.Interval != 30*time.Minute {
		t.Fatalf("冲刺间隔不放大声明，得 %s", e.decl.Interval)
	}
	// 声明已更短（1m）→ 以声明为准。
	objs[0].Content = wfDoc("{enabled: true, interval: 1m}")
	entries = sprintEntries(t, func() (time.Duration, bool) { return 5 * time.Minute, true }, objs)
	if e := entries["global/gh-issue-trigger"]; e.decl.Interval != time.Minute {
		t.Fatalf("声明更短以声明为准，得 %s", e.decl.Interval)
	}
}
