package lifecycle

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// SystemTree is the derived parent/child tree of registered services. Parent
// is declared on ServiceDesc.spec.parent; children are never stored twice.
type SystemTree struct {
	Parent     map[string]string   `json:"parent,omitempty"`
	Children   map[string][]string `json:"children,omitempty"`
	Roots      []string            `json:"roots,omitempty"`
	Warnings   []string            `json:"warnings,omitempty"`
	Registered map[string]bool     `json:"-"`
}

func systemParent(raw []byte, spec Map) string {
	var doc struct {
		Spec struct {
			Parent string `yaml:"parent"`
		} `yaml:"spec"`
	}
	_ = yaml.Unmarshal(raw, &doc)
	if parent := strings.TrimSpace(doc.Spec.Parent); parent != "" {
		return parent
	}
	return strings.TrimSpace(text(spec[schemelib.ServiceDescFieldParent]))
}

// buildSystemTree validates parent links and returns a cycle-safe tree.
// Invalid links stay visible as warnings and are ignored for traversal so
// every lookup remains deterministic even for stale or hand-edited data.
func buildSystemTree(parents map[string]string, registered map[string]bool, maxDepth int) SystemTree {
	t := SystemTree{Parent: map[string]string{}, Children: map[string][]string{}, Registered: map[string]bool{}}
	for name := range registered {
		t.Registered[name] = true
	}
	if maxDepth < 1 {
		maxDepth = 6
	}
	clean := map[string]string{}
	for name, parent := range parents {
		parent = strings.TrimSpace(parent)
		if parent == "" {
			continue
		}
		switch {
		case parent == name:
			t.Warnings = append(t.Warnings, fmt.Sprintf("系统 %s 不能以自身为上级", name))
		case !registered[parent]:
			t.Warnings = append(t.Warnings, fmt.Sprintf("系统 %s 的上级 %s 未登记", name, parent))
		default:
			clean[name] = parent
		}
	}
	// Break cycles deterministically in name order; the dropped edge is reported.
	names := make([]string, 0, len(registered))
	for name := range registered {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		seen := map[string]bool{name: true}
		for cur := clean[name]; cur != ""; cur = clean[cur] {
			if seen[cur] {
				t.Warnings = append(t.Warnings, fmt.Sprintf("系统树存在循环：%s → %s", name, cur))
				delete(clean, name)
				break
			}
			seen[cur] = true
		}
	}
	for name, parent := range clean {
		t.Parent[name] = parent
		t.Children[parent] = append(t.Children[parent], name)
	}
	for name := range t.Children {
		slices.Sort(t.Children[name])
	}
	for _, name := range names {
		if _, has := t.Parent[name]; !has {
			t.Roots = append(t.Roots, name)
		}
		if depth := t.depth(name); depth > maxDepth {
			t.Warnings = append(t.Warnings, fmt.Sprintf("系统 %s 位于系统树第 %d 层，超过上限 %d", name, depth, maxDepth))
		}
	}
	return t
}

func (t SystemTree) depth(system string) int {
	depth, seen := 0, map[string]bool{}
	for cur := system; cur != ""; cur = t.Parent[cur] {
		if seen[cur] {
			break
		}
		seen[cur] = true
		depth++
	}
	return depth
}

// Has reports whether the given name is a registered system.
func (t SystemTree) Has(system string) bool { return t.Registered[system] }

