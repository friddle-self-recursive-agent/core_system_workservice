package apply

import (
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

const scopeAdmitScheme = `apiVersion: core/v1
kind: Scheme
metadata: {name: t, scope: builtin}
spec:
  version: t
  kinds:
    - {kind: Scheme, builtin: true, storage: core/scheme.yaml}
    - {kind: Agent, builtin: true, storage: global/agents/<name>/agent.yaml, spec: {eventScopes: "?[]scopePattern"}}
    - {kind: ServiceDesc, builtin: true, storage: systems/<name>/system.yaml, spec: {}}
    - {kind: Metrics, builtin: true, storage: global/metrics/<name>.yaml, spec: {}}
  scopes:
    - name: business
      bindings:
        - kind: Metrics
          required: [revenue, customers]
          defaults: {currency: CNY}
`

func scopeAdmitEngine(t *testing.T) *Engine {
	t.Helper()
	sch, err := scheme.Load([]byte(scopeAdmitScheme))
	if err != nil {
		t.Fatalf("scheme: %v", err)
	}
	return &Engine{Sch: sch}
}

func TestAdmitScopeRejectsUnregisteredEventScope(t *testing.T) {
	e := scopeAdmitEngine(t)
	o := &repository.Object{Kind: "Agent", Scope: "global", Name: "a",
		Content: []byte("apiVersion: core/v1\nkind: Agent\nmetadata: {name: a, scope: global}\nspec: {eventScopes: [\"business/*\", \"nosuch/*\"]}\n")}
	err := e.admitScope(o)
	if err == nil || !strings.Contains(err.Error(), "eventScopes") {
		t.Fatalf("未注册 eventScope 应拒绝: %v", err)
	}
	o.Content = []byte("apiVersion: core/v1\nkind: Agent\nmetadata: {name: a, scope: global}\nspec: {eventScopes: [\"business/*\", \"devops/**\"]}\n")
	if err := e.admitScope(o); err != nil {
		t.Fatalf("在册 eventScope 应放行: %v", err)
	}
}

func TestAdmitScopeBindingRequiredAndDefaults(t *testing.T) {
	e := scopeAdmitEngine(t)
	o := &repository.Object{Kind: "Metrics", Scope: "business", Name: "m",
		Content: []byte("apiVersion: core/v1\nkind: Metrics\nmetadata: {name: m, scope: business}\nspec: {revenue: 10}\n")}
	err := e.admitScope(o)
	if err == nil || !strings.Contains(err.Error(), "customers") {
		t.Fatalf("缺商业字段应拒绝: %v", err)
	}
	o.Content = []byte("apiVersion: core/v1\nkind: Metrics\nmetadata: {name: m, scope: business}\nspec: {revenue: 10, customers: 3}\n")
	if err := e.admitScope(o); err != nil {
		t.Fatalf("必填齐应放行: %v", err)
	}
	if !strings.Contains(string(o.Content), "currency: CNY") {
		t.Fatalf("缺省值应注入写面内容: %s", o.Content)
	}
}

func TestAdmitScopeServiceDescScopeRef(t *testing.T) {
	e := scopeAdmitEngine(t)
	o := &repository.Object{Kind: "ServiceDesc", Scope: "devops", Name: "devops",
		Content: []byte("apiVersion: core/v1\nkind: ServiceDesc\nmetadata: {name: devops, scope: devops}\nspec: {scopeRef: nosuch}\n")}
	if err := e.admitScope(o); err == nil {
		t.Fatal("未注册 scopeRef 应拒绝")
	}
	o.Content = []byte("apiVersion: core/v1\nkind: ServiceDesc\nmetadata: {name: devops, scope: devops}\nspec: {scopeRef: devops, domains: [business]}\n")
	if err := e.admitScope(o); err != nil {
		t.Fatalf("在册 scopeRef/domains 应放行: %v", err)
	}
}

func TestAdmitScopeFrontmatterDocValidatesWithoutRewrite(t *testing.T) {
	e := scopeAdmitEngine(t)
	raw := []byte("---\nname: m\ndocType: Metrics\nscope: business\n---\nspec: {revenue: 1, customers: 2}\n")
	o := &repository.Object{Kind: "Metrics", Scope: "business", Name: "m", Content: append([]byte{}, raw...)}
	if err := e.admitScope(o); err != nil {
		t.Fatalf("frontmatter 必填齐应放行: %v", err)
	}
	if string(o.Content) != string(raw) {
		t.Fatalf("frontmatter 文档不应被缺省注入重排:\n%s", o.Content)
	}
	bad := []byte("---\nname: m\ndocType: Metrics\nscope: business\n---\nspec: {revenue: 1}\n")
	o.Content = append([]byte{}, bad...)
	if err := e.admitScope(o); err == nil || !strings.Contains(err.Error(), "customers") {
		t.Fatalf("frontmatter 缺字段应拒绝: %v", err)
	}
}
