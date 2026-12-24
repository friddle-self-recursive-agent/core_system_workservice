package workflowcontract

import (
	"encoding/json"
	"fmt"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

type GateAdapter struct{}

func (GateAdapter) Compile(s yaml.Node) (Action, error) {
	var c schemelib.GateNodeSpec
	if err := s.Decode(&c); err != nil {
		return Action{}, err
	}
	switch Control(c.Mode) {
	case Start, Success, Failure:
		return Action{Control: Control(c.Mode)}, nil
	case "approval":
		return task(decodeApproval, "wait", "approval")
	default:
		return Action{}, fmt.Errorf("unknown gate")
	}
}

func decodeApproval(cmd Command, raw json.RawMessage) (Result, error) {
	// Models a decision already authenticated by the approval service.
	var a struct{ Decision, Actor, InputDigest string }
	if json.Unmarshal(raw, &a) != nil || a.Actor == "" || a.InputDigest != cmd.ApprovalDigest() {
		return Result{}, fmt.Errorf("stale or missing approval")
	}
	switch a.Decision {
	case schemelib.EventTypeApprovalGranted:
		out := map[string]Artifact{}
		for k, v := range cmd.Inputs {
			out[k] = v.Artifact
		}
		return Result{a.Decision, out}, nil
	case schemelib.EventTypeApprovalRejected:
		return Result{Decision: a.Decision}, nil
	default:
		return Result{}, fmt.Errorf("invalid approval event")
	}
}
