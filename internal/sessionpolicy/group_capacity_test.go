package sessionpolicy

import (
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"testing"
)

func TestSystemGroupLimits(t *testing.T) {
	type limit = schemelib.RuleSchemeSpecSystemGroupLimitsItem
	five, zero := 5, 0
	valid := limit{SystemGroup: "example", MaxConcurrent: &five}
	for _, c := range []struct {
		scope  string
		limits []limit
		ok     bool
	}{
		{"global", []limit{valid}, true}, {"example", []limit{valid}, false}, {"global", []limit{valid, valid}, false}, {"global", []limit{{SystemGroup: "example", MaxConcurrent: &zero}}, false}, {"global", []limit{{SystemGroup: "example"}}, false}, {"global", []limit{{SystemGroup: "global", MaxConcurrent: &five}}, false},
	} {
		if err := checkWorkflowBindings(c.scope, WorkflowRunPolicy, Rule{SystemGroupLimits: c.limits}); (err == nil) != c.ok {
			t.Fatal(c, err)
		}
	}
}
