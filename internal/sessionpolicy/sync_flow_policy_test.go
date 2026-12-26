package sessionpolicy

import (
	"testing"
)

func TestSyncFlowPolicyValidatesWithoutDocumentDiffRules(t *testing.T) {
	raw := []byte(`apiVersion: core/v1
kind: RuleScheme
metadata: {scope: global, name: sync_flow_policy}
spec:
  type: rule
  enabled: true
  syncFlow:
    maxSyncing: 2
    order: fifo
    waves:
      - {id: dev, targets: [app], gate: all_insync}
`)
	if err := Validator(nil, "RuleScheme")(raw); err != nil {
		t.Fatalf("sync_flow_policy spec.syncFlow rejected: %v", err)
	}
	empty := []byte(`apiVersion: core/v1
kind: RuleScheme
metadata: {scope: global, name: sync_flow_policy}
spec:
  type: rule
`)
	if err := Validator(nil, "RuleScheme")(empty); err == nil {
		t.Fatal("empty RuleScheme without syncFlow/rules accepted")
	}
}
