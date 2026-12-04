// retry42_parse_test.go —— H1/H2/H3 + #39/#42 声明解析与纯判定锚：
// spec.verification 三词（mode/conditions[].command/onFail）/ onFailed backoff 词形 /
// onEscalate 三策略 / rollback 四类与既有通路映射 / loopCount 上限缺省。
package workflow

import (
	"strings"
	"testing"
	"time"
)

const retry42DeclDoc = `apiVersion: core/v1
kind: Workflow
metadata: {name: retry42-decl, scope: global}
spec:
  phases: [Idle, Analyzing, Executing, Verifying, Reporting]
  transitions:
  - {from: Idle, on: advance, to: Analyzing}
  - {from: Verifying, on: retry-develop, to: Executing}
  verification:
    mode: both
    connector: connectops-code-audit
    op: audit
    onFail: retry-develop
    maxRetryLoops: 1
    conditions:
    - {id: lint, kind: code, title: "Lint", command: "connectops-code-audit/audit", required: true}
    - {id: tests, kind: test, title: "Tests", command: "go test ./...", required: false}
    - {id: probe, kind: agent, title: "Probe", command: "agent-verify", required: true}
  onFailed:
    backoff: 30s*2^n
    maxAttempts: 3
    rollbackPolicy: by-step
    escalate: {to: role/ops-lead, notify: bind-role}
  onEscalate: {action: finish-tick, notify: bind-role}
  rollback: {policy: optional, type: irreversible, description: "无逆操作", docRef: "doc/rollback/runbook"}
`

func retry42Resolver(doc string) DocsSpecs {
	return DocsSpecs{Lookup: func(name string) ([]byte, bool) {
		if name == "retry42-decl" {
			return []byte(doc), true
		}
		return nil, false
	}}
}

// TestRetry42DeclParse 三声明面 + 回滚细则一次解析随行，词形原样保留（三词=mode/onFail/command）。
func TestRetry42DeclParse(t *testing.T) {
	v := retry42Resolver(retry42DeclDoc).ResolveSpec("retry42-decl")
	if v.Verification.Mode != "both" || v.Verification.OnFail != "retry-develop" || v.Verification.Connector != "connectops-code-audit" {
		t.Fatalf("verification mode/onFail/connector 应原样投影: %+v", v.Verification)
	}
	if v.Verification.MaxRetryLoops != 1 {
		t.Fatalf("maxRetryLoops 声明应投影=1，得 %d", v.Verification.MaxRetryLoops)
	}
	if len(v.Verification.Conditions) != 3 {
		t.Fatalf("conditions 应 3 条: %+v", v.Verification.Conditions)
	}
	if c := v.Verification.Conditions[0]; c.ID != "lint" || c.Command != "connectops-code-audit/audit" || !c.Required {
		t.Fatalf("command/required 应原样投影（required 缺省=true）: %+v", c)
	}
	if v.Verification.Conditions[1].Required {
		t.Fatalf("required=false 应投影为 false（warn 条件）")
	}
	if v.OnFailed.Backoff != "30s*2^n" || v.OnFailed.MaxAttempts != 3 || v.OnFailed.EscalateTo != "role/ops-lead" || v.OnFailed.EscalateNotify != "bind-role" {
		t.Fatalf("onFailed 应原样投影: %+v", v.OnFailed)
	}
	if v.OnEscalate.Action != "finish-tick" || v.OnEscalate.Notify != "bind-role" {
		t.Fatalf("onEscalate 应原样投影: %+v", v.OnEscalate)
	}
	if v.Rollback.Policy != "optional" || v.Rollback.Type != "irreversible" || v.Rollback.DocRef == "" {
		t.Fatalf("rollback 四类应原样投影: %+v", v.Rollback)
	}
	// 未命中/损坏/未声明=零投影（既有行为面零翻转的机械判据）。
	if z := retry42Resolver(retry42DeclDoc).ResolveSpec("absent"); z.Verification.Declared() || z.OnFailed.Declared() || z.OnEscalate.Declared() || z.Rollback.Declared() {
		t.Fatalf("未命中=零声明投影: %+v", z)
	}
}

// TestRetry42DeclDefaults 缺省词形：onFail=retry-develop、maxRetryLoops=2、onEscalate=pause、
// backoff 非法=0、escalate 缺省 root（规则 10 / scheme 缺省 / #39 缺省）。
func TestRetry42DeclDefaults(t *testing.T) {
	var v VerificationView
	if v.OnFailWord() != EdgeRetryDevelop || v.RetryLoops() != DefaultMaxRetryLoops || DefaultMaxRetryLoops != 2 {
		t.Fatalf("验收缺省应 retry-develop / 上限 2: %+v", v)
	}
	var e OnEscalateView
	if e.EscalateAction() != "pause" {
		t.Fatalf("onEscalate 缺省 pause（规则 10）: %s", e.EscalateAction())
	}
	var f OnFailedView
	if f.EscalateTarget() != "root" || f.BackoffBase() != 0 || f.BackoffFor(3) != 0 {
		t.Fatalf("onFailed 缺省 root / 零退避: %+v", f)
	}
	if f.BackoffFor(-1) != 0 {
		t.Fatalf("负 attempt 应零退避")
	}
}

