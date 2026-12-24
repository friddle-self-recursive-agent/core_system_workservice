package workflowcontract

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
)

type Address struct {
	Scope, Run, Node string
	Visit, Attempt   int
}

type Artifact struct{ Type, Ref, Digest string }
type Binding struct {
	Port     string
	Artifact Artifact
}

type Handoff struct {
	Producer         Address
	Decision, Target string
	Bindings         map[string]Binding
}

type Command struct {
	ID        Address
	Operation []string
	Inputs    map[string]Binding
}

func (c Command) ApprovalDigest() string {
	b, _ := json.Marshal(c)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

func bind(id Address, result Result, required map[string]string, e Edge) (Handoff, error) {
	if len(result.Outputs) != len(required) {
		return Handoff{}, fmt.Errorf("missing or extra outputs")
	}
	for name, typ := range required {
		v, ok := result.Outputs[name]
		if !ok || v.Type != typ || v.Ref == "" || v.Digest == "" {
			return Handoff{}, fmt.Errorf("invalid output %s", name)
		}
	}
	h := Handoff{id, result.Decision, e.To, map[string]Binding{}}
	for input, port := range e.Bind {
		h.Bindings[input] = Binding{port, result.Outputs[port]}
	}
	return h, nil
}

func (h Handoff) copy() Handoff { h.Bindings = maps.Clone(h.Bindings); return h }
