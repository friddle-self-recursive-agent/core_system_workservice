package apply

import (
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

// authreqEmitScheme registry fixture：ApprovalNeeded 已注册（emitAuthReqSubmitted 闸门通过）。
func authreqEmitScheme(t *testing.T) *scheme.Scheme {
	t.Helper()
	s, err := scheme.Load([]byte(`apiVersion: core/v1
kind: Scheme
metadata: {name: test, scope: builtin}
spec:
  version: core/v1
  kinds:
    - {kind: Scheme, builtin: true, storage: global/schemes/<name>.yaml}
  eventTypes:
    - {type: ApprovalNeeded, source: "permission|core|authreq", defaultLevel: warn, dedup: "<rule>:<obj>", route: notification/*}
`))
	if err != nil {
		t.Fatalf("scheme load: %v", err)
	}
	return s
}

// TestEmitAuthReqSubmittedOnCreate —— human-collab.md §4 缺口收口：AgentAuthReq 提交（create）
// 自产 ApprovalNeeded（source=authreq，dedup=authreq:<obj>）；update（判定翻转）不产；未注册不产。
func TestEmitAuthReqSubmittedOnCreate(t *testing.T) {
	s := authreqEmitScheme(t)
	bus := eventbus.NewBus(nil)
	e := &Engine{Sch: s, Bus: bus}
	sub, stop := bus.Subscribe("ApprovalNeeded")
	defer stop()

	obj := &repository.Object{Kind: "AgentAuthReq", Scope: "global", Name: "req-1"}
	e.emitAuthReqSubmitted(obj, "create")
	select {
	case ev := <-sub:
		if ev.Type != "ApprovalNeeded" || ev.Source != "authreq" ||
			ev.Involved != "AgentAuthReq/global/req-1" || ev.DedupKey != "authreq:AgentAuthReq/global/req-1" {
			t.Fatalf("authreq ApprovalNeeded 投影: %+v", ev)
		}
	default:
		t.Fatal("create 应自产 ApprovalNeeded（human-collab.md §3.1 一事实一事件）")
	}

	// update（判定翻转 approved/rejected）不产——等人事实已决，通知由判定账承担。
	e.emitAuthReqSubmitted(obj, "update")
	select {
	case ev := <-sub:
		t.Fatalf("update 不应产事件: %+v", ev)
	default:
	}

	// 非 AgentAuthReq kind 不产。
	e.emitAuthReqSubmitted(&repository.Object{Kind: "Role", Scope: "global", Name: "r1"}, "create")
	select {
	case ev := <-sub:
		t.Fatalf("Role create 不应走 authreq 源: %+v", ev)
	default:
	}
}

// TestEmitAuthReqUnregisteredSilent —— 类型注册闸门前置：ApprovalNeeded 未注册=零发布零 panic。
func TestEmitAuthReqUnregisteredSilent(t *testing.T) {
	s, err := scheme.Load([]byte("apiVersion: core/v1\nkind: Scheme\nmetadata: {name: test, scope: builtin}\nspec:\n  version: core/v1\n  kinds:\n    - {kind: Scheme, builtin: true, storage: global/schemes/<name>.yaml}\n  eventTypes: []\n"))
	if err != nil {
		t.Fatalf("scheme load: %v", err)
	}
	bus := eventbus.NewBus(nil)
	e := &Engine{Sch: s, Bus: bus}
	e.emitAuthReqSubmitted(&repository.Object{Kind: "AgentAuthReq", Scope: "global", Name: "req-2"}, "create") // 不 panic 即过
}
