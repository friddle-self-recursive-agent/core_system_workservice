package main

import (
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

const auditScheme = `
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
    - {type: ApprovalGranted, source: human, defaultLevel: info, dedup: "approval:<obj>", route: dead-letter}
    - {type: ApprovalRejected, source: human, defaultLevel: warn, dedup: "approval:<obj>", route: dead-letter}
`

func TestApprovalVerdictHookLedgerAndSource(t *testing.T) {
	sch, err := scheme.Load([]byte(auditScheme))
	if err != nil {
		t.Fatalf("scheme 载入失败: %v", err)
	}
	bus := eventbus.NewBus(&eventbus.Options{DedupWindow: time.Millisecond})
	ch, cancel := bus.Subscribe("")
	defer cancel()
	store, err := opslog.OpenSQLite("")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	hook := approvalVerdictHook(bus, sch, store, func(string, ...any) {})
	run := workflow.RunRecord{Run: 30, Involved: "Repository/global/r#30",
		ApprovalPolicy: workflow.ApprovalPolicy{MaxRiskLevel: "low"}}
	hook(run, workflow.ApprovalVerdict{Granted: true, Risk: "low", DocName: "inneragent-approval-run30"})

	// ① agent 判决进 approval_log（可 --by agent 过滤；ReasonRef=判决文档锚）。
	rows, err := store.QueryApprovals(opslog.ApprovalQuery{By: opslog.ApprovalByAgent})
	if err != nil || len(rows) != 1 {
		t.Fatalf("by=agent 行=%d err=%v, 要 1", len(rows), err)
	}
	row := rows[0]
	if row.JudgedBy != AgentJudgeID || row.Decision != opslog.DecisionGranted || row.ReasonRef != "inneragent-approval-run30" {
		t.Fatalf("agent 账行字段不符: %+v", row)
	}

	// ② 审批事件 source=agent（不再全 human）。
	select {
	case ev := <-ch:
		if ev.Type != "ApprovalGranted" || ev.Source != eventpub.SourceAgent {
			t.Fatalf("事件 type/source=%q/%q, 要 ApprovalGranted/agent", ev.Type, ev.Source)
		}
	case <-time.After(time.Second):
		t.Fatal("未收到 ApprovalGranted 事件")
	}
}

func TestApprovalVerdictHookRejectEscalate(t *testing.T) {
	sch, err := scheme.Load([]byte(auditScheme))
	if err != nil {
		t.Fatal(err)
	}
	bus := eventbus.NewBus(&eventbus.Options{DedupWindow: time.Millisecond})
	ch, cancel := bus.Subscribe("")
	defer cancel()
	store, err := opslog.OpenSQLite("")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	hook := approvalVerdictHook(bus, sch, store, func(string, ...any) {})
	run := workflow.RunRecord{Run: 31, Involved: "Repository/global/r#31",
		ApprovalPolicy: workflow.ApprovalPolicy{MaxRiskLevel: "low"}}
	// 超险（high>low）与真驳回同口径：均不批准 → rejected 事件 + rejected 账行。
	hook(run, workflow.ApprovalVerdict{Granted: true, Risk: "high", DocName: "inneragent-approval-run31"})
	rows, err := store.QueryApprovals(opslog.ApprovalQuery{Decision: opslog.DecisionRejected})
	if err != nil || len(rows) != 1 {
		t.Fatalf("rejected 行=%d err=%v, 要 1", len(rows), err)
	}
	select {
	case ev := <-ch:
		if ev.Type != "ApprovalRejected" || ev.Source != eventpub.SourceAgent {
			t.Fatalf("事件 type/source=%q/%q, 要 ApprovalRejected/agent", ev.Type, ev.Source)
		}
	case <-time.After(time.Second):
		t.Fatal("未收到 ApprovalRejected 事件")
	}
}
