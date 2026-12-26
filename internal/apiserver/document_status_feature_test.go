package apiserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apply"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/draft"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	lc "github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/report"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionpolicy"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/setup"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

type docFeatureFixture struct {
	sch    *scheme.Scheme
	repo   *repository.SQLiteRepo
	bus    *eventbus.Bus
	runner *fakeManualRun
	docs   *docrepo.Set
	drafts *draft.Store
	life   *systemLifecycle
	ts     *httptest.Server
	root   string
}

func newDocFeatureFixture(t *testing.T, files map[string]string) *docFeatureFixture {
	t.Helper()
	sch, err := scheme.Load(setup.DefaultScheme())
	if err != nil {
		t.Fatal(err)
	}
	sch.EnableDocuments()
	sch.EnableLifecycle()
	sessionpolicy.Register(sch)
	ops, err := opslog.OpenSQLite("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ops.Close() })
	repo, err := repository.OpenSQLite(t.TempDir()+"/docs.db", sch, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Close() })
	perm := permission.NewLoadedSystem()
	if err := perm.LoadObjects([]permission.ObjectDoc{{Kind: "Role", Name: "design-editor", Scope: "global", Content: []byte(designDocsRole)}}); err != nil {
		t.Fatal(err)
	}
	root := designDocRepo(t, files)
	docs, err := docrepo.NewSet("team=" + root)
	if err != nil {
		t.Fatal(err)
	}
	drafts := draft.NewStore(nil)
	bus := eventbus.NewBus(nil)
	docs.BindEngine(&docrepo.Engine{Bus: bus, Ops: ops, Perm: perm, Domain: "core/design-docs"})
	engine := &apply.Engine{Sch: sch, Repo: repo, Perm: perm, Bus: bus, Ops: ops}
	pub := &eventpub.Publisher{Sch: sch, Bus: bus, Perm: perm}
	runner := &fakeManualRun{out: workflow.StartOutcome{Accepted: true, RunID: 71}}
	runs := &w7refRuns{}
	o := &options{bus: bus, perm: perm, manualRun: runner, designDocs: docs}
	d := &deps{sch: sch, objects: repo, applier: engine, drafts: drafts, publisher: pub, runs: runs, o: o}
	l := &systemLifecycle{deps: d}
	mux := http.NewServeMux()
	registerLifecycle(d, mux)
	registerDesignDocRoutesWithBatch(mux, docs, drafts, nil, repo, sch, nil, o.designBatchPlan)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return &docFeatureFixture{sch: sch, repo: repo, bus: bus, runner: runner, docs: docs, drafts: drafts, life: l, ts: ts, root: root}
}

func (f *docFeatureFixture) ctx() context.Context {
	return repository.WithDocumentAccess(context.Background(), "test", func(_, _ string) bool { return true })
}

func (f *docFeatureFixture) write(t *testing.T, objs ...*repository.Object) {
	t.Helper()
	for _, o := range objs {
		if _, _, err := f.repo.Write(f.ctx(), o, "test", ""); err != nil {
			t.Fatalf("write %s: %v", lc.ID(o), err)
		}
	}
}

func (f *docFeatureFixture) seedSystem(t *testing.T, name string, environments ...map[string]any) {
	t.Helper()
	spec := map[string]any{
		"initialState": "insync", "goalRef": name + "/docs/goal.md", "descRef": name + "/docs/desc.md",
		"serviceGroup": "team",
	}
	if len(environments) > 0 {
		list := make([]any, 0, len(environments))
		for _, e := range environments {
			list = append(list, e)
		}
		f.write(t, lc.Body("SystemScheme", name, "default", map[string]any{"workflows": map[string]any{}, "environments": list}, nil, 0))
	} else {
		f.write(t, lc.Body("SystemScheme", name, "default", map[string]any{"workflows": map[string]any{}}, nil, 0))
	}
	f.write(t, lc.Body("ServiceDesc", name, name, spec, nil, 0),
		lc.Body("ChangeScheme", name, "docs", lc.Map{
			"triggers": []string{"SystemChannel"}, "inputKinds": []string{"DesignDoc"},
			"mode": "document", "stages": []string{"document"},
		}, nil, 0))
	baseline := lc.Plan{Digest: lc.Hash("baseline-" + name), Operation: "state", Target: "ServiceDesc/" + name + "/" + name,
		Phase: "Completed", Systems: []string{name},
		Loop: &lc.SystemLoop{System: name, State: "insync", Sequence: 1, Mode: "auto", Level: 1}}
	f.write(t, baseline.Record(name, 0))
}

