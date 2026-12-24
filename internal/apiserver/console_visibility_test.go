package apiserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/usersys"
)

func TestConsoleVisibility(t *testing.T) {
	sch := testSchemeRaw(t, `apiVersion: core/v1
kind: Scheme
metadata: {name: default, scope: builtin}
spec:
  version: core/v1
  scopes: [{name: sales, system: host, workbench: true}]
  kinds:
    - {kind: ServiceDesc, storage: systems/<name>/system.yaml}
    - {kind: Agent, storage: global/agents/<name>/agent.yaml}
    - {kind: User, storage: global/users/<name>.yaml}
`)
	objects := &fakeObjSrc{objs: []*repository.Object{
		{Kind: "ServiceDesc", Scope: "orders", Name: "orders", Content: []byte("spec: {domains: [devops, sales]}")},
		{Kind: "ServiceDesc", Scope: "billing", Name: "billing", Content: []byte("spec: {domains: [devops, sales]}")},
		{Kind: "Agent", Scope: "global", Name: "builder", Content: []byte("spec: {eventScopes: [develop]}")},
		{Kind: "Agent", Scope: "global", Name: "monitor", Content: []byte("spec: {eventScopes: [devops]}")},
		{Kind: "Agent", Scope: "global", Name: "general", Content: []byte("spec: {eventScopes: []}")},
	}}
	perm := permission.NewLoadedSystem()
	if err := perm.LoadObjects([]permission.ObjectDoc{
		{Kind: "Role", Scope: "global", Name: "single", Content: []byte("spec: {permissions: [{scope: 'systems/orders/*', actions: [read]}]}")},
		{Kind: "Role", Scope: "global", Name: "ops", Content: []byte("spec: {permissions: [{scope: global, actions: [read]}, {scope: 'systems/devops/*', actions: [read]}]}")},
		{Kind: "Role", Scope: "global", Name: "host", Content: []byte("spec: {permissions: [{scope: 'systems/host/*', actions: [read]}]}")},
		{Kind: "Group", Scope: "global", Name: "team", Content: []byte("spec: {roles: [role/global/single]}")},
	}); err != nil {
		t.Fatal(err)
	}
	acct := usersys.Account{User: "user/global/demo"}
	ledger := usersys.New(usersys.WithConnectorAuth(&workbenchDirectory{}))
	h := New(sch, objects, nil, nil, nil, nil, nil, nil, nil, WithPerm(perm), WithAuthRequired(true),
		WithUsers(ledger, newFakeUsersStore(), func(string) usersys.Expectation {
			return usersys.Expectation{ConnectorRefs: []string{"connector:connectops-ldap:user-auth"}}
		}, func(string) *usersys.Account { return &acct }),
		WithUserPortal(func(context.Context) (usersys.Portal, error) {
			return usersys.Portal{Type: "ldap", Action: "attach", Connector: "connectops-ldap"}, nil
		}, nil))
	var cookie *http.Cookie
	get := func(path string, status int) string {
		t.Helper()
		req := httptest.NewRequest("GET", "/v1/"+path, nil)
		if cookie != nil {
			req.AddCookie(cookie)
		}
		req.Header.Set(SubjectHeader, `{"user":"user/global/demo","roles":["global/admin"]}`)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s got %d, want %d", path, w.Code, status)
		}
		return w.Body.String()
	}
	get("system-facets", 401)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("POST", "/v1/users/login", strings.NewReader(`{"user":"demo","cred":"directory-test"}`)))
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	cookie = w.Result().Cookies()[0]
	facets := func(scopes, systems int) systemFacets {
		t.Helper()
		var f systemFacets
		if err := json.Unmarshal([]byte(get("system-facets", 200)), &f); err != nil || f.Scopes == nil || len(f.Scopes) != scopes || len(f.Systems) != systems {
			t.Fatalf("scope/system visibility: %+v %v", f, err)
		}
		return f
	}
	if !facets(0, 0).Restricted {
		t.Fatal("unassigned user received full shell")
	}
	get("user-system/directory", 403)
	get("chat/sessions", 403)
	get("stream", 403)
	get("users/me", 200)
	get("objects/Agent/monitor?scope=global", 404)
	get("objects/Agent/global/monitor", 404)
	get("objects/ServiceDesc/orders?scope=orders", 404)
	for _, path := range []string{"objects/Agent?limit=1", "objects/ServiceDesc", "object-refs?view=browse&kind=Agent", "object-refs?view=browse&kind=ServiceDesc", "snapshot?fields=objects&objectKinds=Agent,ServiceDesc"} {
		body := get(path, 200)
		if strings.Contains(body, "monitor") || strings.Contains(body, "orders") || strings.Contains(body, "builder") {
			t.Fatalf("%s leaked results: %s", path, body)
		}
	}
	acct.Groups = []string{"group/global/team"}
	if len(facets(0, 1).Systems["orders"].Scopes) != 2 {
		t.Fatal("system membership lost")
	}
	get("objects/ServiceDesc/orders?scope=orders", 200)
	get("objects/ServiceDesc/billing?scope=billing", 404)
	acct.Roles = []string{"role/global/ops"}
	f := facets(1, 1)
	if f.Scopes[0].Name != "devops" || !f.WorkflowRead {
		t.Fatal(f)
	}
	get("objects/Agent/global/monitor", 200)
	get("objects/Agent/global/builder", 404)
	for _, path := range []string{"objects/Agent?limit=1", "object-refs?view=browse&kind=Agent", "snapshot?fields=objects"} {
		body := get(path, 200)
		if !strings.Contains(body, "monitor") || strings.Contains(body, "builder") || strings.Contains(body, "general") || strings.Contains(body, "billing") {
			t.Fatalf("unexpected view %s %s", path, body)
		}
	}
	acct.Groups = nil
	acct.Roles = []string{"role/global/host"}
	if facets(1, 0).Scopes[0].Name != "sales" {
		t.Fatal("host permission missing")
	}
	acct.Roles = []string{permission.DefaultAdmin}
	if facets(5, 2).Restricted {
		t.Fatal("administrator restricted")
	}
	get("objects/Agent/global/builder", 200)
	if !strings.Contains(get("snapshot?fields=objects", 200), "billing") {
		t.Fatal("shared snapshot mutated")
	}
	acct.Roles = nil
	facets(0, 0)
	get("objects/Agent/global/monitor", 404)
}
