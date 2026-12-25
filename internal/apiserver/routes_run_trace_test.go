package apiserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func TestRunTraceEndpointFullLinkageAndHistoryNote(t *testing.T) {
	rawSch, err := os.ReadFile(filepath.Join("..", "setup", "default_scheme.yaml"))
	if err != nil {
		t.Fatalf("读取 default_scheme.yaml: %v", err)
	}
	sch, err := scheme.Load(rawSch)
	if err != nil {
		t.Fatalf("载入 default_scheme.yaml: %v", err)
	}
	repo, err := repository.OpenSQLite(filepath.Join(t.TempDir(), "docs.db"), sch, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Close() })

	rtStore, err := runtimestore.Open("sqlite", filepath.Join(t.TempDir(), "rt.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rtStore.Close() })

	bus := eventbus.NewBus(nil)
	hub := workflow.NewTriggerHub(nil)
	runs := workflow.NewRunLog(&workflow.RunOptions{Store: rtStore})
	hub.BindRuns(runs)
	detach := hub.AttachDispatch(bus, sch.Spec.Dispatch)
	t.Cleanup(detach)

	perm := permission.NewLoadedSystem() // #455：admin 主体的注入判定走快照内置对象
	pub := &eventpub.Publisher{Sch: sch, Bus: bus, Perm: perm}

	// 启动一条 run 并灌入产物、人工介入、raw session 与 commit 关联。
	out := runs.StartRunOutcome(workflow.TriggerRecord{
		Seq: 1, EventID: "ev-seed-276", Type: "GhIssueEvent",
		Route:      "workflows/dev-delivery",
		Involved:   "Repository/global/core_system_workservice#276",
		ReceivedAt: time.Now(),
	}, workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: "workflows/dev-delivery"})
	runID := out.RunID
	runs.RecordArtifact(runID, workflow.NodeArtifact{
		Node: "batch-judge", Phase: "Analyzing", Kind: "WorkflowPlan",
		Name: "plan-run1", Role: "defer", Summary: "defer 判定写入",
	})
	runs.RecordArtifact(runID, workflow.NodeArtifact{
		Node: "batch-judge", Phase: "Analyzing", Kind: "NodeResult", Role: "VerifyReport", Name: "batch-judge:VerifyReport",
	})
	runs.RecordCommits(runID, []workflow.RunCommitRef{{
		SHA: "1234567890abcdef", Repo: "core_system_workservice",
		Branch: "agent/issue-276", Message: "fix: run 全留痕 #276",
	}})
	runs.Advance() // Analyzing → AwaitingApproval
	runs.ResumeSignal(workflow.TriggerRecord{
		Type: "ApprovalGranted", TargetRun: runID, EventID: "ev-appr-1",
		Actor: "console-operator", Note: "同意执行 #276",
	})
	// 写一份 SessionLog 到 docs DB。
	sessYAML := "apiVersion: core/v1\nkind: SessionLog\nmetadata:\n  name: session-raw-run1-developer-system\n  scope: global\nspec:\n  run: 1\n  node: developer-system\n  phase: Executing\n  sessionId: fixture-session\n  format: raw\n  raw: |\n    line1\n    line2\n"
	if _, _, err := repo.Write(context.Background(), &repository.Object{
		Kind: "SessionLog", Scope: "global", Name: "session-raw-run1-developer-system",
		Content: []byte(sessYAML),
	}, "workflow-engine", "test"); err != nil {
		t.Fatal(err)
	}

	srv := New(sch, repo, nil, nil, hub, runs, nil, nil, pub, WithRunRecordStore(rtStore))
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)

	// 1. 提交人工 escalation 答复（POST /v1/workflows/runs/1/interventions）。
	postBody, _ := json.Marshal(map[string]any{
		"kind":    "escalation-answer",
		"content": "按方案 A 继续，保留全量留痕",
		"subject": map[string]any{"user": "friddle", "roles": []string{"global/admin"}},
	})
	resp, err := http.Post(ts.URL+"/v1/workflows/runs/1/interventions", "application/json", bytes.NewReader(postBody))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST interventions 状态=%d，期望 200", resp.StatusCode)
	}

	// 2. GET /v1/workflows/runs/1/trace 验证全链路。
	traceResp, err := http.Get(ts.URL + "/v1/workflows/runs/1/trace")
	if err != nil {
		t.Fatal(err)
	}
	defer traceResp.Body.Close()
	if traceResp.StatusCode != http.StatusOK {
		t.Fatalf("GET trace 状态=%d，期望 200", traceResp.StatusCode)
	}
	var body map[string]any
	if err := json.NewDecoder(traceResp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	styles, _ := body["outputPresentations"].(map[string]any)
	if styles["VerifyReport"] != "report" {
		t.Fatalf("missing Scheme presentation for a named output: %v", styles)
	}
	ivs, _ := body["interventions"].([]any)
	if len(ivs) < 2 {
		t.Fatalf("期望至少 2 条人工介入（审批+答复），得 %+v", ivs)
	}
	raws, _ := body["rawSessions"].([]any)
	if len(raws) != 1 {
		t.Fatalf("期望发现 1 条 SessionLog rawSessions，得 %+v", raws)
	}
	session, _ := raws[0].(map[string]any)
	if session["node"] != "developer-system" || session["sessionId"] != "fixture-session" {
		t.Fatalf("archived session linkage was lost: %+v", session)
	}
	rels, _ := body["relations"].(map[string]any)
	commits, _ := rels["commits"].([]any)
	issues, _ := rels["issues"].([]any)
	if len(commits) != 1 || len(issues) != 1 {
		t.Fatalf("关联图 commits/issues 缺失: %+v", rels)
	}
	policy, _ := body["cleanupPolicy"].(map[string]any)
	if policy["enabled"] != false || policy["workflow"] != "runtime-artifact-cleanup" {
		t.Fatalf("cleanupPolicy 必须默认关闭并指向 runtime-artifact-cleanup: %+v", policy)
	}
	runMap, _ := body["run"].(map[string]any)
	hist, _ := runMap["history"].([]any)
	sawNote := false
	for _, h := range hist {
		hm, _ := h.(map[string]any)
		if hm["note"] == "同意执行 #276" && hm["actor"] == "console-operator" {
			sawNote = true
		}
	}
	if !sawNote {
		t.Fatalf("historyRowsPayload 必须投影 note 与 actor: %+v", hist)
	}

	// Cleanup is a runtime policy. Only advertise the optional workflow if the catalog ships it.
	wfResp, err := http.Get(ts.URL + "/v1/workflows")
	if err != nil {
		t.Fatal(err)
	}
	defer wfResp.Body.Close()
	var wfBody struct {
		Workflows []struct {
			Name      string `json:"name"`
			Effective *struct {
				Enabled *bool `json:"enabled"`
			} `json:"effective"`
		} `json:"workflows"`
	}
	if err := json.NewDecoder(wfResp.Body).Decode(&wfBody); err != nil {
		t.Fatal(err)
	}
	foundCleanup := false
	for _, w := range wfBody.Workflows {
		if w.Name == workflow.BuiltinWorkflowCleanup {
			foundCleanup = true
			if w.Effective == nil || w.Effective.Enabled == nil || *w.Effective.Enabled {
				t.Fatalf("runtime-artifact-cleanup 默认必须为 enabled=false: %+v", w.Effective)
			}
		}
	}
	expectedCleanup := !sch.FactoryWorkflowCatalog() || slices.Contains(sch.BuiltinWorkflows(), workflow.BuiltinWorkflowCleanup)
	if foundCleanup != expectedCleanup {
		t.Fatalf("cleanup definition present=%t, catalog requires=%t", foundCleanup, expectedCleanup)
	}
	if len(wfBody.Workflows) == 0 {
		t.Fatal("missing factory workflow catalog")
	}
}

