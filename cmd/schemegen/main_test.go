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

func TestDeclarationDrift(t *testing.T) {
	k := kind{Name: "Demo", Spec: map[string]any{"mode": "?fast|slow"}}
	a, err := generate("demo", []kind{k})
	if err != nil {
		t.Fatal(err)
	}
	k.Spec["mode"] = "?fast|slow|auto"
	b, err := generate("demo", []kind{k})
	if err != nil || bytes.Equal(a, b) {
		t.Fatal("enum change must invalidate generated library", err)
	}
	k.Spec["café"] = "?string"
	if _, err := generate("demo", []kind{k}); err == nil {
		t.Fatal("non-ASCII field accepted")
	}
}

func TestBuiltinExcludesBusinessExtensions(t *testing.T) {
	ks := []kind{{Name: "Product", Builtin: true}, {Name: "BusinessWatch", Spec: map[string]any{"target": "string"}}}
	got, err := generate("builtin", ks)
	if err != nil {
		t.Fatal(err)
	}
	want, err := generate("builtin", ks[:1])
	if err != nil || !bytes.Equal(got, want) || !bytes.Contains(got, []byte("KindProduct")) {
		t.Fatalf("business extension changed product library: %v", err)
	}
	other, err := generate("guide", ks)
	if err != nil || !bytes.Contains(other, []byte("BusinessWatchSpec")) {
		t.Fatalf("separate Scheme lost its own object: %v", err)
	}
}

func TestEnumGeneration(t *testing.T) {
	k := kind{Name: "Demo", Spec: map[string]any{"mode": "?fast|use-cache", "names": "?[]one|two", "extension": "?default|<custom>"}}
	raw, err := generate("demo", []kind{k})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"type DemoSpecMode string", "DemoSpecModeUseCache", "func (v DemoSpecMode) Valid() bool", "[]DemoSpecNamesItem"} {
		if !bytes.Contains(raw, []byte(want)) {
			t.Fatalf("missing %s in %s", want, raw)
		}
	}
	if bytes.Contains(raw, []byte("type DemoSpecExtension string")) {
		t.Fatal("extension must remain open")
	}
	k.Spec["mode"] = "?use-cache|use_cache"
	if _, err = generate("demo", []kind{k}); err == nil {
		t.Fatal("accepted ambiguous enum names")
	}
}
