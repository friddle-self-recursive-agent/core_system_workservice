// alias_admit_test.go —— Alias 声明面准入：目标引用形态、禁嵌套（Alias→Alias 拒绝）、
// 目标 kind 未注册拒绝；合法别名入库（concepts/alias.md）。
package apply

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

const aliasScheme = `apiVersion: core/v1
kind: Scheme
metadata: {name: test, scope: builtin}
spec:
  version: core/v1
  kinds:
    - {kind: Scheme, builtin: true, storage: core/scheme.yaml}
    - {kind: Alias, builtin: true, storage: global/aliases/<name>.yaml}
    - {kind: Provider, builtin: true, storage: global/providers/<name>.yaml}
  eventTypes:
    - {type: SystemChannel, source: core, defaultLevel: info, route: owner-workflow}
`

func newAliasWorld(t *testing.T) *world {
	t.Helper()
	sch, err := scheme.Load([]byte(aliasScheme))
	if err != nil {
		t.Fatalf("载入 scheme: %v", err)
	}
	dir := t.TempDir()
	ops, err := opslog.OpenSQLite(dir + "/ops.db")
	if err != nil {
		t.Fatalf("ops DB: %v", err)
	}
	t.Cleanup(func() { _ = ops.Close() })
	repo, err := repository.NewGit(dir, sch, &repository.Options{Ops: ops, WatchInterval: 10 * time.Millisecond})
	if err != nil {
		t.Fatalf("git 后端: %v", err)
	}
	t.Cleanup(func() { _ = repo.Close() })
	bus := eventbus.NewBus(&eventbus.Options{Ops: ops, DedupWindow: 50 * time.Millisecond})
	return &world{repo: repo, ops: ops, bus: bus, engine: &Engine{
		Sch: sch, Repo: repo, Bus: bus, Ops: ops,
		Perm:    permission.NewLoadedSystem(),
		Subject: permission.Subject{User: "agent:test", Roles: []string{permission.DefaultAdmin}},
	}}
}

func aliasContent(target string) []byte {
	return []byte(`apiVersion: core/v1
kind: Alias
metadata: {name: primary-model, scope: global}
spec:
  target: ` + target + `
`)
}

func TestAliasAdmit_Accepted(t *testing.T) {
	w := newAliasWorld(t)
	obj := &repository.Object{Kind: "Alias", Scope: "global", Name: "primary-model", Content: aliasContent("Provider/global/model-one")}
	if _, err := w.engine.Apply(context.Background(), obj, Options{FieldManager: "test:alias"}); err != nil {
		t.Fatalf("合法别名应入库: %v", err)
	}
	got, err := w.repo.Get(context.Background(), "Alias", "global", "primary-model")
	if err != nil || got == nil {
		t.Fatalf("入库后应可读: %v", err)
	}
}

func TestAliasAdmit_NestedRejected(t *testing.T) {
	w := newAliasWorld(t)
	obj := &repository.Object{Kind: "Alias", Scope: "global", Name: "outer", Content: aliasContent("Alias/global/inner")}
	_, err := w.engine.Apply(context.Background(), obj, Options{FieldManager: "test:alias"})
	if err == nil || !strings.Contains(err.Error(), "禁嵌套") {
		t.Fatalf("别名指别名应拒绝，got %v", err)
	}
}

func TestAliasAdmit_UnregisteredKindRejected(t *testing.T) {
	w := newAliasWorld(t)
	obj := &repository.Object{Kind: "Alias", Scope: "global", Name: "odd", Content: aliasContent("NotAKind/global/x")}
	_, err := w.engine.Apply(context.Background(), obj, Options{FieldManager: "test:alias"})
	if err == nil || !strings.Contains(err.Error(), "未注册") {
		t.Fatalf("目标 kind 未注册应拒绝，got %v", err)
	}
}

func TestAliasAdmit_MalformedTargetRejected(t *testing.T) {
	w := newAliasWorld(t)
	obj := &repository.Object{Kind: "Alias", Scope: "global", Name: "odd", Content: aliasContent("model-one")}
	_, err := w.engine.Apply(context.Background(), obj, Options{FieldManager: "test:alias"})
	if err == nil || !strings.Contains(err.Error(), "三段引用") {
		t.Fatalf("非 Kind/scope/name 目标应拒绝，got %v", err)
	}
}
