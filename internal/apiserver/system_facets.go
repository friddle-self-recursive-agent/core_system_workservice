package apiserver

import (
	"bytes"
	"context"
	"net/url"
	"os"
	"slices"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/refresolve"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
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
	Group  string       `json:"system_group"`
	Scopes []string     `json:"scopes"`
	Pages  []systemPage `json:"pages,omitempty"`
}
type scopeView struct {
	Name       string `json:"name"`
	Label      string `json:"label,omitempty"`
	System     string `json:"system,omitempty"`
	SystemPage string `json:"systemPage,omitempty"`
}
type systemFacets struct {
	Scopes  []scopeView            `json:"scopes"`
	Systems map[string]systemFacet `json:"systems"`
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
	if _, ok := f.Systems[name]; ok {
		return name
	}
	return ""
}
func (f systemFacets) forSystem(system, storage string) systemFacet {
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
	f := systemFacets{Systems: map[string]systemFacet{}}
	for _, d := range sch.WorkbenchScopes() {
		f.Scopes = append(f.Scopes, scopeView{d.Name, d.Label, d.System, d.SystemPage})
	}
	if objects == nil {
		return f
	}
	rows, err := objects.List(ctx, "ServiceDesc", "")
	if err != nil {
		return f
	}
	codes := refresolve.NewCodeRefs(objects)
	for _, o := range rows {
		if o == nil || o.Name == "" {
			continue
		}
		var doc struct {
			Metadata struct {
				Group string `yaml:"serviceGroup"`
				Alias string `yaml:"system_group"`
			}
			Spec struct {
				Group    string `yaml:"serviceGroup"`
				Domains  []string
				ScopeRef string `yaml:"scopeRef"`
				Pages    yaml.Node
				Ref      string
				Embed    bool `yaml:"fio_embed"`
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
		v := systemFacet{Group: doc.Metadata.Group}
		if v.Group == "" {
			v.Group = doc.Metadata.Alias
		}
		if v.Group == "" {
			v.Group = doc.Spec.Group
		}
		domains := doc.Spec.Domains
		if doc.Spec.ScopeRef != "" {
			domains = append(domains, doc.Spec.ScopeRef)
		}
		for _, d := range f.Scopes {
			if d.System == o.Name {
				domains = append(domains, d.Name)
			}
		}
		v.Scopes = f.membership(domains...)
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
			if p.Adapter != "" {
				if p.Adapter != kolSystem || o.Name != kolSystem || !p.Embed {
					continue
				}
				// Keep the source website in installation config. This is a
				// browser link only, never the upstream for the private API.
				if p.Ref == "" {
					p.Ref = os.Getenv("FIO_KOL_WEB_URL")
				}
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
	}
	return f
}

// An identity object can be global even though it belongs to the user workbench.
// An explicit owner always wins over the default for a kind.
func (f systemFacets) forObject(kind, owner, storage string) systemFacet {
	if owner == "" && storage == "global" {
		switch kind {
		case "User", "Group", "Role", "UserBinding", "UserPreference":
			return systemFacet{Scopes: f.membership("user")}
		}
	}
	return f.forSystem(owner, storage)
}
