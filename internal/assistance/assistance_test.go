package assistance

import (
	"context"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

func report(name, target, source string, version int, status string) Report {
	return Report{Name: name, Scope: source, Ref: KindAssistantReport + "/" + source + "/" + name,
		Spec: Spec{Target: target, Source: source, Version: version, Status: status, Summary: "assist " + target}}
}

func TestParseAndValidateSpec(t *testing.T) {
	raw := []byte("apiVersion: core/v1\nkind: AssistantReport\nmetadata: {scope: sso, name: r1}\nspec:\n  target: users\n  source: sso\n  version: 2\n  status: pending\n  summary: SSO 联调失败\n")
	got, ok := Parse(raw)
	if !ok || got.Target != "users" || got.Source != "sso" || got.Version != 2 || got.Status != StatusPending {
		t.Fatalf("parse=%+v ok=%v", got, ok)
	}
	cfg := scheme.AssistanceConfig{MaxVersion: 10}
	if err := ValidateSpec(got, cfg); err != nil {
		t.Fatal(err)
	}
	got.Version = 11
	if err := ValidateSpec(got, cfg); err == nil || !strings.Contains(err.Error(), "超过上限 10") {
		t.Fatalf("max version not rejected: %v", err)
	}
	got.Version = 0
	if err := ValidateSpec(got, cfg); err == nil {
		t.Fatal("non-positive version accepted")
	}
	got.Version = 1
	got.Target = got.Source
	if err := ValidateSpec(got, cfg); err == nil {
		t.Fatal("self assistance accepted")
	}
	got.Target = "users"
	got.Priority = "urgent"
	if err := ValidateSpec(got, cfg); err == nil {
		t.Fatal("unknown priority accepted")
	}
}

func TestValidateReportMonotonicAndCycle(t *testing.T) {
	existing := []Report{report("r1", "users", "sso", 1, StatusPending)}
	if err := ValidateReport(existing, report("r2", "users", "sso", 2, StatusPending)); err != nil {
		t.Fatalf("increasing version rejected: %v", err)
	}
	if err := ValidateReport(existing, report("r2", "users", "sso", 1, StatusPending)); err == nil || !strings.Contains(err.Error(), "严格递增") {
		t.Fatalf("equal version accepted: %v", err)
	}
	if err := ValidateReport(existing, report("r1", "users", "sso", 1, StatusCompleted)); err != nil {
		t.Fatalf("same report completion must be allowed: %v", err)
	}
	// Target depends on source; adding the reverse edge closes a cycle.
	back := []Report{report("r1", "b", "a", 1, StatusPending), report("r2", "c", "b", 1, StatusPending)}
	err := ValidateReport(back, report("r3", "a", "c", 1, StatusPending))
	if err == nil || !strings.Contains(err.Error(), "成环") || !strings.Contains(err.Error(), "a → c → b → a") {
		t.Fatalf("cycle not reported deterministically: %v", err)
	}
	if cycle := FindCycle(map[string][]string{"b": {"a"}, "a": {"b"}}); len(cycle) != 3 || cycle[0] != "a" || cycle[2] != "a" {
		t.Fatalf("cycle=%v", cycle)
	}
}

func TestResolveCumulativeAndPending(t *testing.T) {
	reports := []Report{
		report("p1", "users", "sso", 1, StatusPending),
		report("p2", "users", "sso", 2, StatusPending),
		report("p3", "users", "sso", 1, StatusCompleted),
	}
	st := Resolve(reports, nil, nil)
	if deps := st.Pending["users"]; len(deps) != 1 || deps[0].Version != 2 || deps[0].System != "sso" || deps[0].Report == "" {
		t.Fatalf("pending=%+v", st.Pending)
	}
	if st.Obligations["sso"] != 2 {
		t.Fatalf("obligations=%+v", st.Obligations)
	}
	// A later version completes first and satisfies all lower pending versions.
	reports = append(reports, report("p4", "users", "sso", 2, StatusCompleted))
	st = Resolve(reports, nil, nil)
	if len(st.Pending["users"]) != 0 || st.Obligations["sso"] != 0 {
		t.Fatalf("completed version 2 did not satisfy lower versions: %+v %+v", st.Pending, st.Obligations)
	}
	// Completed plan version satisfies pending edges from that source.
	reports = []Report{report("p1", "users", "sso", 1, StatusPending), report("p2", "users", "sso", 2, StatusPending)}
	st = Resolve(reports, map[string]int{"sso": 2}, nil)
	if len(st.Pending["users"]) != 0 {
		t.Fatalf("completed plan version did not satisfy: %+v", st.Pending)
	}
	st = Resolve(reports, map[string]int{"sso": 1}, nil)
	if deps := st.Pending["users"]; len(deps) != 1 || deps[0].Version != 2 {
		t.Fatalf("only v2 should remain: %+v", deps)
	}
}

func TestResolveSkipAndDeterminism(t *testing.T) {
	reports := []Report{
		report("p1", "users", "sso", 1, StatusPending),
		report("p2", "users", "sso", 1, StatusPending),
		report("p3", "users", "pay", 1, StatusPending),
	}
	skip := func(r Report) bool { return r.Source == "pay" }
	st := Resolve(reports, nil, skip)
	deps := st.Pending["users"]
	if len(deps) != 1 || deps[0].System != "sso" || deps[0].Report != KindAssistantReport+"/sso/p1" {
		t.Fatalf("deterministic pending=%+v", deps)
	}
	if again := Resolve(reports, nil, skip); again.Pending["users"][0] != deps[0] {
		t.Fatal("resolution not deterministic")
	}
	if st := Resolve([]Report{report("c1", "a", "b", 1, StatusPending), report("c2", "b", "a", 1, StatusPending)}, nil, nil); len(st.Cycle) == 0 {
		t.Fatal("cycle missing")
	}
}

func TestEvaluateAccessPolicy(t *testing.T) {
	usersScopes := []string{"users", "media"}
	perm := permission.NewLoadedSystem()
	if err := perm.LoadObjects([]permission.ObjectDoc{
		{Kind: schemelib.KindRole, Name: "source-writer", Scope: "global", Content: []byte(`apiVersion: core/v1
kind: Role
metadata: {name: source-writer, scope: global}
spec:
  permissions:
    - {scope: "systems/sso/*", actions: [write]}
`)},
		{Kind: schemelib.KindRole, Name: "team-writer", Scope: "global", Content: []byte(`apiVersion: core/v1
kind: Role
metadata: {name: team-writer, scope: global}
spec:
  permissions:
    - {scope: "systems/media/*", actions: [write]}
`)},
		{Kind: schemelib.KindRole, Name: "target-writer", Scope: "global", Content: []byte(`apiVersion: core/v1
kind: Role
metadata: {name: target-writer, scope: global}
spec:
  permissions:
    - {scope: "systems/users/*", actions: [write]}
`)},
	}); err != nil {
		t.Fatal(err)
	}
	admin := &permission.Subject{User: "root", Roles: []string{"global/admin"}}
	if d := EvaluateAccess(admin, perm, "users", usersScopes, "", false); !d.Direct {
		t.Fatalf("default admin must direct: %+v", d)
	}
	owner := &permission.Subject{User: "u1", Roles: []string{"source-writer"}}
	if d := EvaluateAccess(owner, perm, "users", usersScopes, "", false); d.Direct || d.Action != ActionProposal {
		t.Fatalf("no target permission must require proposal: %+v", d)
	}
	if d := EvaluateAccess(owner, perm, "sso", []string{"sso"}, "", false); !d.Direct {
		t.Fatalf("system scope write must direct: %+v", d)
	}
	writer := &permission.Subject{User: "u2", Roles: []string{"target-writer"}}
	if d := EvaluateAccess(writer, perm, "users", usersScopes, "", false); !d.Direct {
		t.Fatalf("target write permission must direct: %+v", d)
	}
	groupWriter := &permission.Subject{User: "u3", Roles: []string{"team-writer"}}
	if d := EvaluateAccess(groupWriter, perm, "users", usersScopes, "", false); !d.Direct {
		t.Fatalf("ancestor system write must direct: %+v", d)
	}
	if d := EvaluateAccess(owner, perm, "users", usersScopes, "Workflow/media/release", false); !d.Direct {
		t.Fatalf("ancestor-scope workflow must direct: %+v", d)
	}
	if d := EvaluateAccess(owner, perm, "users", usersScopes, "Workflow/other/release", false); d.Direct {
		t.Fatalf("other-group workflow must not direct: %+v", d)
	}
	if d := EvaluateAccess(owner, perm, "framework", []string{"framework", "media"}, "", true); !d.Direct || !d.DirectEdit {
		t.Fatalf("directEdit exception must direct: %+v", d)
	}
	if d := EvaluateAccess(nil, perm, "users", usersScopes, "", false); d.Direct {
		t.Fatalf("nil subject must not direct: %+v", d)
	}
}

func TestValidatorMaxVersionAndCycle(t *testing.T) {
	sch, err := scheme.Load([]byte(`apiVersion: core/v1
kind: Scheme
metadata: {name: test, scope: builtin}
spec:
  version: core/v1
  kinds:
    - {kind: Scheme, builtin: true, storage: core/scheme.yaml}
  runtime:
    assistance: {maxVersion: 3, autoApprove: true}
`))
	if err != nil {
		t.Fatal(err)
	}
	cfg := sch.AssistanceConfig()
	if cfg.MaxVersion != 3 || !cfg.AutoApprove {
		t.Fatalf("runtime assistance=%+v", cfg)
	}
	src := &memoryReports{}
	v := Validator(src, sch)
	raw := func(name, target, source string, version int) []byte {
		return []byte("apiVersion: core/v1\nkind: AssistantReport\nmetadata: {scope: " + source + ", name: " + name + "}\nspec:\n  target: " + target + "\n  source: " + source + "\n  version: " + itoa(version) + "\n  status: pending\n  summary: s\n")
	}
	if err := v(raw("r1", "users", "sso", 4)); err == nil || !strings.Contains(err.Error(), "超过上限 3") {
		t.Fatalf("max version through validator: %v", err)
	}
	if err := v(raw("r1", "users", "sso", 1)); err != nil {
		t.Fatal(err)
	}
	src.add("sso", "r1", "users", "sso", 1, StatusPending)
	if err := v(raw("r2", "users", "sso", 1)); err == nil || !strings.Contains(err.Error(), "严格递增") {
		t.Fatalf("monotonic through validator: %v", err)
	}
	src.add("other", "r3", "sso", "other", 1, StatusPending)
	if err := v(raw("r4", "other", "sso", 2)); err == nil || !strings.Contains(err.Error(), "成环") {
		t.Fatalf("cycle through validator: %v", err)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

type memoryReports struct{ objs []*repository.Object }

func (m *memoryReports) List(_ context.Context, kind, _ string) ([]*repository.Object, error) {
	var out []*repository.Object
	for _, o := range m.objs {
		if o.Kind == kind {
			out = append(out, o)
		}
	}
	return out, nil
}

func (m *memoryReports) add(scope, name, target, source string, version int, status string) {
	spec := report(name, target, source, version, status).Spec
	m.objs = append(m.objs, Body(scope, name, spec))
}