// TestRetry42ConditionsForMode mode 过滤：code=code/test/probe、agent=agent/custom、both=全量、
// human=空（人工验收不跑机械条件）。
func TestRetry42ConditionsForMode(t *testing.T) {
	v := retry42Resolver(retry42DeclDoc).ResolveSpec("retry42-decl").Verification
	if got := v.ConditionsForMode(); len(got) != 3 {
		t.Fatalf("both=全量 3 条，得 %d", len(got))
	}
	v.Mode = "code"
	if got := v.ConditionsForMode(); len(got) != 2 || got[0].ID != "lint" || got[1].ID != "tests" {
		t.Fatalf("code 应 lint+tests: %+v", got)
	}
	v.Mode = "agent"
	if got := v.ConditionsForMode(); len(got) != 1 || got[0].ID != "probe" {
		t.Fatalf("agent 应 probe: %+v", got)
	}
	v.Mode = "human"
	if got := v.ConditionsForMode(); len(got) != 0 {
		t.Fatalf("human=空: %+v", got)
	}
	v.Mode = "unknown"
	if got := v.ConditionsForMode(); len(got) != 3 {
		t.Fatalf("未知 mode=全量兜底（不静默跳过）: %+v", got)
	}
}

// TestRetry42Backoff 词形解析：30s*2^n → base 30s，attempt 0/1/2 → 30s/60s/120s；纯 30s 同 base。
func TestRetry42Backoff(t *testing.T) {
	v := OnFailedView{Backoff: "30s*2^n"}
	if v.BackoffBase() != 30*time.Second {
		t.Fatalf("base 应 30s，得 %v", v.BackoffBase())
	}
	want := []time.Duration{30 * time.Second, 60 * time.Second, 120 * time.Second}
	for i, w := range want {
		if got := v.BackoffFor(i); got != w {
			t.Fatalf("attempt %d 应 %v 得 %v", i, w, got)
		}
	}
	if got := (OnFailedView{Backoff: "45s"}).BackoffFor(2); got != 180*time.Second {
		t.Fatalf("纯时长词形同 base*2^n: %v", got)
	}
	if got := (OnFailedView{Backoff: "not-a-duration"}).BackoffFor(1); got != 0 {
		t.Fatalf("非法词形零退避（诚实降级）: %v", got)
	}
	// 指数封顶不溢出。
	if got := v.BackoffFor(1000); got <= 0 {
		t.Fatalf("高 attempt 应仍为正有限值: %v", got)
	}
}

// TestRetry42RollbackPaths 四类回滚 + optional+irreversible 走既有通路机械落点。
func TestRetry42RollbackPaths(t *testing.T) {
	cases := []struct {
		name string
		view RollbackView
		want RollbackPath
	}{
		{"never", RollbackView{Policy: RollbackNever}, RollbackPathNone},
		{"auto-code", RollbackView{Policy: RollbackAuto, Type: RollbackCode}, RollbackPathOps},
		{"auto-agent", RollbackView{Policy: RollbackAuto, Type: RollbackAgent}, RollbackPathInner},
		{"auto-human", RollbackView{Policy: RollbackAuto, Type: RollbackHuman}, RollbackPathApproval},
		{"auto-unknown", RollbackView{Policy: RollbackAuto}, RollbackPathAsk},
		{"ask", RollbackView{Policy: RollbackAsk}, RollbackPathAsk},
		{"optional-irreversible", RollbackView{Policy: RollbackOptional, Type: RollbackIrreversible}, RollbackPathNone},
		{"optional-other", RollbackView{Policy: RollbackOptional}, RollbackPathAsk},
		{"by-step", RollbackView{Policy: RollbackByStep}, RollbackPathAsk},
		{"unset", RollbackView{}, RollbackPathAsk},
	}
	for _, tc := range cases {
		if got := tc.view.ResolvePath(); got != tc.want {
			t.Fatalf("%s 应 %s 得 %s", tc.name, tc.want, got)
		}
	}
}

// TestRetry42DeclNodeRollback 节点级 rollback 随 phases 投影（#42 节点级优先于 workflow 级）。
func TestRetry42DeclNodeRollback(t *testing.T) {
	doc := `apiVersion: core/v1
kind: Workflow
metadata: {name: retry42-decl}
spec:
  phases:
  - {name: build, phase: Executing, unit: connectops, op: build, rollback: {policy: auto, type: code, inverseOp: build-undo, description: "确定性回退"}}
  - {name: deploy, phase: Deploying, unit: connectops, op: rollout, rollback: {policy: ask, description: "问人"}}
`
	v := retry42Resolver(doc).ResolveSpec("retry42-decl")
	if len(v.Nodes) != 2 {
		t.Fatalf("节点应 2 条: %+v", v.Nodes)
	}
	if rb := v.Nodes[0].Rollback; rb.Policy != RollbackAuto || rb.Type != RollbackCode || rb.InverseOp != "build-undo" {
		t.Fatalf("节点级 rollback 应投影: %+v", rb)
	}
	if path := v.Nodes[0].Rollback.ResolvePath(); path != RollbackPathOps {
		t.Fatalf("auto+code 应走 ops: %s", path)
	}
	if path := v.Nodes[1].Rollback.ResolvePath(); path != RollbackPathAsk {
		t.Fatalf("ask 应走 ask: %s", path)
	}
}

// TestRetry42Briefing 重修 briefing 带失败上下文（note/失败条件 command/审计锚/轮次）。
func TestRetry42Briefing(t *testing.T) {
	conds := []VerifyConditionView{{ID: "lint", Command: "connectops-code-audit/audit"}, {ID: "probe", Command: "agent-verify"}}
	b := retryBrief(2, "R-PUB-1 违规", conds, "audit-x", []string{"R-PUB-1 error docs/a.md:3 手机号"})
	for _, want := range []string{"2 轮重修", "R-PUB-1 违规", "connectops-code-audit/audit", "agent-verify", "audit-x"} {
		if !strings.Contains(b, want) {
			t.Fatalf("briefing 应含 %q：%s", want, b)
		}
	}
	if empty := retryBrief(1, "", nil, "", nil); !strings.Contains(empty, "1 轮重修") {
		t.Fatalf("空上下文也应给轮次: %s", empty)
	}
}
