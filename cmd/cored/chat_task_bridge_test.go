package main

import (
	"context"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionchat"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func TestChatTaskBridgeDispatchAndReceipt(t *testing.T) {
	sch := &scheme.Scheme{}
	bus := eventbus.NewBus(nil)
	ch, cancel := bus.Subscribe("")
	defer cancel()
	b := newChatTaskBridge(&eventpub.Publisher{Sch: sch, Bus: bus}, sch, t.Logf)
	b.runs = workflow.NewRunLog(&workflow.RunOptions{RingSize: 32})
	text := "提交任务 one\n保留全部验收条件 token=abcdef123456"
	if _, err := b.SubmitChatTask(context.Background(), "s", text); err == nil {
		t.Fatal("missing event registration accepted")
	}
	sch.Spec.EventTypes = []scheme.EventType{{Type: workflow.ChatTaskEvent, Source: sessionchat.ChatTaskSource, DefaultLevel: "info", Route: "workflows/default-task"}}
	if _, err := b.SubmitChatTask(context.Background(), "s", text); err == nil {
		t.Fatal("unbound event accepted")
	}
	sch.Spec.Dispatch = []scheme.DispatchRule{{On: workflow.ChatTaskEvent, For: "any", Dispatch: "workflows/default-task"}}
	if _, err := b.SubmitChatTask(context.Background(), "s", text); err == nil {
		t.Fatal("missing preflight accepted")
	}
	b.check = func(context.Context, string, string, string, string) (string, string, error) {
		return strings.Repeat("a", 64), "", nil
	}
	go func() {
		e, ok := <-ch
		if !ok {
			return
		}
		if e.Source != eventpub.SourceSystem || !strings.Contains(e.Note, "保留全部验收条件") || strings.Contains(e.Note, "abcdef123456") {
			t.Error("body omitted or sensitive value exposed")
		}
		b.runs.StartRunOutcome(workflow.TriggerRecord{EventID: e.ID, Type: e.Type, Source: e.Source, Involved: e.Involved, DedupKey: e.DedupKey, Route: "workflows/default-task", Note: e.Note}, workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: "default-task"})
	}()
	r, err := b.SubmitChatTask(context.Background(), "s", text)
	if err != nil || r.Run <= 0 || r.Workflow != "default-task" || r.EventID == "" {
		t.Fatalf("%+v %v", r, err)
	}
	second, err := b.SubmitChatTask(context.Background(), "s", text)
	if err != nil || r != second || b.runs.State().Started != 1 {
		t.Fatal("repeat task receipt changed")
	}
}

func TestPreflightNeverDispatchesOnFailureOrPreview(t *testing.T) {
	sch := &scheme.Scheme{}
	sch.Spec.EventTypes = []scheme.EventType{{Type: workflow.ChatTaskEvent, Source: sessionchat.ChatTaskSource, DefaultLevel: "info", Route: "workflows/default-task"}}
	sch.Spec.Dispatch = []scheme.DispatchRule{{On: workflow.ChatTaskEvent, For: "any", Dispatch: "workflows/default-task"}}
	bus := eventbus.NewBus(nil)
	events, stop := bus.Subscribe("")
	defer stop()
	b := newChatTaskBridge(&eventpub.Publisher{Sch: sch, Bus: bus}, sch, t.Logf)
	b.runs = workflow.NewRunLog(&workflow.RunOptions{RingSize: 32})
	body := "提交任务 ServiceInstance/example/main\n需要验证"
	checks := 0
	b.check = func(ctx context.Context, wf, scope, sid, text string) (string, string, error) {
		checks++
		if scope != "example" || text != body || sid != "abc" || wf != "default-task" {
			t.Fatal(scope, text, sid, wf)
		}
		if checks == 1 {
			return "", "", context.Canceled
		}
		return strings.Repeat("a", 64), "checked", nil
	}
	a, err := b.CheckedChatTask(context.Background(), "abc", "example", body, false)
	if err != nil || !a.Blocked || a.Run != 0 {
		t.Fatal(a, err)
	}
	a, err = b.CheckedChatTask(context.Background(), "abc", "example", body, true)
	if err != nil || a.Blocked || a.Run != 0 || !a.DryRun || checks != 2 {
		t.Fatal(a, err)
	}
	select {
	case <-events:
		t.Fatal("unexpected event")
	default:
	}
	go func() {
		e, ok := <-events
		if !ok {
			return
		}
		if !strings.Contains(e.Note, " preflight="+strings.Repeat("a", 64)+"\n"+body) {
			t.Error("unbound preflight", e.Note)
		}
		b.runs.StartRunOutcome(workflow.TriggerRecord{EventID: e.ID, Type: e.Type, Source: e.Source, Involved: e.Involved, DedupKey: e.DedupKey, Route: "workflows/default-task", Note: e.Note}, workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: "default-task"})
	}()
	a, err = b.CheckedChatTask(context.Background(), "abc", "example", body, false)
	if err != nil || a.Run <= 0 || checks != 3 || a.Preflight != "checked" {
		t.Fatal(a, err)
	}
}

func TestInstanceDocs(t *testing.T) {
	for _, body := range []string{"spec: {}\nfields: {docs: {impl: a, verify: b}}", "spec: {docs: {impl: a, verify: b}}"} {
		refs, err := instanceDocs([]byte(body))
		if err != nil || refs["impl"] != "a" || refs["verify"] != "b" {
			t.Fatal(refs, err)
		}
	}
	if _, err := instanceDocs([]byte("spec: {docs: {impl: a}}\nfields: {docs: {impl: b}}")); err == nil {
		t.Fatal("ambiguous reference")
	}
}