func (f *docFeatureFixture) call(t *testing.T, method, path string, payload any, subject string) (int, map[string]any) {
	t.Helper()
	return designCall(t, f.ts, method, path, payload, subject)
}

func (f *docFeatureFixture) plans(t *testing.T) []lc.Plan {
	t.Helper()
	rows, err := f.repo.List(f.ctx(), "ChangePlan", "")
	if err != nil {
		t.Fatal(err)
	}
	out := make([]lc.Plan, 0, len(rows))
	for _, row := range rows {
		if p, e := lc.ReadPlan(row); e == nil {
			out = append(out, p)
		}
	}
	return out
}

func (f *docFeatureFixture) reports(t *testing.T) []report.Spec {
	t.Helper()
	rows, err := f.repo.List(f.ctx(), report.Kind, "")
	if err != nil {
		t.Fatal(err)
	}
	out := make([]report.Spec, 0, len(rows))
	for _, row := range rows {
		if spec, ok := report.Object(row); ok {
			out = append(out, spec)
		}
	}
	return out
}

func (f *docFeatureFixture) finishSystem(t *testing.T, name string) {
	t.Helper()
	states, err := lc.Statuses(f.ctx(), f.repo)
	if err != nil {
		t.Fatal(err)
	}
	receipt := states[name].Receipt
	parts := strings.Split(receipt, "/")
	if len(parts) != 3 {
		t.Fatalf("system %s has no receipt: %+v", name, states[name])
	}
	obj, err := f.repo.Get(f.ctx(), parts[0], parts[1], parts[2])
	if err != nil {
		t.Fatal(err)
	}
	p, err := lc.ReadPlan(obj)
	if err != nil {
		t.Fatal(err)
	}
	p.Loop.Sequence++
	p.Loop.State = "insync"
	p.Phase = "Completed"
	p.Digest = lc.Hash(p)
	f.write(t, p.Record(p.Loop.System, 0))
}

