package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
	sch.Spec.EventTypes = []scheme.EventType{{Type: workflow.ChatTaskEvent, Source: sessionchat.ChatTaskSource, DefaultLevel: "info", Route: "workflows/install-task"}}
	if _, err := b.SubmitChatTask(context.Background(), "s", text); err == nil {
		t.Fatal("unbound event accepted")
	}
	sch.Spec.Dispatch = []scheme.DispatchRule{{On: workflow.ChatTaskEvent, For: "any", Dispatch: "workflows/install-task"}}
	if _, err := b.SubmitModeTask(context.Background(), "s", text, []string{"Workflow/global/install-task"}); err == nil {
		t.Fatal("chat must never enter installation")
	}
	select {
	case <-ch:
		t.Fatal("rejected task published an event")
	default:
	}
	note := chatTaskPayload(text)
	if !strings.Contains(note, "保留全部验收条件") || strings.Contains(note, "abcdef123456") {
		t.Fatal("body omitted or sensitive value exposed")
	}
}

func TestOrdinaryChatTaskRunsSimpleTask(t *testing.T) {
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
	if _, err := bridge.SubmitModeTask(ctx, "blocked", text, []string{"Workflow/global/install-task"}); err == nil {
		t.Fatal("mode cannot authorize a different workflow")
	}
	receipt, err := bridge.SubmitChatTask(ctx, "review", text)
	if err != nil || receipt.Run < 1 || receipt.EventID == "" || receipt.Workflow != "simple-task" {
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
	// Exercise the HTTP path, persisted chat mode, event dispatch and pinned run together.
	svc := sessionchat.New(t.TempDir(), nil, nil)
	svc.Schemes = true
	svc.Objects = db
	svc.AttachChatTaskPublisher(bridge)
	mux := http.NewServeMux()
	svc.Register(mux)
	post := func(path string, body any) map[string]any {
		t.Helper()
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/chat/sessions"+path, bytes.NewReader(raw)))
		var result map[string]any
		if w.Code/100 != 2 || json.Unmarshal(w.Body.Bytes(), &result) != nil {
			t.Fatalf("HTTP %d %s", w.Code, w.Body.String())
		}
		return result
	}
	sid := post("", map[string]string{})["sessionId"].(string)
	command := map[string]string{"text": "https://github.com/example/sample 帮我研究这个项目。为编辑器做方案分析\n仅输出参考报告"}
	submit := func() map[string]any { return post("/"+sid+"/messages?async=1", command) }
	got := submit()
	if got["channel"] != "task" || got["workflow"] != "simple-task" || got["eventId"] == nil || got["run"] == nil || got["run"] == float64(0) {
		t.Fatal(got)
	}
	if dup := submit(); dup["run"] != got["run"] || dup["eventId"] != got["eventId"] || bridge.runs.State().Started != 2 {
		t.Fatal("HTTP request duplicate", dup)
	}
	httpRun, ok := bridge.runs.RunOf(int64(got["run"].(float64)))
	intent, background, _ := strings.Cut(command["text"], "\n")
	if !ok || httpRun.EventID != got["eventId"] || httpRun.Phase != "Executing" || httpRun.RunRequest == nil ||
		httpRun.RunRequest.Intent != intent || httpRun.RunRequest.Context != background ||
		httpRun.RunRequest.WorkflowRef != sessionchat.SimpleTaskWorkflow || httpRun.RunRequest.WorkflowRevision != run.RunRequest.WorkflowRevision ||
		httpRun.RunRequest.PolicyRevision != run.RunRequest.PolicyRevision {
		t.Fatalf("HTTP run %d lost its request or binding", httpRun.Run)
	}
	t.Logf("HTTP task event=%v run=%v workflow=%v", got["eventId"], got["run"], got["workflow"])
	original := sch.Spec.Dispatch
	sch.Spec.Dispatch = append(append([]scheme.DispatchRule(nil), original...), scheme.DispatchRule{On: workflow.ChatTaskEvent, For: "any", Dispatch: "workflows/install-task"})
	if _, err := bridge.SubmitChatTask(ctx, "ambiguous", text); err == nil || bridge.runs.State().Started != 2 {
		t.Fatal("ambiguous dispatch accepted")
	}
	sch.Spec.Dispatch = original
	rule, err := db.Get(ctx, "RuleScheme", "global", sessionpolicy.WorkflowRunPolicy)
	if err != nil {
		t.Fatal(err)
	}
	rule.Content = bytes.Replace(rule.Content, []byte("enabled: true"), []byte("enabled: false"), 1)
	if _, _, err := db.Write(ctx, rule, "operator", "disable"); err != nil {
		t.Fatal(err)
	}
	if _, err := bridge.SubmitChatTask(ctx, "next", text); err == nil || bridge.runs.State().Started != 2 {
		t.Fatal("disabled policy was ignored")
	}
}
