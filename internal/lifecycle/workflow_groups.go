package lifecycle

import (
	"context"
	"errors"
	"fmt"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sysref"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// WorkflowAliases maps legacy storage names to one unambiguous service.
// A real service of the same name always takes precedence at lookup.
type WorkflowAliases map[string]string

func (a WorkflowAliases) Add(scope, service string) {
	if scope == "" || scope == "global" || scope == "builtin" || service == "" {
		return
	}
	if prior, exists := a[scope]; exists && prior != service {
		a[scope] = ""
		return
	}
	a[scope] = service
}

// WorkflowGroups indexes the registered service, never a user-entered group.
// A legacy workflowScope is a lookup key only, not an additional group.
type WorkflowGroups struct {
	Owners  WorkflowAliases
	Members map[string]string
	Groups  map[string]bool
}

func serviceGroup(raw []byte, spec Map) string {
	var doc struct {
		Metadata struct {
			Group string `yaml:"serviceGroup"`
			Alias string `yaml:"system_group"`
		} `yaml:"metadata"`
	}
	_ = yaml.Unmarshal(raw, &doc)
	if doc.Metadata.Group != "" {
		return doc.Metadata.Group
	}
	if doc.Metadata.Alias != "" {
		return doc.Metadata.Alias
	}
	return text(spec[schemelib.ServiceDescFieldServiceGroup])
}

func LoadWorkflowGroups(ctx context.Context, r Reader) (WorkflowGroups, error) {
	var out WorkflowGroups
	objects, err := r.List(ctx, schemelib.KindServiceDesc, "")
	if err != nil && !errors.Is(err, repository.ErrNotRegistered) {
		return out, err
	}
	out.Members = map[string]string{}
	out.Groups = map[string]bool{}
	out.Owners = WorkflowAliases{}
	declared := map[string]bool{}
	for _, o := range objects {
		if o == nil || o.Kind != schemelib.KindServiceDesc || o.Name == "" {
			continue
		}
		spec, err := sysref.Fields(o.Content)
		if err != nil {
			return WorkflowGroups{}, fmt.Errorf("无法核对系统分组 %s", o.Name)
		}
		group := serviceGroup(o.Content, spec)
		if prior, ok := out.Members[o.Name]; ok && prior != group {
			return WorkflowGroups{}, errors.New("工作流作用域对应多个系统组")
		}
		out.Members[o.Name] = group
		declared[o.Name] = true
		if scope := text(spec[schemelib.ServiceDescFieldWorkflowScope]); scope != "" && scope != "global" {
			if prior, ok := out.Members[scope]; ok && prior != group {
				return WorkflowGroups{}, errors.New("工作流作用域对应多个系统组")
			}
			out.Members[scope] = group
			out.Owners.Add(scope, o.Name)
		}
		if slug.MatchString(group) && group != "global" && group != "builtin" {
			out.Groups[group] = true
		}
	}
	for name := range declared {
		out.Owners[name] = name
	}
	for name := range out.Members {
		delete(out.Groups, name)
	}
	return out, nil
}

const WorkflowRunPolicy = "workflow_run_policy"
const WorkflowRunPolicyRef = "RuleScheme/global/" + WorkflowRunPolicy

func sharedOnly(o *Object) (bool, error) {
	if o == nil {
		return false, nil
	}
	var rule schemelib.RuleSchemeSpec[any]
	if err := repository.DecodeObjectSpec(o.Content, &rule); err != nil {
		return false, err
	}
	return rule.SharedWorkflowsOnly != nil && *rule.SharedWorkflowsOnly, nil
}

// Only the global instance rule can restrict ownership. Older installations
// without this rule keep the original system-level authoring behavior.
func SharedWorkflowsOnly(ctx context.Context, r Reader) (bool, error) {
	if r == nil {
		return false, nil
	}
	obj, err := r.Get(ctx, schemelib.KindRuleScheme, "global", WorkflowRunPolicy)
	if errors.Is(err, repository.ErrNotFound) || errors.Is(err, repository.ErrNotRegistered) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if obj == nil {
		return false, errors.New("无法读取全局工作流归属规则")
	}
	return sharedOnly(obj)
}

// Existing plans can finish against their pinned identities in either mode.
func CheckWorkflowOwner(ctx context.Context, r Reader, raw []byte) error {
	var doc struct {
		Metadata struct {
			Scope string `yaml:"scope"`
		} `yaml:"metadata"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return err
	}
	scope := doc.Metadata.Scope
	if scope == "" || scope == "global" {
		return nil
	}
	restricted, err := SharedWorkflowsOnly(ctx, r)
	if err != nil || !restricted {
		return err
	}
	groups, err := LoadWorkflowGroups(ctx, r)
	if err != nil {
		return err
	}
	if !groups.Groups[scope] {
		return errors.New("Workflow 仅支持 global 或已登记的 system_group，系统和任务请放在 Run 的上下文中")
	}
	return nil
}

// AcceptsWorkflow also reads legacy bindings already recorded by older plans.
func (g *Graph) AcceptsWorkflow(system string, n *Node) bool {
	if n == nil || n.Kind != schemelib.KindWorkflow {
		return false
	}
	if n.Scope == "global" || n.Owner == system {
		return true
	}
	sys, ok := g.bySystem[system]
	if !ok || sys.Source != schemelib.KindServiceDesc || g.objects[sys.Root] == nil {
		return false
	}
	if other, exists := g.bySystem[n.Scope]; exists && other.Source == schemelib.KindServiceDesc {
		return false
	}
	return n.Scope != "" && n.Scope == serviceGroup(g.objects[sys.Root].Content, g.specs[sys.Root])
}

// A group workflow advertises the stages it serves in planStages. Multiple
// profiles for a stage are still one binding. Nodes are sorted by ID before
// indexing so ambiguity is reported deterministically, never resolved by order.
func (g *Graph) indexGroupWorkflows(aliases WorkflowAliases) {
	g.GroupWorkflows = map[string]map[string][]string{}
	for _, sys := range g.bySystem {
		group := g.groupOf(sys)
		_, alias := aliases[group]
		if slug.MatchString(group) && group != "global" && group != "builtin" && !alias && g.bySystem[group].Source != schemelib.KindServiceDesc {
			g.GroupWorkflows[group] = map[string][]string{}
		}
	}
	for _, n := range g.Nodes {
		byStage := g.GroupWorkflows[n.Scope]
		if n.Kind != schemelib.KindWorkflow || byStage == nil || !g.Enabled(n.ID) {
			continue
		}
		for _, raw := range mapping(g.specs[n.ID][schemelib.WorkflowFieldPlanStages]) {
			stage := text(mapping(raw)["stage"])
			switch stage {
			case schemelib.StageKindBootstrap, schemelib.StageKindDevelopment, schemelib.StageKindOperations, schemelib.StageKindDeployment, schemelib.StageKindVerification:
				refs := byStage[stage]
				if len(refs) == 0 || refs[len(refs)-1] != n.ID {
					byStage[stage] = append(refs, n.ID)
				}
			}
		}
	}
}
