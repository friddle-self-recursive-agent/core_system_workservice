package workflowcontract

import (
	"encoding/json"
	"fmt"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

type AgentAdapter struct{}

func (AgentAdapter) Compile(s yaml.Node) (Action, error) {
	var c schemelib.AgentNodeSpec
	if s.Decode(&c) != nil || !ref(c.AgentRef, schemelib.KindAgent) || (!ref(c.AgentWorkRef, schemelib.KindAgentWorkScheme) && !ref(c.AgentWorkRef, schemelib.KindWorkScheme)) {
		return Action{}, fmt.Errorf("invalid agent and work references")
	}
	return task(decodeAgent, "agent", c.AgentRef, c.AgentWorkRef)
}

func decodeAgent(_ Command, raw json.RawMessage) (Result, error) {
	var rec struct {
		Result
		Status, Session, Verdict string
	}
	if json.Unmarshal(raw, &rec) != nil || rec.Status != "completed" || rec.Session == "" {
		return Result{}, fmt.Errorf("incomplete session")
	}
	if !(rec.Verdict == "done" && rec.Decision == "advance" || rec.Verdict == "blocked" && rec.Decision == "blocked") {
		return Result{}, fmt.Errorf("unknown or conflicting verdict/decision")
	}
	return rec.Result, nil
}
