package workflowcontract

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"gopkg.in/yaml.v3"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func file(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(".", p))
	check(t, err)
	return b
}

func catalog(t *testing.T) *Catalog {
	t.Helper()
	c, err := Load(".", DefaultRegistry())
	check(t, err)
	check(t, c.AddNodes(file(t, "examples/nodes.yaml")))
	return c
}

func graph(t *testing.T, which string) *Graph {
	t.Helper()
	g, err := catalog(t).Compile(file(t, "examples/"+which+".yaml"))
	check(t, err)
	return g
}

func start(t *testing.T, which string) *Run {
	t.Helper()
	r, err := graph(t, which).Start("demo-1")
	check(t, err)
	return r
}

func at(t *testing.T, r *Run, phase string) Command {
	t.Helper()
	got, status, cmd := r.State()
	t.Log(got, status, cmd.ID.Node, cmd.ID.Attempt)
	if got != phase {
		t.Fatalf("wanted %s, got %s", phase, got)
	}
	return cmd
}

func encode(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	check(t, err)
	return b
}

func art(typ string) Artifact { return Artifact{typ + "@1", "fixture/" + typ, "test-digest-" + typ} }
func done(port, typ string) map[string]any {
	return map[string]any{"Decision": "advance", "Outputs": map[string]Artifact{port: art(typ)}}
}

func agent(port, typ string) map[string]any {
	m := done(port, typ)
	m["Session"] = "synthetic-" + port
	m["Status"] = "completed"
	m["Verdict"] = "done"
	return m
}

func send(t *testing.T, r *Run, c Command, m map[string]any) Handoff {
	t.Helper()
	h, err := r.Complete(c.ID, encode(t, m))
	check(t, err)
	return h
}

func reject(t *testing.T, r *Run, c Command, m map[string]any) {
	t.Helper()
	before, _, cmd := r.State()
	if _, err := r.Complete(c.ID, encode(t, m)); err == nil {
		t.Fatal("invalid receipt accepted")
	}
	after, _, next := r.State()
	if before != after || cmd.ID != next.ID {
		t.Fatal("invalid receipt advanced run")
	}
}

func TestDocumentToScheme(t *testing.T) {
	c := catalog(t)
	legacy, err := Load(".", DefaultRegistry())
	check(t, err)
	check(t, legacy.AddNodes(bytes.ReplaceAll(file(t, "examples/nodes.yaml"), []byte("AgentWorkScheme/"), []byte("WorkScheme/"))))
	_, err = legacy.Compile(file(t, "examples/feedback.yaml"))
	check(t, err)
	t.Log("AgentWorkScheme and legacy WorkScheme references accepted")
	if len(c.types) != 8 || len(c.nodes) != 11 {
		t.Fatal("unexpected catalog size")
	}
	for _, which := range []string{"feedback", "delivery"} {
		g := graph(t, which)
		rows := map[string]bool{}
		for _, line := range strings.Split(string(file(t, g.designRef)), "\n") {
			cells := strings.Split(line, "|")
			if len(cells) == 6 && cells[1] != " 来源相位 " && !strings.Contains(cells[1], "---") {
				if rows[line] {
					t.Fatal("duplicate documented edge", line)
				}
				rows[line] = true
			}
		}
		for _, e := range g.edges {
			binding := "—"
			for k, v := range e.Bind {
				binding = k + " ← " + v
			}
			row := fmt.Sprintf("| %s | %s | %s | %s |", e.From, e.On, e.To, binding)
			if !rows[row] {
				t.Fatal("edge or mapping not documented:", row)
			}
			delete(rows, row)
		}
		if len(rows) != 0 {
			t.Fatal("document has extra edges", rows)
		}
		t.Logf("%s: %d phases, %d edges and input mappings matched", which, len(g.nodes), len(g.edges))
	}
}

func TestFeedback(t *testing.T) {
	r := start(t, "feedback")
	a := at(t, r, "Preparing")
	result := agent("workspace", "Workspace")
	h := send(t, r, a, result)
	if h.Producer != a.ID || h.Target != "Developing" || h.Bindings["base"].Port != "workspace" {
		t.Fatal(h)
	}
	raw, err := yaml.Marshal(map[string]any{"spec": h})
	check(t, err)
	check(t, scheme.ValidateDoc(catalog(t).types["Handoff"].schema, raw))
	t.Logf("%s", raw)
	delete(h.Bindings, "base")
	b := at(t, r, "Developing")
	if b.Inputs["base"].Artifact != art("Workspace") {
		t.Fatal(b)
	}
	delete(b.Inputs, "base")
	h = send(t, r, a, result)
	if len(h.Bindings) != 1 || len(at(t, r, "Developing").Inputs) != 1 {
		t.Fatal("mutated snapshot")
	}
	reject(t, r, a, agent("workspace", "Foreign"))
	send(t, r, b, agent("source", "SourceSnapshot"))
	send(t, r, a, result)
	phase, status, c := r.State()
	if phase != "Reporting" || status != "converged" || c.ID.Node != "" || len(r.history) != 3 {
		t.Fatal("terminal or duplicate error")
	}
}

