package lifecycle

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/delivery"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

type DesignRequest struct {
	Checks   []string `json:"checks"`
	Redeploy bool     `json:"redeploy,omitempty"`
}

type Request struct {
	DesignLoop  *DesignRequest `json:"designLoop,omitempty"`
	State       string         `json:"state,omitempty"`
	Operation   string         `json:"operation"`
	System      string         `json:"system,omitempty"`
	Group       string         `json:"group,omitempty"`
	Provider    string         `json:"provider,omitempty"`
	Replacement string         `json:"replacement,omitempty"`
	Scheme      string         `json:"scheme,omitempty"`
	Content     string         `json:"content,omitempty"`
	Repository  string         `json:"repository,omitempty"`
	Force       bool           `json:"force,omitempty"`
	Task        bool           `json:"task,omitempty"`
	Confirm     string         `json:"confirm,omitempty"`
}
type Stage struct {
	Uncertain        bool   `json:"uncertain,omitempty" yaml:"uncertain,omitempty"`
	WaitingFor       string `json:"waitingFor,omitempty" yaml:"waitingFor,omitempty"`
	Unit             string `json:"unit,omitempty" yaml:"unit,omitempty"`
	ApprovedBy       string `json:"approvedBy,omitempty" yaml:"approvedBy,omitempty"`
	PreapprovedBy    string `json:"preapprovedBy,omitempty" yaml:"preapprovedBy,omitempty"`
	System           string `json:"system"`
	Kind             string `json:"kind"`
	SystemScope      string `json:"systemScope,omitempty" yaml:"systemScope,omitempty"`
	Workflow         string `json:"workflow,omitempty"`
	WorkflowRevision int64  `json:"workflowRevision,omitempty" yaml:"workflowRevision,omitempty"`
	Run              int64  `json:"run,omitempty"`
	State            string `json:"state"`
}

const (
	AwaitingRecovery = schemelib.StageStateAwaitingRecovery
	AwaitingEvidence = schemelib.StageStateAwaitingEvidence
)

// TrackingRun includes stopped attempts whose recovery decision is outstanding.
// They retain the original run and lease but must never dispatch again on a poll.
func (s Stage) TrackingRun() bool {
	return s.State == schemelib.StageStateRunning || s.State == AwaitingRecovery || s.State == AwaitingEvidence
}

func (s Stage) Claimed() bool { return s.State == schemelib.StageStateDispatching || s.TrackingRun() }

type Plan struct {
	AssistVersion int                 `json:"assistVersion,omitempty"`
	Delivery      *delivery.Snapshot  `json:"delivery,omitempty"`
	Ref           string              `json:"ref,omitempty"`
	Loop          *SystemLoop         `json:"systemLoop,omitempty"`
	Documents     Map                 `json:"documents,omitempty"`
	BindingDigest string              `json:"bindingDigest,omitempty"`
	RenameDigest  string              `json:"renameDigest,omitempty"`
	Operation     string              `json:"operation"`
	Target        string              `json:"target"`
	Wave          string              `json:"wave,omitempty"`
	Event         string              `json:"event"`
	Replacement   string              `json:"replacement,omitempty"`
	Scheme        string              `json:"scheme,omitempty"`
	Digest        string              `json:"digest"`
	Phase         string              `json:"phase"`
	Impact        []string            `json:"impact"`
	Systems       []string            `json:"systems"`
	Changes       []string            `json:"changes,omitempty"`
	Reports       []string            `json:"reports,omitempty"`
	Environments  []EnvironmentStatus `json:"environments,omitempty"`
	Blockers      []string            `json:"blockers,omitempty"`
	Warnings      []string            `json:"warnings,omitempty"`
	Stages        []Stage             `json:"stages,omitempty"`
	Sync          *SyncPlan           `json:"sync,omitempty"`
	Git           *GitPlan            `json:"git,omitempty"`
	Receipt       string              `json:"receipt,omitempty"`
	TaskRef       string              `json:"taskRef,omitempty"`
	objects       []*Object
	rename        []repository.RenameChange
}

