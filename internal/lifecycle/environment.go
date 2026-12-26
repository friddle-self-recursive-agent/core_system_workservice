package lifecycle

import (
	"slices"
	"sort"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// EnvironmentStatus is the per-environment projection attached to a system
// status and a ChangePlan. A system still has one state machine; multiple
// environments are annotations (name/status/docs), never separate systems.
type EnvironmentStatus struct {
	Name      string   `json:"name" yaml:"name"`
	Status    string   `json:"status" yaml:"status"` // synced | pending
	Docs      []string `json:"docs,omitempty" yaml:"docs,omitempty"`
	Reference bool     `json:"reference,omitempty" yaml:"reference,omitempty"`
	DocScope  string   `json:"docScope,omitempty" yaml:"docScope,omitempty"`
}

// EnvironmentDoc is a design-repository document associated with environments.
type EnvironmentDoc struct {
	Ref          string   `json:"ref" yaml:"ref"`
	System       string   `json:"system,omitempty" yaml:"system,omitempty"`
	SystemGroup  string   `json:"systemGroup,omitempty" yaml:"systemGroup,omitempty"`
	Environments []string `json:"environments,omitempty" yaml:"environments,omitempty"`
	DocScope     string   `json:"docScope,omitempty" yaml:"docScope,omitempty"`
	Status       string   `json:"status,omitempty" yaml:"status,omitempty"` // active|reference|disabled
}

type envDeclaration struct {
	Name   string
	Docs   []string
	Status string
}

// systemEnvironments reads SystemScheme.environments declarations for a system.
func (g *Graph) systemEnvironments(system string) []envDeclaration {
	var out []envDeclaration
	for _, n := range g.Nodes {
		if n.Kind != schemelib.KindSystemScheme || n.Owner != system {
			continue
		}
		obj := g.Object(n.ID)
		if obj == nil {
			continue
		}
		var doc struct {
			Spec struct {
				Environments []struct {
					Name   string   `yaml:"name"`
					Docs   []string `yaml:"docs"`
					DocRef string   `yaml:"docRef"`
					Status string   `yaml:"status"`
				} `yaml:"environments"`
			} `yaml:"spec"`
		}
		if yaml.Unmarshal(obj.Content, &doc) != nil {
			continue
		}
		for _, e := range doc.Spec.Environments {
			name := strings.ToLower(strings.TrimSpace(e.Name))
			if name == "" {
				continue
			}
			docs := append([]string(nil), e.Docs...)
			if e.DocRef != "" {
				docs = append(docs, e.DocRef)
			}
			out = append(out, envDeclaration{Name: name, Docs: docs, Status: strings.TrimSpace(e.Status)})
		}
	}
	return out
}

// environmentScan flattens all scanned environment documents. Scanning is
// global because shared group documents and explicitly declared documents may
// live in another system's directory or in a group document path.
func (g *Graph) environmentScan() (map[string]EnvironmentDoc, []EnvironmentDoc, bool) {
	if g == nil || g.EnvironmentDocs == nil {
		return map[string]EnvironmentDoc{}, nil, false
	}
	keys := make([]string, 0, len(g.EnvironmentDocs))
	for key := range g.EnvironmentDocs {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	byRef := map[string]EnvironmentDoc{}
	var all []EnvironmentDoc
	for _, key := range keys {
		for _, d := range g.EnvironmentDocs[key] {
			d.Ref = strings.TrimSpace(d.Ref)
			if d.Ref == "" {
				continue
			}
			if d.System == "" && key != "" && key != "global" && !strings.HasPrefix(key, "group:") {
				d.System = key
			}
			if existing, ok := byRef[d.Ref]; ok {
				if existing.SystemGroup == "" {
					existing.SystemGroup = d.SystemGroup
				}
				if len(existing.Environments) == 0 {
					existing.Environments = d.Environments
				}
				if existing.DocScope == "" {
					existing.DocScope = d.DocScope
				}
				if existing.System == "" {
					existing.System = d.System
				}
				byRef[d.Ref] = existing
				continue
			}
			byRef[d.Ref] = d
			all = append(all, d)
		}
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].Ref < all[j].Ref })
	return byRef, all, true
}

// lookupEnvironmentDoc resolves an exact canonical ref, then a unique
// DesignDoc/<ref> or suffix form used by hand-written declarations.
func lookupEnvironmentDoc(byRef map[string]EnvironmentDoc, ref string) (EnvironmentDoc, bool) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return EnvironmentDoc{}, false
	}
	if d, ok := byRef[ref]; ok {
		return d, true
	}
	if d, ok := byRef["DesignDoc/"+ref]; ok {
		return d, true
	}
	var match EnvironmentDoc
	found := false
	for r, d := range byRef {
		if r == ref || strings.HasSuffix(r, "/"+ref) {
			if found && match.Ref != d.Ref {
				return EnvironmentDoc{}, false // ambiguous suffix
			}
			match, found = d, true
		}
	}
	return match, found
}

func environmentDocRelevant(d EnvironmentDoc, system, group string) bool {
	if d.System != "" && strings.EqualFold(strings.TrimSpace(d.System), system) {
		return true
	}
	return group != "" && strings.EqualFold(strings.TrimSpace(d.SystemGroup), group)
}

