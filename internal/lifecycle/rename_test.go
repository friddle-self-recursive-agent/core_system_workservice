package lifecycle

import (
	"errors"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sysref"
)

func TestRenamePreservesDeletedStateAndHistory(t *testing.T) {
	ctx, repo, read := fixture(t)
	old := "sample-old"
	next := "sample-new"
	put(t, ctx, repo,
		Body("ServiceDesc", old, old, Map{
			"initialState": "design", "schemeRef": "SystemScheme/" + old + "/default",
			"goalRef": "design/systems/" + old + "/docs/goal.md",
		}, nil, 0),
		Body("SystemScheme", old, "default", Map{"workflows": Map{}}, nil, 0),
		Body("Workflow", "global", "observer", Map{"systemRef": "ServiceDesc/" + old + "/" + old}, nil, 0),
		Body("Report", old, "checkpoint", Map{"summary": "historical"}, nil, 0),
		&Object{Kind: "Doc", Scope: old, Name: "manual", Content: []byte("---\ndocType: Guide\ntitle: Manual\n---\nKeep " + old + " in body. Example: DesignDoc/design/systems/" + old + "/docs/example.md\n")},
	)
	deleted := Plan{Operation: "state", Target: "ServiceDesc/" + old + "/" + old,
		Digest: Hash("deleted-old"), Phase: "Completed", Systems: []string{old},
		Loop: &SystemLoop{System: old, From: "predelete", State: "delete", Sequence: 39}}
	put(t, ctx, repo, deleted.Record(old, 0))
	before := read()
	if sys, ok := before.System(old); !ok || sys.State != "delete" {
		t.Fatalf("expected deleted source: %+v %v", sys, ok)
	}
	p, err := before.Plan(ctx, Request{Operation: "rename", System: old, Replacement: next}, nil)
	if err != nil || len(p.Blockers) != 0 || len(p.RenameChanges()) < 3 {
		t.Fatalf("rename preview: %v blockers=%v changes=%v", err, p.Blockers, p.Changes)
	}
	p.Phase = "Completed"
	p.Loop.Actor = "test"
	rec := p.Record(old, 0)
	if err := repo.RenameSystem(ctx, old, next, p.RenameChanges(), *rec, "test"); err != nil {
		t.Fatal(err)
	}
	after := read()
	if _, ok := after.System(old); ok {
		t.Fatal("old system still present")
	}
	if sys, ok := after.System(next); !ok || sys.State != "delete" || sys.Sequence != 40 {
		t.Fatalf("deleted state was not carried: %+v %v", sys, ok)
	}
	if _, err := repo.Get(ctx, "ServiceDesc", old, old); !errors.Is(err, repository.ErrNotFound) {
		t.Fatalf("old current root remains: %v", err)
	}
	if history, err := repo.DocHistory("ServiceDesc", old, old); err != nil || len(history) != 1 {
		t.Fatalf("old history: %v %v", history, err)
	}
	root, err := repo.Get(ctx, "ServiceDesc", next, next)
	if err != nil || !strings.Contains(string(root.Content), "design/systems/"+next+"/docs/goal.md") {
		t.Fatalf("new root/doc ref: %v %s", err, root.Content)
	}
	observer, err := repo.Get(ctx, "Workflow", "global", "observer")
	if err != nil || !strings.Contains(string(observer.Content), "ServiceDesc/"+next+"/"+next) {
		t.Fatalf("external ref: %v %s", err, observer.Content)
	}
	if _, err := repo.Get(ctx, "ChangePlan", old, rec.Name); err != nil {
		t.Fatalf("rename receipt missing: %v", err)
	}
	if report, err := repo.Get(ctx, "Report", old, "checkpoint"); err != nil || !strings.Contains(string(report.Content), "historical") {
		t.Fatalf("historical report changed: %v %v", report, err)
	}
	if doc, err := repo.Get(ctx, "Doc", next, "manual"); err != nil || !strings.Contains(string(doc.Content), "Keep "+old+" in body.") {
		t.Fatalf("manual markdown was lost: %v %v", doc, err)
	}
}

func TestRenameTransactionRejectsStaleSourceWithoutReceipt(t *testing.T) {
	ctx, repo, read := fixture(t)
	put(t, ctx, repo, Body("ServiceDesc", "origin", "origin", Map{"initialState": "design"}, nil, 0))
	p, err := read().Plan(ctx, Request{Operation: "rename", System: "origin", Replacement: "target"}, nil)
	if err != nil || len(p.Blockers) != 0 {
		t.Fatalf("preview: %v %v", err, p.Blockers)
	}
	current, _ := repo.Get(ctx, "ServiceDesc", "origin", "origin")
	put(t, ctx, repo, Body("ServiceDesc", "origin", "origin", Map{"initialState": "design", "descRef": "origin/docs/new.md"}, nil, current.ResourceVersion))
	p.Phase = "Completed"
	rec := p.Record("origin", 0)
	if err := repo.RenameSystem(ctx, "origin", "target", p.RenameChanges(), *rec, "test"); err == nil {
		t.Fatal("stale rename committed")
	}
	if _, err := repo.Get(ctx, "ServiceDesc", "origin", "origin"); err != nil {
		t.Fatalf("source lost: %v", err)
	}
	if _, err := repo.Get(ctx, "ServiceDesc", "target", "target"); !errors.Is(err, repository.ErrNotFound) {
		t.Fatalf("target unexpectedly created: %v", err)
	}
	if _, err := repo.Get(ctx, "ChangePlan", "origin", rec.Name); !errors.Is(err, repository.ErrNotFound) {
		t.Fatalf("receipt unexpectedly created: %v", err)
	}
}

