package main

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionchat"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionpolicy"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/setup"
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

func TestOrdinaryChatTaskRunsSimpleShot(t *testing.T) {
	ctx := t.Context()
	sch, err := scheme.Load(setup.DefaultScheme())
	if err != nil {
		t.Fatal(err)
	}
	sch.EnableDocuments()
	sessionpolicy.Register(sch)
	db, err := repository.OpenSQLite(filepath.Join(t.TempDir(), "docs.db"), sch, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	boot := &coredStartup{scheme: sch, stores: &coredStores{repo: db}}
	if err := boot.seedBuiltins(ctx); err != nil {
		t.Fatal(err)
	}
	bus := eventbus.NewBus(nil)
	bridge := newChatTaskBridge(&eventpub.Publisher{Sch: sch, Bus: bus}, sch, t.Logf)
	bridge.repo = db
	bridge.runs = workflow.NewRunLog(&workflow.RunOptions{
		Specs:       workflow.SpecFunc(func(string) workflow.SpecView { return workflow.SpecView{} }),
		ChatRequest: func(rec workflow.TriggerRecord) (*workflow.RunRequest, error) { return chatRequest(ctx, db, rec.Note) },
		ReviewedSpec: func(scope, name string) workflow.SpecView {
			obj, err := db.Get(ctx, "Workflow", scope, name)
			if err != nil {
				return workflow.SpecView{BindingError: err.Error()}
			}
			return boundWorkflowObject(ctx, db, obj)
		},
	})
	hub := workflow.NewTriggerHub(nil)
	hub.BindRuns(bridge.runs)
	hub.WireExecutor(workflow.ExecWorkflow)
	stop := hub.AttachDispatch(bus, sch.DispatchRules())
	defer stop()
	text := "执行任务 复核报告\n只读取 v5"
	if _, err := bridge.SubmitModeTask(ctx, "blocked", text, []string{sessionchat.LegacyTaskWorkflow}); err == nil {
		t.Fatal("mode cannot authorize a different workflow")
	}
	receipt, err := bridge.SubmitChatTask(ctx, "review", text)
	if err != nil || receipt.Run < 1 || receipt.EventID == "" || receipt.Workflow != "simple-shot" {
		t.Fatalf("receipt %+v, %v, triggers %+v", receipt, err, hub.State())
	}
	again, err := bridge.SubmitChatTask(ctx, "review", text)
	if err != nil || again != receipt || bridge.runs.State().Started != 1 {
		t.Fatal("repeat submission", again, err)
	}
	run := bridge.runs.State().Runs[0]
	if run.Phase != "Executing" || run.RunRequest == nil || run.RunRequest.Intent != "执行任务 复核报告" || run.RunRequest.Context != "只读取 v5" || run.RunRequest.PolicyRevision != 1 {
		t.Fatalf("phase %s, request %+v", run.Phase, run.RunRequest)
	}
	rule, err := db.Get(ctx, "RuleScheme", "global", sessionpolicy.WorkflowRunPolicy)
	if err != nil {
		t.Fatal(err)
	}
	rule.Content = bytes.Replace(rule.Content, []byte("enabled: true"), []byte("enabled: false"), 1)
	if _, _, err := db.Write(ctx, rule, "operator", "disable"); err != nil {
		t.Fatal(err)
	}
	if _, err := bridge.SubmitChatTask(ctx, "next", text); err == nil || bridge.runs.State().Started != 1 {
		t.Fatal("disabled policy was ignored")
	}
}
