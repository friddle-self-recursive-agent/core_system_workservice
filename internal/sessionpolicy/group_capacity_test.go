package sessionpolicy

import (
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"testing"
)

func TestSystemLimits(t *testing.T) {
	type limit = schemelib.RuleSchemeSpecSystemLimitsItem
	five, zero := 5, 0
	valid := limit{System: "example", MaxConcurrent: &five}
	for _, c := range []struct {
		scope  string
		limits []limit
		ok     bool
	}{
		{"global", []limit{valid}, true}, {"team", []limit{valid}, false}, {"global", []limit{valid, valid}, false}, {"global", []limit{{System: "example", MaxConcurrent: &zero}}, false}, {"global", []limit{{System: "example"}}, false}, {"global", []limit{{System: "global", MaxConcurrent: &five}}, false},
	} {
		if err := checkWorkflowBindings(c.scope, WorkflowRunPolicy, Rule{SystemLimits: c.limits}); (err == nil) != c.ok {
			t.Fatal(c, err)
		}
	}
}
