package scheme

import "testing"

func TestAssistanceConfig(t *testing.T) {
	base := DefaultAssistanceConfig()
	if base.MaxVersion != 100 || base.AutoApprove {
		t.Fatalf("defaults=%+v", base)
	}
	if rules := LifecycleRuleset(); rules.Assistance.MaxVersion != 100 || rules.Assistance.AutoApprove {
		t.Fatalf("lifecycle rules assistance=%+v", rules.Assistance)
	}
	if got := (*Scheme)(nil).AssistanceConfig(); got != base {
		t.Fatalf("nil scheme config=%+v", got)
	}
	sch, err := Load([]byte(`apiVersion: core/v1
kind: Scheme
metadata: {name: test, scope: builtin}
spec:
  version: core/v1
  kinds:
    - {kind: Scheme, builtin: true, storage: core/scheme.yaml}
  runtime:
    assistance: {maxVersion: 7, autoApprove: true}
`))
	if err != nil {
		t.Fatal(err)
	}
	if got := sch.AssistanceConfig(); got.MaxVersion != 7 || !got.AutoApprove {
		t.Fatalf("runtime override=%+v", got)
	}
	bad, err := Load([]byte(`apiVersion: core/v1
kind: Scheme
metadata: {name: test, scope: builtin}
spec:
  version: core/v1
  kinds:
    - {kind: Scheme, builtin: true, storage: core/scheme.yaml}
  runtime:
    assistance: {maxVersion: zero, autoApprove: "maybe"}
`))
	if err != nil {
		t.Fatal(err)
	}
	if got := bad.AssistanceConfig(); got.MaxVersion != 100 || got.AutoApprove {
		t.Fatalf("malformed override must fall back: %+v", got)
	}
}
