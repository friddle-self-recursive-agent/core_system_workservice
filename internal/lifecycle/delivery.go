package lifecycle

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/delivery"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// Called for both explicit state transitions and queued SystemChannel revisions.
func (g *Graph) configureDelivery(p *Plan, schemeRef string) {
	spec := g.specs[schemeRef]
	raw, present := spec[schemelib.SystemSchemeFieldDelivery]
	if !present && g.DeliveryBindings == nil {
		return
	}
	snap := &delivery.Snapshot{Bindings: map[string]delivery.Bindings{}, SchemeVersions: map[string]int64{}}
	if present {
		encoded, err := json.Marshal(raw)
		if err == nil {
			d := json.NewDecoder(bytes.NewReader(encoded))
			d.DisallowUnknownFields()
			err = d.Decode(&snap.Config)
		}
		if err == nil {
			err = snap.Config.Validate()
		}
		if err != nil {
			p.Blockers = append(p.Blockers, "交付配置无效 · "+err.Error())
			return
		}
	}
	for _, ref := range []string{schemeRef, p.Scheme} {
		if n := g.Index[ref]; n != nil {
			snap.SchemeVersions[ref] = n.Revision
		}
	}
	// With no explicit schemeRef the workflow policy combines the system's
	// applicable schemes. Pin each contributing revision.
	if len(p.Systems) == 1 {
		sys, _ := g.System(p.Systems[0])
		if text(g.specs[sys.Root][schemelib.ServiceDescFieldSchemeRef]) == "" {
			for _, n := range g.Manifest(sys.Name) {
				if n.Kind == schemelib.KindSystemScheme {
					snap.SchemeVersions[n.ID] = n.Revision
				}
			}
		}
	}
	base := p.Stages
	previous := -1
	for _, s := range base {
		rank := slices.Index([]string{schemelib.StageKindDocument, schemelib.StageKindBootstrap, schemelib.StageKindDevelopment, schemelib.StageKindOperations, schemelib.StageKindDeployment, schemelib.StageKindVerification}, s.Kind)
		if present && rank <= previous {
			p.Blockers = append(p.Blockers, "交付阶段应按文档、初始化、开发、维护、部署、复验顺序各执行一次")
			return
		}
		previous = rank
	}
	p.Stages = nil
	for _, s := range base {
		if !present || s.Kind == schemelib.StageKindDocument {
			p.Stages = append(p.Stages, s)
		}
		if s.Workflow == "" {
			continue
		}
		key := s.Workflow
		shared := g.specs[s.Workflow][schemelib.WorkflowFieldPlanStages] != nil
		if shared {
			key += "#" + s.Kind
		}
		if _, ok := snap.Bindings[key]; ok {
			continue
		}
		flow := g.objects[s.Workflow]
		// A reviewed bootstrap template is part of this plan, not yet stored.
		if flow == nil {
			for _, o := range p.objects {
				if o.Kind == schemelib.KindWorkflow && ID(o) == s.Workflow {
					flow = o
					break
				}
			}
		}
		if g.DeliveryBindings == nil || flow == nil {
			p.Blockers = append(p.Blockers, "无法解析工作流输入 "+s.Workflow)
			continue
		}
		system := ""
		if shared {
			system = s.System
			var err error
			flow, err = expandStageWorkflow(flow, g.objects[schemeRef], system, s.Kind, s.SystemScope != "" && s.SystemScope == flow.Scope)
			if err != nil {
				p.Blockers = append(p.Blockers, key+" · "+err.Error())
				continue
			}
		}
		b, err := g.DeliveryBindings(flow, system)
		if err != nil {
			p.Blockers = append(p.Blockers, s.Workflow+" · "+err.Error())
			continue
		}
		if shared {
			if b.Versions == nil {
				b.Versions = map[string]int64{}
			}
			b.StageScheme = schemeRef
			b.Versions[schemeRef] = g.objects[schemeRef].ResourceVersion
			b.Versions[s.Workflow] = flow.ResourceVersion
		}
		snap.Bindings[key] = b
	}
	for _, u := range snap.Units {
		for _, s := range base {
			if s.Kind != schemelib.StageKindDocument {
				s.Unit = u.Name
				p.Stages = append(p.Stages, s)
			}
		}
	}
	if present && slices.ContainsFunc(base, func(s Stage) bool { return s.Kind != schemelib.StageKindDocument }) && !slices.ContainsFunc(base, func(s Stage) bool { return s.Kind == schemelib.StageKindVerification }) {
		p.Blockers = append(p.Blockers, "交付单元缺少复验阶段")
	}
	snap.Digest = Hash(snap)
	p.Delivery = snap
}

func (p Plan) Assignment(index int) *delivery.Assignment {
	s := p.Stages[index]
	return p.Delivery.Assignment(s.Unit, s.Kind, s.Workflow)
}

// YAML reads an absent map back as an empty map. Compare the actual
// bindings without rewriting the reviewed snapshot or its digest.
func comparableBindings(src map[string]delivery.Bindings) map[string]delivery.Bindings {
	out := make(map[string]delivery.Bindings, len(src))
	for ref, b := range src {
		if len(b.Versions) == 0 {
			b.Versions = nil
		}
		out[ref] = b
	}
	return out
}

// Pending differences retain the reviewed and proposed values independently.
func (g *Graph) DeliveryChanges(p Plan, sys System) []string {
	if p.Delivery == nil {
		return nil
	}
	next := Plan{Operation: p.Operation, Target: p.Target, Event: p.Event, Scheme: p.Scheme, Systems: p.Systems}
	g.configureLoop(&next, sys, "syncing")
	if next.Delivery == nil {
		return append([]string{"交付配置已移除或无效"}, next.Blockers...)
	}
	var changes []string
	for _, s := range p.Delivery.Units {
		i := slices.IndexFunc(next.Delivery.Units, func(u delivery.Unit) bool { return u.Name == s.Name })
		if i < 0 {
			changes = append(changes, "移除单元 "+s.Name)
			continue
		}
		n := next.Delivery.Units[i]
		if Hash(s) != Hash(n) {
			a, _ := json.Marshal(s)
			b, _ := json.Marshal(n)
			changes = append(changes, fmt.Sprintf("%s · %s → %s", s.Name, a, b))
		}
	}
	for _, n := range next.Delivery.Units {
		if !slices.ContainsFunc(p.Delivery.Units, func(u delivery.Unit) bool { return u.Name == n.Name }) {
			changes = append(changes, "新增单元 "+n.Name)
		}
	}
	diff := func(label string, old, new any) {
		a, _ := json.Marshal(old)
		b, _ := json.Marshal(new)
		if !bytes.Equal(a, b) {
			changes = append(changes, fmt.Sprintf("%s · %s → %s", label, a, b))
		}
	}
	if len(p.Delivery.Acceptance)+len(next.Delivery.Acceptance) > 0 {
		diff("验收", p.Delivery.Acceptance, next.Delivery.Acceptance)
	}
	diff("执行输入", comparableBindings(p.Delivery.Bindings), comparableBindings(next.Delivery.Bindings))
	if len(p.Delivery.SchemeVersions)+len(next.Delivery.SchemeVersions) > 0 {
		diff("方案版本", p.Delivery.SchemeVersions, next.Delivery.SchemeVersions)
	}
	return changes
}
