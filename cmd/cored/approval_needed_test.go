package main

import (
	"fmt"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

const neededScheme = `
apiVersion: core/v1
kind: Scheme
metadata: {name: default, scope: builtin}
spec:
  version: core/v1
  kinds:
    - kind: Scheme
      builtin: true
      storage: core/scheme.yaml
      spec: {version: string}
  eventTypes:
    - {type: ApprovalNeeded, source: "permission|core", defaultLevel: warn, dedup: "approval:<obj>", route: notification/*}
`

// 闸锚挂起事件必带 Workflow 锚 + run 一等锚 + 对账 dedup（#492 involved 无 issue 号时
// 不能沿用 Repository 锚——那正是审批卡锚丢的根因）。
func TestApprovalNeededHookPublishesRunAnchor(t *testing.T) {
	sch, err := scheme.Load([]byte(neededScheme))
	if err != nil {
		t.Fatal(err)
	}
	bus := eventbus.NewBus(&eventbus.Options{DedupWindow: time.Millisecond})
	ch, cancel := bus.Subscribe("ApprovalNeeded")
	defer cancel()
	hook := approvalNeededHook(bus, sch, func(string, ...any) {})

	// involved 无 issue 号（#492 现场）与缺席两态都落到同一 Workflow/<scope>/<wf> 锚。
	for _, tc := range []struct {
		run      int64
		involved string
	}{
		{492, "Repository/global/core_system_workservice"},
		{493, ""},
	} {
		hook(workflow.RunRecord{Run: tc.run, Workflow: "gh-issue-trigger", Owner: "global", Involved: tc.involved})
		select {
		case ev := <-ch:
			if ev.Type != "ApprovalNeeded" || ev.Source != eventpub.SourceSystem {
				t.Fatalf("type/source=%q/%q, 要 ApprovalNeeded/system", ev.Type, ev.Source)
			}
			if ev.Run != tc.run {
				t.Fatalf("run=%d, 要 %d", ev.Run, tc.run)
			}
			if ev.DedupKey != fmt.Sprintf("approval-needed:%d", tc.run) {
				t.Fatalf("dedup=%q, 要 approval-needed:%d", ev.DedupKey, tc.run)
			}
			if ev.Involved != "Workflow/global/gh-issue-trigger" {
				t.Fatalf("involved=%q, 要 Workflow/global/gh-issue-trigger（绝不用 Repository 锚）", ev.Involved)
			}
		case <-time.After(time.Second):
			t.Fatal("未收到 ApprovalNeeded 事件")
		}
	}
}
