package apiserver

import (
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

// fence_test.go —— #458 ①段网关围栏接线单测（纯判定面：subject.Workflow + resolver 命中 →
// CheckFenced 收敛；不依赖 connector 注册——判定在 Invoke 之前）。

func TestFenceScopeOfResolver(t *testing.T) {
	o := &options{}
	if _, ok := o.fenceScopeOf("anything"); ok {
		t.Fatal("resolver 缺席=无围栏面，ok 应 false")
	}
	o.fenceScopeResolver = func(wf string) (string, bool) {
		if wf == "wf-a" {
			return "devops", true
		}
		return "", false
	}
	if scope, ok := o.fenceScopeOf("wf-a"); !ok || scope != "devops" {
		t.Fatalf("resolver 命中: %q %v", scope, ok)
	}
	if _, ok := o.fenceScopeOf("wf-b"); ok {
		t.Fatal("resolver 未命中=无围栏面")
	}
	if _, ok := o.fenceScopeOf(""); ok {
		t.Fatal("空 workflow 锚=无围栏面")
	}
}

func TestFencedCheckAtGateway(t *testing.T) {
	// 与 permission/fence_test.go 同款快照：devops-ops 条目落 systems/devops。
	perm := permission.NewLoadedSystem() // #455：装载=内置 seed 在册
	err := perm.LoadObjects([]permission.ObjectDoc{
		{Kind: "Role", Name: "devops-ops", Scope: "global", Content: []byte("apiVersion: core/v1\nkind: Role\nmetadata: {name: devops-ops, scope: global}\nspec:\n  permissions:\n    - {scope: \"systems/devops/*\", actions: [read, write, call]}\n")},
	})
	if err != nil {
		t.Fatal(err)
	}
	sub := permission.Subject{User: "agent:a", Roles: []string{"role/devops-ops"}}
	// devops 围栏内 call 判定=放行（条目落域→不产生 FencedOff）。
	fr := perm.CheckFenced(sub, "devops", "ops/connectops-gh", "call", permission.ByRole)
	if fr.Domain != "systems/devops" || fr.FencedOff != 0 {
		t.Fatalf("同域围栏: %+v", fr)
	}
	// developer-system 围栏=条目越 scope 不参与（拒绝+注记可查）。
	fr2 := perm.CheckFenced(sub, "developer-system", "ops/connectops-gh", "call", permission.ByRole)
	if fr2.Admitted || fr2.FencedOff == 0 {
		t.Fatalf("越域围栏: %+v", fr2)
	}
	// scheme 注册含事件词（可查注记出账面）。
	sch, err := scheme.Load([]byte(connectopsFixture))
	if err != nil {
		t.Fatal(err)
	}
	_ = sch // 事件词注册由 default_scheme.yaml 管（本 fixture 最小，零断言）
}
