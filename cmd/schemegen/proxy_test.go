package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"gopkg.in/yaml.v3"
)

// Compare the two wire contracts without linking the optional tool into Core.
func TestMihomoProtocol(t *testing.T) {
	dir := os.Getenv("MIHOMO_REPO")
	if dir == "" {
		t.Skip("make proxy-check supplies the optional tool checkout")
	}
	load := func(base string) toolSchema {
		raw, err := os.ReadFile(filepath.Join(base, "scheme_define", "config.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		var schema toolSchema
		if err = yaml.Unmarshal(raw, &schema); err != nil {
			t.Fatal(err)
		}
		return schema
	}
	core, tool := load("../.."), load(dir)
	for _, name := range []string{"Source", "Result", "Confirmation", "EnsureRequest"} {
		fields := tool.Types[name]
		for i, f := range fields {
			if f.Type == "Source" {
				fields[i].Type = "ProxySource"
			}
		}
		if len(fields) == 0 || !reflect.DeepEqual(fields, core.Types["Proxy"+name]) {
			t.Errorf("incompatible proxy wire contract: %s", name)
		}
	}
}
