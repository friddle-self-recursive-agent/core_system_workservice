package workflowcontract

import (
	"encoding/json"
	"fmt"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

type ConnectOpsAdapter struct{}

func (ConnectOpsAdapter) Compile(s yaml.Node) (Action, error) {
	var c schemelib.ConnectOpsNodeSpec
	if s.Decode(&c) != nil || !ref(c.Connector, schemelib.KindConnectorOps) {
		return Action{}, fmt.Errorf("invalid connector")
	}
	return task(decodeOperation, string(c.Dispatch), c.Connector, c.Op)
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
