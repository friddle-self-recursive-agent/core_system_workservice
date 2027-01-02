package main

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionpolicy"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

type workFixture map[string]string

func (f workFixture) Get(ctx context.Context, k, s, n string) (*repository.Object, error) {
	spec, ok := f[k+"/"+s+"/"+n]
	if !ok {
		return nil, repository.ErrNotFound
	}
	return &repository.Object{Kind: k, Scope: s, Name: n, ResourceVersion: 1, Content: []byte(fmt.Sprintf("kind: %s\nmetadata: {scope: %s, name: %s}\nspec: %s\n", k, s, n, spec))}, nil
}
func TestAgentWorkRuntimeSwap(t *testing.T) {
	ctx := context.Background()
	f := workFixture{"Interface/global/context": "{ops: [{op: lookup}]}", "ConnectorOps/global/tools": "{mode: cli, ops: [verify, deny]}", "RuleScheme/cored/safe": "{requiredInputs: [trigger], requiredOutputs: [result], deniedTools: [deny]}"}
	var work, partition string
	for _, runtime := range []string{"codex", "dsh"} {
		f["Agent/global/"+runtime] = "{runtime: " + runtime + ", defaultProvider: Provider/global/" + runtime + ", startup: {imports: [Interface/global/context, ConnectorOps/global/tools]}}"
		f["Provider/global/"+runtime] = "{connector: ConnectorOps/global/" + runtime + "}"
		f["ConnectorOps/global/"+runtime] = "{mode: cli, ops: [" + runtime + "-exec]}"
		raw := []byte("kind: Workflow\nmetadata: {scope: cored, name: qa}\nspec:\n  imports: [MemoryScheme/global/full]\n  phases:\n  - {phase: Review, name: judge, unit: agent, agentRef: Agent/global/" + runtime + ", agentWorkRef: WorkScheme/global/default, imports: [RuleScheme/cored/safe], contextPassing: {fields: [trigger]}}\n")
		if err := workflow.ValidateDecl(raw, nil); err != nil {
			t.Fatal(err)
		}
		v := bindWorkflow(ctx, f, workflow.DocsSpecs{Lookup: func(string) ([]byte, bool) { return raw, true }}.ResolveSpec("qa"))
		if v.BindingError != "" || len(v.Nodes) != 1 {
			t.Fatalf("%+v", v)
		}
		n := v.Nodes[0]
		e, err := resolveWorker(ctx, f, "cored", &n)
		if err != nil || len(n.Startup) != 2 || n.Op != runtime+"-exec" || len(n.RefRules) != 1 || len(n.Startup[1].Ops) != 1 || len(e.Rules.RequiredInputs) != 1 {
			t.Fatal(n, err)
		}
		if _, _, err := (&connectorAgentRuntime{}).workerContext(ctx, workflow.RunRecord{}, n, e, nil); err == nil {
			t.Fatal("missing input")
		}
		key := e.Partition("cored", n.AgentWorkRef, "Repository/cored/demo")
		if work != "" && (work != n.Prompt || key != partition) {
			t.Fatal("work changed")
		}
		partition, work = key, n.Prompt
		n.SchemeVersions[n.AgentRef] = 10
		if _, err := resolveWorker(ctx, f, "cored", &n); err == nil || !strings.Contains(err.Error(), "版本") {
			t.Fatal("stale binding accepted", err)
		}
	}
}

type workerMemoryStore struct {
	repository.Repository
	repository.SessionConfigStore
	rows []repository.SessionWriteback
}

func (s *workerMemoryStore) AppendSessionWriteback(_ context.Context, wb repository.SessionWriteback) error {
	s.rows = append(s.rows, wb)
	return nil
}
func (s *workerMemoryStore) MemoryRows(context.Context, string, int) ([]repository.SessionWriteback, error) {
	return s.rows, nil
}
func (s *workerMemoryStore) Get(context.Context, string, string, string) (*repository.Object, error) {
	return nil, repository.ErrNotFound
}
func TestAgentWorkExperienceReuse(t *testing.T) {
	src := &workerMemoryStore{}
	r := &connectorAgentRuntime{repo: src}
	ctx := context.Background()
	e, err := sessionpolicy.Resolve(ctx, nil, "cored", "WorkScheme/global/default", nil)
	if err != nil {
		t.Fatal(err)
	}
	n := workflow.NodeView{AgentRef: "Agent/global/dsh", AgentWorkRef: e.Ref}
	run := workflow.RunRecord{WorkflowScope: "cored", Workflow: "first", Involved: "Repository/cored/sample"}
	key, _, err := r.workerContext(ctx, run, n, e, map[string]any{})
	if err != nil || key == "" {
		t.Fatal(err)
	}
	r.writeExperience(ctx, run, n, e, key, connectorAgentReceipt{SessionID: "demo"}, `{"verdict":"done","filesTouched":["test.go"],"lessons":["check the version"]}`, false)
	if len(src.rows) != 1 || len(src.rows[0].FilesTouched) != 1 {
		t.Fatal(src.rows)
	}
	run.Workflow = "second"
	n.AgentRef = "Agent/global/codex"
	in := map[string]any{}
	another, _, err := r.workerContext(ctx, run, n, e, in)
	if err != nil || another != key || strings.TrimSpace(in["work"].(map[string]any)["memory"].(string)) != "check the version" {
		t.Fatal(in, err)
	}
	e.Memory.Writeback = false
	r.writeExperience(ctx, run, n, e, key, connectorAgentReceipt{}, `{}`, false)
	if len(src.rows) != 1 {
		t.Fatal("writeback disabled")
	}
}

