// Package lifecycle is the cored system lifecycle interpreter. The graph and
// every plan are derived views of the same committed repository revisions.
package lifecycle

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/assistance"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/delivery"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sysref"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

type Object = repository.Object
type Map = map[string]any
type Reader interface {
	List(context.Context, string, string) ([]*Object, error)
	Get(context.Context, string, string, string) (*Object, error)
}
type Node struct {
	ID       string        `json:"id"`
	Kind     string        `json:"kind"`
	Scope    string        `json:"scope"`
	Name     string        `json:"name"`
	Owner    string        `json:"owner,omitempty"`
	Revision int64         `json:"revision"`
	Links    []sysref.Link `json:"links,omitempty"`
	Facts    []string      `json:"facts,omitempty"`
	Topic    string        `json:"topic,omitempty"`
	TopicKey string        `json:"topicKey,omitempty"`
	Managed  bool          `json:"managed,omitempty"`
}
type System struct {
	SystemStatus
	AggregateState string   `json:"aggregateState,omitempty"`
	Name           string   `json:"name"`
	Scope          string   `json:"scope"`
	Source         string   `json:"source"`
	Root           string   `json:"root"`
	Parent         string   `json:"parent,omitempty"`
	Children       []string `json:"children,omitempty"`
	Depth          int      `json:"depth,omitempty"`
}
type Graph struct {
	bootstrap            *BootstrapProfile
	bootstrapMissing     bool
	DeliveryBindings     func(*Object, string) (delivery.Bindings, error) `json:"-"`
	Lifecycle            scheme.LifecycleRules                            `json:"lifecycle"`
	Plans                []PlanEntry                                      `json:"plans,omitempty"`
	Kinds                []scheme.Kind                                    `json:"kinds"`
	DocTypes             []scheme.DocType                                 `json:"docTypes,omitempty"`
	EventTypes           []scheme.EventType                               `json:"eventTypes,omitempty"`
	Nodes                []*Node                                          `json:"nodes"`
	SystemWorkflows      map[string]map[string][]string                   `json:"systemWorkflows,omitempty"`
	SystemTree           SystemTree                                       `json:"systemTree"`
	Systems              []System                                         `json:"systems"`
	Events               []string                                         `json:"events"`
	Routes               []scheme.DispatchRule                            `json:"routes"`
	Warnings             []string                                         `json:"warnings,omitempty"`
	Index                map[string]*Node                                 `json:"-"`
	Reverse              map[string][]string                              `json:"-"`
	bySystem             map[string]System
	stageWorkflowChoices map[string]map[string]StageWorkflowChoice
	objects              map[string]*Object
	specs                map[string]Map
	managed              map[string]string
	reports              []assistance.Report
	// EnvironmentDocs is injected by the apiserver from design-repo metadata;
	// nil means no scan (declarations are still consulted).
	EnvironmentDocs map[string][]EnvironmentDoc `json:"-"`
}

func ID(o *Object) string { return o.Kind + "/" + o.Scope + "/" + o.Name }
func Hash(v any) string   { b, _ := json.Marshal(v); return fmt.Sprintf("%x", sha256.Sum256(b)) }

var slug = regexp.MustCompile(`^[a-z0-9]([a-z0-9_.-]{0,110}[a-z0-9])?$`)
var word = regexp.MustCompile(`^[a-zA-Z0-9一-鿿][a-zA-Z0-9_.@/一-鿿:+ -]{0,116}$`)

