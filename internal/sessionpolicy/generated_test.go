package sessionpolicy

import (
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docalign"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

func TestGeneratedSessionDefaults(t *testing.T) {
	s := new(scheme.Scheme)
	Register(s)
	for _, name := range Kinds() {
		k, err := s.Lookup(name)
		if err != nil {
			t.Fatal(err)
		}
		cases := map[string]map[string]any{"default": DefaultSpec(name)}
		switch name {
		case schemelib.KindMemoryScheme, schemelib.KindMemoryMode:
			cases["full"] = DefaultSpecFull()
		case schemelib.KindRuleScheme:
			cases[docalign.Name] = DefaultSpec(docalign.Name)
			cases[WorkflowRunPolicy] = DefaultSpec(WorkflowRunPolicy)
		}
		for key, spec := range cases {
			if spec == nil {
				t.Fatalf("missing %s/%s", name, key)
			}
			raw, err := yaml.Marshal(map[string]any{"kind": name, "metadata": map[string]string{"scope": "global", "name": key}, "spec": spec})
			if err != nil {
				t.Fatal(err)
			}
			if err = scheme.ValidateDoc(k, raw); err != nil {
				t.Error(err)
			}
			if err = Validator(nil, name)(raw); err != nil {
				t.Errorf("%s/%s: %v", name, key, err)
			}
		}
	}
}
