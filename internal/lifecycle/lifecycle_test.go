package lifecycle

import (
	"context"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

const root = `apiVersion: core/v1
kind: Scheme
metadata: {name: test, scope: builtin}
spec:
  version: core/v1
  kinds:
    - {kind: Scheme, builtin: true, storage: core/scheme.yaml}
    - {kind: ServiceDesc, builtin: true, storage: systems/<name>/system.yaml}
    - {kind: Workflow, builtin: true, storage: "global/workflows/<name>.yaml | systems/<s>/workflows/<name>.yaml"}
    - {kind: Provider, builtin: true, storage: global/providers/<name>.yaml}
    - {kind: Task, storage: "global/tasks/<name>.yaml | systems/<s>/tasks/<name>.yaml"}
    - {kind: RuleScheme, storage: "global/ruleschemes/<name>.yaml | systems/<s>/ruleschemes/<name>.yaml"}
`

func fixture(t *testing.T) (context.Context, *repository.SQLiteRepo, func() *Graph) {
	t.Helper()
	sch, err := scheme.Load([]byte(root))
	if err != nil {
		t.Fatal(err)
	}
	sch.EnableDocuments()
	sch.EnableLifecycle()
	sch.EnableLifecycle()
	repo, err := repository.OpenSQLite(filepath.Join(t.TempDir(), "docs.db"), sch, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { repo.Close() })
	ctx := repository.WithDocumentAccess(context.Background(), "test", func(_, _ string) bool { return true })
	return ctx, repo, func() *Graph {
		g, err := Snapshot(ctx, repo, sch)
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
}
func put(t *testing.T, ctx context.Context, r *repository.SQLiteRepo, objs ...*Object) {
	t.Helper()
	for _, o := range objs {
		if _, _, err := r.Write(ctx, o, "tests", ""); err != nil {
			t.Fatalf("%s %v", ID(o), err)
		}
	}
}
func TestImpactAndGuard(t *testing.T) {
	ctx, r, read := fixture(t)
	const cap = "Capability/global/logs"
	const from = "Provider/global/elk"
	const to = "Provider/global/clickhouse"
	put(t, ctx, r, initial("ops"), initial("shop"),
		Body("Capability", "global", "logs", Map{"version": "v1", "operations": []string{"query"}}, nil, 0),
		Body("Provider", "global", "elk", Map{"capabilityRefs": []string{cap}}, nil, 0),
		Body("Provider", "global", "clickhouse", Map{}, nil, 0),
		Body("Provider", "global", "proxy", Map{"providerRef": from}, nil, 0),
		Body("SystemScheme", "shop", "production", Map{"dependencies": []Map{{"providerRef": "Provider/global/proxy"}}}, nil, 0),
		Body("SystemScheme", "ops", "production", Map{"dependencies": []Map{{"providerRef": from, "capabilityRef": cap, "operations": []string{"query"}}}, "workflows": Map{"deployment": "Workflow/global/deploy"}}, nil, 0),
		Body("Workflow", "global", "deploy", Map{"enabled": true}, nil, 0))
	q := Request{Operation: "replace", Provider: from, Replacement: to}
	p, e := read().Plan(ctx, q, nil)
	if e != nil || p.Phase != "Blocked" || !slices.Equal(p.Systems, []string{"ops", "shop"}) {
		t.Fatalf("%+v %v", p, e)
	}
	if _, e = r.Delete("Provider", "global", "elk", 1, "test", ""); e == nil {
		t.Fatal("unguarded deletion")
	}
	put(t, ctx, r, Body("Provider", "global", "clickhouse", Map{"capabilityRefs": []string{cap}}, nil, 1))
	p, e = read().Plan(ctx, q, nil)
	if e != nil || p.Phase != "Planned" || p.Stages[2].State != "AwaitingApproval" {
		t.Fatalf("%+v %v", p, e)
	}
	p.TaskRef = "Task/global/change-" + p.Digest[:24]
	put(t, ctx, r, p.Record("global", 0), p.Task("global", 0))
	saved := read().Plans[0]
	if saved.TaskRef != p.TaskRef || saved.Stages[2] != p.Stages[2] || saved.Digest != p.Digest {
		t.Fatal(saved)
	}
	if _, err := read().Rebind(saved.Plan); err == nil {
		t.Fatal("no verification evidence")
	}
	for i := range saved.Stages {
		if saved.Stages[i].Kind == "verification" {
			saved.Stages[i].Run = int64(i + 1)
			saved.Stages[i].State = "Succeeded"
		}
	}
	updated, err := read().Rebind(saved.Plan)
	if err != nil || len(updated) != 2 {
		t.Fatalf("rebind %d %v", len(updated), err)
	}
	put(t, ctx, r, updated...)
	if len(read().Impact(from)) != 0 {
		t.Fatal("provider still in use")
	}
	if _, err := read().Rebind(saved.Plan); err == nil {
		t.Fatal("stale migration was accepted")
	}
	if _, e = r.Delete("Provider", "global", "elk", 1, "test", ""); e != nil {
		t.Fatal(e)
	}
}
func TestSyncRoundtrip(t *testing.T) {
	ctx, r, read := fixture(t)
	put(t, ctx, r, initial("alpha"), Body("SystemScheme", "alpha", "db", Map{"evidence": Map{"desired": "abcdef0", "commit": "fffffff", "deployed": "fffffff"}}, nil, 0))
	g := read()
	if !strings.Contains(g.Consistency("alpha"), "差异") {
		t.Fatal(g.Consistency("alpha"))
	}
	p, err := g.PlanSync("*")
	if err != nil || p.Create < 10 {
		t.Fatal(p, err)
	}
	if p.Apply(ctx, r, "bad") == nil {
		t.Fatal("unguarded sync")
	}
	if err = p.Apply(ctx, r, p.Digest); err != nil {
		t.Fatal(err)
	}
	synced := read()
	for _, page := range p.Pages {
		if n := synced.Index[page.Ref]; n == nil || !n.Managed || n.TopicKey != page.Topic || n.Topic != topicName(page.Topic) {
			t.Fatalf("missing document topic for %s", page.Ref)
		}
	}
	next, err := synced.PlanSync("*")
	if err != nil || len(next.Conflicts) > 0 || next.Same != p.Create {
		t.Fatal(next.Same, next.Update, next.Conflicts, err)
	}
	put(t, ctx, r, Body("SystemScheme", "alpha", "db", Map{"evidence": Map{"desired": "abcdef0", "commit": "abcdef0", "deployed": "fffffff"}}, nil, 1))
	next, _ = read().PlanSync("*")
	if next.Update < 2 {
		t.Fatal(next.Update)
	}
	page := next.Pages[0].object
	old, e := r.Get(ctx, "Doc", page.Scope, page.Name)
	if e != nil {
		t.Fatal(e)
	}
	old.Content = append(old.Content, []byte("人工补充\n")...)
	if e := r.ImportDocuments(ctx, []*Object{old}, "manual"); e != nil {
		t.Fatal(e)
	}
	latest, _ := read().PlanSync("*")
	if len(latest.Conflicts) != 1 || latest.Apply(ctx, r, latest.Digest) == nil {
		t.Fatal("manual edits would be lost")
	}
}
func TestGitPublishImport(t *testing.T) {
	ctx, r, read := fixture(t)
	put(t, ctx, r, initial("alpha"))
	dir := t.TempDir()
	remote := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if b, e := cmd.CombinedOutput(); e != nil {
			t.Fatalf("%v %s", e, b)
		}
	}
	run("init", "--bare", remote)
	run("init", "-b", "main")
	run("remote", "add", "origin", remote)
	run("-c", "user.name=test", "-c", "user.email=test@localhost", "commit", "--allow-empty", "-m", "seed")
	run("push", "origin", "main")
	p, e := read().PrepareGit(ctx, "alpha", dir, true)
	if e != nil {
		t.Fatal(e)
	}
	if e = p.Publish(ctx); e != nil || p.Commit == p.Head {
		t.Fatal(p, e)
	}
	imp, e := read().PrepareGit(ctx, "alpha", dir, false)
	if e != nil || len(imp.objects) != 1 || !Equivalent(imp.objects[0], initial("alpha")) {
		t.Fatal(imp, e)
	}
}
func TestCommand(t *testing.T) {
	for _, cmd := range []string{"init", "import", "update", "delete", "sync", "publish"} {
		q, match, e := Command("/task /" + cmd + " system test --plan")
		if !match || e != nil || !q.Task || q.System != "test" || q.Operation != cmd || q.Confirm != "" {
			t.Fatal(q, e)
		}
	}
}

func TestProviderEvents(t *testing.T) {
	previous := Body("Provider", "global", "logs", Map{"enabled": true, "providerRef": "Provider/global/db"}, nil, 1)
	for event, spec := range map[string]Map{"ProviderUnavailable": {"enabled": false}, "ProviderDeprecated": {"deprecated": true}, "ProviderDependencyChanged": {"providerRef": "Provider/global/new"}, "ProviderUpdated": {"providerRef": "Provider/global/db"}} {
		if got := ProviderEvent(previous, Body("Provider", "global", "logs", spec, nil, 2)); got != event {
			t.Fatal(got, event)
		}
	}
}
func TestChangeSchemeDocumentMode(t *testing.T) {
	ctx, r, read := fixture(t)
	put(t, ctx, r, initial("app"), Body("ChangeScheme", "app", "light", Map{"mode": "document", "triggers": []string{"SystemChannel"}}, nil, 0))
	g := read()
	sys, _ := g.System("app")
	p := g.RevisionPlan(sys, "DesignDoc/app/readme", "1", "")
	if p.Scheme != "ChangeScheme/app/light" || len(p.Stages) != 1 || p.Stages[0].Kind != "document" {
		t.Fatal(p)
	}
}

func TestInitExternalService(t *testing.T) {
	ctx, _, read := fixture(t)
	q, ok, e := Command("/task /init system audit --plan\nkind: Provider\nmetadata: {name: logs}\nspec: {capabilityRefs: [Capability/global/log-query]}")
	if !ok || e != nil {
		t.Fatal(q, e)
	}
	p, e := read().Plan(ctx, q, nil)
	if e != nil || len(p.Objects()) != 3 || !strings.Contains(string(p.Objects()[2].Content), "Provider/audit/logs") {
		t.Fatal(p, e)
	}
	if _, _, e := Command("/sync system * --plan --confirm=test"); e == nil {
		t.Fatal("conflicting intents accepted")
	}
}

func TestGeneratedPlanRoundTrip(t *testing.T) {
	p := Plan{Digest: strings.Repeat("f", 64), Scheme: "ChangeScheme/global/deploy", Operation: "update", Target: "ServiceDesc/demo/demo", Phase: "Planned", Stages: []Stage{{System: "demo", Kind: "development", WorkflowRevision: 5}}, Documents: Map{"test": "doc"}, Loop: &SystemLoop{System: "demo", Sequence: 2}}
	o := p.Record("demo", 3)
	sch, err := scheme.Load([]byte(root))
	if err != nil {
		t.Fatal(err)
	}
	sch.EnableLifecycle()
	k, err := sch.Lookup(o.Kind)
	if err != nil {
		t.Fatal(err)
	}
	if err := scheme.ValidateDoc(k, o.Content); err != nil {
		t.Fatal(err)
	}
	got, err := ReadPlan(o)
	if err != nil || got.Scheme != p.Scheme || got.Documents["test"] != "doc" || got.Loop == nil || got.Loop.Sequence != 2 || !slices.Equal(p.Stages, got.Stages) {
		t.Fatalf("round trip: %+v %v", got, err)
	}
}

func TestStorageScopesDoNotRegisterSystems(t *testing.T) {
	ctx, r, read := fixture(t)
	put(t, ctx, r, Body("ServiceDesc", "retail", "retail", Map{"goalRef": "retail/docs/goal.md", "descRef": "retail/docs/desc.md"}, nil, 0),
		Body("ServiceDesc", "shop", "shop", Map{"parent": "retail", "workflowScope": "old-shop"}, nil, 0),
		Body("Workflow", "retail", "release", Map{"enabled": true}, nil, 0),
		Body("Workflow", "old-shop", "watch", Map{"enabled": true}, nil, 0),
		Body("Provider", "old-shop", "agent", Map{}, nil, 0),
		Body("Workflow", "archive", "collect", Map{"enabled": true}, nil, 0))
	g := read()
	if len(g.Systems) != 2 || g.Systems[0].Name != "retail" || g.Systems[1].Name != "shop" {
		t.Fatalf("unexpected systems: %+v", g.Systems)
	}
	for _, scope := range []string{"old-shop", "archive"} {
		if _, ok := g.System(scope); ok {
			t.Fatalf("scope %s registered as system", scope)
		}
	}
	for _, id := range []string{"Workflow/old-shop/watch", "Provider/old-shop/agent"} {
		if n := g.Index[id]; n == nil || n.Owner != "shop" || n.Scope != "old-shop" {
			t.Fatalf("alias lost: %+v", n)
		}
	}
	w := g.Index["Workflow/retail/release"]
	if w == nil || w.Owner != "retail" || !g.AcceptsWorkflow("shop", w) || !slices.Equal(g.SystemsFor([]string{w.ID}), []string{"retail"}) {
		t.Fatalf("wrong subtree binding: %+v", w)
	}
	p, err := g.PlanSync("*")
	if err != nil || len(p.Systems) != 2 || p.Systems[0].Name != "retail" || p.Systems[1].Name != "shop" {
		t.Fatalf("unexpected sync target: %+v %v", p.Systems, err)
	}
}

func TestWorkflowAliasNeverOverridesDeclaredSystem(t *testing.T) {
	ctx, r, read := fixture(t)
	put(t, ctx, r, Body("ServiceDesc", "one", "one", Map{"workflowScope": "other"}, nil, 0),
		Body("ServiceDesc", "two", "two", Map{"workflowScope": "other"}, nil, 0),
		Body("Workflow", "other", "release", Map{"enabled": true}, nil, 0))
	if n := read().Index["Workflow/other/release"]; n.Owner != "" {
		t.Fatal(n)
	}
	put(t, ctx, r, initial("other"))
	if n := read().Index["Workflow/other/release"]; n.Owner != "other" {
		t.Fatal(n)
	}
}
