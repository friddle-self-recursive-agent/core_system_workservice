package lifecycle

import (
	"errors"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

func CheckGroupLimits(limits []schemelib.RuleSchemeSpecSystemGroupLimitsItem) error {
	seen := map[string]bool{}
	for _, item := range limits {
		group := item.SystemGroup
		if !slug.MatchString(group) || group == "global" || group == "builtin" || seen[group] ||
			item.MaxConcurrent == nil || *item.MaxConcurrent < 1 {
			return errors.New("系统组并发需要唯一组名和正整数 maxConcurrent")
		}
		seen[group] = true
	}
	return nil
}

func (g *Graph) groupOf(sys System) string {
	obj := g.objects[sys.Root]
	if obj == nil || obj.Kind != schemelib.KindServiceDesc {
		return ""
	}
	return serviceGroup(obj.Content, g.specs[sys.Root])
}

// FullGroup runs under the same controller lock as the durable dispatch
// claim. Only the current plan of each system counts, regardless of workflow
// ownership. Recovery and evidence waits keep their delivery leases.
func (g *Graph) FullGroup(system string) (string, error) {
	obj := g.objects[WorkflowRunPolicyRef]
	if obj == nil {
		return "", nil
	}
	var rule schemelib.RuleSchemeSpec[any]
	if err := repository.DecodeObjectSpec(obj.Content, &rule); err != nil {
		return "", err
	}
	if err := CheckGroupLimits(rule.SystemGroupLimits); err != nil {
		return "", err
	}
	group := g.groupOf(g.bySystem[system])
	for _, rule := range rule.SystemGroupLimits {
		if rule.SystemGroup != group {
			continue
		}
		used := 0
		for _, sys := range g.Systems {
			if sys.State == "syncing" && (sys.StageState == schemelib.StageStateRunning ||
				sys.StageState == schemelib.StageStateDispatching) && g.groupOf(sys) == group {
				used++
			}
		}
		if used >= *rule.MaxConcurrent {
			return group, nil
		}
	}
	return "", nil
}
