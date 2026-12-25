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
	Stages         map[string]struct {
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
		// Say so in the plan. A silent fallback reads as a binding error.
		g.bootstrapMissing = true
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
	for i, k := range []string{schemelib.StageKindDocument, schemelib.StageKindDevelopment, schemelib.StageKindDeployment, schemelib.StageKindVerification} {
		if p.Stages[i].Kind != k {
			return
		}
	}
	base := g.Object(id)
	spec := g.specs[id]
	source := mapping(spec[schemelib.SystemSchemeFieldSource])
	if base == nil || base.Kind != schemelib.KindSystemScheme || base.Scope != sys.Name || b.Group == "" || b.Group != text(g.specs[sys.Root][schemelib.ServiceDescFieldServiceGroup]) ||
		!slug.MatchString(b.Repository) || b.Repository != text(source[schemelib.BootstrapSourceFieldProposedRepository]) ||
		len(b.Directories) == 0 || !slices.Equal(b.Directories, stringsOf(source[schemelib.BootstrapSourceFieldProposedDirectories])) ||
		!strings.HasPrefix(b.EnvironmentRef, "DesignDoc/") || !slug.MatchString(b.Namespace) || !slug.MatchString(b.Domain) {
		p.Blockers = append(p.Blockers, "初始化配置与系统归属、源码范围或测试环境不符")
		return
	}
	bindings := Map{}
	maps.Copy(bindings, mapping(spec[schemelib.SystemSchemeFieldWorkflows]))
	if text(bindings[schemelib.StageKindBootstrap]) != "" {
		return
	}
	stages := slices.Insert(slices.Clone(p.Stages), 1, Stage{System: sys.Name, Kind: schemelib.StageKindBootstrap, State: schemelib.StageStateAwaitingBinding})
	restricted, err := sharedOnly(g.objects[WorkflowRunPolicyRef])
	if err != nil {
		p.Blockers = append(p.Blockers, "无法核对工作流归属规则")
		return
	}
	var writes []*Object
	for i := range stages {
		st := &stages[i]
		if st.State != schemelib.StageStateAwaitingBinding {
			continue
		}
		k := st.Kind
		pair, ok := b.Stages[k]
		if ref := pair.WorkflowRef; ref != "" {
			n := g.Index[ref]
			if len(pair.Work) > 0 || len(pair.Workflow) > 0 || !g.AcceptsWorkflow(sys.Name, n) || (restricted && n.Owner == sys.Name) ||
				!g.Enabled(ref) || n.Revision < 1 || n.Revision != pair.WorkflowRevision {
				p.Blockers = append(p.Blockers, "请核对已审核的 workflowRef 与 workflowRevision "+k)
				return
			}
			st.Workflow, st.WorkflowRevision, st.State = ref, n.Revision, "AwaitingApproval"
			bindings[k] = ref
			continue
		}
		if restricted || pair.WorkflowRevision != 0 {
			p.Blockers = append(p.Blockers, "请绑定已审核的工作流及版本 "+k)
			return
		}
		wf := sys.Name + "-" + k
		docs := stringsOf(pair.Work[schemelib.AgentWorkSchemeFieldRefDocs])
		if !ok || !slices.Contains(docs, b.EnvironmentRef) || pair.Workflow[schemelib.WorkflowFieldEnabled] != true ||
			pair.Work[schemelib.AgentWorkSchemeFieldType] != schemelib.AgentWorkSchemeSpecTypeAgentwork || len(asList(pair.Workflow[schemelib.WorkflowFieldPhases])) == 0 || !slug.MatchString(wf) {
			p.Blockers = append(p.Blockers, "初始化模板缺失或环境引用无效 "+k)
			return
		}
		work := Body(schemelib.KindAgentWorkScheme, sys.Name, k, pair.Work, nil, 0)
		for _, val := range asList(pair.Workflow[schemelib.WorkflowFieldPhases]) {
			if text(mapping(val)[schemelib.WorkflowPhaseFieldAgentWorkRef]) == schemelib.KindWorkScheme+"/"+sys.Name+"/"+k {
				work = Body(schemelib.KindWorkScheme, sys.Name, k, pair.Work, nil, 0)
				break
			}
		}
		flow := Body(schemelib.KindWorkflow, sys.Name, wf, pair.Workflow, nil, 0)
		found := false
		for _, val := range asList(pair.Workflow[schemelib.WorkflowFieldPhases]) {
			node := mapping(val)
			if node[schemelib.WorkflowPhaseFieldUnit] == schemelib.NodeUnitAgent && text(node[schemelib.WorkflowPhaseFieldAgentWorkRef]) == ID(work) && strings.HasPrefix(text(node[schemelib.WorkflowPhaseFieldAgentRef]), schemelib.KindAgent+"/global/") {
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
				if o.Kind == schemelib.KindWorkflow {
					st.WorkflowRevision = old.ResourceVersion
				}
			} else {
				writes = append(writes, o)
			}
		}
		st.Workflow = ID(flow)
		st.State = schemelib.StageStateAwaitingApproval
		bindings[k] = st.Workflow
	}
	// Preserve metadata, unrelated fields, existing stage bindings and approval.
	var env Map
	if yaml.Unmarshal(base.Content, &env) != nil || mapping(env[schemelib.EnvelopeFieldSpec]) == nil {
		p.Blockers = append(p.Blockers, "无法校验原系统方案")
		return
	}
	mapping(env[schemelib.EnvelopeFieldSpec])[schemelib.SystemSchemeFieldWorkflows] = bindings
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