func text(v any) string { t, _ := v.(string); return t }
func mapping(x any) Map { m, _ := x.(Map); return m }
func stringsOf(v any) []string {
	var r []string
	switch x := v.(type) {
	case string:
		r = []string{x}
	case []any:
		for _, n := range x {
			if v := text(n); v != "" {
				r = append(r, v)
			}
		}
	}
	return r
}
func unique(s []string) []string { sort.Strings(s); return slices.Compact(s) }
func facts(s Map) []string {
	var res []string
	if inv := mapping(s["inventory"]); inv != nil {
		if cat := text(inv["category"]); word.MatchString(cat) {
			res = append(res, fmt.Sprintf("分类 = %s · 记录数 = %d", cat, len(asList(inv["records"]))))
		}
	}
	for _, f := range strings.Fields("state requirementsRef goalRef descRef designRef parent domains type kind protocol version operations defaultWorkflows pages triggers stages dependencies workflows providerRef connector schemeRef capabilityRefs docs instances provides requires externalRefs phases documentType") {
		v := s[f]
		list, _ := v.([]any)
		if list == nil {
			list = []any{v}
		}
		for _, item := range list {
			values := stringsOf(item)
			for _, k := range []string{"name", "interface", "capabilities", "op", "ref", "phase"} {
				values = append(values, stringsOf(mapping(item)[k])...)
			}
			for _, value := range values {
				if word.MatchString(value) && !strings.Contains(value, "://") && !sysref.Protected(value) {
					res = append(res, f+" = "+value)
				}
			}
		}
	}
	for k, v := range mapping(s[schemelib.SystemSchemeFieldWorkflows]) {
		if word.MatchString(k) && word.MatchString(text(v)) && !sysref.Protected(k) {
			res = append(res, "workflows."+k+" = "+text(v))
		}
	}
	for _, row := range asList(s[schemelib.SystemSchemeFieldDependencies]) {
		for _, k := range []string{"providerRef", "capabilityRef", "level", "protocol", "version", "operations"} {
			for _, v := range stringsOf(mapping(row)[k]) {
				if word.MatchString(v) {
					res = append(res, "dependencies."+k+" = "+v)
				}
			}
		}
	}
	if b, ok := s["enabled"].(bool); ok {
		res = append(res, fmt.Sprintf("enabled = %t", b))
	}
	return unique(res)
}
func Snapshot(ctx context.Context, src Reader, sch *scheme.Scheme) (*Graph, error) {
	g := &Graph{Lifecycle: scheme.LifecycleRuleset(), Nodes: []*Node{}, Systems: []System{}, Kinds: sch.ListKinds(), Events: sch.EventTypeNames(), Routes: sch.DispatchRules(), Index: map[string]*Node{}, Reverse: map[string][]string{}, objects: map[string]*Object{}, specs: map[string]Map{}, bySystem: map[string]System{}, managed: map[string]string{}}
	for _, name := range g.Events {
		if typ, err := sch.LookupEventType(name); err == nil {
			g.EventTypes = append(g.EventTypes, *typ)
		}
	}
	seen := map[string]bool{}
	for _, k := range g.Kinds {
		seen[k.Name] = true
	}
	for _, d := range sch.ListDocTypes() {
		if d.IsRuntimeDoc() {
			continue
		}
		g.DocTypes = append(g.DocTypes, d)
		if !seen[d.Name] {
			g.Kinds = append(g.Kinds, scheme.Kind{Name: d.Name, Storage: "docType/" + d.Name})
			seen[d.Name] = true
		}
	}
	sort.Slice(g.Kinds, func(i, j int) bool { return g.Kinds[i].Name < g.Kinds[j].Name })
	aliases := WorkflowAliases{}
	sources := []System{}
	parents := map[string]string{}
	registered := map[string]bool{}
	for _, kind := range g.Kinds {
		k := kind.Name
		if k == schemelib.KindChangePlan {
			rows, e := src.List(ctx, k, "")
			if e != nil {
				return nil, e
			}
			for _, o := range rows {
				if p, e := ReadPlan(o); e == nil {
					g.Plans = append(g.Plans, PlanEntry{p, o.ResourceVersion})
				}
			}
			continue
		}
		if (sysref.Historical(k) && k != schemelib.KindReport) || k == schemelib.KindUserBinding || k == "UserPreference" || k == schemelib.KindGroup || k == "SessionConfig" {
			continue
		}
		rows, err := src.List(ctx, k, "")
		if err != nil {
			return nil, fmt.Errorf("读取 %s 失败: %w", k, err)
		}
		for _, o := range rows {
			if o == nil {
				continue
			}
			id := ID(o)
			if g.Index[id] != nil {
				continue
			}
			s, err := sysref.Fields(o.Content)
			if err != nil {
				g.Warnings = append(g.Warnings, id)
				s = Map{}
			}
			owner, _, _ := strings.Cut(o.Scope, "/")
			if owner == "global" || owner == "builtin" {
				owner = ""
			}
			if k == schemelib.KindServiceDesc {
				owner = o.Name
				aliases.Add(text(s[schemelib.ServiceDescFieldWorkflowScope]), owner)
				registered[owner] = true
				parents[owner] = systemParent(o.Content, s)
				g.bySystem[owner] = System{Name: owner, Scope: o.Scope, Source: schemelib.KindServiceDesc, Root: id, SystemStatus: InitialStatus(s)}
			}

			n := &Node{ID: id, Kind: k, Scope: o.Scope, Name: o.Name, Owner: owner, Revision: o.ResourceVersion, Facts: facts(s)}
			if k == schemelib.KindDoc {
				if !strings.HasPrefix(o.Name, "sync-") {
					n.Facts = unique(append(n.Facts, sourceFacts(o.Content)...))
				}
				if strings.HasPrefix(o.Name, "sync-") && text(s[schemelib.DocFieldManagedBy]) == Manager {
					n.Managed = true
					n.TopicKey = text(s[schemelib.DocFieldTopic])
					n.Topic = topicName(n.TopicKey)
					g.managed[id] = text(s[schemelib.DocFieldSystem])
					n.Owner = g.managed[id]
				} else if a := text(s[schemelib.DocFieldSystem]); slug.MatchString(a) && text(s[schemelib.DocFieldDocumentType]) == "SourceIndex" {
					sources = append(sources, System{Name: a, Scope: o.Scope, Source: "SourceIndex", Root: id})
				}
			}
			if !n.Managed {
				n.Links = sysref.Links(k, o.Scope, s)
			}
			g.Nodes = append(g.Nodes, n)
			g.Index[id] = n
			g.objects[id] = o
			g.specs[id] = s
			if k == assistance.KindAssistantReport {
				if r, ok := assistance.ParseObject(o); ok {
					g.reports = append(g.reports, r)
				}
			}
		}
	}
	sort.Slice(g.Nodes, func(i, j int) bool { return g.Nodes[i].ID < g.Nodes[j].ID })
	for _, sys := range sources {
		g.Index[sys.Root].Owner = sys.Name
		if _, ok := g.bySystem[sys.Name]; !ok {
			g.bySystem[sys.Name] = sys
		}
	}
	// A storage scope can host shared workflows, connectors or documents.
	// Only a service declaration or explicit import registers a system.
	for _, n := range g.Nodes {
		if _, registered := g.bySystem[n.Owner]; registered || n.Owner == "" {
			continue
		}
		n.Owner = aliases[n.Owner]
	}
	treeMax := 6
	if sch != nil {
		treeMax = sch.TreeLimits().SystemMaxDepth
	}
	g.SystemTree = buildSystemTree(parents, registered, treeMax)
	g.indexSystemWorkflows(aliases)
	for key, sys := range g.bySystem {
		if sys.Source == schemelib.KindServiceDesc {
			for _, entry := range g.Plans {
				sys.Observe(key, entry.Plan)
			}
			g.bySystem[key] = sys
		}
		g.Systems = append(g.Systems, sys)
	}
	sort.Slice(g.Systems, func(i, j int) bool { return g.Systems[i].Name < g.Systems[j].Name })
	for i := range g.Systems {
		sys := &g.Systems[i]
		if sys.Source != schemelib.KindServiceDesc {
			continue
		}
		sys.Parent = g.SystemTree.Parent[sys.Name]
		sys.Children = g.SystemTree.Children[sys.Name]
		sys.Depth = g.SystemTree.Depth(sys.Name)
		sys.AggregateState = RollupSystemState(sys.State, g.SystemTree.Descendants(sys.Name), func(name string) string {
			return g.bySystem[name].State
		})
		g.bySystem[sys.Name] = *sys
	}
	for _, n := range g.Nodes {
		if n.Managed {
			continue
		}
		for i, edge := range n.Links {
			if !seen[strings.Split(edge.To, "/")[0]] {
				continue
			}
			if g.Index[edge.To] == nil && strings.HasPrefix(edge.Field, "defaultWorkflows[") {
				global := "Workflow/global/" + edge.To[strings.LastIndex(edge.To, "/")+1:]
				if g.Index[global] != nil {
					edge.To = global
					n.Links[i].To = global
				}
			}
			g.Reverse[edge.To] = append(g.Reverse[edge.To], n.ID)
		}
		// Ownership participates in reverse impact without making siblings depend on each other.
		if root := g.bySystem[n.Owner].Root; root != "" && root != n.ID {
			if n.Kind != schemelib.KindProvider {
				g.Reverse[n.ID] = append(g.Reverse[n.ID], root)
			}
		}
	}
	for key, ids := range g.Reverse {
		g.Reverse[key] = unique(ids)
	}
	return g, nil
}
func (g *Graph) Impact(id string) []string {
	visited := map[string]bool{id: true}
	queue := []string{id}
	for i := 0; i < len(queue); i++ {
		for _, key := range g.Reverse[queue[i]] {
			if !visited[key] {
				visited[key] = true
				queue = append(queue, key)
			}
		}
	}
	return queue[1:]
}
func (g *Graph) SystemsFor(ids []string) []string {
	var out []string
	for _, id := range ids {
		if n := g.Index[id]; n != nil && n.Owner != "" {
			out = append(out, n.Owner)
		}
	}
	return unique(out)
}
func (g *Graph) Manifest(system string) []*Node {
	var out []*Node
	for _, n := range g.Nodes {
		if n.Owner == system && !n.Managed {
			out = append(out, n)
		}
	}
	return out
}

type PlanEntry struct {
	Plan
	Revision int64 `json:"revision"`
}

func (g *Graph) Enabled(id string) bool { return g.specs[id]["enabled"] == true }
