package lifecycle

import (
	"errors"
	"fmt"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/collector"
	reports "github.com/friddle-self-recursive-agent/core_system_workservice/internal/report"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// CollectorOwner requires one exact deployment identity. The instance name
// and the environment display name are not reliable cluster identifiers.
func CollectorOwner(instances []*Object, o collector.Observation) (*Object, error) {
	var found *Object
	for _, inst := range instances {
		if inst == nil || inst.Kind != schemelib.KindServiceInstance {
			continue
		}
		var doc struct {
			Metadata struct{ Labels map[string]string }
		}
		if err := yaml.Unmarshal(inst.Content, &doc); err != nil {
			return nil, fmt.Errorf("invalid instance %s: %w", ID(inst), err)
		}
		l := doc.Metadata.Labels
		cluster := l["cluster"]
		if cluster == "" {
			cluster = l["environment"]
		}
		workload := l["workload"]
		if workload == "" {
			workload = inst.Scope
		}
		if cluster != o.Environment || l["namespace"] != o.Namespace || workload != o.Service {
			continue
		}
		if found != nil {
			return nil, errors.New("多个 ServiceInstance 匹配，禁止跨系统选择")
		}
		found = inst
	}
	if found == nil {
		return nil, errors.New("缺少集群、命名空间和工作负载完全匹配的 ServiceInstance")
	}
	return found, nil
}

// CollectorReport maps an already verified observation to a plan input. It
// never grants approval or invents a delivery binding on the target system.
func (g *Graph) CollectorReport(instance *Object, o collector.Observation, route, ticket, event string, run int64) (reports.Spec, error) {
	sys, ok := g.System(instance.Scope)
	if !ok || sys.Name != instance.Scope || sys.Source != schemelib.KindServiceDesc || g.Object(sys.Root) == nil {
		return reports.Spec{}, errors.New("实例缺少所属 ServiceDesc")
	}
	tp, kind := reports.TypeBug, "WorkloadBug"
	if route == "ops" {
		tp, kind = "IncidentReport", "IncidentReport"
	} else if route != "code" {
		return reports.Spec{}, errors.New("无法识别的处置类型")
	}
	return reports.Spec{Type: tp, System: sys.Name, Source: ID(instance), Target: kind + "/" + sys.Name + "/" + ticket, Run: run, Revision: ticket, Verdict: route,
		Summary:  fmt.Sprintf("%s/%s %s · %s · %s · %d 次 · %s", o.Environment, o.Namespace, o.Service, o.Rule, ticket, o.Count, o.At.UTC().Format("2006-01-02T15:04:05.999999999Z")),
		Evidence: []string{"event/" + event, fmt.Sprintf("run/%d", run), fmt.Sprintf("%s@%d", ID(instance), instance.ResourceVersion)}}, nil
}

func (g *Graph) CheckCollectorPlan(s reports.Spec) error {
	sys, ok := g.System(s.System)
	if !ok {
		return errors.New("未登记系统")
	}
	p := g.RevisionPlan(sys, s.Target, s.Revision, "")
	if len(p.Blockers) > 0 {
		return errors.New(p.Blockers[0])
	}
	if p.Loop == nil || p.Loop.Mode != "human" {
		return errors.New("采集入口需要已审核的人工审批策略")
	}
	want := schemelib.StageKindDevelopment
	if s.Type == "IncidentReport" {
		want = schemelib.StageKindOperations
	}
	found := false
	for _, st := range p.Stages {
		if st.System != sys.Name {
			return errors.New("禁止跨系统派发")
		}
		if st.Kind == want && st.Workflow != "" {
			found = true
		}
		if st.Kind == schemelib.StageKindVerification && st.Workflow != "" && found {
			return nil
		}
	}
	return fmt.Errorf("缺少 %s 和后续独立复验阶段", want)
}
