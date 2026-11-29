// trust_trace_test.go —— BUG-014 / issue #43 信任闸留痕事件出口验收。
package eventpub

import (
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

func TestPublishTrustTraceBuiltinType(t *testing.T) {
	bus, sch, ch, cancel := pubTestBus(t)
	defer cancel()
	p := &Publisher{Sch: sch, Bus: bus}
	traces := []scheme.TrustTrace{
		{Field: "body", Action: scheme.GateActionEscaped, Reason: "directive-pattern-0", Digest: "abc123"},
		{Field: "systemNote", Action: scheme.GateActionFieldDropped, Reason: "not-whitelisted"},
		{Field: "title", Action: scheme.GateActionPass, Reason: "clean"},
	}
	if err := p.PublishTrustTrace(43, "gh-issue-trigger", traces); err != nil {
		t.Fatalf("PublishTrustTrace 失败: %v", err)
	}
	ev := <-ch
	if ev.Type != TrustGateSanitizedEvent {
		t.Fatalf("事件类型=%q want %q", ev.Type, TrustGateSanitizedEvent)
	}
	if ev.Source != SourceAgent {
		t.Fatalf("来源=%q want agent（机器通路判定）", ev.Source)
	}
	if ev.Involved != "Workflow/global/gh-issue-trigger" {
		t.Fatalf("involved=%q", ev.Involved)
	}
	if ev.DedupKey != "trustgate:43:"+TrustGateSanitizedEvent {
		t.Fatalf("dedupKey=%q", ev.DedupKey)
	}
	if !strings.Contains(ev.Decision, "escaped:1") || !strings.Contains(ev.Decision, "dropped:1") {
		t.Fatalf("Decision 应聚合动作计数，得 %q", ev.Decision)
	}
	if strings.Contains(ev.Decision, "pass") {
		t.Fatalf("pass 不应进留痕计数：%q", ev.Decision)
	}
	if ev.Level != "warn" {
		t.Fatalf("缺省 level 应为 warn，得 %q", ev.Level)
	}
}

func TestPublishTrustTraceBlockedLevelAndUnknownType(t *testing.T) {
	bus, sch, ch, cancel := pubTestBus(t)
	defer cancel()
	p := &Publisher{Sch: sch, Bus: bus}
	if err := p.PublishTrustTrace(44, "agent-release", []scheme.TrustTrace{
		{Field: "body", Action: scheme.GateActionBlocked, Reason: "onReject=block"},
	}); err != nil {
		t.Fatal(err)
	}
	ev := <-ch
	if ev.Type != TrustGateBlockedEvent || ev.Level != "error" {
		t.Fatalf("blocked 事件应 error 级：type=%q level=%q", ev.Type, ev.Level)
	}
	// 注入面严格注册闸门不拆：内建类型只走 PublishAs，不开放给 HTTP 注入。
	if _, err := p.Publish(Request{Type: TrustGateSanitizedEvent}, adminSub()); err == nil {
		t.Fatal("HTTP 注入面不应允许发布代码内建信任闸事件")
	}
	// 其它未知类型仍拒绝
	if _, err := p.PublishAs(Request{Type: "Mystery"}, SourceAgent); err == nil {
		t.Fatal("未知类型仍应走 ErrNotRegistered")
	}
}
