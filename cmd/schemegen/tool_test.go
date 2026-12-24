package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestToolGeneration(t *testing.T) {
	root := t.TempDir()
	source := []byte(`package: schemelib
types:
  Settings:
    - {name: IDs, key: ids, type: '[]string'}
    - {name: Visible, key: visible, type: '*bool', omitEmpty: true}
`)
	if err := os.MkdirAll(filepath.Join(root, "scheme_define"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "scheme_define", "config.yaml"), source, 0600); err != nil {
		t.Fatal(err)
	}
	if err := runTool(root, true); err == nil {
		t.Fatal("accepted missing library")
	}
	if err := runTool(root, false); err != nil {
		t.Fatal(err)
	}
	if err := runTool(root, true); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "schemelib", "config_scheme_gen.go")
	raw, err := os.ReadFile(path)
	if err != nil || !bytes.Contains(raw, []byte(`json:"visible,omitempty" yaml:"visible,omitempty"`)) || !bytes.Contains(raw, []byte("SettingsFieldIDs")) {
		t.Fatalf("output: %s %v", raw, err)
	}
	if err := os.WriteFile(path, []byte("hand-written"), 0600); err != nil {
		t.Fatal(err)
	}
	if runTool(root, true) == nil || runTool(root, false) == nil {
		t.Fatal("overwrote a hand-written file")
	}
	for _, bad := range []string{strings.Replace(string(source), "key: ids", "key: visible", 1), strings.Replace(string(source), "*bool", "Unknown", 1), strings.Replace(string(source), "visible", "bad.key", 1), string(source) + "---\n{}"} {
		if _, _, e := renderTool([]byte(bad)); e == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}