func TestDocumentStatusDraftFlaggedByBackendAndSingleDraft(t *testing.T) {
	f := newDocFeatureFixture(t, map[string]string{
		"systems/app/docs/guide.md": "---\nsystem: app\ndocType: Desc\n---\n# Guide\n\n正文\n",
	})
	f.seedSystem(t, "app")
	// Seed single doc read: active status + version.
	code, doc := get(t, f.ts, "/v1/design-docs/team/systems/app/docs/guide.md")
	if code != 200 || doc["status"] != "active" || doc["effectiveStatus"] != "active" || doc["version"] == "" || doc["draft"] != nil {
		t.Fatalf("initial status: %d %v", code, doc)
	}
	sha := doc["sha"].(string)
	// Stage first draft.
	payload := map[string]any{"repo": "team", "path": "systems/app/docs/guide.md", "content": "# Draft one\n",
		"baseSha": sha, "fieldManager": "console:editor", "reasonRef": "test:draft"}
	code, body := f.call(t, "POST", "/v1/design-docs/draft", payload, designEditorSubject)
	if code != 200 || body["status"] != "draft" || body["updatedAt"] == "" {
		t.Fatalf("stage draft: %d %v", code, body)
	}
	firstAt := body["updatedAt"]
	// Read/list/catalogue responses all flag the pending draft from backend state.
	code, doc = get(t, f.ts, "/v1/design-docs/team/systems/app/docs/guide.md")
	if code != 200 || doc["status"] != "draft" || doc["draft"] != true || doc["effectiveStatus"] != "active" ||
		doc["version"] != sha || doc["draftUpdatedAt"] != firstAt || doc["content"] != "---\nsystem: app\ndocType: Desc\n---\n# Guide\n\n正文\n" {
		t.Fatalf("draft status read: %d %v", code, doc)
	}
	code, list := get(t, f.ts, "/v1/design-docs?repo=team")
	if code != 200 {
		t.Fatal(code, list)
	}
	found := false
	for _, raw := range list["docs"].([]any) {
		row := raw.(map[string]any)
		if row["path"] == "systems/app/docs/guide.md" {
			found = row["status"] == "draft" && row["draft"] == true
		}
	}
	if !found {
		t.Fatalf("list missing draft flag: %v", list)
	}
	code, cat := get(t, f.ts, "/v1/design-docs?view=catalog&repo=team")
	if code != 200 {
		t.Fatal(code, cat)
	}
	rowsAny, _ := cat["items"].([]any)
	if len(rowsAny) == 0 {
		rowsAny, _ = cat["docs"].([]any)
	}
	if len(rowsAny) == 0 {
		t.Fatalf("catalogue empty: %v", cat)
	}
	row := rowsAny[0].(map[string]any)
	if row["status"] != "draft" || row["draft"] != true {
		t.Fatalf("catalogue missing draft flag: %v", row)
	}
	// Re-saving replaces the same unique draft (no parallel drafts).
	payload["content"] = "# Draft two\n"
	payload["expectedUpdatedAt"] = firstAt
	code, body = f.call(t, "POST", "/v1/design-docs/draft", payload, designEditorSubject)
	if code != 200 {
		t.Fatalf("replace draft: %d %v", code, body)
	}
	if f.drafts.Len() != 1 {
		t.Fatalf("expected one unique draft per document, got %d", f.drafts.Len())
	}
	code, draft := get(t, f.ts, "/v1/design-docs/draft/team/systems/app/docs/guide.md")
	if code != 200 || draft["content"] != "# Draft two\n" || draft["status"] != "draft" {
		t.Fatalf("draft read: %d %v", code, draft)
	}
	// Discard returns to the effective online version.
	code, body = f.call(t, "DELETE", "/v1/design-docs/draft/team/systems/app/docs/guide.md?expectedUpdatedAt="+body["updatedAt"].(string), nil, designEditorSubject)
	if code != 200 || body["action"] != "discarded" {
		t.Fatalf("discard: %d %v", code, body)
	}
	if f.drafts.Len() != 0 {
		t.Fatal("draft not cleared")
	}
	code, doc = get(t, f.ts, "/v1/design-docs/team/systems/app/docs/guide.md")
	if code != 200 || doc["status"] != "active" || doc["draft"] != nil || doc["content"] != "---\nsystem: app\ndocType: Desc\n---\n# Guide\n\n正文\n" {
		t.Fatalf("after discard: %d %v", code, doc)
	}
	// Self-described status warning is non-blocking and does not write status to content.
	code, body = f.call(t, "POST", "/v1/design-docs/draft", map[string]any{
		"repo": "team", "path": "systems/app/docs/guide.md", "content": "# Guide\n\n状态：待评审草稿\n",
		"baseSha": sha, "fieldManager": "console:editor", "reasonRef": "test:warning",
	}, designEditorSubject)
	if code != 200 || body["warnings"] == nil || !strings.Contains(strings.Join(toStrings(body["warnings"]), " "), "状态自述") {
		t.Fatalf("self-status warning: %d %v", code, body)
	}
}

func toStrings(v any) []string {
	var out []string
	if list, ok := v.([]any); ok {
		for _, item := range list {
			out = append(out, item.(string))
		}
	}
	return out
}

