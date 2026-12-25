package apiserver

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionchat"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func TestMentionVisibilityCacheAndResolve(t *testing.T) {
	sch := testSchemeRaw(t, `apiVersion: core/v1
kind: Scheme
metadata: {name: default, scope: builtin}
spec:
  version: core/v1
  scopes: [{name: core, system: core, workbench: true}]
  kinds:
    - {kind: ServiceDesc, storage: systems/<name>/system.yaml}
    - {kind: Agent, storage: global/agents/<name>/agent.yaml}
`)
	objects := &fakeObjSrc{objs: []*repository.Object{
		{Kind: "ServiceDesc", Scope: "orders", Name: "orders", ResourceVersion: 1, Content: []byte("spec: {serviceGroup: retail}")},
		{Kind: "ServiceDesc", Scope: "billing", Name: "billing", Content: []byte("spec: {serviceGroup: finance}")},
		{Kind: "Agent", Scope: "global", Name: "writer", Content: []byte("spec: {eventScopes: [core]}")},
		{Kind: "Agent", Scope: "global", Name: "hidden", Content: []byte("spec: {eventScopes: [devops]}")},
	}}
	perm := permission.NewLoadedSystem()
	load := func(system string) {
		t.Helper()
		err := perm.LoadObjects([]permission.ObjectDoc{
			{Kind: "Role", Scope: "global", Name: "limited", Content: []byte("spec: {permissions: [{scope: 'systems/core/*', actions: [read]}, {scope: 'systems/" + system + "/*', actions: [read]}]}")},
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	load("orders")
	const path = "systems/orders/docs/guide.md"
	docs, err := docrepo.NewSet("team=" + designDocRepo(t, map[string]string{
		path:                              "# Order details\n\n## Search\norchidlookup",
		"systems/billing/docs/private.md": "# Billing details\n\n## Search\norchidlookup",
	}))
	if err != nil {
		t.Fatal(err)
	}
	ix := contextidx.New(nil, nil)
	ix.UpsertDesignDoc("team", path, []byte("# Order details\n\n## Search\norchidlookup"))
	db, err := opslog.OpenSQLite("")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, system := range []string{"orders", "billing"} {
		if err := db.AppendApproval(opslog.ApprovalLog{Ts: time.Now(), Obj: "Proposal/" + system + "/release", ApprovalID: "decision-" + system, Decision: opslog.DecisionGranted, ResourceVersion: 1}); err != nil {
			t.Fatal(err)
		}
	}
	runs := &relRuns{st: workflow.RunState{Runs: []workflow.RunRecord{
		{Run: 42, Workflow: "release", WorkflowScope: "orders", SessionID: "ws42", Status: "running"},
		{Run: 43, Workflow: "release", WorkflowScope: "billing", SessionID: "ws43", Status: "running"},
	}}}
	ms := newMentionSearch(&deps{sch: sch, objects: objects, runs: runs, o: &options{perm: perm, designDocs: docs, approval: db, chat: &sessionchat.Service{Index: ix}}}, ix)
	calls := 0
	ms.register(mentionAdapter{keys: []string{"Example"}, aliases: "扩展", list: func(*mentionView) ([]mention, error) {
		calls++
		return []mention{{Kind: "Example", Name: "demo", Scope: "global", Ref: "Example/global/demo"}}, nil
	}, read: func(_ *mentionView, ref string) (mention, string, string) {
		return mention{Ref: ref}, "example body", "1"
	}})
	request := func(role, q string) *http.Request {
		r := withSubjectSource(httptest.NewRequest("GET", "/v1/context/find?view=mentions&k=50&q="+url.QueryEscape(q), nil), SubjectSourceSession)
		r.Header.Set(SubjectHeader, `{"user":"user/global/test","roles":["global/`+role+`"]}`)
		return r
	}
	query := func(role, q string) []mention {
		t.Helper()
		w := httptest.NewRecorder()
		ms.serve(w, request(role, q), "mentions")
		var result struct{ Hits []mention }
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
		return result.Hits
	}
	find := func(role, q, ref string) mention {
		t.Helper()
		hits := query(role, q)
		for _, m := range hits {
			if strings.Contains(m.Ref, ref) {
				return m
			}
		}
		t.Fatalf("missing %s for %s %s: %v", ref, role, q, hits[:min(len(hits), 3)])
		return mention{}
	}
	for q, want := range map[string]string{
		"@system": "ServiceDesc/orders/orders", "system/ord": "ServiceDesc/orders/orders", "系统：orders": "ServiceDesc/orders/orders",
		"agent": "Agent/global/writer", "Agent/global/wr": "Agent/global/writer", "@智能体 writer": "Agent/global/writer",
		"system/billing": "", "agent/hidden": "", "system/guide": "", "agent/g": "", "agent/orchidlookup": "",
	} {
		hits := query("limited", q)
		if want == "" && len(hits) != 0 || want != "" && (len(hits) != 1 || hits[0].Ref != want) {
			t.Fatalf("direct %q: %+v", q, hits)
		}
	}
	if calls != 0 {
		t.Fatal("explicit selectors loaded unrelated sources")
	}
	for _, q := range []string{"@agent", "@system"} {
		if hits := query("admin", q); len(hits) != 2 {
			t.Fatalf("admin %q: %+v", q, hits)
		}
	}
	for q, ref := range map[string]string{"扩展": "Example/global/demo", "system": "ServiceDesc/orders/orders", "文档": "DesignDoc/team/" + path, "agent": "Agent/global/writer", "worksession": "WorkSession/run-42/ws42", "workflow run": "Run/release/42", "审批": "decision-orders", "orchidlookup": "DesignDoc/team/" + path} {
		m := find("limited", q, ref)
		out, err := ms.resolve(request("limited", ""), sessionchat.Selection{}, []string{m.Ref})
		if err != nil || len(out.Sources) != 1 || out.Sources[0].Text == "" {
			t.Fatalf("resolve %v: %v", m, err)
		}
	}
	if calls != 1 {
		t.Fatalf("catalog rebuilt %d times", calls)
	}
	for _, ref := range []string{"ServiceDesc/billing/billing", "DesignDoc/team/systems/billing/docs/private.md", "Agent/global/hidden", "Run/release/43", "WorkSession/run-43/ws43", "decision-billing"} {
		m := find("admin", ref, ref)
		for _, hit := range query("limited", ref) {
			if hit.Ref == m.Ref {
				t.Fatalf("cross-principal hit for %s: %v", ref, hit)
			}
		}
		if _, err := ms.resolve(request("limited", ""), sessionchat.Selection{}, []string{m.Ref}); err == nil {
			t.Fatalf("forged %s accepted", m.Ref)
		}
	}
	if calls != 2 {
		t.Fatalf("expected two cache partitions, got %d", calls)
	}
	sel := sessionchat.Selection{Group: "retail", System: "orders"}
	objects.objs[0].Content = []byte("spec: {serviceGroup: retail, revision: latest}")
	out, err := ms.resolve(request("limited", ""), sel, []string{"ServiceDesc/orders/orders"})
	if err != nil || !strings.Contains(out.Sources[0].Text, "latest") {
		t.Fatalf("not a live read: %v %v", out, err)
	}
	if !out.AllowedRuns[42] || out.AllowedRuns[43] {
		t.Fatalf("wrong run grants: %v", out.AllowedRuns)
	}
	if _, err := ms.resolve(request("admin", ""), sel, []string{"ServiceDesc/billing/billing"}); err == nil {
		t.Fatal("cross-system reference accepted")
	}
	load("billing")
	find("limited", "system", "ServiceDesc/billing/billing")
	if len(query("limited", "system/orders")) != 0 {
		t.Fatal("stale direct selector grant")
	}
	find("limited", "billing", "ServiceDesc/billing/billing")
	if calls != 3 {
		t.Fatal("role reload did not invalidate cache")
	}
	if _, err := ms.resolve(request("limited", ""), sel, []string{"ServiceDesc/orders/orders"}); err == nil {
		t.Fatal("stale grant")
	}
}

// A new source controls where it appears without modifying the search loop.
func TestMentionAdapterPriority(t *testing.T) {
	sch := testSchemeRaw(t, `apiVersion: core/v1
kind: Scheme
metadata: {name: default, scope: builtin}
spec:
  version: core/v1
  kinds:
    - {kind: ServiceDesc, storage: systems/<name>/system.yaml}
`)
	ms := newMentionSearch(&deps{sch: sch, o: &options{}}, nil)
	rows := []mention{
		{Kind: "ChangePlan", Name: "earlier", Ref: "ChangePlan/orders/earlier", System: "orders"},
		{Kind: "Run", Name: "100", Ref: "Run/build/100", System: "orders", recent: 100},
		{Kind: "Doc", Name: "acceptance.md", Ref: "DesignDoc/team/orders/acceptance.md", System: "orders"},
		{Kind: "ServiceDesc", Name: "orders", Ref: "ServiceDesc/orders/orders", System: "orders"},
		{Kind: "Doc", Name: "architecture.md", Ref: "DesignDoc/team/orders/architecture.md", System: "orders"},
		{Kind: "Plugin", Name: "custom", Ref: "Plugin/orders/custom", System: "orders"},
	}
	ms.register(mentionAdapter{keys: []string{"Plugin"}, selector: "widget", priority: 12, list: func(*mentionView) ([]mention, error) { return rows, nil }})
	// Exercise the same adapter metadata enrichment as a live catalogue.
	ms.sources = ms.sources[len(ms.sources)-1:]
	items, err := ms.list(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	for q, want := range map[string]int{"@system": 3, "SYTEM ord": 3, "system/orders": 3, "widget:cus": 5} {
		hits := ms.find(items, sessionchat.Selection{}, q, 20)
		if len(hits) != 1 || hits[0].Ref != rows[want].Ref {
			t.Fatalf("direct selector %q mixed child objects: %+v", q, hits)
		}
		if hits := ms.find(items, sessionchat.Selection{System: "other"}, q, 20); len(hits) > 0 {
			t.Fatalf("selector %q leaked out-of-scope hits: %+v", q, hits)
		}
	}
	for _, query := range []string{"orders", "ord", "orders/"} {
		hits := ms.find(items, sessionchat.Selection{}, query, 2)
		if len(hits) != 2 || hits[0].Ref != rows[4].Ref || hits[1].Ref != rows[3].Ref {
			t.Fatalf("system query %q: %+v", query, hits)
		}
	}
	for q, want := range map[string]int{"": 5, "earlier": 0, "run": 1, "系统": 3, "文档": 4, "orders earlier": 0, "system/orders": 3, "DesignDoc/team/orders/acceptance.md": 2} {
		hits := ms.find(items, sessionchat.Selection{}, q, 1)
		if len(hits) != 1 || hits[0].Ref != rows[want].Ref {
			t.Fatalf("priority %q: %v", q, hits)
		}
	}
}
