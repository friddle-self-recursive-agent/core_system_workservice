package workflowcontract

import (
	"encoding/json"
	"fmt"

	"gopkg.in/yaml.v3"
)

type ConnectOpsAdapter struct{}

func (ConnectOpsAdapter) Compile(s yaml.Node) (Action, error) {
	var c struct{ Connector, Op, Dispatch string }
	if s.Decode(&c) != nil || !ref(c.Connector, "ConnectorOps") {
		return Action{}, fmt.Errorf("invalid connector")
	}
	return task(decodeOperation, c.Dispatch, c.Connector, c.Op)
}

func decodeOperation(_ Command, raw json.RawMessage) (Result, error) {
	var rec struct {
		Result
		OperationID string
		Confirmed   bool
	}
	if json.Unmarshal(raw, &rec) != nil || !rec.Confirmed || rec.OperationID == "" {
		return Result{}, fmt.Errorf("unconfirmed operation")
	}
	return rec.Result, nil
}
