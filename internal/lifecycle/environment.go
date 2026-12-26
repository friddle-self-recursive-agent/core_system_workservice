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

// EnvironmentsFor derives environment annotations for a system. Matching
// environment documents (including reference/devops documents) make that
// environment synced; declared environments without matching docs are pending.
func (g *Graph) EnvironmentsFor(system string) []EnvironmentStatus {
	if system == "" {
		return nil
	}
	decls := g.systemEnvironments(system)
	scanned := g.EnvironmentDocs[system]
	scanAvailable := g.EnvironmentDocs != nil
	byRef := map[string]EnvironmentDoc{}
	for _, d := range scanned {
		byRef[d.Ref] = d
	}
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
	for _, d := range decls {
		addEnv(d.Name)
		declared[d.Name] = d
		for _, doc := range d.Docs {
			if doc != "" && !slices.Contains(docsByEnv[d.Name], doc) {
				docsByEnv[d.Name] = append(docsByEnv[d.Name], doc)
			}
		}
	}
	for _, doc := range scanned {
		envs := append([]string(nil), doc.Environments...)
		if len(envs) == 0 && strings.EqualFold(doc.DocScope, "devops") {
			envs = []string{"devops"}
		}
		for _, env := range envs {
			env = strings.ToLower(strings.TrimSpace(env))
			if env == "" {
				continue
			}
			addEnv(env)
			if !slices.Contains(docsByEnv[env], doc.Ref) {
				docsByEnv[env] = append(docsByEnv[env], doc.Ref)
			}
		}
	}
	if len(order) == 0 {
		return nil
	}
	sort.SliceStable(order, func(i, j int) bool { return order[i] < order[j] })
	var out []EnvironmentStatus
	for _, name := range order {
		docs := docsByEnv[name]
		sort.Strings(docs)
		valid := 0
		hasReference, hasDevops := false, false
		var kept []string
		for _, ref := range docs {
			if scanAvailable {
				if doc, ok := byRef[ref]; ok {
					if doc.Status == "disabled" {
						continue
					}
					if doc.Status == "reference" {
						hasReference = true
					}
					if strings.EqualFold(doc.DocScope, "devops") {
						hasDevops = true
					}
					if !slices.Contains(kept, ref) {
						kept = append(kept, ref)
					}
					valid++
				} else if decl, isDeclared := declared[name]; isDeclared && len(decl.Docs) == 0 {
					// Unmatched declaration document cannot prove environment sync.
					continue
				} else if !scanAvailable {
					kept = append(kept, ref)
					valid++
				}
			} else {
				kept = append(kept, ref)
				valid++
			}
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
				continue
			}
			seen[env.Name] = len(merged)
			merged = append(merged, env)
		}
	}
	p.Environments = merged
}
