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
	data, _ := json.Marshal(Map{"group": "demo", "domain": "app.dev.test", "repository": "web", "directories": []string{"app/"}, "namespace": "demo-dev", "environmentRef": "DesignDoc/demo/environment.md", "stages": stages})
	if err := os.WriteFile(filepath.Join(dir, "app.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	return dir
}
func TestBootstrapLifecycle(t *testing.T) {
	ctx, r, read := fixture(t)
	put(t, ctx, r, Body("ServiceDesc", "app", "app", Map{"initialState": "design", "schemeRef": "default", "serviceGroup": "demo"}, nil, 0),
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
	g.bootstrap.Group = "other"
	if plan(g).Phase != "Blocked" {
		t.Fatal("foreign group")
	}
	g.bootstrap.Group = "demo"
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
