package workflowcontract

import (
	"encoding/json"
	"fmt"

	"gopkg.in/yaml.v3"
)

type NodeExecuteAdapter struct{}

func (NodeExecuteAdapter) Compile(s yaml.Node) (Action, error) {
	var c struct {
		Object string `yaml:"nodeExecute"`
		Op     string
	}
	if s.Decode(&c) != nil || !ref(c.Object, "NodeExecuteOps") {
		return Action{}, fmt.Errorf("invalid action")
	}
	return task(decodeExit, "nodeExecute", c.Object, c.Op)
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
