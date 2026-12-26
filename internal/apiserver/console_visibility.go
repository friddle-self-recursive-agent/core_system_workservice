package apiserver

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync"

	lc "github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// A system's domains group it for navigation. Being a member of a domain
// does not grant access to its management console (or to sibling systems).
type consoleVisibility struct {
	scopes map[string]bool
	read   func(string) bool
	chain  func(string) []string
	agents func() map[string]bool
}
type visibilityKey struct{}

func visibility(ctx context.Context) *consoleVisibility {
	v, _ := ctx.Value(visibilityKey{}).(*consoleVisibility)
	return v
}

// system reports whether the subject may read a system. Permission on an
// ancestor system covers its whole subtree.
func (v *consoleVisibility) system(name string) bool {
	if v == nil {
		return true
	}
	if name == "" {
		return false
	}
	if v.read("systems/" + name) {
		return true
	}
	if v.chain != nil {
		for _, scope := range v.chain(name) {
			if scope != name && v.read("systems/"+scope) {
				return true
			}
		}
	}
	return false
}

func (v *consoleVisibility) design(system string) bool {
	if v == nil {
		return true
	}
	if system == "" {
		return v.scopes["core"]
	}
	return v.system(system)
}

func (v *consoleVisibility) designAccess(system string) bool {
	return v.design(system)
}

func (v *consoleVisibility) visible(kind, scope, name string) bool {
	if v == nil {
		return true
	}
	switch kind {
	case schemelib.KindAgent:
		if scope == "" {
			scope = "global"
		}
		return v.agents()[scope+"/"+name]
	case schemelib.KindServiceDesc:
		return v.system(name)
	case schemelib.KindGroup, schemelib.KindUser, schemelib.KindRole, schemelib.KindUserBinding, "UserPreference":
		return v.scopes["user"]
	case schemelib.KindSessionLog:
		return v.scopes["core"]
	case schemelib.KindScope:
		return v.scopes[facetAlias(name)]
	}
	return true
}

func (v *consoleVisibility) filter(objs []*repository.Object) []*repository.Object {
	if v == nil {
		return objs
	}
	out := make([]*repository.Object, 0, len(objs))
	for _, o := range objs {
		if o != nil && v.visible(o.Kind, o.Scope, o.Name) {
			out = append(out, o)
		}
	}
	return out
}

func (v *consoleVisibility) loadAgents(ctx context.Context, source ObjectSource) map[string]bool {
	allowed := map[string]bool{}
	if source == nil || len(v.scopes) == 0 {
		return allowed
	}
	rows, err := source.List(ctx, schemelib.KindAgent, "")
	if err != nil {
		return allowed
	}
	for _, o := range rows {
		if o == nil {
			continue
		}
		var doc struct {
			Spec struct {
				Events []string `yaml:"eventScopes"`
			}
		}
		if yaml.Unmarshal(o.Content, &doc) != nil {
			continue
		}
		events := doc.Spec.Events
		if len(events) == 0 {
			events = []string{"core"}
		}
		for _, pattern := range events {
			root, _, _ := strings.Cut(strings.TrimSpace(pattern), "/")
			if v.scopes[facetAlias(root)] || root == "*" && len(v.scopes) > 0 {
				allowed[o.Scope+"/"+o.Name] = true
				break
			}
		}
	}
	return allowed
}

func withConsoleVisibility(d *deps, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if d.o.perm == nil || d.o.userPortal == nil || subjectSourceOf(r) != SubjectSourceSession {
			next.ServeHTTP(w, r)
			return
		}
		perm, sub := d.o.perm, *subjectFrom(r, nil)
		roles := perm.ResolvedRoles(sub)
		v := d.roleVisibility(r.Context(), roles)
		if v == nil {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "private, no-store")
		if !v.allowRoute(r.URL.Path) || (!readerRequest(r) && len(roles) == 0) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "当前账号没有此操作的权限"})
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), visibilityKey{}, v)))
	})
}

// The global stream shares patch frames across subscribers. Restricted
// workbenches use filtered HTTP snapshots, evaluated on each request.
func (v *consoleVisibility) allowRoute(path string) bool {
	switch {
	case path == "/v1/stream":
		return false
	case strings.HasPrefix(path, "/v1/user-system/directory"), strings.HasPrefix(path, "/v1/user-system/bindings/"):
		return v.scopes["user"]
	case path == "/v1/inner-devops/overview":
		return v.scopes["devops"]
	case strings.HasPrefix(path, "/v1/agent-terminal/"), strings.HasPrefix(path, "/v1/agents/"),
		strings.HasPrefix(path, "/v1/agent-questions"), path == "/v1/workflows/agent-cli-spawns",
		strings.HasPrefix(path, "/v1/chat/sessions"), strings.HasPrefix(path, "/v1/sessions"),
		strings.HasPrefix(path, "/v1/surfaces"):
		return v.scopes["core"]
	}
	return true
}

func (d *deps) roleVisibility(ctx context.Context, roles []*permission.Role) *consoleVisibility {
	if slices.ContainsFunc(roles, func(role *permission.Role) bool { return role.Holds("*", "*") }) {
		return nil
	}
	v := &consoleVisibility{scopes: map[string]bool{}, read: func(domain string) bool {
		return slices.ContainsFunc(roles, func(role *permission.Role) bool { return role.Holds(domain, "read") })
	}}
	if d.objects != nil {
		if tree, err := lc.LoadSystemTree(ctx, d.objects); err == nil {
			v.chain = tree.Chain
		}
	}
	for _, s := range d.sch.WorkbenchScopes() {
		if v.system(s.Name) || v.system(strings.TrimPrefix(s.System, "System/")) {
			v.scopes[s.Name] = true
		}
	}
	v.agents = sync.OnceValue(func() map[string]bool { return v.loadAgents(ctx, d.objects) })

	return v
}
