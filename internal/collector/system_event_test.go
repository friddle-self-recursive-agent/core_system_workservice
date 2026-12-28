package collector

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestCollectorSystemEventIdentity(t *testing.T) {
	now := time.Unix(1780000000, 0).UTC()
	src := Source{Name: "events", Environment: "lab", Mode: "sample", Namespaces: []string{"sandbox"}, Ops: "ConnectorOps/global/logs"}
	wf := "Workflow/global/triage"
	p := Policy{Enabled: true, SystemRouting: true, Involved: "WorkService/global/reader", Environments: map[string]Lane{"lab": {Class: "test", Event: "Fault", Workflow: wf}}, Sources: []Source{src}}
	p.Filter.CodeRules = []string{"panic"}
	p.Dedup.RetainHours = 1
	key := Fingerprint(Observation{Environment: "lab", Namespace: "sandbox", Service: "billing", Rule: "panic"})
	event := fmt.Sprintf(`{"kind":"Collector","ticket":"INC-%s","source":"events","connector":"logs","route":"code","finding":{"observedAt":%q,"environment":"lab","namespace":"sandbox","service":"billing","rule":"panic","count":1}}`, key, now.Format(time.RFC3339Nano))
	dedup := fmt.Sprintf("collector:%s:%d", key, now.UnixNano())
	verify := func(body string, when time.Time) error {
		_, _, _, err := p.VerifyEvent(body, p.Involved, "Fault", dedup, wf, when)
		return err
	}
	if err := verify(event, now); err != nil {
		t.Fatal(err, src.Connector())
	}
	for _, word := range []string{"code", "lab", "sandbox", "logs", "billing", "events", "INC-", "panic"} {
		if verify(strings.ReplaceAll(event, word, word+"x"), now) == nil {
			t.Fatal(word)
		}
	}
	if verify(event, now.Add(2*time.Hour)) == nil {
		t.Fatal("expired event accepted")
	}
	if _, _, _, e := p.VerifyEvent(event, p.Involved, "Fault", dedup, wf+"x", now); e == nil {
		t.Fatal("wrong workflow")
	}
	p.SystemRouting = false
	if verify(event, now) == nil {
		t.Fatal("not opted in")
	}
}