func TestRenameTransactionRejectsOldSessionConfig(t *testing.T) {
	ctx, repo, read := fixture(t)
	put(t, ctx, repo, Body("ServiceDesc", "origin", "origin", Map{"initialState": "design"}, nil, 0))
	p, err := read().Plan(ctx, Request{Operation: "rename", System: "origin", Replacement: "target"}, nil)
	if err != nil || len(p.Blockers) != 0 {
		t.Fatalf("preview: %v %v", err, p.Blockers)
	}
	cfg, err := repo.GetSessionConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ScopeScheme = map[string][]repository.SessionStageScheme{"origin": {}}
	if _, err := repo.SetSessionConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	p.Phase = "Completed"
	rec := p.Record("origin", 0)
	if err := repo.RenameSystem(ctx, "origin", "target", p.RenameChanges(), *rec, "test"); err == nil {
		t.Fatal("old session configuration was not rejected")
	}
	if _, err := repo.Get(ctx, "ServiceDesc", "origin", "origin"); err != nil {
		t.Fatalf("source lost: %v", err)
	}
	if _, err := repo.Get(ctx, "ChangePlan", "origin", rec.Name); !errors.Is(err, repository.ErrNotFound) {
		t.Fatalf("receipt unexpectedly created: %v", err)
	}
}

func TestRenameMarkdownAndScopeReferences(t *testing.T) {
	old, next := "archive-old", "archive-new"
	md := []byte("---\ndocType: Guide\ntitle: A guide\nparentRef: systems/archive-old/docs/source.md\n---\nKeep systems/archive-old/ in prose.\n")
	out, changed, err := rewriteRenameContent(md, old, next, next, "manual", true)
	if err != nil || !changed || !strings.Contains(string(out), "scope: "+next) || !strings.Contains(string(out), "name: manual") ||
		!strings.Contains(string(out), "parentRef: systems/"+next+"/docs/source.md") ||
		!strings.Contains(string(out), "Keep systems/archive-old/ in prose.") {
		t.Fatalf("markdown rewrite: changed=%v err=%v\n%s", changed, err, out)
	}
	yaml := []byte("apiVersion: core/v1\nkind: Scope\nmetadata: {scope: global, name: child}\nspec:\n  parent: " + old + "\n  scopeRef: Scope/global/" + old + "\n  system: " + old + "\n  description: Keep " + old + " in prose\n")
	out, changed, err = rewriteRenameContent(yaml, old, next, "global", "child", false)
	if err != nil || !changed || !strings.Contains(string(out), "parent: "+next) ||
		!strings.Contains(string(out), "Scope/global/"+next) || !strings.Contains(string(out), "system: "+next) ||
		!strings.Contains(string(out), "description: Keep "+old+" in prose") {
		t.Fatalf("scope rewrite: changed=%v err=%v\n%s", changed, err, out)
	}
}

func TestRenameSystemURIReferences(t *testing.T) {
	old, next := "legacy-core", "modern-core"
	content := []byte("apiVersion: core/v1\nkind: ServiceDesc\nmetadata: {scope: legacy-core, name: legacy-core}\nspec:\n  goalRef: system://legacy-core/goal\n  descRef: system://legacy-core/desc\n  otherRef: system://legacy-core-extra/keep\n  description: Keep system://legacy-core/goal as prose\n")
	out, changed, err := rewriteRenameContent(content, old, next, next, next, true)
	if err != nil || !changed || !strings.Contains(string(out), "system://"+next+"/goal") ||
		!strings.Contains(string(out), "system://"+next+"/desc") ||
		!strings.Contains(string(out), "system://legacy-core-extra/keep") ||
		!strings.Contains(string(out), "Keep system://legacy-core/goal as prose") {
		t.Fatalf("system URI rewrite: changed=%v err=%v\n%s", changed, err, out)
	}
	stale, err := sysref.StaleRenameDeclarations(out, old)
	if err != nil || len(stale) != 0 {
		t.Fatalf("system URI still declared after rename: %v %v", stale, err)
	}
}

func TestRenameBlocksEditedManagedPage(t *testing.T) {
	ctx, repo, read := fixture(t)
	old := "page-old"
	put(t, ctx, repo, Body("ServiceDesc", old, old, Map{"initialState": "design"}, nil, 0))
	page := &Object{Kind: "Doc", Scope: old, Name: "sync-page-old-overview-12345678",
		Content: []byte("---\nname: sync-page-old-overview-12345678\nscope: page-old\nspec:\n  managedBy: " + Manager + "\n  system: page-old\n  bodyDigest: " + Hash("original\n") + "\n---\nmanual edit\n")}
	put(t, ctx, repo, page)
	p, err := read().Plan(ctx, Request{Operation: "rename", System: old, Replacement: "page-new"}, nil)
	if err != nil || !strings.Contains(strings.Join(p.Blockers, " "), "受管同步页正文已被修改") {
		t.Fatalf("edited managed page must block rename: err=%v blockers=%v", err, p.Blockers)
	}
}
