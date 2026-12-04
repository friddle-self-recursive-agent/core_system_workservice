// scope_test.go —— BUG-010 scope 闸门三路判定机读锚（event.md 规则 19②③：派发/消费双侧）。
package flowbind

import (
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

// stubScopes 声明解析桩（patterns/own/ok 三态可控）。
type stubScopes struct {
	patterns []string
	own      string
	ok       bool
}

func (s stubScopes) EventScopes(string) ([]string, string, bool) {
	return s.patterns, s.own, s.ok
}

func TestAgentScopeGateJudge(t *testing.T) {
	cases := []struct {
		name    string
		res     AgentEventScopes
		scope   string
		want    bool
		reason  string
		comment string
	}{
		{
			name: "锚不在册只收 global", res: stubScopes{ok: false},
			scope: "global", want: true, comment: "保守缺省放行 global",
		},
		{
			name: "锚不在册拒 systems", res: stubScopes{ok: false},
			scope: "systems/core", want: false, reason: BlockReasonNoAgent,
		},
		{
			name: "在册未声明只收 global", res: stubScopes{ok: true, own: "systems/core"},
			scope: "global", want: true,
		},
		{
			name: "在册未声明收自身 scope", res: stubScopes{ok: true, own: "systems/core"},
			scope: "systems/core", want: true, comment: "own=第二收窄项",
		},
		{
			name: "在册未声明拒他人 scope", res: stubScopes{ok: true, own: "systems/core"},
			scope: "systems/other", want: false, reason: BlockReasonUndeclared,
		},
		{
			name: "已声明子树放行", res: stubScopes{ok: true, patterns: []string{"systems/core/*"}},
			scope: "systems/core/instances/i1", want: true,
		},
		{
			name: "已声明越界拒", res: stubScopes{ok: true, patterns: []string{"systems/core/*"}},
			scope: "systems/other", want: false, reason: BlockReasonOutOfDeclaration,
		},
		{
			name: "通配全收", res: stubScopes{ok: true, patterns: []string{"*"}},
			scope: "builtin", want: true,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			g := &AgentScopeGate{Resolver: c.res}
			got, reason := g.Judge(c.scope, "some-agent")
			if got != c.want {
				t.Fatalf("Judge(%q)=%v 期望 %v（%s）", c.scope, got, c.want, c.comment)
			}
			if !got && reason != c.reason {
				t.Fatalf("拦截因由=%q 期望 %q", reason, c.reason)
			}
		})
	}
}

func TestAgentScopeGateNilResolverDenies(t *testing.T) {
	// 装配缺口=宁拒不降级（默认拒绝+告警回调可见）。
	var blocked *ScopeBlockedBlock
	g := &AgentScopeGate{OnBlocked: func(b ScopeBlockedBlock) { blocked = &b }}
	if g.Allow("global", "a") {
		t.Fatal("nil Resolver 应恒拒（宁拒不降级）")
	}
	if blocked == nil || blocked.Reason != BlockReasonNoAgent {
		t.Fatalf("nil Resolver 拦截应触发 OnBlocked 告警，得 %+v", blocked)
	}
}

func TestAgentScopeGateAllowEmitsBlocked(t *testing.T) {
	// 派发闸拦截必经 OnBlocked（可见不静默——规则 19③ 的机械落点）。
	var calls int
	g := &AgentScopeGate{
		Resolver:  stubScopes{ok: true, patterns: []string{"systems/core/*"}},
		OnBlocked: func(ScopeBlockedBlock) { calls++ },
	}
	if g.Allow("systems/other", "a") {
		t.Fatal("越界应拦")
	}
	if calls != 1 {
		t.Fatalf("OnBlocked 调用数=%d 期望 1（拦截必有痕）", calls)
	}
	if !g.Allow("systems/core", "a") {
		t.Fatal("声明内应放行")
	}
	if calls != 1 {
		t.Fatalf("放行不应产生告警，调用数=%d", calls)
	}
}

// stubIsolation 隔离级解析桩（T-ENG-01 scope-system.md §5.1——soft|hard 两级）。
type stubIsolation map[string]string

func (s stubIsolation) Isolation(scope string) string {
	// 与 Scheme.Isolation 同口径：先整词，miss 回退顶层段（子树词形 finance/ledger → finance）。
	for _, k := range []string{scope, strings.SplitN(scope, "/", 2)[0]} {
		if v, ok := s[k]; ok {
			return v
		}
	}
	return scheme.IsolationSoft // 未注册默认 soft
}

// TestAgentScopeGateIsolation T-ENG-01 两级隔离：soft scope 事件=订阅路由放行（不硬拦，
// debug 计数可见）；hard scope 事件=既有 BUG-010 拦阻逻辑生效（越界 out-of-declaration）。
func TestAgentScopeGateIsolation(t *testing.T) {
	declared := stubScopes{patterns: []string{"systems/core/*"}, own: "systems/core", ok: true}
	hard := stubIsolation{"finance": scheme.IsolationHard, "systems": scheme.IsolationHard}
	gate := &AgentScopeGate{Resolver: declared, Isolation: hard}

	// soft（未注册 scope → 缺省 soft）：声明外事件放行、reason 空、softCross 计数可见。
	if ok, reason := gate.Judge("business/orders", "core-agent"); !ok || reason != "" {
		t.Fatalf("soft scope 声明外事件应放行：ok=%v reason=%q", ok, reason)
	}
	if gate.SoftCross() != 1 {
		t.Fatalf("softCross 计数应=1，实得 %d", gate.SoftCross())
	}
	// hard（finance 在册 isolation=hard）：声明外事件照旧拦（out-of-declaration）。
	if ok, reason := gate.Judge("finance/ledger", "core-agent"); ok || reason != BlockReasonOutOfDeclaration {
		t.Fatalf("hard scope 声明外事件应拦：ok=%v reason=%q", ok, reason)
	}
	if gate.SoftCross() != 1 {
		t.Fatalf("hard 拦截不应计入 softCross，实得 %d", gate.SoftCross())
	}
	// hard 声明内照常放行且不计 softCross。
	if ok, _ := gate.Judge("systems/core/1", "core-agent"); !ok {
		t.Fatal("hard 闸下声明内事件应放行")
	}
	if gate.SoftCross() != 1 {
		t.Fatalf("声明内放行不应计入 softCross，实得 %d", gate.SoftCross())
	}
}