// All returns every registered system name sorted.
func (t SystemTree) All() []string {
	out := make([]string, 0, len(t.Registered))
	for name := range t.Registered {
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

// ParentOf returns the declared parent of one system.
func (t SystemTree) ParentOf(system string) string { return t.Parent[system] }

// ChildrenOf returns the direct children sorted by name.
func (t SystemTree) ChildrenOf(system string) []string {
	return append([]string(nil), t.Children[system]...)
}

// Chain returns the system followed by its ancestors, nearest first.
func (t SystemTree) Chain(system string) []string {
	var out []string
	seen := map[string]bool{}
	for cur := system; cur != "" && !seen[cur]; cur = t.Parent[cur] {
		seen[cur] = true
		out = append(out, cur)
	}
	return out
}

// Ancestors returns every ancestor, nearest first.
func (t SystemTree) Ancestors(system string) []string {
	chain := t.Chain(system)
	if len(chain) < 2 {
		return nil
	}
	return chain[1:]
}

// Descendants returns every descendant in deterministic depth-first order.
func (t SystemTree) Descendants(system string) []string {
	var out []string
	seen := map[string]bool{system: true}
	var walk func(string)
	walk = func(parent string) {
		for _, child := range t.Children[parent] {
			if seen[child] {
				continue
			}
			seen[child] = true
			out = append(out, child)
			walk(child)
		}
	}
	walk(system)
	return out
}

// Subtree returns the system and all of its descendants.
func (t SystemTree) Subtree(system string) []string {
	return append([]string{system}, t.Descendants(system)...)
}

// Contains reports whether ancestor is system itself or one of its ancestors.
func (t SystemTree) Contains(ancestor, system string) bool {
	if ancestor == "" || system == "" {
		return false
	}
	return slices.Contains(t.Chain(system), ancestor)
}

// Depth returns the 1-based level of a system (root = 1).
func (t SystemTree) Depth(system string) int { return t.depth(system) }

// ParentOf returns the parent system name of a registered system.
func (g *Graph) ParentOf(system string) string { return g.SystemTree.ParentOf(system) }

// SubtreeSystems returns the system and all descendants registered in the graph.
func (g *Graph) SubtreeSystems(system string) []string {
	return g.SystemTree.Subtree(system)
}

// ScopeChain returns the system, its ancestors and finally global. This is
// the resolution order for rules, change schemes and workflow scopes.
func (g *Graph) ScopeChain(system string) []string {
	chain := g.SystemTree.Chain(system)
	if len(chain) == 0 && system != "" {
		chain = []string{system}
	}
	return append(chain, "global")
}

// SystemTreeValidator returns the write-time semantic validator for
// ServiceDesc.spec.parent. It checks parent existence, cycles and the maximum
// tree depth using the committed system declarations plus the candidate.
func SystemTreeValidator(read func() (map[string]string, map[string]bool, error), maxDepth int) func([]byte) error {
	return func(raw []byte) error {
		var doc struct {
			Metadata struct {
				Name string `yaml:"name"`
			} `yaml:"metadata"`
			Spec struct {
				Parent string `yaml:"parent"`
			} `yaml:"spec"`
		}
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			return fmt.Errorf("ServiceDesc 无法解析: %w", err)
		}
		parent := strings.TrimSpace(doc.Spec.Parent)
		if parent == "" {
			return nil
		}
		if parent == doc.Metadata.Name {
			return errors.New("上级系统不能是自身")
		}
		parents, registered, err := read()
		if err != nil {
			return fmt.Errorf("无法核对系统树: %w", err)
		}
		if !registered[parent] {
			return fmt.Errorf("上级系统 %s 未登记", parent)
		}
		parents[doc.Metadata.Name] = parent
		if maxDepth < 1 {
			maxDepth = 6
		}
		// Follow the prospective chain from the candidate to detect cycles and depth.
		seen := map[string]bool{doc.Metadata.Name: true}
		depth := 1
		for cur := parent; cur != ""; cur = parents[cur] {
			if seen[cur] {
				return fmt.Errorf("系统树存在循环：%s → %s", doc.Metadata.Name, cur)
			}
			seen[cur] = true
			depth++
			if depth > maxDepth {
				return fmt.Errorf("系统树超过最大层级 %d（%s 位于第 %d 层）", maxDepth, doc.Metadata.Name, depth)
			}
		}
		return nil
	}
}

// ServiceParent reads the declared parent system name from a ServiceDesc
// document for write-time validation and authoring helpers.
func ServiceParent(raw []byte) string { return systemParent(raw, nil) }