func Body(kind, scope, name string, spec, status any, rv int64) *Object {
	row := Map{schemelib.EnvelopeFieldApiVersion: "core/v1", schemelib.EnvelopeFieldKind: kind, schemelib.EnvelopeFieldMetadata: Map{"scope": scope, "name": name}, schemelib.EnvelopeFieldSpec: spec}
	if status != nil {
		row["status"] = status
	}
	raw, _ := yaml.Marshal(row)
	return &Object{Kind: kind, Name: name, Scope: scope, Content: raw, ResourceVersion: rv}
}
func (p Plan) Record(scope string, rv int64) *Object {
	spec := schemelib.ChangePlanSpec{
		Ref: p.Ref, BindingDigest: p.BindingDigest, Operation: p.Operation, Target: p.Target,
		Digest: p.Digest, Impact: p.Impact, Event: p.Event, Systems: p.Systems,
		Changes: p.Changes, Reports: p.Reports, Replacement: p.Replacement, SchemeRef: p.Scheme, Wave: p.Wave,
		Environments: environmentAny(p.Environments),
	}
	if p.AssistVersion > 0 {
		v := p.AssistVersion
		spec.AssistVersion = &v
	}
	if p.Delivery != nil {
		spec.Delivery = p.Delivery
	}
	if p.Documents != nil {
		spec.Documents = p.Documents
	}
	if p.Sync != nil {
		spec.Documents = Map{"digest": p.Sync.Digest, "create": p.Sync.Create, "update": p.Sync.Update, "same": p.Sync.Same}
	}
	if p.Git != nil {
		spec.Git = p.Git
	}
	status := schemelib.ChangePlanStatus[Stage]{SystemLoop: p.Loop, TaskRef: p.TaskRef, Phase: p.Phase, Stages: p.Stages, Blockers: p.Blockers, Warnings: p.Warnings}
	return Body(schemelib.KindChangePlan, scope, "change-"+p.Digest[:24], spec, status, rv)
}
func environmentAny(list []EnvironmentStatus) []any {
	if len(list) == 0 {
		return nil
	}
	out := make([]any, 0, len(list))
	for _, env := range list {
		row := map[string]any{"name": env.Name, "status": env.Status}
		if len(env.Docs) > 0 {
			row["docs"] = env.Docs
		}
		if env.Reference {
			row["reference"] = true
		}
		if env.DocScope != "" {
			row["docScope"] = env.DocScope
		}
		out = append(out, row)
	}
	return out
}