func TestBadEvidenceAndRetry(t *testing.T) {
	r := start(t, "feedback")
	a := at(t, r, "Preparing")
	for k, v := range map[string]any{"Decision": "typo", "Verdict": "blocked", "Session": "", "Status": "failed", "Outputs": nil} {
		bad := agent("workspace", "Workspace")
		bad[k] = v
		reject(t, r, a, bad)
	}
	reject(t, r, a, agent("workspace", "WrongType"))
	other := a
	other.ID.Run = "another"
	reject(t, r, other, agent("workspace", "Workspace"))
	if r.Retry(a.ID, false, 2) == nil {
		t.Fatal("unsafe retry")
	}
	check(t, r.Retry(a.ID, true, 2))
	next := at(t, r, "Preparing")
	if next.ID.Attempt != 2 || r.Retry(next.ID, true, 2) == nil {
		t.Fatal("retry budget")
	}
	reject(t, r, a, agent("workspace", "Workspace"))
	send(t, r, next, map[string]any{"Session": "x", "Status": "completed", "Decision": "blocked", "Verdict": "blocked"})
	phase, status, _ := r.State()
	if status != "failed" || phase != "Failed" {
		t.Fatal("blocked should take failure edge")
	}
}

func approval(t *testing.T) (*Run, Command) {
	t.Helper()
	r := start(t, "delivery")
	a := at(t, r, "Preparing")
	v := done("workspace", "Workspace")
	reject(t, r, a, v)
	v["ExitCode"] = 0
	send(t, r, a, v)
	send(t, r, at(t, r, "Developing"), agent("source", "SourceSnapshot"))
	return r, at(t, r, "AwaitingApproval")
}

func TestDelivery(t *testing.T) {
	r, gate := approval(t)
	vote := map[string]any{"Decision": "ApprovalGranted", "Actor": "test-approver", "InputDigest": "old"}
	reject(t, r, gate, vote)
	vote["InputDigest"] = gate.ApprovalDigest()
	vote["Decision"] = "advance"
	reject(t, r, gate, vote)
	vote["Decision"] = "ApprovalGranted"
	send(t, r, gate, vote)
	p := at(t, r, "Publishing")
	if p.Inputs["source"].Artifact != art("SourceSnapshot") {
		t.Fatal("wrong approved source")
	}
	op := done("deployment", "Deployment")
	reject(t, r, p, op)
	op["Confirmed"] = true
	op["OperationID"] = "op1"
	send(t, r, p, op)
	svc := at(t, r, "Inspecting")
	m := done("report", "Inspection")
	m["Status"] = "completed"
	m["Ticket"] = gate.ID
	reject(t, r, svc, m)
	m["Ticket"] = svc.ID
	send(t, r, svc, m)
	wf := at(t, r, "Verifying")
	if wf.Inputs["inspection"].Artifact != art("Inspection") {
		t.Fatal("report lost")
	}
	join := map[string]any{"Expected": 2, "Succeeded": 1, "Outputs": map[string]Artifact{"results": art("CheckSet")}}
	reject(t, r, wf, join)
	join["Succeeded"] = 2
	send(t, r, wf, join)
	at(t, r, "Reporting")
	if r.status != "converged" || len(r.history) != 7 {
		t.Fatal("incomplete graph")
	}
}

func TestRejected(t *testing.T) {
	r, gate := approval(t)
	send(t, r, gate, map[string]any{"Decision": "ApprovalRejected", "Actor": "test-approver", "InputDigest": gate.ApprovalDigest()})
	at(t, r, "Failed")
}

func TestBadDefinitions(t *testing.T) {
	c := catalog(t)
	source := file(t, "examples/feedback.yaml")
	for _, p := range [][2]string{
		{"base: workspace", "base: source"},
		{"name: develop", "name: prepare"},
		{"phase: Developing", "phase: Preparing"},
		{"AgentNode/demo/develop", "AgentNode/demo/missing"},
		{"from: Developing, on: blocked", "from: Developing, on: advance"},
		{"from: Preparing, on: blocked", "from: Preparing, on: typo"},
		{"to: Reporting, bind: {source: source}", "to: Preparing"},
		{"docs/feedback-development.md", "docs/unknown.md"},
		{"to: Reporting, bind: {source: source}", "to: Reporting"},
	} {
		raw := bytes.Replace(source, []byte(p[0]), []byte(p[1]), 1)
		if _, err := c.Compile(raw); err == nil {
			t.Fatal("accepted", p)
		} else {
			t.Log(err)
		}
	}
	kinds := DefaultRegistry()
	if kinds.Register("agent/v1", AgentAdapter{}) == nil {
		t.Fatal("duplicate registration")
	}
	delete(kinds, "agent/v1")
	if _, err := Load(".", kinds); err == nil {
		t.Fatal("missing adapter")
	}
	for _, p := range [][2]string{{"dispatch: http", "dispatch: mail"}, {"agentWorkRef: AgentWorkScheme/demo/development", "prompt: typo"}} {
		bad, err := Load(".", DefaultRegistry())
		check(t, err)
		if bad.AddNodes(bytes.Replace(file(t, "examples/nodes.yaml"), []byte(p[0]), []byte(p[1]), 1)) == nil {
			t.Fatal("accepted", p)
		}
	}
}

