package main

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/setup"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

func TestPreparePreservesInstance(t *testing.T) {
	root, err := read(setup.DefaultScheme())
	if err != nil {
		t.Fatal(err)
	}
	dst, kinds, err := declarations(root)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate a previous registry with a local kind and extension.
	var keep []any
	for _, item := range kinds {
		k := item.(object)
		switch k["kind"] {
		case schemelib.KindSkill:
			continue
		case schemelib.KindWorkflow:
			fields := k["spec"].(object)
			delete(fields, schemelib.WorkflowFieldDesignRef)
			fields["instanceNote"] = "?string"
		case schemelib.KindChatMode:
			k["spec"].(object)[schemelib.ChatModeFieldMode] = "!talk|direct"
		}
		keep = append(keep, k)
	}
	dst[schemelib.SchemeFieldKinds] = append(keep, object{"kind": "Extension", "storage": "local/<name>.yaml"})
	dst[schemelib.SchemeFieldEventTypes] = []any{object{"type": "FioRuntimeFault", "source": "core", "route": "local"}}
	runtime := object{"extension": object{"enabled": false, "owner": "local"}}
	dst[schemelib.SchemeFieldRuntime] = runtime
	raw, err := yaml.Marshal(root)
	if err != nil {
		t.Fatal(err)
	}
	out, err := prepare(raw)
	if err != nil {
		t.Fatal(err)
	}
	next, err := scheme.Load(out)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"Extension", schemelib.KindSkill} {
		if _, err = next.Lookup(k); err != nil {
			t.Fatal(err)
		}
	}
	wf, _ := next.Lookup(schemelib.KindWorkflow)
	if wf.Spec[schemelib.WorkflowFieldDesignRef] == nil || wf.Spec["instanceNote"] != "?string" {
		t.Fatal("lost workflow fields")
	}
	evt, err := next.LookupEventType("FioRuntimeFault")
	if err != nil || evt.Route != "local" || len(next.EventTypeNames()) < 2 {
		t.Fatal("event registry not merged", err)
	}
	if !reflect.DeepEqual(runtime, next.Spec.Runtime) {
		t.Fatal("runtime changed")
	}
	twice, err := prepare(out)
	if err != nil || !bytes.Equal(out, twice) {
		t.Fatal("non-idempotent", err)
	}
}

func TestPrepareRejectsDestructiveChange(t *testing.T) {
	for _, pair := range [][2]object{
		{{"a": "?string"}, {"a": "?bool"}},
		{{"a": "?a|b|custom"}, {"a": "?a|b|c"}},
		{{}, {"a": "!string"}},
		{{"a": "?{x: string, local: ?string}"}, {"a": "?{x: string, extra: ?int}"}},
	} {
		if err := extend("demo", pair[0], pair[1]); err == nil {
			t.Fatalf("accepted %v", pair)
		}
	}
	path := filepath.Join(t.TempDir(), "existing.yaml")
	if err := os.WriteFile(path, setup.DefaultScheme(), 0600); err != nil {
		t.Fatal(err)
	}
	if err := run(path, path); !os.IsExist(err) {
		t.Fatalf("overwrite: %v", err)
	}
	if _, err := prepare(append(bytes.Clone(setup.DefaultScheme()), []byte("\n---\nkind: Other\n")...)); err == nil {
		t.Fatal("accepted second doc")
	}
}