func (p Plan) Task(scope string, rv int64) *Object {
	name := "change-" + p.Digest[:24]
	phase := "blocked"
	if p.Phase == schemelib.ChangePhaseCompleted || p.Phase == schemelib.ChangePhaseDocumentsSynced || p.Phase == schemelib.ChangePhasePublished {
		phase = "done"
	} else if p.Phase == schemelib.ChangePhaseFailed {
		phase = "failed"
	}
	spec := schemelib.TaskSpec{Title: p.Operation + " · " + p.Target, Source: "manual", SourceRef: schemelib.KindChangePlan + "/" + scope + "/" + name, Priority: "normal", Summary: "系统生命周期任务 · " + p.Phase, OwnerRefs: p.Impact}
	status := schemelib.TaskStatus{Phase: schemelib.TaskStatusPhase(phase), Attempts: new(1), LastAction: p.Phase}
	return Body(schemelib.KindTask, scope, name, spec, status, rv)
}
func (g *Graph) policy(p *Plan, requested string) {
	anchor := ""
	if p.Loop != nil {
		anchor = p.Loop.System
	} else if len(p.Systems) == 1 {
		anchor = p.Systems[0]
	}
	covers := func(scope string) bool {
		if scope == "global" {
			return true
		}
		if anchor != "" {
			return g.SystemTree.Contains(scope, anchor)
		}
		for _, sys := range p.Systems {
			if g.SystemTree.Contains(scope, sys) {
				return true
			}
		}
		return false
	}
	specificity := func(scope string) int {
		if scope == "global" {
			return 1 << 20
		}
		best := 1 << 20
		targets := p.Systems
		if anchor != "" {
			targets = []string{anchor}
		}
		for _, sys := range targets {
			for i, name := range g.SystemTree.Chain(sys) {
				if name == scope && i < best {
					best = i
				}
			}
		}
		return best
	}
	buckets := map[int][]string{}
	var matched []string
	for _, n := range g.Nodes {
		if n.Kind != schemelib.KindChangeScheme || !covers(n.Scope) {
			continue
		}
		if kinds := stringsOf(g.specs[n.ID][schemelib.ChangeSchemeFieldInputKinds]); len(kinds) > 0 {
			// A whole-system sync has no changed object. In particular a
			// document-only or verify-only update must not replace initial delivery.
			if p.Operation == "state" {
				continue
			}
			kind, _, _ := strings.Cut(p.Target, "/")
			if p.Operation == "update" && kind != schemelib.KindReport && !slices.Contains(kinds, kind) {
				continue
			}
		}
		if !slices.Contains(stringsOf(g.specs[n.ID][schemelib.ChangeSchemeFieldTriggers]), p.Event) {
			continue
		}
		matched = append(matched, n.ID)
		rank := specificity(n.Scope)
		buckets[rank] = append(buckets[rank], n.ID)
	}
	if requested != "" {
		if !slices.Contains(matched, requested) {
			p.Blockers = append(p.Blockers, "变更方案未匹配当前事件或作用域")
			return
		}
		p.Scheme = requested
	} else {
		bestRank := 1 << 30
		for rank := range buckets {
			if rank < bestRank {
				bestRank = rank
			}
		}
		found := buckets[bestRank]
		if len(found) == 1 {
			p.Scheme = found[0]
		} else if len(found) > 1 {
			p.Blockers = append(p.Blockers, "多个变更方案匹配，请显式选择")
			return
		}
	}
	policy := g.specs[p.Scheme]
	policyScope := ""
	if n := g.Index[p.Scheme]; n != nil {
		policyScope = n.Scope
	}
	for _, sys := range p.Systems {
		bindings := Map{}
		active := ""
		inheritedBindings := map[string]bool{}
		bootstrapInput := false
		if sysInfo, ok := g.System(sys); ok {
			active = text(g.specs[sysInfo.Root][schemelib.ServiceDescFieldSchemeRef])
		}
		if active != "" && !strings.Contains(active, "/") {
			active = schemelib.KindSystemScheme + "/" + sys + "/" + active
		}
		if active != "" && (g.Index[active] == nil || g.Index[active].Owner != sys || g.Index[active].Kind != schemelib.KindSystemScheme) {
			p.Blockers = append(p.Blockers, sys+" 的运行方案未登记")
		}
		for _, n := range g.Manifest(sys) {
			if n.Kind == schemelib.KindSystemScheme && (active == "" || active == n.ID) {
				if mapping(g.specs[n.ID][schemelib.SystemSchemeFieldWorkflowInputs])[schemelib.StageKindBootstrap] != nil {
					bootstrapInput = true
				}
				for k, v := range mapping(g.specs[n.ID][schemelib.SystemSchemeFieldWorkflows]) {
					if prev, ok := bindings[k]; ok && text(prev) != text(v) {
						p.Blockers = append(p.Blockers, sys+" 的流程绑定冲突")
					}
					bindings[k] = v
				}
			}
		}
		// A complete, explicitly configured legacy chain may deliberately
		// omit preparation. Do not add a new step to that chain on upgrade.
		standard := []string{schemelib.StageKindDocument, schemelib.StageKindDevelopment, schemelib.StageKindDeployment, schemelib.StageKindVerification}
		complete := !slices.ContainsFunc(standard[1:], func(k string) bool { return text(bindings[k]) == "" })
		// A ChangeScheme defined at an ancestor system is a shared default.
		// The system's own SystemScheme binding always wins over it.
		policyInherited := policyScope != "" && policyScope != "global" && policyScope != sys && g.SystemTree.Contains(policyScope, sys)
		for k, v := range mapping(policy[schemelib.ChangeSchemeFieldWorkflows]) {
			if policyInherited {
				if _, explicit := bindings[k]; explicit {
					continue
				}
				inheritedBindings[k] = true
			}
			bindings[k] = v
		}
		stages := stringsOf(policy[schemelib.ChangeSchemeFieldStages])
		if policy[schemelib.ChangeSchemeFieldMode] == "document" {
			stages = []string{schemelib.StageKindDocument}
		}
		if len(stages) == 0 {
			stages = standard
		}
		bootChoice, hasBoot := g.StageWorkflow(sys, schemelib.StageKindBootstrap)
		hasSharedBoot := hasBoot && len(bootChoice.Refs) > 0
		// Keep server-reviewed bootstrap templates and their revision checks.
		if g.bootstrap != nil && text(bindings[schemelib.StageKindBootstrap]) == "" && slices.Equal(stages, standard) {
			hasSharedBoot = false
		}
		bootstrap := text(bindings[schemelib.StageKindBootstrap]) != "" || hasSharedBoot && (!complete || bootstrapInput)
		if bootstrap && slices.Equal(stages, standard) {
			stages = slices.Insert(stages, 1, schemelib.StageKindBootstrap)
		}
		if slices.Contains(stages, schemelib.StageKindOperations) && (p.Loop == nil || stages[len(stages)-1] != schemelib.StageKindVerification) {
			p.Blockers = append(p.Blockers, "维护任务须由系统计划执行并以复验结束")
		}
		for _, k := range stages {
			if !schemelib.StageKind(k).Valid() || k == schemelib.StageKindRebind {
				p.Blockers = append(p.Blockers, "未知流程阶段 "+k)
				continue
			}
			raw, explicit := bindings[k]
			wf := text(raw)
			var inherited string
			if inheritedBindings[k] {
				inherited = policyScope
			}
			state := schemelib.StageStateAwaitingBinding
			if !explicit && k != schemelib.StageKindDocument {
				if choice, ok := g.StageWorkflow(sys, k); ok && len(choice.Refs) > 0 {
					if len(choice.Refs) == 1 {
						wf, inherited = choice.Refs[0], choice.Scope
					} else {
						state = schemelib.ChangePhaseBlocked
						p.Blockers = append(p.Blockers, fmt.Sprintf("系统作用域 %s 的 %s 阶段有多个启用的工作流，请只保留一个 · %s", choice.Scope, k, strings.Join(choice.Refs, "、")))
					}
				}
			}
			if k == schemelib.StageKindDocument && wf == "" {
				state = schemelib.StageStateSyncRequired
			}
			if wf != "" {
				n := g.Index[wf]
				if !g.AcceptsWorkflow(sys, n) || !g.Enabled(wf) || (inherited != "" && n.Scope != inherited && n.Owner != inherited && n.Scope != "global") {
					p.Blockers = append(p.Blockers, sys+" 未绑定可用的 "+k+" 工作流")
					state = schemelib.ChangePhaseBlocked
				} else {
					state = schemelib.StageStateAwaitingApproval
				}
			}
			stage := Stage{System: sys, SystemScope: inherited, Kind: k, Workflow: wf, State: state}
			if n := g.Index[wf]; n != nil {
				stage.WorkflowRevision = n.Revision
			}
			p.Stages = append(p.Stages, stage)
		}
	}
}
func (g *Graph) ProviderChange(from, to, event, policy string) Plan {
	p := Plan{Operation: "replace", Target: from, Replacement: to, Event: event, Phase: schemelib.ChangePhasePlanned, Impact: g.Impact(from)}
	p.Systems = g.SystemsFor(append([]string{from}, p.Impact...))
	if n := g.Index[from]; event != "ProviderDeleted" && (n == nil || n.Kind != schemelib.KindProvider) {
		p.Blockers = append(p.Blockers, "来源 Provider 未登记")
	}
	if event == "ProviderDeleteRequested" {
		p.Operation = "delete"
		if len(p.Impact) > 0 {
			p.Blockers = append(p.Blockers, "存在活动引用，先迁移再删除")
		}
	} else if event == "ProviderReplaceRequested" {
		if n := g.Index[to]; n == nil || n.Kind != schemelib.KindProvider || from == to {
			p.Blockers = append(p.Blockers, "目标必须是另一已登记 Provider")
		}
		if slices.Contains(p.Impact, to) {
			p.Blockers = append(p.Blockers, "目标仍依赖来源，替换会产生环")
		}
		if g.specs[to][schemelib.ProviderFieldEnabled] == false || g.specs[to][schemelib.ProviderFieldDeprecated] == true {
			p.Blockers = append(p.Blockers, "目标 Provider 已停用或废弃")
		}
		contract := stringsOf(g.specs[from][schemelib.ProviderFieldCapabilityRefs])
		if len(contract) == 0 {
			p.Warnings = append(p.Warnings, "尚未声明能力，必须验证读写协议与数据兼容性")
		}
		for _, cap := range contract {
			if !slices.Contains(stringsOf(g.specs[to][schemelib.ProviderFieldCapabilityRefs]), cap) || g.Index[cap] == nil {
				p.Blockers = append(p.Blockers, "目标缺少已注册能力 "+cap)
			}
		}
		for _, key := range g.Reverse[from] {
			for _, entry := range asList(g.specs[key][schemelib.SystemSchemeFieldDependencies]) {
				d := mapping(entry)
				if d["providerRef"] != from {
					continue
				}
				cap := text(d["capabilityRef"])
				if cap == "" {
					continue
				}
				if !slices.Contains(stringsOf(g.specs[to][schemelib.ProviderFieldCapabilityRefs]), cap) || g.Index[cap] == nil {
					p.Blockers = append(p.Blockers, "不满足 "+key+" 所需能力 "+cap)
					continue
				}
				for _, field := range []string{"version", "protocol"} {
					if v := text(d[field]); v != "" && v != text(g.specs[cap][field]) {
						p.Blockers = append(p.Blockers, key+" 不兼容 "+field)
					}
				}
				for _, op := range stringsOf(d["operations"]) {
					if !slices.Contains(stringsOf(g.specs[cap][schemelib.CapabilityFieldOperations]), op) {
						p.Blockers = append(p.Blockers, key+" 缺少操作 "+op)
					}
				}
			}
		}
	} else {
		p.Operation = "impact"
	}
	if len(g.Warnings) > 0 {
		p.Blockers = append(p.Blockers, "依赖图存在解析错误，请先核对")
	}
	g.policy(&p, policy)
	if p.Operation == "replace" && len(g.Reverse[from]) > 0 {
		for _, key := range g.Reverse[from] {
			for _, link := range g.Index[key].Links {
				if link.To == from {
					p.Changes = append(p.Changes, key+" · "+link.Field+" → "+to)
				}
			}
		}
		if len(p.Systems) > 0 && len(stringsOf(g.specs[from][schemelib.ProviderFieldCapabilityRefs])) > 0 {
			verified := true
			for _, sys := range p.Systems {
				if !slices.ContainsFunc(p.Stages, func(s Stage) bool { return s.System == sys && s.Kind == schemelib.StageKindVerification }) {
					verified = false
				}
			}
			if verified {
				p.BindingDigest = g.bindingDigest(p)
				p.Stages = append(p.Stages, Stage{System: "global", Kind: schemelib.StageKindRebind, State: schemelib.StageStateAwaitingApproval})
				for _, sys := range p.Systems {
					p.Stages = append(p.Stages, Stage{System: sys, Kind: schemelib.StageKindDocument, State: schemelib.StageStateSyncRequired})
				}
			}
		}
	}
	return p
}
func asList(v any) []any { x, _ := v.([]any); return x }
func (g *Graph) Plan(ctx context.Context, q Request, repos map[string]string) (Plan, error) {
	p := Plan{Operation: q.Operation, Target: q.System, Phase: schemelib.ChangePhasePlanned}
	if q.Content != "" && confidential.MatchString(q.Content) {
		return p, errors.New("声明含敏感字段，请改用凭据引用")
	}
	if q.State != "" && q.Operation != "state" {
		return p, errors.New("只有状态操作可指定目标状态")
	}
	if q.Force && q.Operation != "refresh" || q.Group != "" && q.Operation != "refresh" {
		return p, errors.New("只有按当前输入重新规划允许指定 force 或系统作用域")
	}
	if q.Operation == "sync" && q.System == "" {
		return p, errors.New("请选择系统或明确指定 *")
	}
	if q.Operation == "refresh" && q.System == "" && q.Group == "" {
		return p, errors.New("请选择系统、系统作用域或明确指定 *")
	}
	if q.Content != "" && q.Operation != "init" && q.Operation != "import" && q.Operation != "update" {
		return p, errors.New("此操作不接受声明正文")
	}
	sys, exists := g.bySystem[q.System]
	if q.Provider != "" {
		if q.Operation != "replace" && q.Operation != "delete" {
			return p, errors.New("仅替换和删除允许指定 Provider")
		}
		event := "ProviderReplaceRequested"
		if q.Operation == "delete" {
			event = "ProviderDeleteRequested"
		}
		p = g.ProviderChange(q.Provider, q.Replacement, event, q.Scheme)
	} else {
		if q.Operation != "sync" && q.Operation != "refresh" && (!slug.MatchString(q.System) || q.System == "builtin" || q.System == "global") {
			return p, errors.New("需要有效系统名")
		}
		if q.Operation != "sync" && q.Operation != "refresh" && !exists && q.Operation != "init" && q.Operation != "import" {
			return p, errors.New("未找到目标系统")
		}
		if exists && (sys.State == "delete" || sys.State == "predelete") && q.Operation != "state" && q.Operation != "delete" && q.Operation != "rename" {
			return p, errors.New("待删除或已删除的系统不可变更")
		}
		p.Systems = []string{q.System}
		switch q.Operation {
		case "sync":
			sp, err := g.PlanSync(q.System)
			if err != nil {
				return p, err
			}
			p.Sync = &sp
			p.Systems = nil
			for _, s := range sp.Systems {
				p.Systems = append(p.Systems, s.Name)
			}
			p.Event = "SystemDocumentsSynced"
			p.Blockers = append(p.Blockers, sp.Conflicts...)
			p.Warnings = append(p.Warnings, sp.Warnings...)
			if len(sp.Warnings) > 0 {
				p.Blockers = append(p.Blockers, "来源解析不完整")
			}
		case "rename":
			if err := g.planRename(&p, q.System, q.Replacement); err != nil {
				return p, err
			}
		case "refresh":
			if err := g.planRefresh(&p, q); err != nil {
				return p, err
			}
		case "state", "delete":
			if err := g.transition(&p, q, sys); err != nil {
				return p, err
			}
		case "init", "import", "update", "publish":
			if q.Operation == "init" && exists {
				p.Blockers = append(p.Blockers, "系统已存在，请使用 update")
			}
			p.Event = schemelib.EventTypeSystemChannel
			if q.Operation == "init" || q.Operation == "import" {
				p.Event = "SystemImported"
			}
			if q.Operation == "publish" {
				p.Event = "SystemPublished"
			}
			if q.Repository != "" || q.Operation == "publish" {
				if q.Content != "" {
					return p, errors.New("只能选择一种导入来源")
				}
				if q.Repository == "" {
					q.Repository = q.System
				}
				dir := repos[q.Repository]
				if dir == "" || q.Repository != q.System {
					return p, errors.New("请先以系统名绑定 --code-repo 仓库")
				}
				gp, err := g.PrepareGit(ctx, q.System, dir, q.Operation == "publish")
				if err != nil {
					return p, err
				}
				p.Git = gp
				if q.Operation != "publish" {
					p.objects = gp.objects
				}
			} else if q.Content != "" {
				var in struct {
					Kind     string
					Metadata struct{ Name, Scope string }
					Spec     Map
				}
				if yaml.Unmarshal([]byte(q.Content), &in) != nil || in.Spec == nil {
					return p, errors.New("请提供含 spec 的对象 YAML")
				}
				if in.Kind == "" {
					in.Kind = schemelib.KindServiceDesc
				}
				if in.Metadata.Name == "" {
					in.Metadata.Name = q.System
				}
				if in.Metadata.Scope != "" && in.Metadata.Scope != q.System {
					return p, errors.New("输入作用域不匹配")
				}
				p.objects = []*Object{Body(in.Kind, q.System, in.Metadata.Name, in.Spec, nil, 0)}
				if in.Kind != schemelib.KindServiceDesc && !exists && q.Operation != "update" {
					p.objects = append([]*Object{initial(q.System)}, p.objects...)
				}
			} else if q.Operation == "init" {
				p.objects = []*Object{initial(q.System)}
			} else {
				return p, errors.New("需要系统声明或已绑定的仓库")
			}
			// A new service has an addressable scheme from day one. Existing
			// declarations keep their own scheme and bindings on import or update.
			if !exists && q.Repository == "" && (q.Operation == "init" || q.Operation == "import") && len(p.objects) > 0 && p.objects[0].Kind == schemelib.KindServiceDesc {
				var env Map
				if yaml.Unmarshal(p.objects[0].Content, &env) != nil {
					return p, errors.New("无法读取系统声明")
				}
				spec := mapping(env[schemelib.EnvelopeFieldSpec])
				if text(spec[schemelib.ServiceDescFieldSchemeRef]) == "" {
					ref := schemelib.KindSystemScheme + "/" + q.System + "/default"
					var deps []schemelib.SystemSchemeSpecDependenciesItem
					provided := false
					for _, o := range p.objects {
						if o.Kind == schemelib.KindSystemScheme {
							ref = ID(o)
							provided = true
						}
						if o.Kind == schemelib.KindProvider {
							var obj Map
							_ = yaml.Unmarshal(o.Content, &obj)
							caps := stringsOf(mapping(obj[schemelib.EnvelopeFieldSpec])[schemelib.ProviderFieldCapabilityRefs])
							if len(caps) == 0 {
								deps = append(deps, schemelib.SystemSchemeSpecDependenciesItem{ProviderRef: ID(o), Level: "must"})
							}
							for _, cap := range caps {
								deps = append(deps, schemelib.SystemSchemeSpecDependenciesItem{ProviderRef: ID(o), CapabilityRef: cap, Level: "must"})
							}
						}
					}
					spec[schemelib.ServiceDescFieldSchemeRef] = ref
					p.objects[0] = Body(schemelib.KindServiceDesc, q.System, q.System, spec, nil, 0)
					if !provided {
						p.objects = append(p.objects, Body(schemelib.KindSystemScheme, q.System, "default", schemelib.SystemSchemeSpec{Dependencies: deps}, nil, 0))
					}
				}
			}
			for _, o := range p.objects {
				if !slices.Contains([]string{schemelib.KindServiceDesc, schemelib.KindServiceInstance, schemelib.KindSystemScheme, schemelib.KindChangeScheme, schemelib.KindCapability, schemelib.KindProvider, schemelib.KindDoc}, o.Kind) || o.Scope != q.System || !slug.MatchString(o.Name) || o.Kind == schemelib.KindServiceDesc && o.Name != q.System {
					return p, errors.New("不支持的对象类型或跨系统导入")
				}
				if confidential.Match(o.Content) {
					return p, errors.New("对象含敏感配置，请使用凭据引用")
				}
				old := g.objects[ID(o)]
				if o.Kind == schemelib.KindServiceDesc {
					var v Map
					if yaml.Unmarshal(o.Content, &v) != nil || mapping(v[schemelib.EnvelopeFieldSpec]) == nil {
						return p, errors.New("系统声明无效")
					}
					spec := mapping(v[schemelib.EnvelopeFieldSpec])
					if old == nil || g.specs[ID(o)][schemelib.ServiceDescFieldInitialState] == "design" {
						spec[schemelib.ServiceDescFieldInitialState] = "design"
					} else {
						delete(spec, schemelib.ServiceDescFieldInitialState)
					}
					if old != nil {
						var before Map
						if yaml.Unmarshal(old.Content, &before) != nil {
							return p, errors.New("原系统声明无效")
						}
						v[schemelib.EnvelopeFieldMetadata] = before[schemelib.EnvelopeFieldMetadata]
						if status, ok := before["status"]; ok {
							v["status"] = status
						}
					}
					o.Content, _ = yaml.Marshal(v)
				}
				if old != nil {
					o.ResourceVersion = old.ResourceVersion
					if q.Operation == "import" || q.Operation == "init" {
						if !Equivalent(old, o) {
							p.Blockers = append(p.Blockers, ID(o)+" 已存在不同版本，请使用 update")
						}
					}
				}
				verb := "创建 "
				if old != nil {
					verb = "更新 "
					if Equivalent(old, o) {
						verb = "无变化 "
					}
				}
				p.Changes = append(p.Changes, verb+ID(o))
				p.Impact = append(p.Impact, g.Impact(ID(o))...)
			}
			p.Impact = unique(p.Impact)
			p.Systems = unique(append(p.Systems, g.SystemsFor(p.Impact)...))
			if q.Operation == "update" && len(p.objects) == 1 && p.objects[0].Kind == schemelib.KindProvider {
				o := p.objects[0]
				p.Event = ProviderEvent(g.Object(ID(o)), o)
				p.Target = ID(o)
			}
			if q.Operation == "update" {
				if sys.Legacy || sys.Source != schemelib.KindServiceDesc {
					g.policy(&p, q.Scheme)
				}
			}
		default:
			return p, errors.New("不支持的系统操作")
		}
	}
	if len(p.Blockers) > 0 {
		p.Phase = schemelib.ChangePhaseBlocked
	}
	revisions := map[string]int64{}
	for _, sys := range p.Systems {
		for _, n := range g.Manifest(sys) {
			revisions[n.ID] = n.Revision
		}
	}
	for _, id := range append([]string{p.Target, p.Replacement, p.Scheme}, p.Impact...) {
		if n := g.Index[id]; n != nil {
			revisions[id] = n.Revision
		}
	}
	for _, step := range p.Stages {
		if n := g.Index[step.Workflow]; n != nil {
			revisions[n.ID] = n.Revision
		}
	}
	// A refresh replaces the plans it lists. Any change to one of them
	// invalidates the preview, including a stage that finished meanwhile.
	if q.Operation == "refresh" {
		for _, active := range g.activePlans(p.Systems) {
			revisions["plan:"+active.Receipt] = active.Revision
		}
	}
	if sys.Sequence > 0 {
		revisions["systemState"] = sys.Sequence
	}
	g.attachEnvironments(&p)
	q.Confirm = ""
	p.Digest = Hash([]any{q, p, revisions})
	return p, nil
}
func initial(name string) *Object {
	return Body(schemelib.KindServiceDesc, name, name, Map{"goalRef": name + "/docs/goal.md", "descRef": name + "/docs/desc.md", "instances": []any{}}, nil, 0)
}
func (p Plan) Objects() []*Object                       { return p.objects }
func (p Plan) RenameChanges() []repository.RenameChange { return p.rename }
func (g *Graph) Object(id string) *Object               { return g.objects[id] }
func Equivalent(a, b *Object) bool {
	if a.Kind == schemelib.KindDoc {
		return string(a.Content) == string(b.Content)
	}
	var x, y Map
	for o, m := range map[*Object]*Map{a: &x, b: &y} {
		if yaml.Unmarshal(o.Content, m) != nil {
			return false
		}
		delete(mapping((*m)[schemelib.EnvelopeFieldMetadata]), "resourceVersion")
	}
	return Hash(x) == Hash(y)
}
func Command(input string) (Request, bool, error) {
	line, content, _ := strings.Cut(strings.TrimSpace(input), "\n")
	q := Request{Content: strings.TrimSpace(content)}
	for _, prefix := range []string{"/task ", "Task: ", "提交任务 ", "创建任务 "} {
		if strings.HasPrefix(line, prefix) {
			q.Task = true
			line = strings.TrimSpace(strings.TrimPrefix(line, prefix))
			break
		}
	}
	a := strings.Fields(line)
	if len(a) < 1 || !slices.ContainsFunc(scheme.LifecycleRuleset().Operations, func(op scheme.SystemOperation) bool { return a[0] == "/"+op.Name }) {
		return q, false, nil
	}
	q.Operation = strings.TrimPrefix(a[0], "/")
	a = a[1:]
	if len(a) > 0 && a[0] == "system" {
		a = a[1:]
	}
	// A group refresh names no system: /refresh system --group=<组>
	if len(a) == 0 {
		return q, true, errors.New("用法 /" + q.Operation + " system <系统名|*> [--group=<系统作用域>] [--force] --plan。")
	}
	args := a
	if strings.HasPrefix(a[0], "Provider/") {
		q.Provider = a[0]
		args = a[1:]
	} else if !strings.HasPrefix(a[0], "--") {
		q.System = a[0]
		args = a[1:]
	}
	planOnly := false
	for _, arg := range args {
		switch {
		case arg == "--plan":
			planOnly = true
		case arg == "--task":
			q.Task = true
		case strings.HasPrefix(arg, "--confirm="):
			q.Confirm = strings.TrimPrefix(arg, "--confirm=")
		case strings.HasPrefix(arg, "--repo="):
			q.Repository = strings.TrimPrefix(arg, "--repo=")
		case strings.HasPrefix(arg, "--state="):
			q.State = strings.TrimPrefix(arg, "--state=")
		case strings.HasPrefix(arg, "--to=") && q.Operation == "rename":
			q.Replacement = strings.TrimPrefix(arg, "--to=")
		case strings.HasPrefix(arg, "--scheme="):
			q.Scheme = strings.TrimPrefix(arg, "--scheme=")
		case strings.HasPrefix(arg, "--group="):
			q.Group = strings.TrimPrefix(arg, "--group=")
		case arg == "--force":
			q.Force = true
		case strings.HasPrefix(arg, "Provider/") && q.Operation == "replace":
			q.Replacement = arg
		default:
			return q, true, fmt.Errorf("无法识别参数，请检查命令")
		}
	}
	if planOnly && q.Confirm != "" {
		return q, true, errors.New("预览与确认不能同时使用")
	}
	if q.Content != "" && strings.HasPrefix(q.Content, "{") {
		var raw Map
		if json.Unmarshal([]byte(q.Content), &raw) != nil {
			return q, true, errors.New("无效 JSON")
		}
	}
	return q, true, nil
}

