package scheme

import (
	_ "embed"
	"slices"

	"gopkg.in/yaml.v3"
)

//go:embed system-lifecycle.yaml
var systemLifecycleYAML []byte

type SystemStateRule struct {
	Action      string   `json:"action,omitempty"`
	State       string   `json:"state"`
	Label       string   `json:"label"`
	Next        []string `json:"next"`
	Outcomes    []string `json:"outcomes,omitempty"`
	Execution   string   `json:"execution"`
	OnChange    string   `json:"onChange" yaml:"onChange"`
	Description string   `json:"description"`
}
type SystemOperation struct {
	Name    string `json:"name"`
	Label   string `json:"label"`
	Handler string `json:"handler"`
}
type LifecycleRules struct {
	DocumentApproval struct {
		Unit     string `json:"unit"`
		Decision string `json:"decision"`
		MaxFiles int    `json:"maxFiles" yaml:"maxFiles"`
	} `json:"documentApproval" yaml:"documentApproval"`
	ReferenceDocTypes []string `json:"referenceDocTypes" yaml:"referenceDocTypes"`
	Inputs            []string `json:"inputs"`
	Initial           string   `json:"initial"`
	Legacy            string   `json:"legacy"`
	Approval          struct {
		Mode      string `json:"mode"`
		AuthLevel int    `json:"authLevel" yaml:"authLevel"`
	} `json:"approval"`
	States     []SystemStateRule `json:"states"`
	Operations []SystemOperation `json:"operations"`
}

var builtinLifecycle = func() LifecycleRules {
	var doc struct{ Spec LifecycleRules }
	if err := yaml.Unmarshal(systemLifecycleYAML, &doc); err != nil {
		panic(err)
	}
	return doc.Spec
}()

func LifecycleRuleset() LifecycleRules { return builtinLifecycle }
func SystemRule(state string) (SystemStateRule, bool) {
	for _, r := range builtinLifecycle.States {
		if r.State == state {
			return r, true
		}
	}
	return SystemStateRule{}, false
}
func SystemInput(kind string) bool { return slices.Contains(builtinLifecycle.Inputs, kind) }
func IsReferenceDoc(docType string) bool {
	return docType != "" && slices.Contains(builtinLifecycle.ReferenceDocTypes, docType)
}
func SystemTransition(from, to string) bool {
	r, ok := SystemRule(from)
	return ok && slices.Contains(r.Next, to)
}