func TestRunTraceEventsRetainTriggerAndPageByRun(t *testing.T) {
	log, err := opslog.OpenSQLite(filepath.Join(t.TempDir(), "events.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = log.Close() })
	at := time.Now().UTC()
	seed := func(e opslog.EventLog) {
		t.Helper()
		if err := log.AppendEvent(e); err != nil {
			t.Fatal(err)
		}
	}
	seed(opslog.EventLog{Ts: at, EventID: "trigger", Type: "SystemChannel"})
	seed(opslog.EventLog{Ts: at.Add(time.Second), EventID: "different-run", Run: 99, Type: "SystemChannel"})
	for i := range opslog.MaxEventLimit + 1 {
		seed(opslog.EventLog{Ts: at.Add(time.Duration(i+2) * time.Second), EventID: fmt.Sprintf("signal-%d", i),
			Run: 42, Type: workflow.SignalAgentCLIDone, DedupKey: fmt.Sprintf("agent-cli:42:execute:%d", i)})
	}
	rec := workflow.RunRecord{Run: 42, EventID: "trigger"}
	rows, next := runTraceEvents(&scheme.Scheme{}, log, rec, time.Time{})
	if len(rows) != opslog.MaxEventLimit+1 || rows[0]["eventId"] != "trigger" || rows[1]["node"] != "execute" {
		t.Fatalf("unexpected first-page linkage: rows=%d", len(rows))
	}
	until, err := time.Parse(time.RFC3339Nano, next)
	if err != nil {
		t.Fatal(err)
	}
	rows, next = runTraceEvents(&scheme.Scheme{}, log, rec, until)
	if len(rows) != 2 || rows[1]["eventId"] != "signal-0" || next != "" {
		t.Fatalf("unexpected final page: rows=%v next=%q", rows, next)
	}
}
