package scheme

import (
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

func TestTypedContractRequires(t *testing.T) {
	var spec map[string]any
	if err := yaml.Unmarshal([]byte(`requires:
  - {type: cli, name: tool}
  - {type: connectOps, name: github.com/example/tool}
  - {interface: Interface/global/sample}
  - {type: auth, name: model, secretRef: ' secret:test '}
  - {type: component, from: market, key: sample}
  - {type: remote, name: build, endpoint: 'ssh://builder.example'}
`), &spec); err != nil {
		t.Fatal(err)
	}
	req := RequiresOfSpec(spec)
	if err := ValidateRequires(req); err != nil {
		t.Fatal(err)
	}
	if len(req) != len(schemelib.RequireTypeValues()) || req[2].Type != RequireTypeInterface || req[3].SecretRef != "secret:test" || req[4].Key != "sample" || req[5].Endpoint != "ssh://builder.example" {
		t.Fatal("dependency reader drift")
	}
	for _, item := range req {
		if !item.Type.Valid() || item.Level != RequireLevelMust {
			t.Fatal("invalid generated value")
		}
	}
	req[3].SecretRef = "plain"
	if ValidateRequires(req) == nil {
		t.Fatal("accepted a non-reference credential")
	}
}