func TestDocumentStatusReferenceActiveDisablePrecedenceAndSync(t *testing.T) {
	f := newDocFeatureFixture(t, map[string]string{
		"systems/app/docs/guide.md": "---\nsystem: app\ndocType: Desc\n---\n# Guide\n\n正文\n",
	})
	f.seedSystem(t, "app")
	code, doc := get(t, f.ts, "/v1/design-docs/team/systems/app/docs/guide.md")
	if code != 200 {
		t.Fatal(code, doc)
	}
	sha := doc["sha"].(string)
	beforePlans := len(f.plans(t))
	// Set reference: no sync plan.
	code, body := f.call(t, "POST", "/v1/design-docs/lifecycle",
		map[string]any{"action": "reference", "repo": "team", "path": "systems/app/docs/guide.md", "baseSha": sha, "fieldManager": "console:design-doc"}, designEditorSubject)
	if code != 200 || body["action"] != "reference" || body["docStatus"] != "reference" {
		t.Fatalf("set reference: %d %v", code, body)
	}
	if got := len(f.plans(t)); got != beforePlans {
		t.Fatalf("reference status triggered a ChangePlan: %d -> %d", beforePlans, got)
	}
	code, doc = get(t, f.ts, "/v1/design-docs/team/systems/app/docs/guide.md")
	if code != 200 || doc["status"] != "reference" || doc["effectiveStatus"] != "reference" || doc["referenceOnly"] != true {
		t.Fatalf("reference read: %d %v", code, doc)
	}
	// Disable preserves reference; enable restores reference (precedence disabled > reference).
	code, body = f.call(t, "POST", "/v1/design-docs/lifecycle",
		map[string]any{"action": "disable", "repo": "team", "path": "systems/app/docs/guide.md", "baseSha": sha, "fieldManager": "console:design-doc"}, designEditorSubject)
	if code != 200 {
		t.Fatalf("disable: %d %v", code, body)
	}
	code, doc = get(t, f.ts, "/v1/design-docs/team/systems/app/docs/guide.md")
	if code != 200 || doc["status"] != "disabled" || doc["effectiveStatus"] != "disabled" || doc["disabled"] != true || doc["referenceOnly"] == true {
		t.Fatalf("disabled status: %d %v", code, doc)
	}
	code, body = f.call(t, "POST", "/v1/design-docs/lifecycle",
		map[string]any{"action": "enable", "repo": "team", "path": "systems/app/docs/guide.md", "baseSha": sha, "fieldManager": "console:design-doc"}, designEditorSubject)
	if code != 200 {
		t.Fatalf("enable: %d %v", code, body)
	}
	code, doc = get(t, f.ts, "/v1/design-docs/team/systems/app/docs/guide.md")
	if code != 200 || doc["status"] != "reference" || doc["referenceOnly"] != true {
		t.Fatalf("enable did not restore reference: %d %v", code, doc)
	}
	// Draft overlays reference (draft precedence) while effectiveStatus stays reference.
	code, staged := f.call(t, "POST", "/v1/design-docs/draft", map[string]any{
		"repo": "team", "path": "systems/app/docs/guide.md", "content": "# Candidate\n",
		"baseSha": sha, "fieldManager": "console:editor", "reasonRef": "test:draft-ref",
	}, designEditorSubject)
	if code != 200 {
		t.Fatalf("stage ref draft: %d %v", code, staged)
	}
	code, doc = get(t, f.ts, "/v1/design-docs/team/systems/app/docs/guide.md")
	if code != 200 || doc["status"] != "draft" || doc["effectiveStatus"] != "reference" || doc["referenceOnly"] != true || doc["draft"] != true {
		t.Fatalf("draft overlay on reference: %d %v", code, doc)
	}
	// Discard draft, set active: active triggers sync planning.
	if code, body = f.call(t, "DELETE", "/v1/design-docs/draft/team/systems/app/docs/guide.md?expectedUpdatedAt="+staged["updatedAt"].(string), nil, designEditorSubject); code != 200 {
		t.Fatal(code, body)
	}
	beforePlans = len(f.plans(t))
	code, body = f.call(t, "POST", "/v1/design-docs/lifecycle",
		map[string]any{"action": "active", "repo": "team", "path": "systems/app/docs/guide.md", "baseSha": sha, "fieldManager": "console:design-doc"}, designEditorSubject)
	if code != 200 || body["action"] != "active" || body["docStatus"] != "active" {
		t.Fatalf("set active: %d %v", code, body)
	}
	if got := len(f.plans(t)); got <= beforePlans {
		t.Fatalf("active status did not trigger a ChangePlan: %d -> %d", beforePlans, got)
	}
	code, doc = get(t, f.ts, "/v1/design-docs/team/systems/app/docs/guide.md")
	if code != 200 || doc["status"] != "active" || doc["effectiveStatus"] != "active" || doc["referenceOnly"] == true {
		t.Fatalf("active read: %d %v", code, doc)
	}
}

