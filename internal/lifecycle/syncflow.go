package lifecycle

import (
	"sort"
	"strconv"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

// SyncFlowPolicyName is the builtin RuleScheme name controlling deterministic
// admission, maxSyncing, queue ordering and wave gates for SystemLoop.
const SyncFlowPolicyName = "sync_flow_policy"

// SyncFlowPolicy is the deterministic flow-control policy (no agent/LLM
// decisions). It is resolved per system: system rule, group rule, then global.
type SyncFlowPolicy struct {
	Enabled    *bool      `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	MaxSyncing int        `yaml:"maxSyncing,omitempty" json:"maxSyncing,omitempty"`
	Order      string     `yaml:"order,omitempty" json:"order,omitempty"`
	Waves      []SyncWave `yaml:"waves,omitempty" json:"waves,omitempty"`
}

// SyncWave groups systems that may be admitted together and gates the next
// wave. Targets match system names, system groups or "*"; SystemGroup matches
// the ServiceDesc group. Gate values: "", "all_insync", "integration_acceptance".
type SyncWave struct {
	ID          string   `yaml:"id,omitempty" json:"id,omitempty"`
	Title       string   `yaml:"title,omitempty" json:"title,omitempty"`
	Targets     []string `yaml:"targets,omitempty" json:"targets,omitempty"`
	SystemGroup string   `yaml:"systemGroup,omitempty" json:"systemGroup,omitempty"`
	MaxSyncing  int      `yaml:"maxSyncing,omitempty" json:"maxSyncing,omitempty"`
	Gate        string   `yaml:"gate,omitempty" json:"gate,omitempty"`
}

func (p *SyncFlowPolicy) maxSyncing() int {
	if p == nil || p.MaxSyncing < 1 {
		return 1
	}
	return p.MaxSyncing
}

// GlobalLimit is the policy-wide concurrency cap (default 1).
func (p *SyncFlowPolicy) GlobalLimit() int { return p.maxSyncing() }

// EnabledPolicy reports whether the policy is present and not disabled.
func (p *SyncFlowPolicy) EnabledPolicy() bool {
	return p != nil && (p.Enabled == nil || *p.Enabled)
}

func parseSyncFlowPolicy(obj *Object) *SyncFlowPolicy {
	if obj == nil {
		return nil
	}
	var doc struct {
		Enabled  *bool           `yaml:"enabled,omitempty" json:"enabled,omitempty"`
		SyncFlow *SyncFlowPolicy `yaml:"syncFlow,omitempty" json:"syncFlow,omitempty"`
	}
	if err := repository.DecodeObjectSpec(obj.Content, &doc); err != nil || doc.SyncFlow == nil {
		return nil
	}
	p := doc.SyncFlow
	if doc.Enabled != nil {
		p.Enabled = doc.Enabled
	}
	if !p.EnabledPolicy() {
		return nil
	}
	if p.Order == "" {
		p.Order = "fifo"
	}
	return p
}

// SyncFlowPolicy resolves the most specific RuleScheme/<scope>/sync_flow_policy
// for a system (system -> system group -> global). nil means legacy direct flow.
func (g *Graph) SyncFlowPolicy(system string) *SyncFlowPolicy {
	if g == nil {
		return nil
	}
	scopes := []string{}
	if system != "" {
		scopes = append(scopes, system)
		if group := g.GroupOf(system); group != "" && group != system {
			scopes = append(scopes, group)
		}
	}
	scopes = append(scopes, "global")
	for _, scope := range scopes {
		if p := parseSyncFlowPolicy(g.objects["RuleScheme/"+scope+"/"+SyncFlowPolicyName]); p != nil {
			return p
		}
	}
	return nil
}

// WaveOf returns the declared wave index and metadata for a system, or the
// implicit final wave when no declared wave matches. When the policy declares
// no waves the implicit final wave is index 0.
func (p *SyncFlowPolicy) WaveOf(g *Graph, system string) (int, *SyncWave) {
	if p == nil {
		return 0, nil
	}
	group := ""
	if g != nil {
		group = g.GroupOf(system)
	}
	for i := range p.Waves {
		w := &p.Waves[i]
		if w.SystemGroup != "" && w.SystemGroup == group && group != "" {
			return i, w
		}
		for _, target := range w.Targets {
			if target == "*" || target == system || (group != "" && target == group) {
				return i, w
			}
		}
	}
	return len(p.Waves), nil
}

// WaveID returns the stable display identifier of a wave index.
func (p *SyncFlowPolicy) WaveID(index int) string {
	if p == nil {
		return ""
	}
	if index < 0 || (len(p.Waves) == 0) {
		return "direct"
	}
	if index >= len(p.Waves) {
		return "final"
	}
	if id := strings.TrimSpace(p.Waves[index].ID); id != "" {
		return id
	}
	return "wave-" + strconv.Itoa(index+1)
}

// WaveLimit returns the effective concurrency limit for a wave index:
// min(global maxSyncing, wave maxSyncing when set); implicit final wave
// defaults to one-by-one admission.
func (p *SyncFlowPolicy) WaveLimit(index int) int {
	if p == nil {
		return 1
	}
	limit := p.maxSyncing()
	if len(p.Waves) == 0 {
		return limit
	}
	if index >= len(p.Waves) {
		return 1
	}
	if w := p.Waves[index].MaxSyncing; w > 0 && w < limit {
		return w
	} else if w > 0 && limit == 1 && p.MaxSyncing == 0 {
		return w
	}
	return limit
}

// WaveGate returns the gate declared on a wave.
func (p *SyncFlowPolicy) WaveGate(index int) string {
	if p == nil || index < 0 || index >= len(p.Waves) {
		return ""
	}
	return strings.TrimSpace(p.Waves[index].Gate)
}

// WaitingEntry is a queued system waiting for deterministic admission.
type WaitingEntry struct {
	System     System
	Entry      PlanEntry
	Policy     *SyncFlowPolicy
	WaveIndex  int
	Wave       *SyncWave
	WaveID     string
	Position   int
	QueueOrder string
}

// WaitingEntries returns waiting systems in deterministic queue order.
func (g *Graph) WaitingEntries() []WaitingEntry {
	var out []WaitingEntry
	for _, sys := range g.Systems {
		if sys.State != "waiting" {
			continue
		}
		idx := -1
		for i := range g.Plans {
			if g.Plans[i].Receipt == sys.Receipt {
				idx = i
				break
			}
		}
		if idx < 0 {
			continue
		}
		entry := g.Plans[idx]
		// Only a waiting plan can be queued; an older syncing plan must not.
		if entry.Loop == nil || entry.Loop.State != "waiting" {
			continue
		}
		policy := g.SyncFlowPolicy(sys.Name)
		waveIdx := 0
		var wave *SyncWave
		if policy != nil {
			waveIdx, wave = policy.WaveOf(g, sys.Name)
		}
		out = append(out, WaitingEntry{
			System: sys, Entry: entry, Policy: policy,
			WaveIndex: waveIdx, Wave: wave, WaveID: func() string {
				if policy != nil {
					return policy.WaveID(waveIdx)
				}
				return ""
			}(),
			QueueOrder: entry.Loop.QueuedAt,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		orderA, orderB := "fifo", "fifo"
		if a.Policy != nil && a.Policy.Order != "" {
			orderA = a.Policy.Order
		}
		if b.Policy != nil && b.Policy.Order != "" {
			orderB = b.Policy.Order
		}
		if orderA != orderB {
			return orderA < orderB
		}
		if orderA == "name" {
			return a.System.Name < b.System.Name
		}
		if a.QueueOrder != b.QueueOrder {
			return a.QueueOrder < b.QueueOrder
		}
		if a.Entry.Loop != nil && b.Entry.Loop != nil && a.Entry.Loop.Sequence != b.Entry.Loop.Sequence {
			return a.Entry.Loop.Sequence < b.Entry.Loop.Sequence
		}
		return a.System.Name < b.System.Name
	})
	for i := range out {
		out[i].Position = i + 1
	}
	return out
}

// WaitingPlan builds a coalesced waiting plan. It carries pending input refs,
// wave/queue metadata and no stages (nothing may be dispatched while waiting).
func (g *Graph) WaitingPlan(sys System, target string, changes []string, pending map[string]string, reports []string, waveID, queuedAt, operation, schemeRef string) Plan {
	if target == "" {
		target = sys.Root
	}
	if operation == "" {
		operation = "update"
	}
	p := Plan{
		Operation: operation, Target: target, Event: "SystemChannel", Phase: "NeedsReview",
		Systems: []string{sys.Name}, Changes: append([]string(nil), changes...),
		Reports: append([]string(nil), reports...), Wave: waveID,
	}
	g.configureLoop(&p, sys, "waiting")
	if p.Loop == nil {
		p.Loop = &SystemLoop{System: sys.Name, Sequence: sys.Sequence + 1, From: sys.State, State: "waiting"}
	}
	if pending != nil {
		p.Loop.Pending = map[string]string{}
		for k, v := range pending {
			p.Loop.Pending[k] = v
		}
	}
	p.Loop.QueuedRevisions = len(p.Loop.Pending)
	if len(changes) > 0 {
		last := changes[len(changes)-1]
		if i := strings.LastIndex(last, " @ "); i >= 0 {
			p.Loop.LatestRevision = last[i+3:]
		}
	}
	p.Loop.QueuedAt = queuedAt
	p.Loop.Wave = waveID
	p.Loop.QueuePosition = 1 // scheduler refreshes exact position for queued entries
	p.Scheme = schemeRef
	g.attachEnvironments(&p)
	return p
}

// PromotePlan turns a waiting plan into a syncing plan carrying all coalesced
// revisions and reports. Caller appends any admission report, then computes
// Digest and writes both the superseded waiting plan and the promoted plan.
func (g *Graph) PromotePlan(entry PlanEntry, sys System, waveID string, position int) Plan {
	base := entry.Plan
	target := base.Target
	if target == "" {
		target = sys.Root
	}
	changes := append([]string(nil), base.Changes...)
	if len(changes) == 0 && base.Loop != nil {
		keys := make([]string, 0, len(base.Loop.Pending))
		for k := range base.Loop.Pending {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			rev := base.Loop.Pending[k]
			if rev == "" {
				changes = append(changes, k)
			} else {
				changes = append(changes, k+" @ "+rev)
			}
		}
	}
	p := g.RevisionPlan(sys, target, "", base.Scheme)
	if len(changes) > 0 {
		p.Changes = changes
	} else {
		p.Changes = []string{target + " @ queued"}
	}
	p.Operation = base.Operation
	if p.Operation == "" {
		p.Operation = "update"
	}
	p.Ref = entry.Receipt
	p.Wave = waveID
	p.Reports = append([]string(nil), base.Reports...)
	p.Loop.Actor = "scheduler"
	p.Loop.Wave = waveID
	p.Loop.QueuePosition = 0
	p.Loop.QueuedAt = base.Loop.QueuedAt
	if base.Loop != nil {
		p.Loop.QueuedRevisions = base.Loop.QueuedRevisions
		p.Loop.LatestRevision = base.Loop.LatestRevision
	}
	g.attachEnvironments(&p)
	return p
}

// WaveSystems returns the registered systems assigned to a wave index under a policy.
func (g *Graph) WaveSystems(policy *SyncFlowPolicy, index int) []string {
	if policy == nil {
		return nil
	}
	var out []string
	for _, sys := range g.Systems {
		if sys.Source != "ServiceDesc" {
			continue
		}
		idx, _ := policy.WaveOf(g, sys.Name)
		if idx == index {
			out = append(out, sys.Name)
		}
	}
	sort.Strings(out)
	return out
}
