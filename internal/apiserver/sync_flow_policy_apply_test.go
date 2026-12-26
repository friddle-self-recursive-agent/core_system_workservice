package apiserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apply"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/draft"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionpolicy"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/setup"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

func TestApplyRuleSchemeSyncFlowPolicyUpdate(t *testing.T) {
	sch, err := scheme.Load(setup.DefaultScheme())
	if err != nil {
		t.Fatal(err)
	}
	sessionpolicy.Register(sch)
	ops, err := opslog.OpenSQLite("")
	if err != nil {
		t.Fatal(err)
	}
	defer ops.Close()
	repo, err := repository.OpenSQLite(t.TempDir()+"/docs.db", sch, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	engine := &apply.Engine{Sch: sch, Repo: repo, Bus: eventbus.NewBus(nil), Ops: ops, Perm: fixturePerm(t)}
	engine.SetSpecSemantics(schemelib.KindRuleScheme, sessionpolicy.Validator(repo, schemelib.KindRuleScheme))
	ts := httptest.NewServer(New(sch, repo, engine, draft.NewStore(nil), nil, nil, nil, nil, nil))
	defer ts.Close()

	content := `apiVersion: core/v1
kind: RuleScheme
metadata: {scope: global, name: sync_flow_policy}
spec:
  type: rule
  enabled: true
  syncFlow:
    maxSyncing: 1
    order: fifo
    waves: []
`
	payload := map[string]any{
		"kind": "RuleScheme", "scope": "global", "name": "sync_flow_policy",
		"content": content, "fieldManager": "test:syncflow",
	}
	code, body := postAuth(t, ts, "/v1/apply", payload)
	if code != http.StatusOK {
		t.Fatalf("create sync_flow_policy: %d %v", code, body)
	}
	updated := strings.Replace(content, "maxSyncing: 1", "maxSyncing: 2", 1)
	payload["resourceVersion"] = 1
	payload["content"] = updated
	code, body = postAuth(t, ts, "/v1/apply", payload)
	if code != http.StatusOK {
		t.Fatalf("update sync_flow_policy: %d %v", code, body)
	}
	if action, _ := body["action"].(string); action != "update" {
		t.Fatalf("update action = %v (%v)", body["action"], body)
	}
	ctx := repository.WithDocumentAccess(context.Background(), "test", func(_, _ string) bool { return true })
	obj, err := repo.Get(ctx, schemelib.KindRuleScheme, "global", "sync_flow_policy")
	if err != nil {
		t.Fatal(err)
	}
	var rule schemelib.RuleSchemeSpec[any]
	if err := repository.DecodeObjectSpec(obj.Content, &rule); err != nil {
		t.Fatal(err)
	}
	if rule.Type != "rule" || rule.SyncFlow == nil || !strings.Contains(string(obj.Content), "maxSyncing: 2") {
		t.Fatalf("sync_flow_policy not updated: %s", obj.Content)
	}
}
