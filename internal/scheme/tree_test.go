package scheme

import "testing"

func TestTreeLimitsDefaultsAndOverrides(t *testing.T) {
	if got := DefaultTreeLimits(); got.SystemMaxDepth != 6 || got.DocMaxDepth != 6 {
		t.Fatalf("defaults=%+v", got)
	}
	if got := (*Scheme)(nil).TreeLimits(); got != DefaultTreeLimits() {
		t.Fatalf("nil scheme=%+v", got)
	}
	sch, err := Load([]byte(`apiVersion: core/v1
kind: Scheme
metadata: {name: test, scope: builtin}
spec:
  version: core/v1
  kinds:
    - {kind: Scheme, builtin: true, storage: core/scheme.yaml}
  runtime:
    systemTree: {maxDepth: 4}
    docHierarchy: {maxDepth: 8}
`))
	if err != nil {
		t.Fatal(err)
	}
	if got := sch.TreeLimits(); got.SystemMaxDepth != 4 || got.DocMaxDepth != 8 {
		t.Fatalf("override=%+v", got)
	}
	bad, err := Load([]byte(`apiVersion: core/v1
kind: Scheme
metadata: {name: test, scope: builtin}
spec:
  version: core/v1
  kinds:
    - {kind: Scheme, builtin: true, storage: core/scheme.yaml}
  runtime:
    systemTree: {maxDepth: zero}
    docHierarchy: {maxDepth: -1}
`))
	if err != nil {
		t.Fatal(err)
	}
	if got := bad.TreeLimits(); got != DefaultTreeLimits() {
		t.Fatalf("malformed override must fall back: %+v", got)
	}
}
