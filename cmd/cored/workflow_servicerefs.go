package main

import (
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// workflowServiceRefs Workflow 声明原文 → unit=service|connectops 节点引用的 service
// 锚集（去重保序）。形态=workflow.md §1.3 节点声明（标量相位行无 unit——只有富节点可携
// unit/service）；connectops 节点可携 service（执行宿主）——其 requires 同闸（#212 R3
// 「workflow service/connectops 节点引用 service+op」）。
// 与 workflow 包 parsePhaseNode 同字段投影（声明面单源——字段漂移由 scheme 声明闸拦）。
// 不可解析=空集（可解析性由 ValidateDecl 既有闸拒绝，本面不双报）。
func workflowServiceRefs(raw []byte) []string {
	var doc struct {
		Spec struct {
			Phases []yaml.Node `yaml:"phases"`
		} `yaml:"spec"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for i := range doc.Spec.Phases {
		n := doc.Spec.Phases[i]
		if n.Kind != yaml.MappingNode {
			continue
		}
		var m struct {
			Unit    string `yaml:"unit"`
			Service string `yaml:"service"`
		}
		if err := n.Decode(&m); err != nil {
			continue
		}
		if (m.Unit != schemelib.NodeUnitService && m.Unit != schemelib.NodeUnitConnectops) || m.Service == "" || seen[m.Service] {
			continue
		}
		seen[m.Service] = true
		out = append(out, m.Service)
	}
	return out
}
