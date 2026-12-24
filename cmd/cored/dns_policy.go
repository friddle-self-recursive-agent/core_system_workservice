package main

import (
	"context"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// authorizesDNSRecord uses the registered provider as the source of the address.
// A request cannot substitute another provider, record, proxy mode or connector.
func (b *opsRunBridge) authorizesDNSRecord(ctx context.Context, run workflow.RunRecord, node workflow.NodeView, params map[string]any) bool {
	if b.repo == nil || node.Provider == "" {
		return false
	}
	obj, err := b.repo.Get(ctx, schemelib.KindProvider, "global", node.Provider)
	if err != nil || obj == nil {
		return false
	}
	var provider struct {
		Spec struct {
			Connector string `yaml:"connector"`
			Config    struct {
				Address string `yaml:"address"`
				Record  string `yaml:"record"`
				Proxied *bool  `yaml:"proxied"`
			} `yaml:"config"`
		} `yaml:"spec"`
	}
	if yaml.Unmarshal(obj.Content, &provider) != nil {
		return false
	}
	spec := provider.Spec
	if spec.Connector != "ConnectorOps/global/"+node.Connector || spec.Config.Proxied == nil || *spec.Config.Proxied ||
		spec.Config.Address == "" || spec.Config.Address != params["content"] || spec.Config.Record != params["name"] {
		return false
	}
	return b.scheme.AllowsDNSRecord(run.WorkflowScope, run.Workflow, node.Connector, node.Provider, spec.Config.Address, params)
}
