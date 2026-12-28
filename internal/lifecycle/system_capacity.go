package lifecycle

import (
	"errors"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// CheckSystemLimits validates workflow_run_policy.spec.systemLimits. Each
// entry names one system scope whose subtree shares a concurrency budget.
func CheckSystemLimits(limits []schemelib.RuleSchemeSpecSystemLimitsItem) error {
	seen := map[string]bool{}
	for _, item := range limits {
		system := item.System
		if !slug.MatchString(system) || system == "global" || system == "builtin" || seen[system] ||
			item.MaxConcurrent == nil || *item.MaxConcurrent < 1 {
			return errors.New("系统并发限制需要唯一系统名和正整数 maxConcurrent")
		}
		seen[system] = true
	}
	return nil
}

// FullSubtree reports the first applicable system subtree whose concurrency
// budget is full. The limit on a system recursively covers all descendants.
// Only the current plan of each system counts, regardless of workflow
// ownership. Recovery and evidence waits keep their delivery leases.
func (g *Graph) FullSubtree(system string) (string, error) {
	// Manual review may coexist with an idle approval. Count real
	// dispatches against the flow limit whenever a focused plan participates.
	if policy := g.SyncFlowPolicy(system); policy != nil {
		used, focused := 0, false
		for _, sys := range g.Systems {
			if sys.State != "syncing" {
				continue
			}
			inFlight := (Stage{State: sys.StageState}).Claimed()
			if inFlight {
				used++
			}
			if sys.Name == system || inFlight {
				for _, entry := range g.activePlans([]string{sys.Name}) {
					if entry.Loop != nil && entry.Loop.DocumentRevision > 0 {
						focused = true
					}
				}
			}
		}
		if focused && used >= policy.GlobalLimit() {
			return "global", nil
		}
	}
	obj := g.objects[WorkflowRunPolicyRef]
	if obj == nil {
		return "", nil
	}
	var rule schemelib.RuleSchemeSpec[any]
	if err := repository.DecodeObjectSpec(obj.Content, &rule); err != nil {
		return "", err
	}
	if err := CheckSystemLimits(rule.SystemLimits); err != nil {
		return "", err
	}
	for _, item := range rule.SystemLimits {
		if !g.SystemTree.Contains(item.System, system) {
			continue
		}
		used := 0
		for _, name := range g.SystemTree.Subtree(item.System) {
			sys, ok := g.bySystem[name]
			if !ok || sys.Source != schemelib.KindServiceDesc {
				continue
			}
			if sys.State == "syncing" && (sys.StageState == schemelib.StageStateRunning ||
				sys.StageState == schemelib.StageStateDispatching) {
				used++
			}
		}
		if used >= *item.MaxConcurrent {
			return item.System, nil
		}
	}
	return "", nil
}
