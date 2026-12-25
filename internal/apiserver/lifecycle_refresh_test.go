package apiserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	aq "github.com/friddle-self-recursive-agent/core_system_workservice/internal/agentquestions"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apply"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	lc "github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionchat"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

type recordingTerminator struct {
	w7refRuns
	terminated [][]int64
}

func (r *recordingTerminator) TerminateRuns(_ time.Time, runs []int64, _ string) workflow.TerminateReport {
	r.terminated = append(r.terminated, slices.Clone(runs))
	decisions := make([]workflow.TerminateDecision, 0, len(runs))
	for _, id := range runs {
		decisions = append(decisions, workflow.TerminateDecision{Run: id, Applied: true})
	}
	return workflow.TerminateReport{Requested: len(runs), Terminated: len(runs), Decisions: decisions}
}

func TestRefreshSupersedesPendingPlanAndReplans(t *testing.T) {
	sch, e := scheme.Load([]byte(`apiVersion: core/v1
kind: Scheme
metadata: {name: test, scope: builtin}
spec:
  version: core/v1
  kinds:
    - {kind: Scheme, builtin: true, storage: core/scheme.yaml}
    - {kind: ServiceDesc, builtin: true, storage: systems/<name>/system.yaml}
    - {kind: Task, storage: "global/tasks/<name>.yaml | systems/<s>/tasks/<name>.yaml"}
    - {kind: Workflow, storage: global/workflows/<name>.yaml}
    - {kind: Provider, storage: global/providers/<name>.yaml}
`))
	if e != nil {
		t.Fatal(e)
	}
	sch.EnableDocuments()
	sch.EnableLifecycle()
	repo, e := repository.OpenSQLite(t.TempDir()+"/test.db", sch, nil, "")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { repo.Close() })
	ctx := context.Background()
	put := func(objs ...*repository.Object) {
		t.Helper()
		for _, o := range objs {
			if _, _, err := repo.Write(ctx, o, "tests", ""); err != nil {
				t.Fatalf("%s %v", lc.ID(o), err)
			}
		}
	}
	workflows := lc.Map{"document": "Workflow/global/deploy", "development": "Workflow/global/deploy", "deployment": "Workflow/global/deploy", "verification": "Workflow/global/deploy"}
	put(
		lc.Body("Workflow", "global", "deploy", lc.Map{"enabled": true}, nil, 0),
		lc.Body("ServiceDesc", "alpha", "alpha", lc.Map{"initialState": "design", "schemeRef": "SystemScheme/alpha/default"}, nil, 0),
		lc.Body("SystemScheme", "alpha", "default", lc.Map{"workflows": workflows}, nil, 0),
		lc.Body("ServiceDesc", "beta", "beta", lc.Map{"initialState": "design", "schemeRef": "SystemScheme/beta/default"}, nil, 0),
		lc.Body("SystemScheme", "beta", "default", lc.Map{"workflows": workflows}, nil, 0),
	)
	plan := func(system, state, phase string, stages ...lc.Stage) lc.Plan {
		p := lc.Plan{Operation: "update", Target: "ServiceDesc/" + system + "/" + system, Event: schemelib.EventTypeSystemChannel, Phase: phase, Systems: []string{system},
			Loop: &lc.SystemLoop{System: system, Sequence: 2, From: "design", State: state, Mode: "auto", Level: 1}, Stages: stages}
		p.Digest = lc.Hash(p)
		p.Receipt = lc.ID(p.Record(system, 0))
		return p
	}
	oldAlpha := plan("alpha", "syncing", schemelib.ChangePhaseNeedsReview,
		lc.Stage{System: "alpha", Kind: schemelib.StageKindDocument, State: schemelib.StageStateSucceeded},
		lc.Stage{System: "alpha", Kind: schemelib.StageKindDeployment, Workflow: "Workflow/global/deploy", State: schemelib.StageStateAwaitingEvidence, Run: 77})
	oldBeta := plan("beta", "insync", schemelib.ChangePhaseCompleted,
		lc.Stage{System: "beta", Kind: schemelib.StageKindDocument, State: schemelib.StageStateSucceeded},
		lc.Stage{System: "beta", Kind: schemelib.StageKindDeployment, Workflow: "Workflow/global/deploy", State: schemelib.StageStateSucceeded, Run: 12})
	put(oldAlpha.Record("alpha", 0), oldBeta.Record("beta", 0))

	perm := permission.NewLoadedSystem()
	a := &apply.Engine{Sch: sch, Repo: repo, Perm: perm}
	runner := &fakeManualRun{out: workflow.StartOutcome{Accepted: true, RunID: 89}}
	bus := eventbus.NewBus(nil)
	store := aq.New(t.TempDir())
	terminator := &recordingTerminator{}
	d := &deps{sch: sch, objects: repo, applier: a, publisher: &eventpub.Publisher{Sch: sch, Bus: bus},
		o: &options{bus: bus, perm: perm, chat: &sessionchat.Service{}, manualRun: runner, agentQuestions: store}}
	d.runs = terminator
	mux := http.NewServeMux()
	registerLifecycle(d, mux)
	post := func(body any, code int) lc.Plan {
		t.Helper()
		b, _ := json.Marshal(body)
		req := withSubjectSource(httptest.NewRequest("POST", "/v1/system/lifecycle", strings.NewReader(string(b))), SubjectSourceSession)
		req.Header.Set(SubjectHeader, `{"user":"operator","roles":["global/admin"]}`)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != code {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
		var out lc.Plan
		if code == 200 {
			if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
				t.Fatal(err)
			}
			return out
		}
		var failure struct {
			Error string  `json:"error"`
			Plan  lc.Plan `json:"plan"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &failure)
		out = failure.Plan
		if failure.Error == "" {
			t.Fatal("missing error")
		}
		return out
	}
	recoveryCall := "system-recovery-" + oldAlpha.Digest[:24] + "-77"
	if e := store.Put(&aq.Record{CallID: recoveryCall, Source: aq.SourceLifecycle, Plan: oldAlpha.Receipt, Run: 77, Workflow: "alpha-deployment", Node: "publish", Attempt: "attempt",
		Questions: []aq.Question{{ID: "recovery", Question: "如何处理？", Options: []aq.QuestionOption{{Label: replan}, {Label: stopPlan}}}}}); e != nil {
		t.Fatal(e)
	}

	// A plain refresh never abandons a worker that may still be running.
	blocked := post(lc.Request{Operation: "refresh", System: "alpha"}, 200)
	if blocked.Phase != schemelib.ChangePhaseBlocked || !slices.ContainsFunc(blocked.Blockers, func(b string) bool { return strings.Contains(b, "运行 #77") }) {
		t.Fatalf("%+v", blocked)
	}
	post(lc.Request{Operation: "refresh", System: "alpha", Confirm: blocked.Digest}, 409)
	if len(terminator.terminated) != 0 || store.Get(recoveryCall).Settled() {
		t.Fatal("blocked confirmation had effects")
	}

	// With force the operator owns the decision: the old plan is retired,
	// the run is finalized and the pending question is closed.
	preview := post(lc.Request{Operation: "refresh", System: "alpha", Force: true}, 200)
	if preview.Phase != schemelib.ChangePhasePlanned || !slices.Equal(preview.Systems, []string{"alpha"}) || preview.Digest == "" {
		t.Fatalf("%+v", preview)
	}
	applied := post(lc.Request{Operation: "refresh", System: "alpha", Force: true, Confirm: preview.Digest}, 200)
	if applied.Phase != schemelib.ChangePhaseCompleted || applied.Receipt == "" {
		t.Fatalf("%+v", applied)
	}
	if !slices.ContainsFunc(applied.Changes, func(c string) bool { return strings.Contains(c, "放弃运行 #77") }) ||
		!slices.ContainsFunc(applied.Changes, func(c string) bool { return strings.Contains(c, "新计划 ChangePlan/alpha/") }) {
		t.Fatalf("%v", applied.Changes)
	}
	if len(terminator.terminated) != 1 || !slices.Equal(terminator.terminated[0], []int64{77}) {
		t.Fatalf("%v", terminator.terminated)
	}
	oldAlphaObj, e := repo.Get(ctx, "ChangePlan", "alpha", "change-"+oldAlpha.Digest[:24])
	if e != nil {
		t.Fatal(e)
	}
	retired, e := lc.ReadPlan(oldAlphaObj)
	if e != nil || retired.Phase != schemelib.ChangePhaseSuperseded || retired.Stages[1].State != schemelib.StageStateFailed ||
		!slices.ContainsFunc(retired.Warnings, func(w string) bool { return strings.Contains(w, "#77") }) {
		t.Fatalf("%+v %v", retired, e)
	}
	question := store.Get(recoveryCall)
	if !question.Settled() || question.AnsweredBy != "operator" || len(question.Answers) != 1 ||
		question.Answers[0].ID != "recovery" || len(question.Answers[0].Selected) != 0 || !strings.Contains(question.Answers[0].Custom, "取代") {
		t.Fatalf("%+v", question)
	}
	statuses, e := lc.Statuses(ctx, repo)
	if e != nil || statuses["alpha"].State != "syncing" || statuses["alpha"].Receipt == oldAlpha.Receipt || statuses["alpha"].Sequence != 3 {
		t.Fatalf("%+v %v", statuses["alpha"], e)
	}
	newObj, e := repo.Get(ctx, "ChangePlan", "alpha", strings.TrimPrefix(statuses["alpha"].Receipt, "ChangePlan/alpha/"))
	if e != nil {
		t.Fatal(e)
	}
	next, e := lc.ReadPlan(newObj)
	if e != nil || next.Loop == nil || next.Loop.State != "syncing" || next.Loop.From != "syncing" || next.Loop.Sequence != 3 ||
		next.Loop.Actor != "operator" || len(next.Stages) == 0 || next.Stages[0].State != schemelib.StageStateAwaitingApproval {
		t.Fatalf("%+v %v", next, e)
	}

	// An insync system needs no force. Its finished plan stays as history.
	betaPreview := post(lc.Request{Operation: "refresh", System: "beta"}, 200)
	post(lc.Request{Operation: "refresh", System: "beta", Confirm: betaPreview.Digest}, 200)
	statuses, e = lc.Statuses(ctx, repo)
	if e != nil || statuses["beta"].State != "syncing" || statuses["beta"].Sequence != 3 {
		t.Fatalf("%+v %v", statuses["beta"], e)
	}
	oldBetaObj, e := repo.Get(ctx, "ChangePlan", "beta", "change-"+oldBeta.Digest[:24])
	if e != nil {
		t.Fatal(e)
	}
	if kept, _ := lc.ReadPlan(oldBetaObj); kept.Phase != schemelib.ChangePhaseCompleted {
		t.Fatal("finished plan was rewritten")
	}

	// An out-of-sync system accepts a new plan as soon as its inputs change.
	put(
		lc.Body("ServiceDesc", "gamma", "gamma", lc.Map{"initialState": "design", "schemeRef": "SystemScheme/gamma/default"}, nil, 0),
		lc.Body("SystemScheme", "gamma", "default", lc.Map{"workflows": workflows}, nil, 0))
	oldGamma := plan("gamma", "outofsync", schemelib.ChangePhaseFailed,
		lc.Stage{System: "gamma", Kind: schemelib.StageKindDevelopment, Workflow: "Workflow/global/deploy", State: schemelib.StageStateFailed, Run: 13})
	put(oldGamma.Record("gamma", 0))
	if statuses, _ = lc.Statuses(ctx, repo); statuses["gamma"].State != "outofsync" {
		t.Fatalf("%+v", statuses["gamma"])
	}
	ev := eventbus.Event{Type: "SystemChannel", Source: "apply", Involved: "DesignDoc/shared/systems/gamma/docs/a.md", Revision: "v1", Action: "update", DedupKey: "apply:doc:gamma:v1"}
	if err := bus.Publish(&ev); err != nil {
		t.Fatal(err)
	}
	statuses, e = lc.Statuses(ctx, repo)
	if e != nil || statuses["gamma"].State != "syncing" || statuses["gamma"].Sequence != 3 || statuses["gamma"].Receipt == oldGamma.Receipt || ev.ChangePlan == "" {
		t.Fatalf("%+v %q %v", statuses["gamma"], ev.ChangePlan, e)
	}
	if kept, _ := lc.ReadPlan(mustGet(t, ctx, repo, "gamma", "change-"+oldGamma.Digest[:24])); kept.Phase != schemelib.ChangePhaseFailed {
		t.Fatal("failed plan was rewritten")
	}
}

func mustGet(t *testing.T, ctx context.Context, repo *repository.SQLiteRepo, scope, name string) *repository.Object {
	t.Helper()
	obj, err := repo.Get(ctx, "ChangePlan", scope, name)
	if err != nil {
		t.Fatal(err)
	}
	return obj
}

func TestLaunchFailureAutoReplan(t *testing.T) {
	stages := []lc.Stage{{System: "unit", Kind: schemelib.StageKindBootstrap, Workflow: "Workflow/unit/bootstrap", State: schemelib.StageStateRunning, Run: 9}}
	base := lc.Plan{Receipt: "ChangePlan/unit/a", Digest: strings.Repeat("b", 64), Loop: &lc.SystemLoop{System: "unit", Mode: "auto", State: "syncing"}, Stages: stages}
	exit := workflow.SystemExit{LaunchFailed: true, Reason: "启动器失败"}
	if d := judgeExit(base, 0, exit); d != replan {
		t.Fatal("confirmed launcher failure should replan", d)
	}
	with := func(change func(*lc.SystemLoop)) lc.Plan {
		p := base
		loop := *base.Loop
		change(&loop)
		p.Loop = &loop
		return p
	}
	for name, p := range map[string]lc.Plan{
		"reviewed session": with(func(l *lc.SystemLoop) { l.Mode = schemelib.DesignLoopModeHuman }),
		"budget exhausted": with(func(l *lc.SystemLoop) { l.LaunchRetries = 3 }),
	} {
		if d := judgeExit(p, 0, exit); d != "ask" {
			t.Fatalf("%s: %s", name, d)
		}
	}
	if d := judgeExit(base, 0, workflow.SystemExit{SessionReviewed: true}); d != "ask" {
		t.Fatal("session failures still need a person")
	}
	next := lc.Plan{Loop: &lc.SystemLoop{System: "unit", Mode: "auto", State: "syncing", Sequence: 4}}
	noteLaunchRetry(base, &next, exit.Reason)
	if next.Loop.LaunchRetries != 1 || next.Loop.RetryAt == "" || next.Loop.RetryDelay(time.Now()) <= 0 {
		t.Fatalf("%+v", next.Loop)
	}
	if next.Loop.RetryDelay(time.Now().Add(2*time.Hour)) != 0 {
		t.Fatal("expired backoff still waits")
	}
	second := noteRetryNext(next)
	if second.Loop.LaunchRetries != 2 || second.Loop.RetryDelay(time.Now()) <= next.Loop.RetryDelay(time.Now()) {
		t.Fatalf("%+v", second.Loop)
	}
}

func noteRetryNext(prev lc.Plan) lc.Plan {
	next := lc.Plan{Loop: &lc.SystemLoop{System: "unit", Mode: "auto", State: "syncing", Sequence: prev.Loop.Sequence + 1,
		LaunchRetries: prev.Loop.LaunchRetries}}
	noteLaunchRetry(prev, &next, "启动器失败")
	return next
}
