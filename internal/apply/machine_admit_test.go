// machine_admit_test.go —— #430 apply 闸 machine 声明面：Provider 子类型词形闸
// （未知 type fail-closed）+ remote 引用闸（指向 Provider 在册且 type=machine）。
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

const machineScheme = `apiVersion: core/v1
kind: Scheme
metadata: {name: test, scope: builtin}
spec:
  version: core/v1
  kinds:
    - {kind: Scheme, builtin: true, storage: core/scheme.yaml}
    - {kind: Provider, builtin: true, storage: global/providers/<name>.yaml}
    - {kind: Agent, builtin: true, storage: global/agents/<name>.yaml}
  eventTypes:
    - {type: DocApplied, source: core, defaultLevel: info, route: owner-workflow}
`

func newMachineWorld(t *testing.T) *world {
	t.Helper()
	sch, err := scheme.Load([]byte(machineScheme))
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
		Perm:    permission.NewLoadedSystem(), // #455：装载=内置 seed 在册（零值=全拒）
		Subject: permission.Subject{User: "agent:test", Roles: []string{permission.DefaultAdmin}},
	}}
}

func machineProviderContent(subtype string) []byte {
	return []byte(`apiVersion: core/v1
kind: Provider
metadata: {name: n77, scope: global}
spec:
  type: ` + subtype + `
  endpoint: ssh://friddle@10.10.32.77
  auth: {secretRef: "secret:machine/b-token"}
`)
}

func TestMachineAdmit_ProviderMachineAccepted(t *testing.T) {
	w := newMachineWorld(t)
	obj := &repository.Object{Kind: "Provider", Scope: "global", Name: "n77", Content: machineProviderContent("machine")}
	res, err := w.engine.Apply(context.Background(), obj, Options{FieldManager: "test:machine"})
	if err != nil {
		t.Fatalf("type=machine Provider 应准入落库: %v", err)
	}
	got, err := w.repo.Get(context.Background(), "Provider", "global", "n77")
	if err != nil || got == nil {
		t.Fatalf("落库后应可读（/v1/objects/Provider 读面同源）: %v", err)
	}
	_ = res
}

func TestMachineAdmit_UnknownSubtypeFailClosed(t *testing.T) {
	w := newMachineWorld(t)
	obj := &repository.Object{Kind: "Provider", Scope: "global", Name: "gpu1", Content: machineProviderContent("gpu-machine")}
	_, err := w.engine.Apply(context.Background(), obj, Options{FieldManager: "test:machine"})
	if err == nil || !strings.Contains(err.Error(), "不在注册表") {
		t.Fatalf("未知子类型应 fail-closed 拒绝，got %v", err)
	}
}

func TestMachineAdmit_MachinePlaintextSecretRef(t *testing.T) {
	w := newMachineWorld(t)
	obj := &repository.Object{Kind: "Provider", Scope: "global", Name: "n78",
		Content: []byte(`apiVersion: core/v1
kind: Provider
metadata: {name: n78, scope: global}
spec:
  type: machine
  endpoint: ssh://friddle@10.10.32.78
  auth: {secretRef: "b-token-plaintext"}
`)}
	_, err := w.engine.Apply(context.Background(), obj, Options{FieldManager: "test:machine"})
	if err == nil || !strings.Contains(err.Error(), "引用式取值") {
		t.Fatalf("明文 secretRef 应拒绝，got %v", err)
	}
}

func TestMachineAdmit_RemoteRefValidation(t *testing.T) {
	w := newMachineWorld(t)
	ctx := context.Background()
	// 先落一个 machine Provider。
	if _, err := w.engine.Apply(ctx, &repository.Object{Kind: "Provider", Scope: "global", Name: "n77",
		Content: machineProviderContent("machine")}, Options{FieldManager: "test:machine"}); err != nil {
		t.Fatalf("machine Provider 落库: %v", err)
	}
	agent := func(remote string) *repository.Object {
		return &repository.Object{Kind: "Agent", Scope: "global", Name: "runner",
			Content: []byte(`apiVersion: core/v1
kind: Agent
metadata: {name: runner, scope: global}
spec:
  remote: {provider: ` + remote + `}
`)}
	}
	if _, err := w.engine.Apply(ctx, agent("n77"), Options{FieldManager: "test:machine"}); err != nil {
		t.Fatalf("指向 machine Provider 的 remote 引用应过: %v", err)
	}
	if _, err := w.engine.Apply(ctx, agent("ghost"), Options{FieldManager: "test:machine"}); err == nil || !strings.Contains(err.Error(), "不在册") {
		t.Fatalf("指向缺席 Provider 应拒绝，got %v", err)
	}
	// 再落一个非 machine Provider（openai），remote 指向它=拒绝。
	if _, err := w.engine.Apply(ctx, &repository.Object{Kind: "Provider", Scope: "global", Name: "llm1",
		Content: []byte("apiVersion: core/v1\nkind: Provider\nmetadata: {name: llm1, scope: global}\nspec: {kind: openai}\n")}, Options{FieldManager: "test:machine"}); err != nil {
		t.Fatalf("存量 openai Provider 应可落库: %v", err)
	}
	if _, err := w.engine.Apply(ctx, agent("llm1"), Options{FieldManager: "test:machine"}); err == nil || !strings.Contains(err.Error(), "不是 machine") {
		t.Fatalf("指向非 machine Provider 应拒绝，got %v", err)
	}
}