func TestApplyGeneratesDiffReportAndPlanReferencesIt(t *testing.T) {
	f := newDocFeatureFixture(t, map[string]string{
		"systems/app/docs/guide.md": "---\nsystem: app\ndocType: Desc\n---\n# Guide\n\nold\n",
	})
	f.seedSystem(t, "app")
	code, doc := get(t, f.ts, "/v1/design-docs/team/systems/app/docs/guide.md")
	if code != 200 {
		t.Fatal(code, doc)
	}
	sha := doc["sha"].(string)
	code, body := f.call(t, "POST", "/v1/design-docs/apply", map[string]any{
		"repo": "team", "path": "systems/app/docs/guide.md", "baseSha": sha,
		"content":      "---\nsystem: app\ndocType: Desc\n---\n# Guide\n\nnew\n状态：待评审草稿\n",
		"fieldManager": "console:editor", "reasonRef": "test:apply",
	}, designEditorSubject)
	if code != 200 || body["diffReport"] == nil || !strings.HasPrefix(body["diffReport"].(string), "Report/global/diff-") {
		t.Fatalf("apply diff report: %d %v", code, body)
	}
	if body["warnings"] == nil || !strings.Contains(strings.Join(toStrings(body["warnings"]), " "), "状态自述") {
		t.Fatalf("apply warning: %v", body)
	}
	diffRef := body["diffReport"].(string)
	parts := strings.Split(diffRef, "/")
	var found *repository.Object
	rows, err := f.repo.List(f.ctx(), report.Kind, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.Name == parts[2] {
			found = row
		}
	}
	if found == nil {
		t.Fatalf("DiffReport %s not persisted", diffRef)
	}
	spec, ok := report.Object(found)
	if !ok || spec.Type != report.TypeDiff || spec.Revision == "" || spec.Diff["added"] == nil {
		t.Fatalf("DiffReport spec: %+v", spec)
	}
	plans := f.plans(t)
	var referenced bool
	for _, p := range plans {
		for _, r := range p.Reports {
			if r == diffRef {
				referenced = true
			}
		}
	}
	if !referenced {
		t.Fatalf("ChangePlan did not reference DiffReport %s: %+v", diffRef, plans)
	}
}

func TestBugReportDrivesStateChangeAndAssistantReportEvidence(t *testing.T) {
	f := newDocFeatureFixture(t, map[string]string{"systems/app/docs/guide.md": "# Guide\n"})
	f.seedSystem(t, "app")
	before := len(f.plans(t))
	code, out := f.call(t, "POST", "/v1/system/lifecycle/report", map[string]any{
		"type": report.TypeBug, "system": "app", "summary": "支付回调重复入账",
	}, designEditorSubject)
	if code != 200 || out["ok"] != true || out["report"] == nil || out["changePlan"] == "" {
		t.Fatalf("BugReport intake: %d %v", code, out)
	}
	bugRef := out["report"].(string)
	plans := f.plans(t)
	if len(plans) <= before {
		t.Fatalf("BugReport did not create a ChangePlan: %d -> %d", before, len(plans))
	}
	var matched bool
	for _, p := range plans {
		if p.Receipt == out["changePlan"] {
			matched = p.Loop != nil && p.Loop.State == "syncing"
			if !matched {
				t.Fatalf("plan state: %+v", p.Loop)
			}
			if !containsString(p.Reports, bugRef) {
				t.Fatalf("plan reports missing bug report: %v", p.Reports)
			}
		}
	}
	if !matched {
		t.Fatalf("returned plan receipt not found: %v", out["changePlan"])
	}
	// Associated generic AssistantReport evidence is recorded on depending plan.
	af := newAssistFixture(t, "")
	af.system(t, "users", "team", false)
	af.system(t, "sso", "ops", false)
	af.addRoles(t, map[string]string{"sso-writer": "systems/sso/*"})
	code, body := af.do(t, "/v1/system/lifecycle/assistant-report", "POST",
		map[string]any{"target": "users", "source": "sso", "version": 1, "summary": "联调失败请求协助"},
		`{"user":"sso-agent","roles":["sso-writer"]}`, true)
	if code != 200 || body["ok"] != true {
		t.Fatalf("assistant report: %d %v", code, body)
	}
	rows, err := af.repo.List(af.ctx(), report.Kind, "")
	if err != nil {
		t.Fatal(err)
	}
	var assistant report.Spec
	for _, row := range rows {
		if spec, ok := report.Object(row); ok && spec.Type == report.TypeAssistant {
			assistant = spec
		}
	}
	if assistant.Plan == "" || assistant.System != "users" {
		t.Fatalf("assistant report not linked to depending plan: %+v", assistant)
	}
	planRows, _ := af.repo.List(af.ctx(), "ChangePlan", "")
	var linked bool
	for _, row := range planRows {
		p, err := lc.ReadPlan(row)
		if err == nil && p.Receipt == assistant.Plan && containsString(p.Reports, "Report/global/"+report.NameOf(assistant)) {
			linked = true
		}
	}
	if !linked {
		t.Fatalf("depending plan missing AssistantReport evidence %q", assistant.Plan)
	}
}

