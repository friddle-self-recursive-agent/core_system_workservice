package lifecycle

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func testBootstrap(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	stages := Map{}
	for _, key := range []string{"bootstrap", "development", "deployment", "verification"} {
		kind := "AgentWorkScheme"
		if key == "bootstrap" {
			kind = "WorkScheme"
		}
		stages[key] = Map{"work": Map{"type": "agentwork", "refDocs": []string{"DesignDoc/demo/rules.md", "DesignDoc/demo/environment.md"}},
			"workflow": Map{"enabled": true, "phases": []Map{{"unit": "agent", "agentRef": "Agent/global/worker", "agentWorkRef": kind + "/app/" + key}}}}
	}
	data, _ := json.Marshal(Map{"systemScope": "demo", "domain": "app.dev.test", "repository": "web", "directories": []string{"app/"}, "namespace": "demo-dev", "environmentRef": "DesignDoc/demo/environment.md", "stages": stages})
	if err := os.WriteFile(filepath.Join(dir, "app.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	return dir
}
func TestBootstrapLifecycle(t *testing.T) {
	ctx, r, read := fixture(t)
	put(t, ctx, r, Body("ServiceDesc", "demo", "demo", Map{"goalRef": "demo/docs/goal.md", "descRef": "demo/docs/desc.md"}, nil, 0), Body("ServiceDesc", "app", "app", Map{"initialState": "design", "schemeRef": "default", "parent": "demo"}, nil, 0),
		Body("SystemScheme", "app", "default", Map{"approval": Map{"mode": "human", "authLevel": 3}, "source": Map{"proposedRepository": "web", "proposedDirectories": []string{"app/"}},
			"workflows": Map{"development": "Workflow/app/existing"}}, nil, 0), Body("Workflow", "app", "existing", Map{"enabled": true}, nil, 0))
	put(t, ctx, r, Body("Workflow", "demo", "shared", Map{"enabled": true}, nil, 0))
	dir := testBootstrap(t)
	q := Request{Operation: "state", System: "app", State: "syncing"}
	plan := func(g *Graph) Plan {
		p, e := g.Plan(ctx, q, nil)
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	g := read()
	if p := plan(g); p.Phase != "Blocked" {
		t.Fatal(p)
	}
	if err := g.LoadBootstrap(dir, "app"); err != nil {
		t.Fatal(err)
	}
	for k, v := range g.bootstrap.Stages {
		v.Work, v.Workflow = nil, nil
		v.WorkflowRef, v.WorkflowRevision = "Workflow/demo/shared", 1
		g.bootstrap.Stages[k] = v
	}
	p := plan(g)
	if p.Phase != "Planned" || len(p.Objects()) != 1 || len(p.Stages) != 5 || p.Stages[1].Kind != "bootstrap" || p.Stages[2].Workflow != "Workflow/app/existing" || p.Loop.Mode != "human" || p.Loop.Level != 3 {
		t.Fatal(p)
	}
	if p.Digest != plan(g).Digest || len(plan(read()).Objects()) > 0 || read().Object("Workflow/app/app-bootstrap") != nil {
		t.Fatal("preview mutated state")
	}
	g.bootstrap.Domain = "other.dev.test"
	if p.Digest == plan(g).Digest {
		t.Fatal("changed profile still approved")
	}
	g.bootstrap.Repository = "other"
	if plan(g).Phase != "Blocked" {
		t.Fatal("foreign repository")
	}
	g.bootstrap.Repository = "web"
	g.bootstrap.SystemScope = "other"
	if plan(g).Phase != "Blocked" {
		t.Fatal("foreign group")
	}
	g.bootstrap.SystemScope = "demo"
	g.bootstrap.Directories = []string{"elsewhere/"}
	if plan(g).Phase != "Blocked" {
		t.Fatal("unexpected paths")
	}
	g.bootstrap.Directories = []string{"app/"}
	if g.AcceptsWorkflow("foreign", g.Index["Workflow/demo/shared"]) {
		t.Fatal("group mismatch")
	}
	g.specs["Workflow/demo/shared"]["enabled"] = false
	if plan(g).Phase != "Blocked" {
		t.Fatal("disabled workflow admitted")
	}
	put(t, ctx, r, p.Objects()[0])
	again := plan(read())
	if again.Phase != "Planned" || len(again.Objects()) != 0 || len(again.Stages) != 5 || again.Stages[1].WorkflowRevision != 1 {
		t.Fatal(again)
	}
}

func TestBootstrapBindReviewedWorkflowWithoutCloning(t *testing.T) {
	ctx, r, read := fixture(t)
	put(t, ctx, r, Body("ServiceDesc", "demo", "demo", Map{"goalRef": "demo/docs/goal.md", "descRef": "demo/docs/desc.md"}, nil, 0), Body("ServiceDesc", "app", "app", Map{"initialState": "design", "schemeRef": "default", "parent": "demo"}, nil, 0),
		Body("SystemScheme", "app", "default", Map{"approval": Map{"mode": "human", "authLevel": 3}, "source": Map{"proposedRepository": "web", "proposedDirectories": []string{"app/"}}}, nil, 0),
		Body("Workflow", "global", "shared", Map{"enabled": true}, nil, 0))
	g := read()
	g.objects[WorkflowRunPolicyRef] = Body("RuleScheme", "global", WorkflowRunPolicy, Map{"sharedWorkflowsOnly": true}, nil, 1)
	if err := g.LoadBootstrap(testBootstrap(t), "app"); err != nil {
		t.Fatal(err)
	}
	plan := func() Plan {
		p, e := g.Plan(ctx, Request{Operation: "state", System: "app", State: "syncing"}, nil)
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	if p := plan(); p.Phase != "Blocked" || len(p.Objects()) != 0 {
		t.Fatal("unexpected creation", p)
	}
	for k, v := range g.bootstrap.Stages {
		v.Work, v.Workflow = nil, nil
		v.WorkflowRef, v.WorkflowRevision = "Workflow/global/shared", 1
		g.bootstrap.Stages[k] = v
	}
	p := plan()
	if p.Phase != "Planned" || len(p.Objects()) != 1 || p.Objects()[0].Kind != "SystemScheme" || len(p.Stages) != 5 {
		t.Fatal(p)
	}
	for _, stage := range p.Stages[1:] {
		if stage.Workflow != "Workflow/global/shared" || stage.WorkflowRevision != 1 {
			t.Fatal(stage)
		}
	}
	pair := g.bootstrap.Stages["development"]
	pair.WorkflowRevision = 2
	g.bootstrap.Stages["development"] = pair
	if p := plan(); p.Phase != "Blocked" || len(p.Objects()) != 0 {
		t.Fatal("stale revision accepted")
	}
}

func TestBootstrapSystemTemplatesByDefault(t *testing.T) {
	ctx, r, read := fixture(t)
	put(t, ctx, r, Body("ServiceDesc", "demo", "demo", Map{"goalRef": "demo/docs/goal.md", "descRef": "demo/docs/desc.md"}, nil, 0), Body("ServiceDesc", "app", "app", Map{"initialState": "design", "schemeRef": "default", "parent": "demo"}, nil, 0),
		Body("SystemScheme", "app", "default", Map{"approval": Map{"mode": "human", "authLevel": 3}, "source": Map{"proposedRepository": "web", "proposedDirectories": []string{"app/"}},
			"workflows": Map{"development": "Workflow/app/existing"}}, nil, 0), Body("Workflow", "app", "existing", Map{"enabled": true}, nil, 0))
	dir := testBootstrap(t)
	q := Request{Operation: "state", System: "app", State: "syncing"}
	plan := func(g *Graph) Plan {
		p, e := g.Plan(ctx, q, nil)
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	g := read()
	if p := plan(g); p.Phase != "Blocked" {
		t.Fatal(p)
	}
	if err := g.LoadBootstrap(dir, "app"); err != nil {
		t.Fatal(err)
	}
	p := plan(g)
	if p.Phase != "Planned" || len(p.Objects()) != 7 || len(p.Stages) != 5 || p.Stages[1].Kind != "bootstrap" || p.Stages[2].Workflow != "Workflow/app/existing" || p.Loop.Mode != "human" || p.Loop.Level != 3 {
		t.Fatal(p)
	}
	if p.Digest != plan(g).Digest || len(plan(read()).Objects()) > 0 || read().Object("Workflow/app/app-bootstrap") != nil {
		t.Fatal("preview mutated state")
	}
	g.bootstrap.Domain = "other.dev.test"
	if p.Digest == plan(g).Digest {
		t.Fatal("changed profile still approved")
	}
	g.bootstrap.Repository = "other"
	if plan(g).Phase != "Blocked" {
		t.Fatal("foreign repository")
	}
	g.bootstrap.Repository = "web"
	g.bootstrap.SystemScope = "other"
	if plan(g).Phase != "Blocked" {
		t.Fatal("foreign group")
	}
	g.bootstrap.SystemScope = "demo"
	g.bootstrap.Directories = []string{"elsewhere/"}
	if plan(g).Phase != "Blocked" {
		t.Fatal("unexpected paths")
	}
	g.bootstrap.Directories = []string{"app/"}
	// A partial previous apply may be resumed. A different definition must survive.
	g.objects["Workflow/app/app-bootstrap"] = p.Objects()[1]
	if len(plan(g).Objects()) != 6 {
		t.Fatal("no idempotent recovery")
	}
	g.objects["Workflow/app/app-bootstrap"] = Body("Workflow", "app", "app-bootstrap", Map{"enabled": false}, nil, 1)
	if plan(g).Phase != "Blocked" {
		t.Fatal("disabled workflow replaced")
	}
	for _, o := range p.Objects() {
		if o.Kind != "WorkScheme" && o.Kind != "AgentWorkScheme" {
			put(t, ctx, r, o)
		}
	}
	again := plan(read())
	if again.Phase != "Planned" || len(again.Objects()) != 0 || len(again.Stages) != 5 || again.Stages[1].WorkflowRevision != 1 {
		t.Fatal(again)
	}
}
