package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"slices"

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

// WorkflowSystems indexes registered services and their parent/child tree.
// A workflow scope is a system; it covers that system's whole subtree.
type WorkflowSystems struct {
	Owners WorkflowAliases
	Tree   SystemTree
}

// ScopeSystem resolves a workflow scope to the owning registered system.
func (ws WorkflowSystems) ScopeSystem(scope string) string {
	if ws.Tree.Has(scope) {
		return scope
	}
	if owner := ws.Owners[scope]; owner != "" && ws.Tree.Has(owner) {
		return owner
	}
	return ""
}

// Shared reports whether a scope is global or a registered system scope with
// descendants (a subtree shared by more than one system). It is the boundary
// used by sharedWorkflowsOnly mode for authoring and rule lookup.
func (ws WorkflowSystems) Shared(scope string) bool {
	if scope == "global" {
		return true
	}
	return ws.Tree.Has(scope) && len(ws.Tree.Descendants(scope)) > 0
}

// Covers reports whether a workflow defined at scope serves the target system.
func (ws WorkflowSystems) Covers(scope, system string) bool {
	if scope == "global" {
		return true
	}
	owner := ws.ScopeSystem(scope)
	return owner != "" && ws.Tree.Contains(owner, system)
}

// LoadSystemTree reads the parent links of all registered ServiceDesc systems
// and returns the validated tree.
func LoadSystemTree(ctx context.Context, r Reader) (SystemTree, error) {
	objects, err := r.List(ctx, schemelib.KindServiceDesc, "")
	if err != nil && !errors.Is(err, repository.ErrNotRegistered) {
		return SystemTree{}, err
	}
	parents := map[string]string{}
	registered := map[string]bool{}
	for _, o := range objects {
		if o == nil || o.Kind != schemelib.KindServiceDesc || o.Name == "" {
			continue
		}
		spec, err := sysref.Fields(o.Content)
		if err != nil {
			return SystemTree{}, fmt.Errorf("无法核对系统树 %s", o.Name)
		}
		registered[o.Name] = true
		parents[o.Name] = systemParent(o.Content, spec)
	}
	return buildSystemTree(parents, registered, 0), nil
}

// LoadWorkflowSystems loads the registered systems, their tree and legacy
// workflowScope aliases.
func LoadWorkflowSystems(ctx context.Context, r Reader) (WorkflowSystems, error) {
	var out WorkflowSystems
	out.Owners = WorkflowAliases{}
	objects, err := r.List(ctx, schemelib.KindServiceDesc, "")
	if err != nil && !errors.Is(err, repository.ErrNotRegistered) {
		return out, err
	}
	parents := map[string]string{}
	registered := map[string]bool{}
	scopes := map[string]string{}
	for _, o := range objects {
		if o == nil || o.Kind != schemelib.KindServiceDesc || o.Name == "" {
			continue
		}
		spec, err := sysref.Fields(o.Content)
		if err != nil {
			return WorkflowSystems{}, fmt.Errorf("无法核对系统树 %s", o.Name)
		}
		registered[o.Name] = true
		parents[o.Name] = systemParent(o.Content, spec)
		scopes[o.Name] = text(spec[schemelib.ServiceDescFieldWorkflowScope])
	}
	out.Tree = buildSystemTree(parents, registered, 0)
	for name, scope := range scopes {
		if scope != "" && scope != "global" && scope != name {
			out.Owners.Add(scope, name)
		}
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
	systems, err := LoadWorkflowSystems(ctx, r)
	if err != nil {
		return err
	}
	if !systems.Shared(scope) {
		return errors.New("Workflow 仅支持 global 或已登记的共享系统作用域（拥有后代系统的系统子树；叶子系统专属流程请放在 Run 上下文或系统计划内）")
	}
	return nil
}

// AcceptsWorkflow reports whether a workflow serves the given system. A
// workflow declared at a system scope is inherited by all of its descendants.
func (g *Graph) AcceptsWorkflow(system string, n *Node) bool {
	if n == nil || n.Kind != schemelib.KindWorkflow {
		return false
	}
	if n.Scope == "global" || n.Owner == system {
		return true
	}
	if system == "" {
		return false
	}
	if g.SystemTree.Has(n.Scope) && g.SystemTree.Contains(n.Scope, system) {
		return true
	}
	return n.Owner != "" && g.SystemTree.Has(n.Owner) && g.SystemTree.Contains(n.Owner, system)
}

// StageWorkflowChoice is the nearest system scope supplying a stage workflow
// and every enabled workflow it declares for that stage. More than one ref
// means an ambiguous scope that blocks instead of guessing.
type StageWorkflowChoice struct {
	Scope string
	Refs  []string
}

// indexSystemWorkflows resolves enabled planStages workflows per registered
// system from its own scope and ancestors. The closest scope wins.
func (g *Graph) indexSystemWorkflows(aliases WorkflowAliases) {
	byScope := map[string]map[string][]string{}
	for _, n := range g.Nodes {
		if n.Kind != schemelib.KindWorkflow || !g.Enabled(n.ID) || n.Scope == "" || n.Scope == "global" {
			continue
		}
		scope := n.Scope
		if !g.SystemTree.Has(scope) {
			if owner := aliases[scope]; owner != "" && g.SystemTree.Has(owner) {
				scope = owner
			} else {
				continue
			}
		}
		byStage := byScope[scope]
		if byStage == nil {
			byStage = map[string][]string{}
			byScope[scope] = byStage
		}
		for _, raw := range mapping(g.specs[n.ID][schemelib.WorkflowFieldPlanStages]) {
			stage := text(mapping(raw)["stage"])
			switch stage {
			case schemelib.StageKindBootstrap, schemelib.StageKindDevelopment, schemelib.StageKindOperations, schemelib.StageKindDeployment, schemelib.StageKindVerification:
				refs := byStage[stage]
				if !slices.Contains(refs, n.ID) {
					byStage[stage] = append(refs, n.ID)
				}
			}
		}
	}
	g.SystemWorkflows = map[string]map[string][]string{}
	g.stageWorkflowChoices = map[string]map[string]StageWorkflowChoice{}
	for _, name := range g.SystemTree.All() {
		choices := map[string]StageWorkflowChoice{}
		refsByStage := map[string][]string{}
		for _, scope := range g.SystemTree.Chain(name) {
			for stage, refs := range byScope[scope] {
				if _, settled := choices[stage]; settled || len(refs) == 0 {
					continue
				}
				choices[stage] = StageWorkflowChoice{Scope: scope, Refs: append([]string(nil), refs...)}
				refsByStage[stage] = append([]string(nil), refs...)
			}
		}
		g.stageWorkflowChoices[name] = choices
		g.SystemWorkflows[name] = refsByStage
	}
}

// StageWorkflow returns the resolved stage workflow choice for one system.
func (g *Graph) StageWorkflow(system, stage string) (StageWorkflowChoice, bool) {
	choice, ok := g.stageWorkflowChoices[system][stage]
	return choice, ok
}
