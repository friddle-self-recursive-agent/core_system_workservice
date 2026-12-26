package apiserver

import (
	"strings"
	"testing"

	lc "github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
)

func seedGroupSystem(t *testing.T, f *docFeatureFixture, name, group string, environments ...map[string]any) {
	t.Helper()
	spec := map[string]any{
		"initialState": "insync", "goalRef": name + "/docs/goal.md", "descRef": name + "/docs/desc.md",
		"serviceGroup": group,
	}
	sysSpec := map[string]any{"workflows": map[string]any{}}
	if len(environments) > 0 {
		list := make([]any, 0, len(environments))
		for _, e := range environments {
			list = append(list, e)
		}
		sysSpec["environments"] = list
	}
	f.write(t, lc.Body("SystemScheme", name, "default", sysSpec, nil, 0),
		lc.Body("ServiceDesc", name, name, spec, nil, 0),
		lc.Body("ChangeScheme", name, "docs", lc.Map{
			"triggers": []string{"SystemChannel"}, "inputKinds": []string{"DesignDoc"},
			"mode": "document", "stages": []string{"document"},
		}, nil, 0))
	baseline := lc.Plan{Digest: lc.Hash("baseline-" + name), Operation: "state", Target: "ServiceDesc/" + name + "/" + name,
		Phase: "Completed", Systems: []string{name},
		Loop: &lc.SystemLoop{System: name, State: "insync", Sequence: 1, Mode: "auto", Level: 1}}
	f.write(t, baseline.Record(name, 0))
}

func latestSyncingPlan(t *testing.T, f *docFeatureFixture, system string) lc.Plan {
	t.Helper()
	var latest lc.Plan
	for _, p := range f.plans(t) {
		if p.Loop != nil && p.Loop.System == system && p.Loop.State == "syncing" {
			latest = p
		}
	}
	if latest.Receipt == "" {
		t.Fatalf("no syncing plan for %s", system)
	}
	return latest
}

func graphSystemEnvs(t *testing.T, f *docFeatureFixture, system string) []lc.EnvironmentStatus {
	t.Helper()
	g, err := f.life.graph(f.ctx())
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range g.Systems {
		if s.Name == system {
			return s.Environments
		}
	}
	t.Fatalf("system %s missing from graph", system)
	return nil
}

func envStatusByName(envs []lc.EnvironmentStatus) map[string]lc.EnvironmentStatus {
	out := map[string]lc.EnvironmentStatus{}
	for _, e := range envs {
		out[e.Name] = e
	}
	return out
}

func applyGuideUpdate(t *testing.T, f *docFeatureFixture, path, body string) {
	t.Helper()
	code, doc := get(t, f.ts, "/v1/design-docs/team/"+path)
	if code != 200 {
		t.Fatalf("read guide: %d %v", code, doc)
	}
	code, resp := f.call(t, "POST", "/v1/design-docs/apply", map[string]any{
		"repo": "team", "path": path, "baseSha": doc["sha"],
		"content":      body,
		"fieldManager": "console:editor", "reasonRef": "test:gap-apply",
	}, designEditorSubject)
	if code != 200 {
		t.Fatalf("apply %s: %d %v", path, code, resp)
	}
}

