package workflowcontract

import (
	"encoding/json"
	"fmt"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

type NodeExecuteAdapter struct{}

func (NodeExecuteAdapter) Compile(s yaml.Node) (Action, error) {
	var c schemelib.NodeExecuteNodeSpec
	if s.Decode(&c) != nil || !ref(c.NodeExecute, schemelib.KindNodeExecuteOps) {
		return Action{}, fmt.Errorf("invalid action")
	}
	return task(decodeExit, "nodeExecute", c.NodeExecute, c.Op)
}

func decodeExit(_ Command, raw json.RawMessage) (Result, error) {
	var rec struct {
		Result
		ExitCode *int
	}
	if json.Unmarshal(raw, &rec) != nil || rec.ExitCode == nil || *rec.ExitCode != 0 {
		return Result{}, fmt.Errorf("no clean exit")
	}
	return rec.Result, nil
}