func TestBatchDocumentApplyCoalescesIntoOnePlan(t *testing.T) {
	f := newDocFeatureFixture(t, map[string]string{"systems/app/docs/base.md": "# Base\n"})
	f.seedSystem(t, "app")
	files := []any{
		map[string]any{"path": "systems/app/docs/a.md", "baseSha": "", "content": "# A\n"},
		map[string]any{"path": "systems/app/docs/b.md", "baseSha": "", "content": "# B\n"},
	}
	req := map[string]any{"repo": "team", "fieldManager": "console:doc-chat", "reasonRef": "test:batch", "files": files, "dryRun": true}
	code, preview := f.call(t, "POST", "/v1/design-docs/apply-batch", req, designEditorSubject)
	if code != 200 || preview["review"] == nil {
		t.Fatalf("batch preview: %d %v", code, preview)
	}
	before := len(f.plans(t))
	req["dryRun"], req["decision"], req["review"] = false, "allow", preview["review"]
	code, out := f.call(t, "POST", "/v1/design-docs/apply-batch", req, designEditorSubject)
	if code != 200 || len(out["results"].([]any)) != 2 {
		t.Fatalf("batch apply: %d %v", code, out)
	}
	refs, _ := out["changePlans"].([]any)
	if len(refs) != 1 {
		t.Fatalf("expected one coalesced ChangePlan, got %v", out["changePlans"])
	}
	plans := f.plans(t)
	if len(plans) != before+1 {
		t.Fatalf("batch created %d plans, want 1 (total %d)", len(plans)-before, len(plans))
	}
	var plan lc.Plan
	for _, p := range plans {
		for _, r := range p.Reports {
			if strings.HasPrefix(r, "Report/global/diff-") && strings.Contains(strings.Join(p.Changes, " "), "systems/app/docs/a.md") {
				plan = p
			}
		}
	}
	if len(plan.Changes) < 2 {
		t.Fatalf("coalesced plan changes missing batch revisions: %+v", plan.Changes)
	}
	diffCount := 0
	for _, r := range plan.Reports {
		if strings.HasPrefix(r, "Report/global/diff-") {
			diffCount++
		}
	}
	if diffCount != 2 {
		t.Fatalf("expected two DiffReports on coalesced plan, got %v", plan.Reports)
	}
}

