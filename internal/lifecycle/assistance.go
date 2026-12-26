package lifecycle

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/assistance"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// Reports returns the persisted AssistantReport projection loaded with the graph.
func (g *Graph) Reports() []assistance.Report {
	return append([]assistance.Report(nil), g.reports...)
}

// SameSystemTree reports whether two registered systems share a system tree
// scope (one is the other's ancestor, or they share an ancestor).
func (g *Graph) SameSystemTree(a, b string) bool {
	if a == "" || b == "" || !g.SystemTree.Has(a) || !g.SystemTree.Has(b) {
		return false
	}
	chainB := g.SystemTree.Chain(b)
	for _, scope := range g.SystemTree.Chain(a) {
		if slices.Contains(chainB, scope) {
			return true
		}
	}
	return false
}

// DirectEditSystem reports whether the ServiceDesc opted into direct edits
// (framework/shared library exception). Default false.
func (g *Graph) DirectEditSystem(name string) bool {
	sys, ok := g.bySystem[name]
	if !ok || sys.Source != schemelib.KindServiceDesc {
		return false
	}
	o := g.objects[sys.Root]
	return o != nil && assistance.DirectEdit(o.Content)
}

func (g *Graph) skipAssistanceReport(r assistance.Report) bool {
	if r.Target == r.Source {
		return true
	}
	target, ok := g.bySystem[r.Target]
	if !ok || target.Source != schemelib.KindServiceDesc {
		return true
	}
	source, ok := g.bySystem[r.Source]
	if !ok || source.Source != schemelib.KindServiceDesc {
		return true
	}
	if o := g.objects[target.Root]; o != nil && assistance.DirectEdit(o.Content) {
		return true // framework/shared library exception
	}
	return g.SameSystemTree(target.Name, source.Name)
}

// CompletedAssistVersions derives the highest completed assistance run version
// per system from persisted completed ChangePlan receipts.
func (g *Graph) CompletedAssistVersions() map[string]int {
	out := map[string]int{}
	for _, entry := range g.Plans {
		p := entry.Plan
		if p.Loop == nil || p.Loop.AssistVersion <= 0 || p.Phase == schemelib.ChangePhaseSuperseded || p.Loop.State != "insync" {
			continue
		}
		if p.Loop.AssistVersion > out[p.Loop.System] {
			out[p.Loop.System] = p.Loop.AssistVersion
		}
	}
	return out
}

// AssistanceState is the deterministic projection of pending dependencies,
// completed versions and cycles for the current graph.
func (g *Graph) AssistanceState() assistance.State {
	return assistance.Resolve(g.reports, g.CompletedAssistVersions(), g.skipAssistanceReport)
}

// PendingObligationVersion returns the highest assistance version this system
// owes to systems depending on it.
func (g *Graph) PendingObligationVersion(system string) int {
	return g.AssistanceState().Obligations[system]
}

// PendingDependencies returns the dependencies of one target system, sorted by
// assisting system.
func (g *Graph) PendingDependencies(system string) []assistance.Dependency {
	return append([]assistance.Dependency(nil), g.AssistanceState().Pending[system]...)
}

// DependencyVersion returns the highest version across dependencies.
func DependencyVersion(deps []assistance.Dependency) int {
	v := 0
	for _, d := range deps {
		if d.Version > v {
			v = d.Version
		}
	}
	return v
}

func (g *Graph) latestLoop(sys System) *SystemLoop {
	var found *SystemLoop
	var seq int64
	for _, entry := range g.Plans {
		p := entry.Plan
		if p.Loop == nil || p.Loop.System != sys.Name || p.Phase == schemelib.ChangePhaseSuperseded {
			continue
		}
		if sys.Receipt != "" && p.Receipt != sys.Receipt {
			continue
		}
		if found == nil || p.Loop.Sequence > seq {
			loop := *p.Loop
			loop.AssistDependsOn = append([]assistance.Dependency(nil), p.Loop.AssistDependsOn...)
			found, seq = &loop, p.Loop.Sequence
		}
	}
	return found
}

// DependingPlan records that a system is waiting for assistance at version.
// It carries the version and the dependency edges so the state is traceable.
func (g *Graph) DependingPlan(sys System, deps []assistance.Dependency, version int, actor string) Plan {
	sources := make([]string, 0, len(deps))
	for _, d := range deps {
		sources = append(sources, fmt.Sprintf("%s v%d", d.System, d.Version))
	}
	changes := []string{fmt.Sprintf("%s · %s → depending · 协助版本 v%d · 等待 %s", sys.Name, sys.State, version, strings.Join(sources, "、"))}
	p := Plan{
		Operation: "assist", Target: sys.Root, Event: schemelib.EventTypeSystemChannel,
		Phase: schemelib.ChangePhaseCompleted, Systems: []string{sys.Name},
		Changes: changes, Impact: g.Impact(sys.Root), AssistVersion: version,
	}
	def := scheme.LifecycleRuleset().Approval
	loop := &SystemLoop{
		System: sys.Name, From: sys.State, State: "depending", Sequence: sys.Sequence + 1,
		Mode: def.Mode, Level: def.AuthLevel,
		Actor: actor, AssistVersion: version, AssistDependsOn: append([]assistance.Dependency(nil), deps...),
	}
	if prev := g.latestLoop(sys); prev != nil {
		loop.Mode, loop.Level, loop.Risk = prev.Mode, prev.Level, prev.Risk
		if loop.Mode == "" {
			loop.Mode = def.Mode
		}
		if loop.Level == 0 {
			loop.Level = def.AuthLevel
		}
	}
	p.Loop = loop
	g.attachEnvironments(&p)
	p.Digest = Hash([]any{p.Operation, p.Target, p.Systems, p.Changes, p.Loop, deps})
	return p
}

// ResumeAssistPlan builds the replan that releases a depending system after its
// dependencies completed. The plan carries the resolved assistance version as
// its run version so its own completion can release dependents in turn.
func (g *Graph) ResumeAssistPlan(sys System, version int, actor string) Plan {
	p := g.RevisionPlan(sys, sys.Root, "协助完成，按最新输入重新规划", "")
	if obligations := g.PendingObligationVersion(sys.Name); obligations > version {
		version = obligations
	}
	p.Loop.From = sys.State
	p.Loop.AssistDependsOn = nil
	p.Loop.Actor = actor
	p.Loop.AssistVersion = version
	p.AssistVersion = version
	if version > 0 {
		p.Changes = append([]string{fmt.Sprintf("%s · depending → syncing · 协助版本 v%d 完成", sys.Name, version)}, p.Changes...)
	} else {
		p.Changes = append([]string{fmt.Sprintf("%s · depending → syncing · 按最新输入重新规划", sys.Name)}, p.Changes...)
	}
	p.Digest = Hash(p)
	return p
}

// SortedSystems returns system declarations ordered by name.
func (g *Graph) SortedSystems() []System {
	out := append([]System(nil), g.Systems...)
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
