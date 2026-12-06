// approvalinner_test.go —— runtime.approval / runtime.innerJudge 覆盖面（#270 B4）。
package scheme

import (
	"testing"
	"time"
)

func TestApprovalOverSchemeWins(t *testing.T) {
	s := govScheme(t, `apiVersion: v1
kind: Scheme
metadata: {name: t, version: "1"}
spec:
  version: "1"
  kinds: [{kind: Scheme, storage: git}]
  runtime:
    approval: {timeout: 2h, proposalAutoApprove: "low"}
`)
	got := s.ApprovalOver(ApprovalConfig{Timeout: 6 * time.Hour})
	if got.Timeout != 2*time.Hour || got.ProposalAutoApprove != "low" {
		t.Errorf("approval 投影=%+v", got)
	}
}

func TestApprovalOverNilPassthrough(t *testing.T) {
	var s *Scheme
	base := ApprovalConfig{Timeout: time.Hour, ProposalAutoApprove: "low,medium"}
	if got := s.ApprovalOver(base); got != base {
		t.Errorf("nil scheme 应原值透传：%+v", got)
	}
}

func TestInnerJudgeDeclaredReads(t *testing.T) {
	s := govScheme(t, `apiVersion: v1
kind: Scheme
metadata: {name: t, version: "1"}
spec:
  version: "1"
  kinds: [{kind: Scheme, storage: git}]
  runtime:
    innerJudge: {agent: custom-judge, timeout: 45s}
`)
	agent, ok := s.InnerJudgeAgent()
	if !ok || agent != "custom-judge" {
		t.Errorf("innerJudge.agent=%q ok=%v", agent, ok)
	}
	d, ok := s.InnerJudgeTimeout()
	if !ok || d != 45*time.Second {
		t.Errorf("innerJudge.timeout=%v ok=%v", d, ok)
	}
	// 缺席段=声明缺席。
	empty := govScheme(t, "apiVersion: v1\nkind: Scheme\nmetadata: {name: t, version: \"1\"}\nspec: {version: \"1\", kinds: [{kind: Scheme, storage: git}]}\n")
	if _, ok := empty.InnerJudgeAgent(); ok {
		t.Errorf("缺席段应 ok=false")
	}
}