func TestWaitingStateWavesIntegrationGateAndCoalescing(t *testing.T) {
	f := newDocFeatureFixture(t, map[string]string{
		"systems/app/docs/start.md": "# App\n",
		"systems/b/docs/start.md":   "# B\n",
		"systems/c/docs/start.md":   "# C\n",
	})
	for _, name := range []string{"app", "b", "c"} {
		f.seedSystem(t, name)
	}
	f.write(t, lc.Body("RuleScheme", "global", "sync_flow_policy", map[string]any{
		"type": "rule", "enabled": true,
		"syncFlow": map[string]any{
			"maxSyncing": 1, "order": "fifo",
			"waves": []any{
				map[string]any{"id": "dev", "targets": []any{"app"}, "gate": "all_insync"},
				map[string]any{"id": "integration", "targets": []any{"b"}, "gate": "integration_acceptance"},
			},
		},
	}, nil, 0))
	if g, gerr := f.life.graph(f.ctx()); gerr != nil || g.SyncFlowPolicy("app") == nil {
		var obj *repository.Object
		if g != nil {
			obj = g.Object("RuleScheme/global/sync_flow_policy")
		}
		t.Fatalf("sync policy not resolved: %v obj=%v", gerr, obj)
	}
	// Batch change across three systems → three waiting plans (one per system), no dispatch.
	files := []any{
		map[string]any{"path": "systems/app/docs/a.md", "baseSha": "", "content": "# A\n"},
		map[string]any{"path": "systems/b/docs/b.md", "baseSha": "", "content": "# B2\n"},
		map[string]any{"path": "systems/c/docs/c.md", "baseSha": "", "content": "# C2\n"},
	}
	req := map[string]any{"repo": "team", "fieldManager": "console:doc-chat", "reasonRef": "test:waves", "files": files, "dryRun": true}
	code, preview := f.call(t, "POST", "/v1/design-docs/apply-batch", req, designEditorSubject)
	if code != 200 {
		t.Fatalf("preview: %d %v", code, preview)
	}
	req["dryRun"], req["decision"], req["review"] = false, "allow", preview["review"]
	code, out := f.call(t, "POST", "/v1/design-docs/apply-batch", req, designEditorSubject)
	if code != 200 {
		t.Fatalf("batch: %d %v", code, out)
	}
	states, _ := lc.Statuses(f.ctx(), f.repo)
	for _, name := range []string{"app", "b", "c"} {
		if states[name].State != "waiting" {
			t.Fatalf("%s should be waiting: %+v", name, states[name])
		}
	}
	if f.runner.calls != 0 {
		t.Fatal("waiting state dispatched a run")
	}
	// Coalesce another revision for app while waiting: same waiting plan, pending count grows.
	req2 := map[string]any{"repo": "team", "fieldManager": "console:doc-chat", "reasonRef": "test:wave2",
		"files": []any{map[string]any{"path": "systems/app/docs/a2.md", "baseSha": "", "content": "# A2\n"}}, "dryRun": true}
	code, preview2 := f.call(t, "POST", "/v1/design-docs/apply-batch", req2, designEditorSubject)
	if code != 200 {
		t.Fatal(code, preview2)
	}
	req2["dryRun"], req2["decision"], req2["review"] = false, "allow", preview2["review"]
	if code, out = f.call(t, "POST", "/v1/design-docs/apply-batch", req2, designEditorSubject); code != 200 {
		t.Fatal(code, out)
	}
	states, _ = lc.Statuses(f.ctx(), f.repo)
	if states["app"].State != "waiting" {
		t.Fatalf("app left waiting before scheduler: %+v", states["app"])
	}
	plans := f.plans(t)
	for _, p := range plans {
		if p.Loop != nil && p.Loop.State == "waiting" && p.Loop.System == "app" {
			if len(p.Loop.Pending) != 2 {
				t.Fatalf("pending revisions not coalesced: %+v", p.Loop.Pending)
			}
			if p.Wave != "dev" || p.Loop.QueuePosition == 0 {
				t.Fatalf("missing wave/queue metadata: wave=%q queue=%d", p.Wave, p.Loop.QueuePosition)
			}
		}
	}
	// Schedule: only app (wave dev) is admitted.
	promoted, err := f.life.Schedule()
	if err != nil || len(promoted) != 1 {
		t.Fatalf("schedule 1: %v %v", promoted, err)
	}
	states, _ = lc.Statuses(f.ctx(), f.repo)
	if states["app"].State != "syncing" || states["b"].State != "waiting" || states["c"].State != "waiting" {
		t.Fatalf("unexpected states after schedule1: %+v", states)
	}
	if p := findPlan(t, f, promoted[0]); p.Wave != "dev" || p.Loop.Wave != "dev" || len(p.Changes) < 2 {
		t.Fatalf("promoted plan wave/changes: %+v", p)
	}
	// app converges → b (wave integration) admitted; c (final) still gated by wave1 insync.
	f.finishSystem(t, "app")
	promoted, err = f.life.Schedule()
	if err != nil || len(promoted) != 1 {
		t.Fatalf("schedule 2: %v %v", promoted, err)
	}
	states, _ = lc.Statuses(f.ctx(), f.repo)
	if states["b"].State != "syncing" || states["c"].State != "waiting" {
		t.Fatalf("unexpected states after schedule2: %+v", states)
	}
	// b converges, but integration gate requires an AcceptanceReport → c stays waiting.
	f.finishSystem(t, "b")
	promoted, err = f.life.Schedule()
	if err != nil || len(promoted) != 0 {
		t.Fatalf("schedule 3 should be gated: %v %v", promoted, err)
	}
	if _, err := report.Record(f.ctx(), f.repo, report.Spec{
		Type: report.TypeAcceptance, System: "b", Outcome: "passed", Summary: "集成验收通过",
	}); err != nil {
		t.Fatal(err)
	}
	promoted, err = f.life.Schedule()
	if err != nil || len(promoted) != 1 {
		t.Fatalf("schedule 4: %v %v", promoted, err)
	}
	states, _ = lc.Statuses(f.ctx(), f.repo)
	if states["c"].State != "syncing" {
		t.Fatalf("c not promoted after gate: %+v", states["c"])
	}
	p := findPlan(t, f, promoted[0])
	if p.Wave != "final" || p.Loop.Wave != "final" {
		t.Fatalf("final wave metadata: %+v %+v", p.Wave, p.Loop)
	}
}

func findPlan(t *testing.T, f *docFeatureFixture, receipt string) lc.Plan {
	t.Helper()
	for _, p := range f.plans(t) {
		if p.Receipt == receipt {
			return p
		}
	}
	t.Fatalf("plan %s not found", receipt)
	return lc.Plan{}
}

