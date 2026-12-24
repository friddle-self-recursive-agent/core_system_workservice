package main

import (
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/providerhealth"
)

func TestProviderHealthTracksClassifiedReceiptOnly(t *testing.T) {
	var health providerhealth.Registry
	p := agentCLIProvider{ref: "Provider/global/service", revision: 1}
	if err := health.Record(p.ref, 1, "ready"); err != nil {
		t.Fatal(err)
	}
	initial := health.Read(p.ref, 1)
	p.observed = &initial.CheckedAt
	for _, r := range []connectorAgentReceipt{{}, {Status: "failed", Summary: "build failed"}, {Status: "completed", Summary: "model proxy HTTP 403"}} {
		p.recordReceiptFailure(&health, r)
		if got := health.Read(p.ref, 1); got != initial {
			t.Fatal(got)
		}
	}
	p.recordReceiptFailure(&health, connectorAgentReceipt{Status: "failed", Summary: "model proxy HTTP 403"})
	if got := health.Read(p.ref, 1); got.Reason != "authorization-required" {
		t.Fatal(got)
	}
	p.recordReceiptFailure(&health, connectorAgentReceipt{Status: "failed", Summary: "model proxy HTTP 402"})
	if got := health.Read(p.ref, 1); got.Reason != "authorization-required" {
		t.Fatal("late result overwrote newer evidence")
	}
}
