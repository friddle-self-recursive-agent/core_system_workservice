package lifecycle

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// BootstrapProfile is installed by the instance operator. Neither request bodies
// nor editable design documents may choose commands, credentials or target agents.
type BootstrapProfile struct {
	Group          string
	Repository     string
	Directories    []string
	EnvironmentRef string
	Domain         string
	Namespace      string
	// A legacy template may create new definitions only when the instance
	// owner explicitly opts in. Normal profiles bind existing revisions.
	AllowWorkflowCreation bool `json:"allowWorkflowCreation,omitempty"`
	Stages                map[string]struct {
		WorkflowRef      string `json:"workflowRef,omitempty"`
		WorkflowRevision int64  `json:"workflowRevision,omitempty"`
		Work             Map
		Workflow         Map
	}
}

// Use a fixed, server-owned directory. An absent profile preserves the normal
// binding checks, including for deployments without a provisioning adapter.
func (g *Graph) LoadBootstrap(dir, system string) error {
	if dir == "" || !slug.MatchString(system) {
		return nil
	}
	data, err := os.ReadFile(filepath.Join(dir, system+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	var profile BootstrapProfile
	if err != nil || json.Unmarshal(data, &profile) != nil {
		return errors.New("无法读取系统初始化配置")
	}
	g.bootstrap = &profile
	return nil
}

func (g *Graph) prepareBootstrap(p *Plan, sys System, id string) {
	b := g.bootstrap
	if b == nil || p.Operation != "state" || (sys.State != "design" && sys.State != "outofsync") ||
		len(p.Blockers) > 0 || len(p.Stages) != 4 {
		return
	}
	for i, k := range []string{"document", "development", "deployment", "verification"} {
		if p.Stages[i].Kind != k {
			return
		}
	}
	base := g.Object(id)
	spec := g.specs[id]
	source := mapping(spec[schemelib.SystemSchemeFieldSource])
	if base == nil || base.Kind != "SystemScheme" || base.Scope != sys.Name || b.Group == "" || b.Group != text(g.specs[sys.Root]["serviceGroup"]) ||
		!slug.MatchString(b.Repository) || b.Repository != text(source["proposedRepository"]) ||
		len(b.Directories) == 0 || !slices.Equal(b.Directories, stringsOf(source["proposedDirectories"])) ||
		!strings.HasPrefix(b.EnvironmentRef, "DesignDoc/") || !slug.MatchString(b.Namespace) || !slug.MatchString(b.Domain) {
		p.Blockers = append(p.Blockers, "初始化配置与系统归属、源码范围或测试环境不符")
		return
	}
	bindings := Map{}
	maps.Copy(bindings, mapping(spec[schemelib.SystemSchemeFieldWorkflows]))
	if text(bindings["bootstrap"]) != "" {
		return
	}
	stages := slices.Insert(slices.Clone(p.Stages), 1, Stage{System: sys.Name, Kind: "bootstrap", State: "AwaitingBinding"})
	var writes []*Object
	for i := range stages {
		st := &stages[i]
		if st.State != "AwaitingBinding" {
			continue
		}
		k := st.Kind
		pair, ok := b.Stages[k]
		wf := sys.Name + "-" + k
		docs := stringsOf(pair.Work["refDocs"])
		if pair.WorkflowRef != "" {
			ref := pair.WorkflowRef
			n := g.Index[ref]
			if len(pair.Work) > 0 || len(pair.Workflow) > 0 || n == nil || n.Kind != schemelib.KindWorkflow ||
				n.Scope != "global" && n.Owner != sys.Name || !g.Enabled(ref) || n.Revision < 1 || n.Revision != pair.WorkflowRevision {
				p.Blockers = append(p.Blockers, "请核对已审核的工作流引用、版本与归属 "+k)
				return
			}
			st.Workflow, st.WorkflowRevision, st.State = ref, n.Revision, "AwaitingApproval"
			bindings[k] = ref
			continue
		}
		if !b.AllowWorkflowCreation && g.Object("Workflow/"+sys.Name+"/"+wf) == nil {
			p.Blockers = append(p.Blockers, "未绑定已有工作流 "+k+"，请提供 workflowRef 与 workflowRevision")
			return
		}
		if !ok || !slices.Contains(docs, b.EnvironmentRef) || pair.Workflow["enabled"] != true ||
			pair.Work["type"] != "agentwork" || len(asList(pair.Workflow["phases"])) == 0 || !slug.MatchString(wf) {
			p.Blockers = append(p.Blockers, "初始化模板缺失或环境引用无效 "+k)
			return
		}
		work := Body("AgentWorkScheme", sys.Name, k, pair.Work, nil, 0)
		for _, val := range asList(pair.Workflow["phases"]) {
			if text(mapping(val)["agentWorkRef"]) == "WorkScheme/"+sys.Name+"/"+k {
				work = Body("WorkScheme", sys.Name, k, pair.Work, nil, 0)
				break
			}
		}
		flow := Body("Workflow", sys.Name, wf, pair.Workflow, nil, 0)
		found := false
		for _, val := range asList(pair.Workflow["phases"]) {
			node := mapping(val)
			if node["unit"] == "agent" && text(node["agentWorkRef"]) == ID(work) && strings.HasPrefix(text(node["agentRef"]), "Agent/global/") {
				found = true
			}
		}
		if !found {
			p.Blockers = append(p.Blockers, "初始化工作流未引用本系统工作方案 "+k)
			return
		}
		for _, o := range []*Object{work, flow} {
			if old := g.Object(ID(o)); old != nil {
				if !Equivalent(old, o) {
					p.Blockers = append(p.Blockers, ID(o)+" 已有不同定义，停止自动初始化")
					return
				}
				if o.Kind == "Workflow" {
					st.WorkflowRevision = old.ResourceVersion
				}
			} else {
				writes = append(writes, o)
			}
		}
		st.Workflow = ID(flow)
		st.State = "AwaitingApproval"
		bindings[k] = st.Workflow
	}
	// Preserve metadata, unrelated fields, existing stage bindings and approval.
	var env Map
	if yaml.Unmarshal(base.Content, &env) != nil || mapping(env["spec"]) == nil {
		p.Blockers = append(p.Blockers, "无法校验原系统方案")
		return
	}
	mapping(env["spec"])["workflows"] = bindings
	next := *base
	next.Content, _ = yaml.Marshal(env)
	p.objects = append(writes, &next)
	p.Stages = stages
	p.BindingDigest = Hash(b)
	p.Changes = append(p.Changes, fmt.Sprintf("bootstrap · %s · %s/%s · %s · %s", b.EnvironmentRef, b.Group, b.Repository, b.Domain, b.Namespace))
	for _, o := range p.objects {
		p.Changes = append(p.Changes, "初始化 "+ID(o))
	}
}
