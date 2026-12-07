package docrepo

import "testing"

func TestProvenanceValidate(t *testing.T) {
	cases := []struct {
		name string
		p    Provenance
		ok   bool
	}{
		{"empty", Provenance{}, true},
		{"run only", Provenance{TriggerRun: "28477"}, true},
		{"all three", Provenance{TriggerRun: "28543", TriggerEvent: "evt-abc_1", TriggerIssue: "Repository/global/core_system_workservice#335"}, true},
		{"bad run", Provenance{TriggerRun: "run-1"}, false},
		{"bad event injection", Provenance{TriggerEvent: "x\ninjected"}, false},
		{"bad issue", Provenance{TriggerIssue: "bad value with space"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := c.p.Validate()
			if c.ok && err != nil {
				t.Fatalf("expect ok, got %v", err)
			}
			if !c.ok && err == nil {
				t.Fatal("expect reject, got ok")
			}
		})
	}
}

func TestProvenanceStringRoundTrip(t *testing.T) {
	p := Provenance{TriggerRun: "28477", TriggerEvent: "evt-1", TriggerIssue: "global/core_system_workservice#335"}
	s := p.String()
	got := ParseProvenance(s)
	if got != p {
		t.Fatalf("round-trip mismatch: %+v vs %+v (s=%q)", got, p, s)
	}
	partial := Provenance{TriggerRun: "9"}
	if rs := ParseProvenance(partial.String()); rs != partial {
		t.Fatalf("partial round-trip mismatch: %+v", rs)
	}
	empty := Provenance{}
	if !empty.Empty() || empty.String() != "" {
		t.Fatalf("empty must be empty: %+v %q", empty, empty.String())
	}
}

func TestProvenanceLabels(t *testing.T) {
	p := Provenance{TriggerRun: "7", TriggerIssue: "global/r#3"}
	labels := p.Labels()
	if len(labels) != 2 || labels[LabelTriggerRun] != "7" || labels[LabelTriggerIssue] != "global/r#3" {
		t.Fatalf("labels mismatch: %+v", labels)
	}
	if _, ok := labels[LabelTriggerEvent]; ok {
		t.Fatal("absent trigger-event must not appear")
	}
}

func TestExtractCommentProvenanceAndFillMissing(t *testing.T) {
	doc := "# rule\n\n<!-- doc-supplement: rule-gap · core/trigger-run=100;core/trigger-issue=Repository/global/r#1 -->\n\n" +
		"<!-- doc-supplement: rule-gap · core/trigger-run=28477;core/trigger-event=evt-28477;core/trigger-issue=Repository/global/core_system_workservice#335 -->\n"
	got := ExtractCommentProvenance(doc)
	want := Provenance{TriggerRun: "28477", TriggerEvent: "evt-28477", TriggerIssue: "Repository/global/core_system_workservice#335"}
	if got != want {
		t.Fatalf("extract mismatch: %+v vs %+v", got, want)
	}
	// 显式字段优先，空位由 fallback 补齐
	explicit := Provenance{TriggerRun: "99999"}
	merged := explicit.FillMissing(got)
	if merged.TriggerRun != "99999" || merged.TriggerEvent != "evt-28477" || merged.TriggerIssue != want.TriggerIssue {
		t.Fatalf("fillMissing mismatch: %+v", merged)
	}
	if !ExtractCommentProvenance("# plain markdown\n").Empty() {
		t.Fatal("plain markdown must yield empty provenance")
	}
}
