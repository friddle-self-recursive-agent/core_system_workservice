// Package workflowcontract is an offline, in-memory contract model.
// It never contacts a worker. Decode receives a receipt from a trusted bridge,
// not untrusted model text. Outbound operations are descriptions, not commands to run.
package workflowcontract

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

type NodeAdapter interface {
	Compile(spec yaml.Node) (Action, error)
}

type Registry map[string]NodeAdapter

func (r Registry) Register(id string, a NodeAdapter) error {
	if id == "" || a == nil || r[id] != nil {
		return fmt.Errorf("invalid or duplicate adapter %q", id)
	}
	r[id] = a
	return nil
}

type Control string

const (
	Task    Control = ""
	Start   Control = "start"
	Success Control = "success"
	Failure Control = "failure"
)

type Decoder func(Command, json.RawMessage) (Result, error)
type Action struct {
	Control   Control
	Operation []string
	Decode    Decoder
}

type Result struct {
	Decision string
	Outputs  map[string]Artifact
}

func ref(s, kind string) bool {
	p := strings.Split(s, "/")
	return len(p) == 3 && p[0] == kind && p[1] != "" && p[2] != ""
}

func task(decode Decoder, parts ...string) (Action, error) {
	for _, p := range parts {
		if strings.TrimSpace(p) == "" {
			return Action{}, fmt.Errorf("empty operation component")
		}
	}
	return Action{Operation: parts, Decode: decode}, nil
}

// DefaultRegistry returns a private copy of the built-in node adapters.
func DefaultRegistry() Registry {
	return Registry{
		schemelib.ConnectOpsNodeAdapter:  ConnectOpsAdapter{},
		schemelib.NodeExecuteNodeAdapter: NodeExecuteAdapter{},
		schemelib.AgentNodeAdapter:       AgentAdapter{},
		schemelib.ServiceNodeAdapter:     ServiceAdapter{},
		schemelib.SubWorkflowNodeAdapter: SubWorkflowAdapter{},
		schemelib.GateNodeAdapter:        GateAdapter{},
	}
}
