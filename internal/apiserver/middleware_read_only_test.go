package apiserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/usersys"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func TestReadOnlyRoleSession(t *testing.T) {
	perm := permission.NewLoadedSystem()
	if err := perm.LoadObjects([]permission.ObjectDoc{
		{Kind: "Role", Scope: "global", Name: "devops", Content: []byte("spec: {permissions: [{scope: global, actions: [read]}, {scope: 'systems/sample-resources/*', actions: [read]}]}")},
		{Kind: "Group", Scope: "global", Name: "observers", Content: []byte("spec: {roles: [role/global/devops]}")},
	}); err != nil {
		t.Fatal(err)
	}
	runLog := workflow.NewRunLog(&workflow.RunOptions{})
	runLog.StartRun(workflow.TriggerRecord{
		Seq: 1, Type: "SystemChannel", DedupKey: "reader:1", ReceivedAt: time.Now(),
		Route: "owner-workflow", Involved: "Document/core/guide",
	}, workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: "developer-loop"})
	run := runLog.State().Runs[0]
	titlePath := "/v1/workflows/runs/" + strconv.FormatInt(run.Run, 10) + "/title"
	acct := usersys.Account{User: "user/global/demo", Roles: []string{"role/global/devops"}}
	ledger := usersys.New(usersys.WithConnectorAuth(&workbenchDirectory{}))
	sch := testSchemeRaw(t, wfFaceFixture)
	sch.RegisterStorageSystem("sample-resources")
	objects := &fakeObjects{objs: []*repository.Object{{
		Kind: "Report", Scope: "sample-resources", Name: "report-1",
		Content: []byte(`kind: Report
metadata:
  name: report-1
  scope: sample-resources
  workshopId: evt-reader-test
  ref: WorkService/global/monitor
  workflowRef: Workflow/sample-resources/monitor
  runId: 1
  node: inspect
  at: "2026-01-01T00:00:00Z"
spec: {stream: devops, service: monitor, outcome: inspected}
`),
	}}}
	h := New(sch, objects, fakeWriteApplier{}, nil, fakeTriggers{}, runLog, nil, nil, nil,
		WithPerm(perm), WithAuthRequired(true),
		WithUsers(ledger, newFakeUsersStore(), func(string) usersys.Expectation {
			return usersys.Expectation{ConnectorRefs: []string{"connector:connectops-ldap:user-auth"}}
		}, func(string) *usersys.Account { return &acct }),
		WithUserPortal(func(context.Context) (usersys.Portal, error) {
			return usersys.Portal{Type: "ldap", Action: "attach", Connector: "connectops-ldap"}, nil
		}, nil))
	var cookie *http.Cookie
	request := func(method, path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: got %d, want %d", method, path, w.Code, want)
		}
		return w
	}
	request("GET", "/v1/workflows", "", 401)
	login := request("POST", "/v1/users/login", `{"user":"demo","cred":"directory-test"}`, 200)
	cookie = login.Result().Cookies()[0]
	request("GET", "/v1/workflows", "", 200)
	request("GET", "/v1/workflows/runs", "", 200)
	hasReport := func() bool {
		return strings.Contains(request("GET", "/v1/run-documents", "", 200).Body.String(), "evt-reader-test")
	}
	if !hasReport() {
		t.Fatal("reader cannot see the report")
	}
	acct.Roles = []string{"role/global/missing"}
	if hasReport() {
		t.Fatal("report still visible after removing the role")
	}
	request("POST", titlePath, `{"title":"changed"}`, 403)
	acct.Roles = []string{"role/global/devops"}
	request("POST", titlePath, `{"title":"changed"}`, 403)
	request("POST", "/v1/authorizations/check", `{"workflow":"example","action":"run"}`, 200)
	request("POST", "/v1/authorizations/grant", `{"workflow":"example","action":"run"}`, 403)
	request("PUT", "/v1/session-config", "{}", 403)
	request("DELETE", "/v1/authorizations/revoke", `{"workflow":"example"}`, 403)
	acct.Roles, acct.Groups = nil, []string{"group/global/observers"}
	if !hasReport() {
		t.Fatal("group reader cannot see the report")
	}
	request("POST", titlePath, `{"title":"changed"}`, 403)
	if runLog.State().Runs[0].Title != run.Title {
		t.Fatal("read-only session changed a run")
	}
	acct.Roles = []string{permission.DefaultAdmin}
	request("POST", titlePath, `{"title":"approved"}`, 200)
	acct.Roles = nil
	request("POST", titlePath, `{"title":"denied"}`, 403)
	if runLog.State().Runs[0].Title != "approved" {
		t.Fatal("role change not enforced")
	}
	request("POST", "/v1/users/logout", "", 200)
	request("GET", "/v1/workflows", "", 401)
}
