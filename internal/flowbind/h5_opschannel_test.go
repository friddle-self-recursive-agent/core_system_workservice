// h5_opschannel_test.go —— H5 调用前闸的 fail-closed 可证伪单测：不可逆/undo:none/声明缺席
// 必拦 + ApprovalNeeded 自产；人批后放行；声明齐备零误拦；注册表未注册不发明事件。
package flowbind

import (
	"context"
	"errors"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

type h5Sink struct{ events []*eventbus.Event }

func (s *h5Sink) Publish(e *eventbus.Event) error {
	copyE := *e
	s.events = append(s.events, &copyE)
	return nil
}

const h5ApprovalScheme = `apiVersion: core/v1
kind: Scheme
metadata: {name: h5-approval, scope: builtin}
spec:
  version: core/v1
  kinds:
    - {kind: ConnectorOps, builtin: true, storage: global/connector-ops/<name>.yaml}
  eventTypes:
    - {type: ApprovalNeeded, source: "permission|core", defaultLevel: warn, dedup: "<rule>:<obj>", route: notification/*}
`

const h5NoApprovalScheme = `apiVersion: core/v1
kind: Scheme
metadata: {name: h5-no-approval, scope: builtin}
spec:
  version: core/v1
  kinds:
    - {kind: ConnectorOps, builtin: true, storage: global/connector-ops/<name>.yaml}
  eventTypes:
    - {type: ReconcileTick, source: core, defaultLevel: info, dedup: "reconcile:<at>", route: dead-letter}
`

func h5Gate(t *testing.T, rawScheme string) (*RollbackGate, *h5Sink) {
	t.Helper()
	sch, err := scheme.Load([]byte(rawScheme))
	if err != nil {
		t.Fatalf("载入 scheme: %v", err)
	}
	sink := &h5Sink{}
	return NewRollbackGate(&GateOptions{Scheme: sch, Sink: sink, Scope: "global"}), sink
}

func h5Decl(typ, undo string, present bool) *repository.ToolRollbackDecl {
	return &repository.ToolRollbackDecl{
		Op: "send-mail", Present: present, Policy: "never", Type: typ, Undo: undo,
		Description: "外发不可撤回，失败按描述走事后通知补救",
	}
}

func TestH5IrreversibleBlockedWithApprovalNeeded(t *testing.T) {
	g, sink := h5Gate(t, h5ApprovalScheme)
	dec, err := g.BeforeInvoke("notify", "send-mail", h5Decl("irreversible", "", true))
	if !errors.Is(err, ErrRollbackApprovalRequired) || dec.Allowed || !dec.NeedApproval {
		t.Fatalf("irreversible 应拦截，得 dec=%+v err=%v", dec, err)
	}
	if len(sink.events) != 1 || sink.events[0].Type != RollbackApprovalEventType ||
		sink.events[0].Source != RollbackApprovalEventSource || sink.events[0].Involved != "ConnectorOps/global/notify" ||
		sink.events[0].DedupKey != "rollback:notify:send-mail" {
		t.Fatalf("ApprovalNeeded 事件形态不符：%+v", sink.events)
	}
}

func TestH5UndoNoneBlocked(t *testing.T) {
	g, sink := h5Gate(t, h5ApprovalScheme)
	dec, err := g.BeforeInvoke("destroy", "wipe", h5Decl("code", "none", true))
	if err == nil || dec.Allowed || dec.Reason == "" {
		t.Fatalf("undo:none 应拦截且给因由，得 dec=%+v err=%v", dec, err)
	}
	if len(sink.events) != 1 {
		t.Fatalf("undo:none 应自产一条审批事件，得 %d", len(sink.events))
	}
}

func TestH5MissingDeclFailClosed(t *testing.T) {
	g, sink := h5Gate(t, h5ApprovalScheme)
	dec, err := g.BeforeInvoke("unknown", "op", nil)
	if err == nil || dec.Allowed {
		t.Fatalf("声明缺席应缺省拦截，得 dec=%+v err=%v", dec, err)
	}
	if len(sink.events) != 1 {
		t.Fatalf("缺省拦截也须自产审批事件让人知悉，得 %d", len(sink.events))
	}
}

func TestH5UnknownTypeFailClosed(t *testing.T) {
	g, _ := h5Gate(t, h5ApprovalScheme)
	dec, err := g.BeforeInvoke("x", "op", h5Decl("magic", "", true))
	if err == nil || dec.Allowed {
		t.Fatalf("声明漂移应缺省拦截，得 dec=%+v err=%v", dec, err)
	}
}

func TestH5DeclaredCodeAllowed(t *testing.T) {
	g, sink := h5Gate(t, h5ApprovalScheme)
	dec, err := g.BeforeInvoke("gitfs", "checkout", h5Decl("code", "full", true))
	if err != nil || !dec.Allowed || dec.NeedApproval {
		t.Fatalf("type=code 应放行，得 dec=%+v err=%v", dec, err)
	}
	if len(sink.events) != 0 {
		t.Fatalf("放行不应自产审批事件，得 %d", len(sink.events))
	}
}

func TestH5GrantThenAllow(t *testing.T) {
	g, _ := h5Gate(t, h5ApprovalScheme)
	id := ApprovalIDOf("notify", "send-mail")
	if _, err := g.BeforeInvoke("notify", "send-mail", h5Decl("irreversible", "", true)); err == nil {
		t.Fatal("未批前应拦截")
	}
	if !g.Grant(id) {
		t.Fatal("Grant 应成功")
	}
	dec, err := g.BeforeInvoke("notify", "send-mail", h5Decl("irreversible", "", true))
	if err != nil || !dec.Allowed || !dec.Granted {
		t.Fatalf("人批后应放行，得 dec=%+v err=%v", dec, err)
	}
	g.Revoke(id)
	if dec, err := g.BeforeInvoke("notify", "send-mail", h5Decl("irreversible", "", true)); err == nil || dec.Allowed {
		t.Fatalf("撤回批准应重新拦截，得 dec=%+v err=%v", dec, err)
	}
}

func TestH5WrapInvokeBlocksExecution(t *testing.T) {
	g, _ := h5Gate(t, h5ApprovalScheme)
	called := 0
	invoke := func(context.Context) ([]byte, error) { called++; return []byte(`{"ok":true}`), nil }
	_, err := g.WrapInvoke(context.Background(), "notify", "send-mail", h5Decl("irreversible", "", true), invoke)
	if err == nil || called != 0 {
		t.Fatalf("闸拦下时调用体不得执行：err=%v called=%d", err, called)
	}
	g.Grant(ApprovalIDOf("notify", "send-mail"))
	raw, err := g.WrapInvoke(context.Background(), "notify", "send-mail", h5Decl("irreversible", "", true), invoke)
	if err != nil || called != 1 || string(raw) != `{"ok":true}` {
		t.Fatalf("人批后应执行一次：err=%v called=%d raw=%s", err, called, raw)
	}
}

func TestH5UnregisteredTypeNoEventStillBlocked(t *testing.T) {
	g, sink := h5Gate(t, h5NoApprovalScheme)
	dec, err := g.BeforeInvoke("notify", "send-mail", h5Decl("irreversible", "", true))
	if err == nil || dec.Allowed {
		t.Fatalf("类型未注册仍须拦截，得 dec=%+v err=%v", dec, err)
	}
	if len(sink.events) != 0 {
		t.Fatalf("未注册事件类型不得发明事件，得 %d", len(sink.events))
	}
}

func TestH5DecisionRingObservable(t *testing.T) {
	g, _ := h5Gate(t, h5ApprovalScheme)
	g.BeforeInvoke("notify", "send-mail", h5Decl("irreversible", "", true))
	g.BeforeInvoke("gitfs", "checkout", h5Decl("code", "full", true))
	st := g.State()
	if st.Accepted != 2 || len(st.Decisions) != 2 ||
		st.Decisions[0].Connector != "notify" || st.Decisions[1].Connector != "gitfs" {
		t.Fatalf("判定投影不可观测：%+v", st)
	}
}
