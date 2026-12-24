package workflowcontract

import (
	"encoding/json"
	"fmt"

	"gopkg.in/yaml.v3"
)

type ServiceAdapter struct{}

func (ServiceAdapter) Compile(s yaml.Node) (Action, error) {
	var c struct{ Service, Op string }
	if s.Decode(&c) != nil || !ref(c.Service, "ServiceDesc") {
		return Action{}, fmt.Errorf("invalid service")
	}
	return task(decodeService, "service", c.Service, c.Op)
}

func decodeService(cmd Command, raw json.RawMessage) (Result, error) {
	var rec struct {
		Result
		Ticket Address
		Status string
	}
	if json.Unmarshal(raw, &rec) != nil || rec.Status != "completed" || rec.Ticket != cmd.ID {
		return Result{}, fmt.Errorf("unmatched service completion")
	}
	return rec.Result, nil
}
