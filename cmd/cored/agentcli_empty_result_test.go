package main

import "testing"

func TestConnectorMissingWorkResult(t *testing.T) {
	r := connectorAgentReceipt{SessionID: "completed-transport", Status: "completed", ResumeKey: "resume"}
	for _, raw := range []string{"", "null", "{}", "[]", `""`} {
		r.Report = []byte(raw)
		if !r.missingWorkResult("  ") {
			t.Fatal(raw)
		}
	}
	if r.missingWorkResult("a result") {
		t.Fatal("text result lost")
	}
	r.Report = []byte(`{"result":"checked"}`)
	if r.missingWorkResult("") {
		t.Fatal("report lost")
	}
	r.Report = nil
	r.Decision = "blocked"
	if r.missingWorkResult("") {
		t.Fatal("blocked decision lost")
	}
}