func TestEnvironmentDocumentsReferencedAndSystemStatusAnnotation(t *testing.T) {
	f := newDocFeatureFixture(t, map[string]string{
		"systems/app/docs/env-dev.md":               "---\nsystem: app\ndocType: Desc\nenvironment: dev\n---\n# Dev\n",
		"systems/app/docs/env-test.md":              "---\nsystem: app\ndocType: Desc\nenvironment: test\n---\n# Test env\n",
		"systems/app/docs/env-test.md.metadatainfo": "status: reference\ndocScope: devops\nenvironments:\n  - test\n",
	})
	f.seedSystem(t, "app",
		map[string]any{"name": "dev"},
		map[string]any{"name": "test"},
		map[string]any{"name": "prod"},
	)
	// Reference devops env doc is exposed with status and metadata.
	code, doc := get(t, f.ts, "/v1/design-docs/team/systems/app/docs/env-test.md")
	if code != 200 || doc["status"] != "reference" || doc["effectiveStatus"] != "reference" || doc["docScope"] != "devops" {
		t.Fatalf("env doc status: %d %v", code, doc)
	}
	envs, _ := doc["environments"].([]any)
	if len(envs) != 1 || envs[0] != "test" {
		t.Fatalf("env doc environments: %v", doc)
	}
	// Trigger a plan via document apply; plan references environment docs.
	code, body := f.call(t, "POST", "/v1/design-docs/apply", map[string]any{
		"repo": "team", "path": "systems/app/docs/guide.md", "baseSha": "",
		"content": "# Guide\n", "fieldManager": "console:editor", "reasonRef": "test:env",
	}, designEditorSubject)
	if code != 200 || body["diffReport"] == nil {
		t.Fatalf("apply: %d %v", code, body)
	}
	plans := f.plans(t)
	var latest lc.Plan
	for _, p := range plans {
		if p.Loop != nil && p.Loop.State == "syncing" && len(p.Environments) > 0 {
			latest = p
		}
	}
	if len(latest.Environments) != 3 {
		t.Fatalf("plan environments not referenced: %+v", latest.Environments)
	}
	byName := map[string]lc.EnvironmentStatus{}
	for _, env := range latest.Environments {
		byName[env.Name] = env
	}
	if byName["dev"].Status != "synced" || len(byName["dev"].Docs) != 1 || !strings.HasSuffix(byName["dev"].Docs[0], "/systems/app/docs/env-dev.md") {
		t.Fatalf("dev env: %+v", byName["dev"])
	}
	if byName["test"].Status != "synced" || !byName["test"].Reference || byName["test"].DocScope != "devops" || len(byName["test"].Docs) != 1 || !strings.HasSuffix(byName["test"].Docs[0], "/systems/app/docs/env-test.md") {
		t.Fatalf("test env: %+v", byName["test"])
	}
	if byName["prod"].Status != "pending" || len(byName["prod"].Docs) != 0 {
		t.Fatalf("prod env: %+v", byName["prod"])
	}
	// System status (GET concepts graph) carries multi-environment annotation.
	repoObj, err := f.repo.Get(f.ctx(), "ChangePlan", latest.Loop.System, "change-"+latest.Digest[:24])
	if err != nil {
		t.Fatal(err)
	}
	_ = repoObj
	states, err := lc.Statuses(f.ctx(), f.repo)
	if err != nil || len(states["app"].Environments) != 3 || states["app"].Environments[0].Name != "dev" {
		t.Fatalf("system env status: %+v %v", states["app"], err)
	}
	// Updating the reference env doc does not create a new plan.
	before := len(f.plans(t))
	code, _ = f.call(t, "POST", "/v1/design-docs/apply", map[string]any{
		"repo": "team", "path": "systems/app/docs/env-test.md", "baseSha": doc["sha"],
		"content":      "---\nsystem: app\ndocType: Desc\nenvironment: test\n---\n# Test env updated\n",
		"fieldManager": "console:editor", "reasonRef": "test:env-ref",
	}, designEditorSubject)
	if code != 200 || len(f.plans(t)) != before {
		t.Fatalf("reference env doc triggered plan: %d %v -> %d", code, code, len(f.plans(t)))
	}
}

var _ = json.Marshal
var _ = http.StatusOK
