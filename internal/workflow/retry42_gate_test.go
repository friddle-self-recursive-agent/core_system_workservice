// retry42_gate_test.go —— H1 声明式验收 gate：mode 过滤 / command 逐条执行 /
// required 失败=error 卡、非 required=warn 不翻转 / 证据锚 / 零声明显式失败不默认通过。
package workflow

import (
	"strings"
	"testing"
)

// retry42CmdRunner 可编程 command 执行回调（按 command 锚出结果）。
func retry42CmdRunner(results map[string]VerifyConditionResult) VerifyCommandRunner {
	return func(run RunRecord, c VerifyConditionView) VerifyConditionResult {
		if r, ok := results[c.Command]; ok {
			r.Condition = c
			return r
		}
		return VerifyConditionResult{Condition: c, OK: true}
	}
}

// TestRetry42DeclaredGateAggregate 三条件：required 失败 2 条 => errorFindings=2 卡；
// 非 required 失败 1 条 => warnFindings=1 不翻转；auditId 回查锚随判定留痕。
func TestRetry42DeclaredGateAggregate(t *testing.T) {
	run := RunRecord{Verification: VerificationView{Mode: "both", Conditions: []VerifyConditionView{
		{ID: "lint", Kind: "code", Command: "audit", Required: true},
		{ID: "tests", Kind: "test", Command: "go-test", Required: true},
		{ID: "warn", Kind: "agent", Command: "probe", Required: false},
	}}}
	g := DeclaredVerifyGate{Run: retry42CmdRunner(map[string]VerifyConditionResult{
		"audit":    {OK: false, Note: "R-PUB-1 违规", AuditID: "audit-42"},
		"go-test":  {OK: false, Note: "单测红"},
		"probe":    {OK: false, Note: "探针 warn"},
		"not-used": {OK: false},
	})}
	v := g.Verify(run)
	if v.OK || v.ErrorFindings != 2 || v.WarnFindings != 1 || v.AuditID != "audit-42" {
		t.Fatalf("判定聚合应 error=2/warn=1/audit-42: %+v", v)
	}
	for _, want := range []string{"R-PUB-1 违规", "单测红", "探针 warn"} {
		if !retry42Contains(v.Note, want) {
			t.Fatalf("note 应含 %q: %s", want, v.Note)
		}
	}
}

// TestRetry42DeclaredGateMode mode 过滤：code 模式只跑 code/test 条件，agent 条件失败不卡。
func TestRetry42DeclaredGateMode(t *testing.T) {
	run := RunRecord{Verification: VerificationView{Mode: "code", Conditions: []VerifyConditionView{
		{ID: "lint", Kind: "code", Command: "audit", Required: true},
		{ID: "probe", Kind: "agent", Command: "agent-verify", Required: true},
	}}}
	g := DeclaredVerifyGate{Run: retry42CmdRunner(map[string]VerifyConditionResult{
		"agent-verify": {OK: false, Note: "不应被 code 模式执行"},
	})}
	if v := g.Verify(run); !v.OK || v.ErrorFindings != 0 {
		t.Fatalf("code 模式应跳过 agent 条件而放行: %+v", v)
	}
}

// TestRetry42DeclaredGateNoDefaultPass 无 runner / 条件清单空 = 显式失败（规则 18 不得默认通过）。
func TestRetry42DeclaredGateNoDefaultPass(t *testing.T) {
	run := RunRecord{Verification: VerificationView{Mode: "both", Conditions: []VerifyConditionView{
		{ID: "lint", Command: "audit", Required: true},
	}}}
	if v := (DeclaredVerifyGate{}).Verify(run); v.OK {
		t.Fatalf("runner 缺席不得默认通过: %+v", v)
	}
	if v := (DeclaredVerifyGate{Run: retry42CmdRunner(nil)}).Verify(RunRecord{}); v.OK {
		t.Fatalf("条件清单空不得默认通过: %+v", v)
	}
	// 全绿判定=放行且证据稿在案（#353 P2：绿也留逐条 pass 稿，note 带条件数——不再裸 "audit ok"）。
	green := (DeclaredVerifyGate{Run: retry42CmdRunner(nil)}).Verify(run)
	if !green.OK || green.PassChecks != 1 || len(green.Findings) != 1 || green.Findings[0].Severity != "pass" {
		t.Fatalf("全绿应放行且 pass 证据在案: %+v", green)
	}
	if len(green.ConditionLines(8)) != 1 || !strings.Contains(green.ConditionLines(8)[0], "✓ lint") {
		t.Fatalf("全绿应有逐条 pass 证据行: %v", green.ConditionLines(8))
	}
}

func retry42Contains(s, sub string) bool {
	if len(sub) > len(s) {
		return false
	}
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
