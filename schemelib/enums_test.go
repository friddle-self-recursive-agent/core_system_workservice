package schemelib

import (
	"encoding/json"
	"reflect"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestTypedContractRoundTrip(t *testing.T) {
	raw := []byte(`requires:
 - {type: auth, name: model, secretRef: "secret:example"}
 - {type: component, from: market, key: sample}
 - {type: remote, name: builder, endpoint: "ssh://example.invalid"}
approval: {mode: human}
trustGate: {mode: both, skipFor: [ConnectorOps/global/test]}
`)
	var w WorkflowSpec
	if err := yaml.Unmarshal(raw, &w); err != nil {
		t.Fatal(err)
	}
	var service ServiceDescSpec
	if err := yaml.Unmarshal(raw, &service); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(service.Requires, w.Requires) || len(w.Requires) != 3 || w.Requires[0].SecretRef != "secret:example" || w.Requires[1].From != "market" || w.Requires[1].Key != "sample" || w.Requires[2].Endpoint != "ssh://example.invalid" || w.Approval == nil || !w.Approval.Mode.Valid() || w.TrustGate == nil || len(w.TrustGate.SkipFor) != 1 {
		t.Fatal("lost fields in dependency or workflow contract")
	}
	b, err := json.Marshal(w)
	var got WorkflowSpec
	if err != nil || json.Unmarshal(b, &got) != nil || !reflect.DeepEqual(w, got) {
		t.Fatal("wire fields changed")
	}
	if NodeUnit("unsupported").Valid() || NodeUnit("").Valid() || !NodeUnit(NodeUnitAgent).Valid() || RequireType("unsupported").Valid() {
		t.Fatal("bad enum validation")
	}
	units := NodeUnitValues()
	units[0] = "invalid"
	if !NodeUnitValues()[0].Valid() {
		t.Fatal("shared enum slice changed")
	}
}