func TestSharedGroupEnvironmentDocumentDrivesGroupSystems(t *testing.T) {
	const shared = "DesignDoc/team/systems/friddle/docs/short-drama/36-dev-environment.md"
	f := newDocFeatureFixture(t, map[string]string{
		"systems/friddle/docs/short-drama/36-dev-environment.md": "---\nsystem_group: short-drama\ndocScope: devops\nenvironments: [dev]\ndocType: Desc\n---\n# 测试环境\n",
		"systems/drama-web/docs/guide.md":                        "---\nsystem: drama-web\ndocType: Desc\n---\n# Guide\n\nold\n",
	})
	seedGroupSystem(t, f, "friddle", "short-drama", map[string]any{"name": "dev"})
	seedGroupSystem(t, f, "drama-web", "short-drama", map[string]any{"name": "dev"}, map[string]any{"name": "test"})

	// Applying an active document triggers one plan; the shared group environment
	// document contributes to all systems in the same ServiceDesc group.
	applyGuideUpdate(t, f, "systems/drama-web/docs/guide.md", "---\nsystem: drama-web\ndocType: Desc\n---\n# Guide\n\nnew\n")
	plan := latestSyncingPlan(t, f, "drama-web")
	if len(plan.Environments) != 2 {
		t.Fatalf("plan environments: %+v", plan.Environments)
	}
	byName := envStatusByName(plan.Environments)
	if dev := byName["dev"]; dev.Status != "synced" || len(dev.Docs) != 1 || dev.Docs[0] != shared || !dev.Reference || dev.DocScope != "devops" {
		t.Fatalf("shared group dev env: %+v", dev)
	}
	if prod := byName["test"]; prod.Status != "pending" || len(prod.Docs) != 0 {
		t.Fatalf("undeclared test env should remain pending: %+v", prod)
	}

	// System status (live graph annotation) carries the same multi-environment view.
	live := envStatusByName(graphSystemEnvs(t, f, "drama-web"))
	if dev := live["dev"]; dev.Status != "synced" || len(dev.Docs) != 1 || dev.Docs[0] != shared {
		t.Fatalf("system status dev annotation: %+v", dev)
	}
	if test := live["test"]; test.Status != "pending" {
		t.Fatalf("system status test annotation: %+v", test)
	}
	// A sibling system in the same group also sees the shared document.
	friddle := envStatusByName(graphSystemEnvs(t, f, "friddle"))
	if dev := friddle["dev"]; dev.Status != "synced" || len(dev.Docs) != 1 || dev.Docs[0] != shared {
		t.Fatalf("sibling system env annotation: %+v", dev)
	}
}

func TestDisabledSharedGroupEnvironmentDocumentNotCounted(t *testing.T) {
	const shared = "DesignDoc/team/systems/friddle/docs/short-drama/36-dev-environment.md"
	f := newDocFeatureFixture(t, map[string]string{
		"systems/friddle/docs/short-drama/36-dev-environment.md":              "---\nsystem_group: short-drama\ndocScope: devops\nenvironments: [dev]\ndocType: Desc\n---\n# 测试环境\n",
		"systems/friddle/docs/short-drama/36-dev-environment.md.metadatainfo": "disabled: true\n",
		"systems/drama-web/docs/guide.md":                                     "---\nsystem: drama-web\ndocType: Desc\n---\n# Guide\n\nold\n",
	})
	seedGroupSystem(t, f, "friddle", "short-drama", map[string]any{"name": "dev"})
	seedGroupSystem(t, f, "drama-web", "short-drama", map[string]any{"name": "dev"})

	live := envStatusByName(graphSystemEnvs(t, f, "drama-web"))
	if dev, ok := live["dev"]; !ok || dev.Status != "pending" || len(dev.Docs) != 0 {
		t.Fatalf("disabled shared env doc must not satisfy environment sync: %+v", live["dev"])
	}
	for _, env := range graphSystemEnvs(t, f, "drama-web") {
		for _, ref := range env.Docs {
			if ref == shared {
				t.Fatalf("disabled shared doc listed in environment %s", env.Name)
			}
		}
	}

	applyGuideUpdate(t, f, "systems/drama-web/docs/guide.md", "---\nsystem: drama-web\ndocType: Desc\n---\n# Guide\n\nnew\n")
	plan := latestSyncingPlan(t, f, "drama-web")
	if dev := envStatusByName(plan.Environments)["dev"]; dev.Status != "pending" || len(dev.Docs) != 0 {
		t.Fatalf("disabled shared env doc counted in plan: %+v", dev)
	}
}

