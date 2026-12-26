package sessionchat

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apply"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

func TestSystemChatTemplateTracksScopedApplyAndRemoval(t *testing.T) {
	ctx := context.Background()
	decl, err := os.ReadFile("../setup/default_scheme.yaml")
	if err != nil {
		t.Fatal(err)
	}
	sch, err := scheme.Load(decl)
	if err != nil {
		t.Fatal(err)
	}
	repo, err := repository.OpenSQLite("", sch, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Close() })
	if _, err := sch.BindScopeSystem(scheme.ScopeDecl{Name: "sales-demo", System: "retail"}); err != nil {
		t.Fatal(err)
	}
	engine := apply.Engine{
		Sch: sch, Repo: repo, Perm: permission.NewLoadedSystem(),
		Subject: permission.Subject{User: "cored:test", Roles: []string{permission.DefaultAdmin}},
	}
	applyObj := func(o *repository.Object) int64 {
		t.Helper()
		if previous, err := repo.Get(ctx, o.Kind, o.Scope, o.Name); err == nil {
			o.ResourceVersion = previous.ResourceVersion
		}
		result, err := engine.Apply(ctx, o, apply.Options{FieldManager: "test"})
		if err != nil {
			t.Fatalf("apply %s/%s: %v", o.Kind, o.Name, err)
		}
		return result.RV
	}
	const templateDoc = `apiVersion: core/v1
kind: Template
metadata: {name: retail-chat, scope: global}
spec:
  appliesTo: servicedesc
  chatModes:
    - {mode: talk, level: %s}
    - {mode: task, level: optional}
    - {mode: doc-edit, level: disable}
`
	template := func(level string) *repository.Object {
		return &repository.Object{Kind: "Template", Name: "retail-chat", Scope: "global", Content: []byte(fmt.Sprintf(templateDoc, level))}
	}
	applyObj(template(scheme.RequireLevelMust))
	// Production installations also permit a system.yaml with metadata in
	// front matter and an embedded spec block in the Markdown body.
	service := &repository.Object{Kind: "ServiceDesc", Name: "retail", Scope: "retail", Content: []byte(`---
name: retail
docType: ServiceDesc
scope: retail
---
# Retail system

spec:
  chatModeTemplateRef: Template/global/retail-chat
`)}
	if _, _, err := repo.Write(ctx, service, "test", ""); err != nil {
		t.Fatal(err)
	}
	svc := New("", repo, nil)
	svc.ModeScopeOwner = func(scope string) string {
		if decl, ok := sch.LookupScope(scope); ok && decl.System != "" {
			return decl.System
		}
		return scope
	}
	svc.sessions()["sales-chat"] = &Session{ID: "sales-chat", Scope: "sales-demo/instance"}
	mux := http.NewServeMux()
	svc.Register(mux)
	readState := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/chat/sessions/sales-chat/state", nil))
		return rec
	}
	if rec := readState(); rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "必选对话模式 chat") {
		t.Fatalf("session hid the missing required mode: %d %s", rec.Code, rec.Body)
	}
	adapter := svc.modeAdapter()
	if _, err := adapter.Resolve(ctx, "sales-demo"); err == nil || !strings.Contains(err.Error(), "必选对话模式 chat") {
		t.Fatalf("missing required talk mode: %v", err)
	}
	stock, err := os.ReadFile("../../docs/chat-modes/talk/mode.yaml")
	if err != nil {
		t.Fatal(err)
	}
	talk := &repository.Object{Kind: "ChatMode", Scope: "sales-demo", Name: "chat-mode-talk",
		Content: []byte(strings.Replace(string(stock), "scope: global", "scope: sales-demo", 1))}
	rv := applyObj(talk)
	if rec := readState(); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"fixed":"chat"`) {
		t.Fatalf("session did not see the installed mode: %d %s", rec.Code, rec.Body)
	}
	route, err := adapter.Resolve(ctx, "sales-demo/instance")
	if err != nil || route.Fixed != ModeChat {
		t.Fatalf("instance did not inherit installed scoped talk mode: %+v %v", route, err)
	}
	for _, mode := range route.Modes {
		if mode.Name == ModeChat && (!mode.Enabled || mode.Level != "must") {
			t.Fatalf("template did not gate %+v", mode)
		}
		if mode.Name == ModeChatEdit && (mode.Enabled || mode.Level != "disable") {
			t.Fatalf("template did not gate %+v", mode)
		}
	}
	global, err := adapter.Resolve(ctx, "global")
	if err != nil || global.Fixed != "" || !global.Gate(ModeDocEdit, CapabilityDocEdit) {
		t.Fatalf("system template affected global defaults: %+v %v", global, err)
	}
	applyObj(template(scheme.RequireLevelOptional))
	if _, err := repo.Delete(talk.Kind, talk.Scope, talk.Name, rv, "test", ""); err != nil {
		t.Fatal(err)
	}
	route, err = adapter.Resolve(ctx, "sales-demo")
	if err != nil || route.Fixed != "" || route.Modes[0].Enabled || route.Gate(ModeChatEdit, CapabilityDocEdit) {
		t.Fatalf("optional removal did not restore the scoped prompt: %+v %v", route, err)
	}
}
