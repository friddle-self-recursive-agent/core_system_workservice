package lifecycle

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// Bindings are edited only after verification. Restrict writes to typed
// provider fields the planner actually inspected. Preserve comments and
// untouched YAML. Prose, aliases, scripts and credential fields are excluded.
func (g *Graph) Rebind(p Plan) ([]*Object, error) {
	if p.Operation != "replace" || p.Replacement == "" || p.BindingDigest == "" || g.bindingDigest(p) != p.BindingDigest {
		return nil, errors.New("依赖或能力已变化，请重新规划替换")
	}
	for _, sys := range p.Systems {
		if !slices.ContainsFunc(p.Stages, func(s Stage) bool {
			return s.System == sys && s.Kind == schemelib.StageKindVerification && s.Run > 0 && s.State == schemelib.StageStateSucceeded
		}) {
			return nil, errors.New("仍有系统缺少验证回执")
		}
	}
	fresh := g.ProviderChange(p.Target, p.Replacement, p.Event, p.Scheme)
	if len(fresh.Blockers) > 0 || len(stringsOf(g.specs[p.Target][schemelib.ProviderFieldCapabilityRefs])) == 0 {
		return nil, errors.New("请核对能力契约与目标状态")
	}
	var out []*Object
	for _, id := range g.Reverse[p.Target] {
		old := g.objects[id]
		if old == nil || !slices.Contains([]string{schemelib.KindSystemScheme, schemelib.KindProvider, schemelib.KindServiceInstance, schemelib.KindServiceDesc, schemelib.KindAgent, schemelib.KindWorkflow, schemelib.KindConnectorOps, schemelib.KindRef}, old.Kind) {
			return nil, fmt.Errorf("%s 需要手工迁移", id)
		}
		fields := map[string]bool{}
		for _, link := range g.Index[id].Links {
			if link.To == p.Target {
				fields[link.Field] = true
			}
		}
		var root yaml.Node
		if yaml.Unmarshal(old.Content, &root) != nil || len(root.Content) != 1 || root.Content[0].Kind != yaml.MappingNode {
			return nil, errors.New("不支持自动改写此来源")
		}
		var replace func(*yaml.Node, string)
		replace = func(n *yaml.Node, path string) {
			switch n.Kind {
			case yaml.MappingNode:
				for i := 0; i+1 < len(n.Content); i += 2 {
					replace(n.Content[i+1], strings.TrimPrefix(path+"."+n.Content[i].Value, "."))
				}
			case yaml.SequenceNode:
				for i, v := range n.Content {
					replace(v, fmt.Sprintf("%s[%d]", path, i))
				}
			case yaml.ScalarNode:
				if !fields[path] || n.Anchor != "" {
					return
				}
				if n.Value == p.Target {
					n.Value = p.Replacement
				} else if "Provider/global/"+n.Value == p.Target && strings.HasPrefix(p.Replacement, "Provider/global/") {
					n.Value = strings.TrimPrefix(p.Replacement, "Provider/global/")
				} else {
					return
				}
				delete(fields, path)
			}
		}
		top := root.Content[0]
		for i := 0; i+1 < len(top.Content); i += 2 {
			if top.Content[i].Value == "spec" {
				replace(top.Content[i+1], "")
			}
		}
		if len(fields) > 0 {
			return nil, fmt.Errorf("%s 含需手工迁移的引用", id)
		}
		data, err := yaml.Marshal(&root)
		if err != nil {
			return nil, err
		}
		next := *old
		next.Content = data
		out = append(out, &next)
	}
	if len(out) == 0 {
		return nil, errors.New("没有可迁移的绑定")
	}
	return out, nil
}

func (g *Graph) bindingDigest(p Plan) string {
	versions := map[string]int64{}
	ids := append([]string{p.Target, p.Replacement, p.Scheme}, g.Impact(p.Target)...)
	ids = append(ids, stringsOf(g.specs[p.Target][schemelib.ProviderFieldCapabilityRefs])...)
	ids = append(ids, stringsOf(g.specs[p.Replacement][schemelib.ProviderFieldCapabilityRefs])...)
	for _, id := range ids {
		if n := g.Index[id]; n != nil {
			versions[id] = n.Revision
		}
	}
	return Hash(versions)
}
