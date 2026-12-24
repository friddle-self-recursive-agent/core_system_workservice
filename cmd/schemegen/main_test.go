package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestGeneration(t *testing.T) {
	k := kind{Name: "Demo", Spec: map[string]any{"items": "![]{name: !string, enabled: ?bool}", "imports": "?[]ref", "extra": "?map"}}
	raw, err := generate("demo", []kind{k})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"DemoFieldImports", "[]string", "DemoSpecItemsItem", "*bool", "enabled,omitempty", "map[string]any"} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("missing %s in %s", want, raw)
		}
	}
	again, err := generate("demo", []kind{k})
	if err != nil || !bytes.Equal(raw, again) {
		t.Fatal("non-deterministic output", err)
	}
	if _, err = generate("demo", []kind{k, k}); err == nil {
		t.Fatal("duplicate kind accepted")
	}
	k.Spec["a-b"], k.Spec["a_b"] = "?int", "?int"
	if _, err = generate("demo", []kind{k}); err == nil {
		t.Fatal("colliding field names accepted")
	}
}