func TestExplicitlyDeclaredSharedEnvironmentDocumentNotPending(t *testing.T) {
	const shared = "DesignDoc/team/systems/friddle/docs/shared-test-env.md"
	f := newDocFeatureFixture(t, map[string]string{
		"systems/friddle/docs/shared-test-env.md": "---\nsystem: friddle\ndocType: Desc\ndocScope: devops\nenvironments: [test]\n---\n# Shared test env\n",
		"systems/drama-web/docs/guide.md":         "---\nsystem: drama-web\ndocType: Desc\n---\n# Guide\n\nold\n",
	})
	seedGroupSystem(t, f, "friddle", "other-group", map[string]any{"name": "test"})
	seedGroupSystem(t, f, "drama-web", "short-drama",
		map[string]any{"name": "test", "docs": []string{shared}},
		map[string]any{"name": "prod"},
	)

	applyGuideUpdate(t, f, "systems/drama-web/docs/guide.md", "---\nsystem: drama-web\ndocType: Desc\n---\n# Guide\n\nnew\n")
	plan := latestSyncingPlan(t, f, "drama-web")
	byName := envStatusByName(plan.Environments)
	if test := byName["test"]; test.Status != "synced" || len(test.Docs) != 1 || test.Docs[0] != shared || !test.Reference || test.DocScope != "devops" {
		t.Fatalf("explicitly declared cross-directory doc: %+v", test)
	}
	if prod := byName["prod"]; prod.Status != "pending" {
		t.Fatalf("undeclared prod env: %+v", prod)
	}
	live := envStatusByName(graphSystemEnvs(t, f, "drama-web"))
	if test := live["test"]; test.Status != "synced" || len(test.Docs) != 1 || test.Docs[0] != shared {
		t.Fatalf("explicitly declared doc in system status: %+v", test)
	}
}