func (g *Graph) System(name string) (System, bool) { sys, ok := g.bySystem[name]; return sys, ok }

// activePlans returns the current plan of each named system that has one.
func (g *Graph) activePlans(systems []string) []PlanEntry {
	var out []PlanEntry
	for _, name := range systems {
		sys, ok := g.bySystem[name]
		if !ok || sys.Receipt == "" {
			continue
		}
		if i := slices.IndexFunc(g.Plans, func(e PlanEntry) bool { return e.Receipt == sys.Receipt }); i >= 0 {
			out = append(out, g.Plans[i])
		}
	}
	return out
}
func ReadPlan(o *Object) (Plan, error) {
	var env struct {
		Spec   Map
		Status Map
	}
	var p Plan
	if yaml.Unmarshal(o.Content, &env) != nil || env.Spec == nil || env.Status == nil {
		return p, errors.New("损坏的变更记录")
	}
	for k, v := range env.Status {
		env.Spec[k] = v
	}
	schemeRef, ok := env.Spec[schemelib.ChangePlanFieldSchemeRef].(string)
	if !ok && env.Spec[schemelib.ChangePlanFieldSchemeRef] != nil {
		return p, errors.New("无效变更方案引用")
	}
	b, err := json.Marshal(env.Spec)
	if err != nil {
		return p, err
	}
	if err = json.Unmarshal(b, &p); err != nil || len(p.Digest) != 64 || o.Name != "change-"+p.Digest[:24] {
		return p, errors.New("无效变更标识")
	}
	p.Scheme = schemeRef
	p.Receipt = ID(o)
	return p, nil
}
