package proxyconnector

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

func TestMihomoObjects(t *testing.T) {
	dir := os.Getenv("MIHOMO_REPO")
	if dir == "" {
		t.Skip("make proxy-check supplies the optional tool checkout")
	}
	registry, err := scheme.LoadFile("../../internal/setup/default_scheme.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for file, kind := range map[string]string{"workservice.yaml": schemelib.KindWorkService, "connector-ops.yaml": schemelib.KindConnectorOps} {
		raw, err := os.ReadFile(filepath.Join(dir, "objects", file))
		if err != nil {
			t.Fatal(err)
		}
		k, err := registry.Lookup(kind)
		if err != nil {
			t.Fatal(err)
		}
		if err := scheme.ValidateDoc(k, raw); err != nil {
			t.Fatal(err)
		}
		if kind == schemelib.KindConnectorOps && !Registered(raw) {
			t.Fatal("tool registration does not match the client")
		}
	}
}
