package workflowcontract

import (
	"encoding/json"
	"fmt"

	"gopkg.in/yaml.v3"
)

type AgentAdapter struct{}

func (AgentAdapter) Compile(s yaml.Node) (Action, error) {
	var c struct {
		AgentRef string `yaml:"agentRef"`
		Work     string `yaml:"agentWorkRef"`
	}
	if s.Decode(&c) != nil || !ref(c.AgentRef, "Agent") || (!ref(c.Work, "AgentWorkScheme") && !ref(c.Work, "WorkScheme")) {
		return Action{}, fmt.Errorf("invalid agent and work references")
	}
	return task(decodeAgent, "agent", c.AgentRef, c.Work)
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