func TestAgentWorkProviderContext(t *testing.T) {
	ctx := context.Background()
	f := workFixture{
		"Agent/global/dsh":        "{runtime: dsh, defaultProvider: Provider/global/model}",
		"Provider/global/model":   "{connector: ConnectorOps/global/dsh}",
		"ConnectorOps/global/dsh": "{mode: cli, ops: [dsh-exec]}",
		"Provider/global/git":     "{auth: {secret: {source: secret:private}}}",
	}
	f["WorkScheme/sample/dev"] = `{type: agentwork, prompt: build, providerRefs: [Provider/global/git], stages: {s1: {action: assemble, label: a, outputs: [pack]}, s2: {action: execute, label: b, outputs: [result]}, s3: {action: record, label: c, outputs: [memo]}}}`
	n := workflow.NodeView{AgentRef: "Agent/global/dsh", AgentWorkRef: "WorkScheme/sample/dev"}
	e, err := resolveWorker(ctx, f, "sample", &n)
	if err != nil || n.SchemeVersions["Provider/global/git"] != 1 {
		t.Fatalf("provider binding: %v %v", err, n.SchemeVersions)
	}
	in := map[string]any{}
	_, _, err = (&connectorAgentRuntime{}).workerContext(ctx, workflow.RunRecord{WorkflowScope: "sample"}, n, e, in)
	if err != nil || strings.Contains(fmt.Sprint(in), "private") || in["work"].(map[string]any)["providers"].(map[string]int64)["Provider/global/git"] != 1 {
		t.Fatalf("provider injection: %v %v", err, in)
	}
	for _, bad := range []string{"Provider/other/git", "Provider/global/missing", "Provider/global/disabled", "Doc/global/git"} {
		f["Provider/global/disabled"] = "{enabled: false}"
		f["WorkScheme/sample/bad"] = strings.Replace(f["WorkScheme/sample/dev"], "Provider/global/git", bad, 1)
		n.AgentWorkRef = "WorkScheme/sample/bad"
		n.SchemeVersions = nil
		if _, err = resolveWorker(ctx, f, "sample", &n); err == nil {
			t.Fatalf("accepted %s", bad)
		}
	}
}

func TestWorkPreviewIsolation(t *testing.T) {
	ctx := context.Background()
	base := workFixture{"Agent/global/build": "{}"}
	w := &repository.Object{Kind: "WorkScheme", Scope: "app", Name: "build"}
	reader := workPreview{base, []*repository.Object{w, {Kind: "Agent", Scope: "global", Name: "build"}}}
	if got, e := reader.Get(ctx, "WorkScheme", "app", "build"); got != w || e != nil {
		t.Fatal(got, e)
	}
	if _, e := reader.Get(ctx, "WorkScheme", "other", "build"); e == nil {
		t.Fatal("cross scope")
	}
	if got, e := reader.Get(ctx, "Agent", "global", "build"); e != nil || got.ResourceVersion != 1 {
		t.Fatal("shadowed runtime")
	}
	if _, e := base.Get(ctx, "WorkScheme", "app", "build"); e == nil {
		t.Fatal("preview persisted")
	}
}

func TestPlanStagePreviewBindsWithoutStarting(t *testing.T) {
	const source = `apiVersion: core/v1
kind: Workflow
metadata: {name: pipeline, scope: team}
spec:
  enabled: true
  phases:
    - {name: start, phase: Idle, unit: gate}
    - {name: test, phase: Testing, unit: agent}
    - {name: review, phase: Checking, unit: agent}
  planStages:
    focused:
      stage: verification
      nodes: [start, test, review]
      transitions:
        - {from: Idle, on: advance, to: Testing}
        - {from: Testing, on: advance, to: Checking}
`
	if err := previewWorkflowBindings([]byte(source), nil, workFixture{}); err != nil {
		t.Fatal(err)
	}
	bad := strings.Replace(source, "to: Checking", "to: Unlisted", 1)
	if err := previewWorkflowBindings([]byte(bad), nil, workFixture{}); err == nil || !strings.Contains(err.Error(), "focused") {
		t.Fatalf("missing scoped error: %v", err)
	}
	docs := workflow.DocsSpecs{Lookup: func(string) ([]byte, bool) { return []byte(source), true }}
	if docs.ResolveSpec("pipeline").BindingError == "" {
		t.Fatal("unbound manual start allowed")
	}
}

func TestGraphitiLessonRequiresIndependentVerification(t *testing.T) {
	ctx := t.Context()
	e, err := sessionpolicy.Imports(ctx, nil, "team", []string{sessionpolicy.GraphitiMemory})
	if err != nil {
		t.Fatal(err)
	}
	src := &workerMemoryStore{}
	r := &connectorAgentRuntime{repo: src}
	key := e.Partition("team", "AgentWorkScheme/team/check", "Repository/team/example")
	run := workflow.RunRecord{Run: 12}
	n := workflow.NodeView{Name: "check"}
	reply := `{"verdict":"done","lessons":["check source versions"]}`
	result := connectorAgentReceipt{SessionID: "one", Decision: "advance"}
	r.writeExperience(ctx, run, n, e, key, result, reply, false)
	if len(src.rows) != 0 {
		t.Fatal("model verdict promoted")
	}
	result.Decision = "blocked"
	r.writeExperience(ctx, run, n, e, key, result, reply, true)
	if len(src.rows) != 1 || len(src.rows[0].Lessons) != 0 {
		t.Fatal("blocked lessons promoted")
	}
	result.Decision = "advance"
	r.writeExperience(ctx, run, n, e, key, result, reply, true)
	if len(src.rows) != 2 || len(src.rows[1].Lessons) != 1 || src.rows[1].Resource != key {
		t.Fatal(src.rows)
	}
}