func TestConcurrentDuplicate(t *testing.T) {
	r := start(t, "feedback")
	a := at(t, r, "Preparing")
	b := encode(t, agent("workspace", "Workspace"))
	var group sync.WaitGroup
	for i := 0; i < 32; i++ {
		group.Go(func() {
			h, err := r.Complete(a.ID, b)
			if err != nil || h.Target != "Developing" {
				t.Error("duplicate", err)
			}
		})
	}
	group.Wait()
	at(t, r, "Developing")
	if len(r.history) != 2 {
		t.Fatal("multiple advances")
	}
}

// Use an alternate executor protocol with the very same Workflow and AgentNode docs.
type alternateAgent struct{}

func (alternateAgent) Compile(s yaml.Node) (Action, error) {
	action, err := (AgentAdapter{}).Compile(s)
	if err != nil {
		return Action{}, err
	}
	action.Operation[0] = "other-runtime"
	action.Decode = func(cmd Command, raw json.RawMessage) (Result, error) {
		var envelope struct{ Completion json.RawMessage }
		if err := json.Unmarshal(raw, &envelope); err != nil {
			return Result{}, err
		}
		return decodeAgent(cmd, envelope.Completion)
	}
	return action, nil
}

func TestAdapterSwap(t *testing.T) {
	registry := DefaultRegistry()
	delete(registry, "agent/v1")
	check(t, registry.Register("agent/v1", alternateAgent{}))
	c, err := Load(".", registry)
	check(t, err)
	check(t, c.AddNodes(file(t, "examples/nodes.yaml")))
	g, err := c.Compile(file(t, "examples/feedback.yaml"))
	check(t, err)
	r, err := g.Start("swap")
	check(t, err)
	a := at(t, r, "Preparing")
	if a.Operation[0] != "other-runtime" {
		t.Fatal("adapter was not replaced")
	}
	send(t, r, a, map[string]any{"Completion": agent("workspace", "Workspace")})
	b := at(t, r, "Developing")
	if b.Inputs["base"].Artifact != art("Workspace") {
		t.Fatal("adapter changed public output")
	}
	send(t, r, b, map[string]any{"Completion": agent("source", "SourceSnapshot")})
	at(t, r, "Reporting")
}

func TestConsecutiveOps(t *testing.T) {
	c := catalog(t)
	// Local fixtures reproduce the exact same-unit boundary from the legacy probe.
	check(t, c.AddNodes([]byte(`
apiVersion: core/v1
kind: ConnectOpsNode
metadata: {scope: demo, name: prepare}
spec:
  connector: ConnectorOps/demo/builder
  dispatch: interface
  op: prepare
  outputs: {advance: {workspace: Workspace@1}, blocked: {}}
---
apiVersion: core/v1
kind: ConnectOpsNode
metadata: {scope: demo, name: develop}
spec:
  connector: ConnectorOps/demo/builder
  dispatch: interface
  op: develop
  inputs: {base: Workspace@1}
  outputs: {advance: {source: SourceSnapshot@1}, blocked: {}}
`)))
	g, err := c.Compile(bytes.ReplaceAll(file(t, "examples/feedback.yaml"), []byte("AgentNode/"), []byte("ConnectOpsNode/")))
	check(t, err)
	r, err := g.Start("ops")
	check(t, err)
	a := at(t, r, "Preparing")
	m := done("workspace", "Workspace")
	m["Confirmed"] = true
	m["OperationID"] = "op-a"
	m["Decision"] = "typo"
	reject(t, r, a, m)
	at(t, r, "Preparing")
	m["Decision"] = "advance"
	send(t, r, a, m)
	b := at(t, r, "Developing")
	send(t, r, a, m)
	if at(t, r, "Developing").ID != b.ID || len(r.history) != 2 {
		t.Fatal("duplicate A completed B")
	}
	m = done("source", "SourceSnapshot")
	m["Confirmed"] = true
	m["OperationID"] = "op-b"
	send(t, r, b, m)
	at(t, r, "Reporting")
}

func TestChildFailure(t *testing.T) {
	c := catalog(t)
	f := c.nodes["SubWorkflowNode/demo/verify"].action.Decode
	result, err := f(Command{}, []byte(`{"expected":2,"succeeded":1,"failed":1}`))
	check(t, err)
	if result.Decision != "children-failed" || result.Outputs != nil {
		t.Fatal("failed child incorrectly joined")
	}
}