func TestApplyFrontmatterClassificationAndSidecarPrecedence(t *testing.T) {
	f := newDocFeatureFixture(t, map[string]string{
		"systems/app/docs/ref.md":                   "---\nsystem: app\ndocType: ReferenceDoc\nenvironment: dev\n---\n# Ref\n\nold\n",
		"systems/app/docs/conflict.md":              "---\nsystem: app\ndocType: ReferenceDoc\ndocScope: devops\nenvironments: [dev]\n---\n# Conflict\n\nold\n",
		"systems/app/docs/conflict.md.metadatainfo": "status: active\ndocScope: general\nenvironments:\n  - test\n",
	})
	seedGroupSystem(t, f, "app", "team", map[string]any{"name": "dev"}, map[string]any{"name": "test"})
	plansBefore := len(f.plans(t))

	// 1) New document with frontmatter docScope=devops: no ChangePlan, recognized by env scan.
	code, resp := f.call(t, "POST", "/v1/design-docs/apply", map[string]any{
		"repo": "team", "path": "systems/app/docs/fm-devops.md", "baseSha": "",
		"content":      "---\nsystem: app\ndocType: Desc\ndocScope: devops\nenvironments: [dev]\n---\n# Frontmatter devops\n",
		"fieldManager": "console:editor", "reasonRef": "test:fm-devops",
	}, designEditorSubject)
	if code != 200 || resp["diffReport"] == nil {
		t.Fatalf("apply frontmatter devops: %d %v", code, resp)
	}
	if got := len(f.plans(t)); got != plansBefore {
		t.Fatalf("frontmatter docScope=devops triggered ChangePlan: %d -> %d", plansBefore, got)
	}
	dev := envStatusByName(graphSystemEnvs(t, f, "app"))["dev"]
	foundDevops := false
	for _, ref := range dev.Docs {
		if strings.HasSuffix(ref, "/systems/app/docs/fm-devops.md") {
			foundDevops = true
		}
	}
	if dev.Status != "synced" || !foundDevops {
		t.Fatalf("frontmatter devops doc not recognized by env scan: %+v", dev)
	}

	// 2) Updating a frontmatter ReferenceDoc: no ChangePlan, remains recognized/read-only reference.
	code, doc := get(t, f.ts, "/v1/design-docs/team/systems/app/docs/ref.md")
	if code != 200 {
		t.Fatal(code, doc)
	}
	code, resp = f.call(t, "POST", "/v1/design-docs/apply", map[string]any{
		"repo": "team", "path": "systems/app/docs/ref.md", "baseSha": doc["sha"],
		"content":      "---\nsystem: app\ndocType: ReferenceDoc\nenvironment: dev\n---\n# Ref\n\nupdated\n",
		"fieldManager": "console:editor", "reasonRef": "test:fm-ref-update",
	}, designEditorSubject)
	if code != 200 {
		t.Fatalf("apply frontmatter ref update: %d %v", code, resp)
	}
	if got := len(f.plans(t)); got != plansBefore {
		t.Fatalf("frontmatter ReferenceDoc update triggered ChangePlan: %d -> %d", plansBefore, got)
	}
	dev = envStatusByName(graphSystemEnvs(t, f, "app"))["dev"]
	foundRef := false
	for _, ref := range dev.Docs {
		if strings.HasSuffix(ref, "/systems/app/docs/ref.md") {
			foundRef = true
		}
	}
	if !foundRef || !dev.Reference {
		t.Fatalf("frontmatter ReferenceDoc not recognized as reference env doc: %+v", dev)
	}

	// 3) New frontmatter ReferenceDoc: no ChangePlan.
	code, resp = f.call(t, "POST", "/v1/design-docs/apply", map[string]any{
		"repo": "team", "path": "systems/app/docs/ref-new.md", "baseSha": "",
		"content":      "---\nsystem: app\ndocType: ReferenceDoc\nenvironment: dev\n---\n# New reference\n",
		"fieldManager": "console:editor", "reasonRef": "test:fm-ref-new",
	}, designEditorSubject)
	if code != 200 {
		t.Fatalf("apply frontmatter new reference: %d %v", code, resp)
	}
	if got := len(f.plans(t)); got != plansBefore {
		t.Fatalf("new frontmatter ReferenceDoc triggered ChangePlan: %d -> %d", plansBefore, got)
	}

	// 4) Sidecar overrides frontmatter: status active (over ReferenceDoc), docScope general
	//    (over devops) and environments [test] (over dev). The document is active/general,
	//    so update triggers a plan, and env scan assigns it to test rather than dev.
	code, doc = get(t, f.ts, "/v1/design-docs/team/systems/app/docs/conflict.md")
	if code != 200 || doc["status"] != "active" || doc["docScope"] != "general" {
		t.Fatalf("conflict doc status read: %d %v", code, doc)
	}
	code, resp = f.call(t, "POST", "/v1/design-docs/apply", map[string]any{
		"repo": "team", "path": "systems/app/docs/conflict.md", "baseSha": doc["sha"],
		"content":      "---\nsystem: app\ndocType: ReferenceDoc\ndocScope: devops\nenvironments: [dev]\n---\n# Conflict\n\nupdated\n",
		"fieldManager": "console:editor", "reasonRef": "test:sidecar-priority",
	}, designEditorSubject)
	if code != 200 {
		t.Fatalf("apply sidecar-conflict doc: %d %v", code, resp)
	}
	if got := len(f.plans(t)); got <= plansBefore {
		t.Fatalf("sidecar status active should override frontmatter ReferenceDoc and trigger plan: %d -> %d", plansBefore, got)
	}
	envs := envStatusByName(graphSystemEnvs(t, f, "app"))
	if test := envs["test"]; test.Status != "synced" || len(test.Docs) != 1 || !strings.HasSuffix(test.Docs[0], "/systems/app/docs/conflict.md") {
		t.Fatalf("sidecar environments should win: %+v", test)
	}
	for _, ref := range envs["dev"].Docs {
		if strings.HasSuffix(ref, "/systems/app/docs/conflict.md") {
			t.Fatalf("frontmatter environment dev should not be used when sidecar declares test: %+v", envs["dev"])
		}
	}
}
