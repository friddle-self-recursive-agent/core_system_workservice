package workflow

import "testing"

func TestGeneratedWorkflowEngineSpec(t *testing.T) {
	raw := []byte(`metadata: {name: demo, scope: global}
spec:
  services: {agent: worker, involved: [api, {ref: backend}]}
  phases: [Initial, {name: second, phase: Update}]
  transitions: [{from: Initial, on: done, to: Update, bind: {answer: result}}]
  verification: {maxRetryLoops: 5, maxVerifyRetries: 2}
  approval: {mode: human, firstGrantMemory: false}
  approvalDiff: {enabled: false}
  planSession: {enabled: true, outputs: [result]}
  regression: {postActions: [{id: write, enabled: true, targetPhase: Done}]}
  onFailed: {maxAttempts: 4, escalate: {to: root}}
`)
	v := (DocsSpecs{Lookup: func(string) ([]byte, bool) { return raw, true }}).ResolveSpec("demo")
	if v.Agent != "worker" || len(v.Services) != 2 || len(v.Phases) != 2 || len(v.Transitions) != 1 || v.Transitions[0].Bind["answer"] != "result" || v.Verification.MaxRetryLoops != 5 || v.Verification.MaxVerifyRetries != 2 || v.Approval.DiffEnabled || v.Approval.FirstGrantMemory == nil || *v.Approval.FirstGrantMemory || v.PlanSession == nil || !v.PlanSession.Enabled || len(v.PostActions) != 1 || v.PostActions[0].TargetPhase != "Done" || !v.PostActions[0].Enabled || v.OnFailed.MaxAttempts != 4 || v.OnFailed.EscalateTo != "root" {
		t.Fatalf("lost generated fields: %+v", v)
	}
}
