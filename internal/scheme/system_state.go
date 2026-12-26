package scheme

import (
	_ "embed"
	"slices"
	"time"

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
	Recovery struct {
		LaunchFailure struct {
			MaxRetries     int   `json:"maxRetries" yaml:"maxRetries"`
			BackoffSeconds []int `json:"backoffSeconds" yaml:"backoffSeconds"`
		} `json:"launchFailure" yaml:"launchFailure"`
	} `json:"recovery" yaml:"recovery"`
	Assistance struct {
		MaxVersion  int  `json:"maxVersion" yaml:"maxVersion"`
		AutoApprove bool `json:"autoApprove" yaml:"autoApprove"`
	} `json:"assistance" yaml:"assistance"`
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

// LaunchRetry reports whether automatic attempt retries+1 after a confirmed
// launcher failure is allowed, and how long the system waits before it. A
// launcher failure created no session, so nothing was executed or delivered.
func LaunchRetry(retries int) (time.Duration, bool) {
	rule := builtinLifecycle.Recovery.LaunchFailure
	if retries < 0 || retries >= rule.MaxRetries || rule.MaxRetries < 1 {
		return 0, false
	}
	seconds := 0
	if len(rule.BackoffSeconds) > 0 {
		i := min(retries, len(rule.BackoffSeconds)-1)
		if rule.BackoffSeconds[i] > 0 {
			seconds = rule.BackoffSeconds[i]
		}
	}
	return time.Duration(seconds) * time.Second, true
}
func IsReferenceDoc(docType string) bool {
	return docType != "" && slices.Contains(builtinLifecycle.ReferenceDocTypes, docType)
}
func SystemTransition(from, to string) bool {
	r, ok := SystemRule(from)
	return ok && slices.Contains(r.Next, to)
}
