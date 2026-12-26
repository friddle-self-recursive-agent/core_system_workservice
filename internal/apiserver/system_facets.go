package apiserver

import (
	"bytes"
	"context"
	"net/url"
	"slices"
	"strings"

	lc "github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/refresolve"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

type systemPage struct {
	Name    string   `yaml:"name" json:"name"`
	Ref     string   `yaml:"ref" json:"ref"`
	Embed   bool     `yaml:"fio_embed" json:"fio_embed,omitempty"`
	Scope   string   `yaml:"scope" json:"scope,omitempty"`
	Scopes  []string `yaml:"scopes" json:"scopes,omitempty"`
	Adapter string   `yaml:"adapter" json:"adapter,omitempty"`
}
type systemFacet struct {
	lc.SystemStatus
	AggregateState      string       `json:"aggregateState,omitempty"`
	AggregateStateLabel string       `json:"aggregateStateLabel,omitempty"`
	StateLabel          string       `json:"stateLabel,omitempty"`
	Parent              string       `json:"parent,omitempty"`
	Children            []string     `json:"children,omitempty"`
	Depth               int          `json:"depth,omitempty"`
	Scopes              []string     `json:"scopes"`
	Pages               []systemPage `json:"pages,omitempty"`
}
type scopeView struct {
	Name       string `json:"name"`
	Label      string `json:"label,omitempty"`
	System     string `json:"system,omitempty"`
	SystemPage string `json:"systemPage,omitempty"`
}
type systemFacets struct {
	aliases      lc.WorkflowAliases
	Restricted   bool                   `json:"restricted,omitempty"`
	WorkflowRead bool                   `json:"workflowRead,omitempty"`
	Scopes       []scopeView            `json:"scopes"`
	Systems      map[string]systemFacet `json:"systems"`
}

func (f systemFacets) names() []string {
	var out []string
	for _, d := range f.Scopes {
		out = append(out, d.Name)
	}
	return out
}
func facetAlias(s string) string {
	s = strings.TrimSpace(s)
	switch s {
	case "business", "bussiness":
		return "bussinses"
	case "develop", "developer":
		return "dev"
	case "deploy":
		return "devops"
	case "global", "builtin", "core_system":
		return "core"
	}
	return s
}
func (f systemFacets) membership(names ...string) []string {
	var out []string
	for _, d := range f.Scopes {
		for _, n := range names {
			if facetAlias(n) == d.Name {
				out = append(out, d.Name)
				break
			}
		}
	}
	if len(out) == 0 {
		return []string{"core"}
	}
	return out
}
func (f systemFacets) owner(storage string) string {
	name, _, _ := strings.Cut(strings.TrimPrefix(storage, "systems/"), "/")
	name = f.canonical(name)
	if _, ok := f.Systems[name]; ok {
		return name
	}
	return ""
}
func (f systemFacets) canonical(name string) string {
	if _, exists := f.Systems[name]; !exists && f.aliases[name] != "" {
		return f.aliases[name]
	}
	return name
}

func (f systemFacets) chain(name string) []string {
	var out []string
	seen := map[string]bool{}
	for cur := name; cur != "" && !seen[cur]; {
		seen[cur] = true
		out = append(out, cur)
		if v, ok := f.Systems[cur]; ok {
			cur = v.Parent
		} else {
			cur = ""
		}
	}
	return out
}

func (f systemFacets) ancestors(name string) []string {
	chain := f.chain(name)
	if len(chain) < 2 {
		return nil
	}
	return chain[1:]
}

func (f systemFacets) subtree(name string) []string {
	out := []string{name}
	seen := map[string]bool{name: true}
	for i := 0; i < len(out); i++ {
		v, ok := f.Systems[out[i]]
		if !ok {
			continue
		}
		for _, child := range v.Children {
			if !seen[child] {
				seen[child] = true
				out = append(out, child)
			}
		}
	}
	return out
}

// covers reports whether a system scope applies to the given system: the
// scope itself, any ancestor system, or global.
func (f systemFacets) covers(scope, name string) bool {
	if scope == "" || scope == name {
		return true
	}
	if scope == "global" {
		return true
	}
	return slices.Contains(f.ancestors(name), scope)
}

// applicable reports whether a document owned by owner is inherited by system.
func (f systemFacets) applicable(owner, system string) bool {
	return owner == "" || owner == system || slices.Contains(f.ancestors(system), owner)
}

func (f systemFacets) forSystem(system, storage string) systemFacet {
	system = f.canonical(system)
	if v, ok := f.Systems[system]; ok {
		return v
	}
	if v, ok := f.Systems[f.owner(storage)]; ok {
		return v
	}
	return systemFacet{Scopes: f.membership(storage)}
}

// Project only navigation fields. System grouping never participates in
// authorization or changes an object's persistent key.
func readSystemFacets(ctx context.Context, objects ObjectSource, sch *scheme.Scheme) systemFacets {
	v := visibility(ctx)
	f := systemFacets{aliases: lc.WorkflowAliases{}, Systems: map[string]systemFacet{}, Scopes: []scopeView{}}
	if v != nil {
		f.Restricted = true
		f.WorkflowRead = v.read("global") || v.scopes["devops"] || v.scopes["core"]
	}
	// Retain membership on individually granted systems even when their
	// management workbench is hidden.
	all := systemFacets{}
	for _, d := range sch.WorkbenchScopes() {
		view := scopeView{d.Name, d.Label, d.System, d.SystemPage}
		all.Scopes = append(all.Scopes, view)
		if v == nil || v.scopes[d.Name] {
			f.Scopes = append(f.Scopes, view)
		}
	}
	if objects == nil || sch != nil && !sch.ReadAdmitted(schemelib.KindServiceDesc) {
		return f
	}
	var statuses map[string]lc.SystemStatus
	if sch != nil && sch.ReadAdmitted(schemelib.KindChangePlan) {
		statuses, _ = lc.Statuses(ctx, objects)
	}
	rows, err := objects.List(ctx, schemelib.KindServiceDesc, "")
	if err != nil {
		return f
	}
	codes := refresolve.NewCodeRefs(objects)
	for _, o := range rows {
		if o == nil || o.Name == "" || !v.system(o.Name) {
			continue
		}
		var doc struct {
			Spec struct {
				WorkflowScope string  `yaml:"workflowScope"`
				InitialState  *string `yaml:"initialState"`
				Parent        string  `yaml:"parent"`
				Domains       []string
				ScopeRef      string `yaml:"scopeRef"`
				Pages         yaml.Node
				Ref           string
				Embed         bool `yaml:"fio_embed"`
			}
		}
		// Both an ordinary resource and a system.yaml with a separate
		// front matter document are supported by the installer.
		decoder := yaml.NewDecoder(bytes.NewReader(o.Content))
		if decoder.Decode(&doc) != nil {
			continue
		}
		if bytes.HasPrefix(bytes.TrimSpace(o.Content), []byte("---")) {
			var body struct{ Spec yaml.Node }
			if decoder.Decode(&body) == nil && body.Spec.Kind == yaml.MappingNode {
				if body.Spec.Decode(&doc.Spec) != nil {
					continue
				}
			}
		}
		v := systemFacet{Parent: doc.Spec.Parent, SystemStatus: statuses[o.Name]}
		if v.State == "" {
			spec := lc.Map{}
			if doc.Spec.InitialState != nil {
				spec[schemelib.ServiceDescFieldInitialState] = *doc.Spec.InitialState
			}
			v.SystemStatus = lc.InitialStatus(spec)
		}
		if rule, ok := scheme.SystemRule(v.State); ok {
			v.StateLabel = rule.Label
		}
		domains := doc.Spec.Domains
		if doc.Spec.ScopeRef != "" {
			domains = append(domains, doc.Spec.ScopeRef)
		}
		for _, d := range all.Scopes {
			if d.System == o.Name {
				domains = append(domains, d.Name)
			}
		}
		v.Scopes = all.membership(domains...)
		var pages []systemPage
		if doc.Spec.Pages.Kind == yaml.SequenceNode {
			for _, node := range doc.Spec.Pages.Content {
				var p systemPage
				if node.Decode(&p) == nil {
					pages = append(pages, p)
				}
			}
		}
		if doc.Spec.Ref != "" {
			pages = append(pages, systemPage{Name: o.Name, Ref: doc.Spec.Ref, Embed: doc.Spec.Embed, Scopes: doc.Spec.Domains})
		}
		for _, p := range pages {
			if p.Name == "" {
				p.Name = o.Name
			}
			// A page cannot grant itself a new facet. In particular, never use
			// membership's storage fallback to publish an embed under Welcome.
			declared := append([]string{}, p.Scopes...)
			if p.Scope != "" {
				declared = append(declared, p.Scope)
			}
			p.Scope, p.Scopes = "", nil
			for _, raw := range declared {
				name := strings.TrimSpace(raw)
				if name != "core" && facetAlias(name) == "core" {
					continue
				}
				name = facetAlias(name)
				if slices.Contains(v.Scopes, name) && !slices.Contains(p.Scopes, name) {
					p.Scopes = append(p.Scopes, name)
				}
			}
			if len(declared) > 0 && len(p.Scopes) == 0 {
				continue
			}
			if len(p.Scopes) == 1 {
				p.Scope = p.Scopes[0]
			}
			p.Embed = p.Embed && len(p.Scopes) > 0
			if p.Adapter != "" && (p.Adapter != o.Name || !p.Embed) {
				continue
			}
			if strings.HasPrefix(p.Ref, "Ref/") {
				p.Ref, _ = codes.URL(ctx, p.Ref)
			}
			p.Ref = strings.TrimSpace(p.Ref)
			u, e := url.Parse(p.Ref)
			if e != nil || u.User != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") {
				continue
			}
			v.Pages = append(v.Pages, p)
		}
		f.Systems[o.Name] = v
		f.aliases.Add(doc.Spec.WorkflowScope, o.Name)
	}
	names := make([]string, 0, len(f.Systems))
	for name := range f.Systems {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		v := f.Systems[name]
		if v.Parent == "" {
			continue
		}
		if _, ok := f.Systems[v.Parent]; !ok || v.Parent == name {
			v.Parent = ""
			f.Systems[name] = v
		}
	}
	for _, name := range names {
		if v, ok := f.Systems[name]; ok && v.Parent != "" {
			parent := f.Systems[v.Parent]
			parent.Children = append(parent.Children, name)
			f.Systems[v.Parent] = parent
		}
	}
	for _, name := range names {
		v := f.Systems[name]
		slices.Sort(v.Children)
		v.Depth = len(f.chain(name))
		f.Systems[name] = v
	}
	for _, name := range names {
		v := f.Systems[name]
		descendants := f.subtree(name)
		if len(descendants) > 1 {
			descendants = descendants[1:]
		}
		v.AggregateState = lc.RollupSystemState(v.State, descendants, func(desc string) string {
			return f.Systems[desc].State
		})
		if rule, ok := scheme.SystemRule(v.AggregateState); ok {
			v.AggregateStateLabel = rule.Label
		}
		f.Systems[name] = v
	}
	return f
}

// An identity object can be global even though it belongs to the user workbench.
// An explicit owner always wins over the default for a kind.
func (f systemFacets) forObject(kind, owner, storage string) systemFacet {
	if owner == "" && storage == "global" {
		switch kind {
		case schemelib.KindUser, schemelib.KindGroup, schemelib.KindRole, schemelib.KindUserBinding, "UserPreference":
			return systemFacet{Scopes: f.membership("user")}
		}
	}
	return f.forSystem(owner, storage)
}