// EnvironmentsFor derives environment annotations for a system. Matching
// environment documents (owned by the system, shared with its ServiceDesc
// system_group, or explicitly declared) make that environment synced; declared
// environments without matching non-disabled docs remain pending.
func (g *Graph) EnvironmentsFor(system string) []EnvironmentStatus {
	if system == "" {
		return nil
	}
	decls := g.systemEnvironments(system)
	byRef, allDocs, scanAvailable := g.environmentScan()
	group := strings.ToLower(strings.TrimSpace(g.GroupOf(system)))
	order := []string{}
	docsByEnv := map[string][]string{}
	declared := map[string]envDeclaration{}
	addEnv := func(name string) {
		name = strings.ToLower(strings.TrimSpace(name))
		if name == "" {
			return
		}
		if _, ok := docsByEnv[name]; !ok {
			docsByEnv[name] = nil
			order = append(order, name)
		}
	}
	addDoc := func(env, ref string) {
		env = strings.ToLower(strings.TrimSpace(env))
		ref = strings.TrimSpace(ref)
		if env == "" || ref == "" {
			return
		}
		addEnv(env)
		if !slices.Contains(docsByEnv[env], ref) {
			docsByEnv[env] = append(docsByEnv[env], ref)
		}
	}
	for _, d := range decls {
		addEnv(d.Name)
		declared[d.Name] = d
		for _, ref := range d.Docs {
			if strings.TrimSpace(ref) == "" {
				continue
			}
			// Prefer the scanned canonical ref so shared docs are listed by
			// their repository address even when declared via an alias.
			if doc, ok := lookupEnvironmentDoc(byRef, ref); ok {
				ref = doc.Ref
			}
			addDoc(d.Name, ref)
		}
	}
	for _, doc := range allDocs {
		if !environmentDocRelevant(doc, system, group) {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(doc.Status), "disabled") {
			continue
		}
		envs := append([]string(nil), doc.Environments...)
		if len(envs) == 0 && strings.EqualFold(doc.DocScope, "devops") {
			envs = []string{"devops"}
		}
		for _, env := range envs {
			addDoc(env, doc.Ref)
		}
	}
	if len(order) == 0 {
		return nil
	}
	sort.Strings(order)
	var out []EnvironmentStatus
	for _, name := range order {
		docs := docsByEnv[name]
		sort.Strings(docs)
		valid := 0
		hasReference, hasDevops := false, false
		var kept []string
		for _, ref := range docs {
			if !scanAvailable {
				if !slices.Contains(kept, ref) {
					kept = append(kept, ref)
				}
				valid++
				continue
			}
			doc, ok := lookupEnvironmentDoc(byRef, ref)
			if !ok {
				// A declaration whose document was not scanned cannot prove
				// environment sync.
				continue
			}
			if strings.EqualFold(strings.TrimSpace(doc.Status), "disabled") {
				continue
			}
			if strings.EqualFold(strings.TrimSpace(doc.Status), "reference") {
				hasReference = true
			}
			if strings.EqualFold(strings.TrimSpace(doc.DocScope), "devops") {
				hasDevops = true
				hasReference = true
			}
			if !slices.Contains(kept, doc.Ref) {
				kept = append(kept, doc.Ref)
			}
			valid++
		}
		status := "pending"
		if valid > 0 {
			status = "synced"
		}
		out = append(out, EnvironmentStatus{Name: name, Status: status, Docs: kept, Reference: hasReference, DocScope: func() string {
			if hasDevops {
				return "devops"
			}
			return ""
		}()})
	}
	return out
}

// RefreshSystemEnvironments writes live environment annotations onto every
// registered ServiceDesc system. It keeps one system state machine while
// attaching per-environment status/documents (multi-environment annotation).
func (g *Graph) RefreshSystemEnvironments() {
	if g == nil {
		return
	}
	for i := range g.Systems {
		sys := &g.Systems[i]
		if sys.Source != schemelib.KindServiceDesc {
			continue
		}
		envs := g.EnvironmentsFor(sys.Name)
		sys.Environments = envs
		if stored, ok := g.bySystem[sys.Name]; ok {
			stored.Environments = envs
			g.bySystem[sys.Name] = stored
		}
	}
}

// attachEnvironments fills environments for the systems referenced by a plan.
func (g *Graph) attachEnvironments(p *Plan) {
	if p == nil {
		return
	}
	var systems []string
	if len(p.Systems) > 0 {
		systems = append(systems, p.Systems...)
	} else if p.Loop != nil && p.Loop.System != "" {
		systems = append(systems, p.Loop.System)
	}
	if len(systems) == 0 {
		return
	}
	var merged []EnvironmentStatus
	seen := map[string]int{}
	for _, sys := range systems {
		for _, env := range g.EnvironmentsFor(sys) {
			if idx, ok := seen[env.Name]; ok {
				merged[idx].Docs = unique(append(merged[idx].Docs, env.Docs...))
				if env.Status == "pending" && merged[idx].Status == "synced" {
					merged[idx].Status = "pending"
				}
				if env.Reference {
					merged[idx].Reference = true
				}
				if merged[idx].DocScope == "" {
					merged[idx].DocScope = env.DocScope
				}
				continue
			}
			seen[env.Name] = len(merged)
			merged = append(merged, env)
		}
	}
	p.Environments = merged
}
