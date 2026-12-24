package workflowcontract

import (
	"encoding/json"
	"fmt"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

type SubWorkflowAdapter struct{}

func (SubWorkflowAdapter) Compile(s yaml.Node) (Action, error) {
	var c schemelib.SubWorkflowNodeSpec
	if s.Decode(&c) != nil || !ref(c.Workflow, schemelib.KindWorkflow) {
		return Action{}, fmt.Errorf("invalid child workflow")
	}
	// Counts come from the parent-side joiner, never from a child.
	join := func(_ Command, raw json.RawMessage) (Result, error) {
		var r struct {
			Expected, Succeeded, Failed int
			Outputs                     map[string]Artifact
		}
		if json.Unmarshal(raw, &r) != nil || r.Expected < 1 || r.Succeeded < 0 || r.Failed < 0 || r.Succeeded+r.Failed != r.Expected || c.Mode == "single" && r.Expected != 1 {
			return Result{}, fmt.Errorf("no complete child set")
		}
		if r.Failed > 0 {
			if c.Join == "allSucceeded" {
				r.Outputs = nil
			}
			return Result{"children-failed", r.Outputs}, nil
		}
		return Result{"fanout-complete", r.Outputs}, nil
	}
	return task(join, "workflow", c.Workflow, string(c.Mode), string(c.Join))
}
