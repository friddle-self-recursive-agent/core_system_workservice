// Package sessionpolicy resolves versioned session imports shared by Chat and Workflow.
package sessionpolicy

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docalign"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workcontext"
	"github.com/friddle-self-recursive-agent/core_system_workservice/scheme_define"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

//go:embed defaults.yaml
var defaults []byte

type Reader interface {
	Get(context.Context, string, string, string) (*repository.Object, error)
}
type Stage struct {
	Action  string   `json:"action" yaml:"action"`
	Label   string   `json:"label" yaml:"label"`
	Outputs []string `json:"outputs" yaml:"outputs"`
}
type Memory schemelib.MemorySchemeSpec

// Full 完全体判定（显式 mode=full；其余形态一律按既有 basic 配额装配——不猜）。
func (m Memory) Full() bool { return m.Enabled && m.Mode == "full" }

func (m Memory) Uses(name string) bool { return m.Enabled && slices.Contains(m.Sources, name) }

type Rule schemelib.RuleSchemeSpec[docalign.Scheme]

func (r Rule) DocumentDiffsEnabled() bool {
	return r.IncludeDocumentDiffs == nil || *r.IncludeDocumentDiffs
}

type Plan schemelib.SessionPlan[workcontext.Template, Stage]
type Effective struct {
	Ref       string           `json:"ref"`
	Plan      Plan             `json:"plan"`
	MemoryRef string           `json:"memoryRef,omitempty"`
	Memory    Memory           `json:"memory"`
	Rules     Rule             `json:"rules"`
	Versions  map[string]int64 `json:"versions"`
}

const DefaultChat = schemelib.KindChatModeScheme + "/global/default"
const DefaultSession = schemelib.KindSessionScheme + "/global/default"
const DefaultWork = schemelib.KindAgentWorkScheme + "/global/default"
const GraphitiName = "graphiti"
const GraphitiMemory = schemelib.KindMemoryScheme + "/global/" + GraphitiName
const GraphitiSource = "Graphiti"

const DefaultMemory = schemelib.KindMemoryScheme + "/global/default"

func Kinds() []string { return schemelib.SessionKinds() }

func Register(s *scheme.Scheme) {
	for _, k := range scheme.MustBuiltinKinds([]byte(schemedef.Session)) {
		if _, err := s.Lookup(k.Name); err != nil {
			s.RegisterRuntimeKind(k)
		}
	}
}

func Split(ref string) (kind, scope, name string, err error) {
	kind, rest, ok := strings.Cut(ref, "/")
	i := strings.LastIndex(rest, "/")
	if !ok || i < 1 || i >= len(rest)-1 || strings.ContainsAny(ref, " \t\n?#\\") || strings.Contains(ref, "..") || strings.Contains(ref, "//") {
		err = fmt.Errorf("无效引用 %q", ref)
		return
	}
	return kind, rest[:i], rest[i+1:], nil
}

func DefaultSpec(kind string) map[string]any {
	var all map[string]map[string]any
	if err := yaml.Unmarshal(defaults, &all); err != nil {
		panic(err)
	}
	if kind == schemelib.KindMemoryMode {
		kind = schemelib.KindMemoryScheme
	}
	return all[kind]
}

// DefaultSpecFull 完全体记忆内置形态（MemoryScheme/global/full 对象缺席时的兜底——
// 新部署未建对象也能以 full 口径装配；对象一经创建即以对象为准）。
func DefaultSpecFull() map[string]any {
	var all map[string]map[string]any
	if err := yaml.Unmarshal(defaults, &all); err != nil {
		panic(err)
	}
	return all["MemorySchemeFull"]
}
func Read(ctx context.Context, src Reader, ref string, target any) (int64, error) {
	k, s, n, err := Split(ref)
	if err != nil {
		return 0, err
	}
	var obj *repository.Object
	if src != nil {
		obj, err = src.Get(ctx, k, s, n)
	} else {
		err = repository.ErrNotFound
	}
	if err == nil && obj != nil {
		return obj.ResourceVersion, repository.DecodeObjectSpec(obj.Content, target)
	}
	if (src == nil || errors.Is(err, repository.ErrNotFound) || errors.Is(err, repository.ErrNotRegistered)) && s == "global" {
		var spec map[string]any
		switch {
		case n == "default":
			spec = DefaultSpec(k)
		case (n == docalign.Name || n == WorkflowRunPolicy || n == SyncFlowPolicy) && k == schemelib.KindRuleScheme:
			spec = DefaultSpec(n)
		case ref == GraphitiMemory:
			spec = DefaultSpec("MemorySchemeGraphiti")
		case n == "full" && (k == schemelib.KindMemoryScheme || k == schemelib.KindMemoryMode):
			spec = DefaultSpecFull()
		}
		if spec != nil {
			b, _ := yaml.Marshal(spec)
			return 0, yaml.Unmarshal(b, target)
		}
	}
	return 0, fmt.Errorf("无法读取 %s", ref)
}
func CheckMemory(m Memory) error {
	if m.Type != "" && m.Type != "memory" {
		return fmt.Errorf("MemoryScheme type 只支持 memory，收到 %q", m.Type)
	}
	if m.MaxChars < 1 || m.MaxChars > 50000 || m.TTLMinutes < 1 || m.TTLMinutes > 525600 || m.HistoryTurns < 0 || m.HistoryTurns > 50 || m.MaxLessons < 0 || m.MaxLessons > 20 {
		return errors.New("记忆参数超出范围")
	}
	if slices.Contains(m.Sources, GraphitiSource) && (!slices.Contains(m.Sources, "CtxCache") ||
		m.Mode != "full" || m.MinRelevance < 0 || m.MinRelevance > 100 || m.MaxDocs < 1 || m.MaxDocs > 50) {
		return errors.New("Graphiti 需要 CtxCache、full 模式、1–50 条资料与 0–100 的相关性门槛")
	}
	for _, s := range m.Sources {
		if s != GraphitiSource && s != "history" && s != "CtxCache" && s != "session_writeback" {
			return fmt.Errorf("未知记忆源 %s", s)
		}
	}
	return nil
}

func validatePlan(k string, p Plan) error {
	if k == schemelib.KindSessionScheme {
		if p.Type != "" && p.Type != "session" || p.SessionSchemeRef != "" || len(p.Stages)+len(p.ProviderRefs)+len(p.Tools)+len(p.Modes)+len(p.RefTags)+len(p.TagRules) > 0 || p.Prompt != "" || p.DesignApply != "" || p.Template.Remote || p.Template.DirectoryEnabled() {
			return errors.New("SessionScheme 仅定义共用记忆、规则、文档与装配模板")
		}
		return nil
	}
	if p.MemoryModeRef != "" {
		return errors.New("memoryModeRef 属于 SessionScheme")
	}
	if k == schemelib.KindAgentWorkScheme {
		k = schemelib.KindWorkScheme
	}
	if k == schemelib.KindChatModeScheme {
		k = schemelib.KindChatScheme
	}
	if k != schemelib.KindWorkScheme && (len(p.ProviderRefs) > 0) {
		return errors.New("Provider 引用只适用于 WorkScheme")
	}
	for _, ref := range p.ProviderRefs {
		kind, _, _, err := Split(ref)
		if err != nil || kind != schemelib.KindProvider {
			return errors.New("工作资源需要 Provider 引用")
		}
	}
	acts := []string{"assemble", "draft", "reconcile"}
	if k == schemelib.KindWorkScheme {
		// agentwork=现行 type（人话标题「AgentWork规则」）；agent=旧值兼容存量对象。
		if p.Type != schemelib.AgentWorkSchemeSpecTypeAgentwork && p.Type != schemelib.AgentWorkSchemeSpecTypeAgent || strings.TrimSpace(p.Prompt) == "" {
			return errors.New("需要 agentwork 类型与工作指令")
		}
		acts = []string{"assemble", "execute", "record"}
	} else if k == schemelib.KindChatScheme {
		if p.Template.Remote || p.Template.DirectoryEnabled() {
			return errors.New("remote and sync require WorkScheme")
		}
		if p.DesignApply != "confirm" && p.DesignApply != "direct" {
			return errors.New("designApply 只支持 confirm 或 direct")
		}
		if len(p.Modes) == 0 {
			return errors.New("需要至少一种对话模式")
		}
		for _, m := range p.Modes {
			if !slices.Contains([]string{"chat", "chat-edit", "chat-install-system", "chat-system-control",
				"talk", "direct", "doc-edit", "task", "debug", "install"}, m) {
				return fmt.Errorf("未知模式 %q", m)
			}
		}
	} else {
		return errors.New("需要 ChatScheme 或 WorkScheme")
	}
	if k == schemelib.KindChatScheme && ((p.Type != "" && p.Type != "chat") || p.Prompt != "" || len(p.Tools)+len(p.RefTags)+len(p.TagRules) > 0) {
		return errors.New("对话资料与工具请在 ChatMode 中声明")
	}
	if k == schemelib.KindWorkScheme && (p.DesignApply != "" || len(p.Modes) > 0) {
		return errors.New("对话策略只适用于 ChatScheme")
	}
	if len(p.Stages) != 3 {
		return errors.New("需要 s1、s2、s3 三段")
	}
	for i, act := range acts {
		st := p.Stages[fmt.Sprintf("s%d", i+1)]
		if st.Action != act || strings.TrimSpace(st.Label) == "" || len(st.Outputs) == 0 {
			return fmt.Errorf("s%d 需要 %s、名称和产物", i+1, act)
		}
	}
	return nil
}
func Resolve(ctx context.Context, src Reader, scope, ref string, extra []string) (Effective, error) {
	var e Effective
	if scope == "" {
		scope = "global"
	}
	if ref == "" {
		var err error
		ref, err = chatDefault(ctx, src, scope)
		if err != nil {
			return e, err
		}
	}
	k, s, _, err := Split(ref)
	if err != nil || s != "global" && s != scope {
		return e, fmt.Errorf("方案不适用于 %s", scope)
	}
	rv, err := Read(ctx, src, ref, &e.Plan)
	if err != nil {
		return e, err
	}
	if e.Plan.Enabled != nil && !*e.Plan.Enabled {
		return e, fmt.Errorf("方案 %s 已停用", ref)
	}
	if err = validatePlan(k, e.Plan); err != nil {
		return e, err
	}
	e.Ref = ref
	e.Versions = map[string]int64{ref: rv}
	err = e.compose(ctx, src, scope, k, extra)
	return e, err
}
func Imports(ctx context.Context, src Reader, scope string, refs []string) (Effective, error) {
	e := Effective{Versions: map[string]int64{}}
	err := e.resolveImports(ctx, src, scope, refs)
	return e, err
}
func (e *Effective) resolveImports(ctx context.Context, src Reader, scope string, refs []string) error {
	for _, ref := range refs {
		if _, seen := e.Versions[ref]; seen && ref != e.Ref {
			continue
		}
		k, s, _, err := Split(ref)
		if err != nil || s != "global" && s != scope {
			return fmt.Errorf("不可导入 %q", ref)
		}
		var rv int64
		switch k {
		case schemelib.KindMemoryScheme, schemelib.KindMemoryMode:
			if e.MemoryRef != "" {
				return errors.New("多个记忆方案冲突，请指定唯一的 MemoryScheme")
			}
			e.MemoryRef = ref
			rv, err = Read(ctx, src, ref, &e.Memory)
			if err == nil {
				err = CheckMemory(e.Memory)
			}
		case schemelib.KindRuleScheme:
			var r Rule
			rv, err = Read(ctx, src, ref, &r)
			if err == nil && r.Enabled != nil && !*r.Enabled {
				return fmt.Errorf("规则方案 %s 已停用", ref)
			}
			if err == nil {
				err = checkDiffRefs(s, r)
			}
			if r.IncludeDocumentDiffs != nil && e.Rules.DocumentDiffsEnabled() {
				e.Rules.IncludeDocumentDiffs = r.IncludeDocumentDiffs
			}
			e.Rules.DocumentDiffRefs = Union(e.Rules.DocumentDiffRefs, r.DocumentDiffRefs)
			e.Rules.RefRules = append(e.Rules.RefRules, r.RefRules...)
			e.Rules.RequiredInputs = append(e.Rules.RequiredInputs, r.RequiredInputs...)
			e.Rules.RequiredOutputs = append(e.Rules.RequiredOutputs, r.RequiredOutputs...)
			e.Rules.DeniedTools = append(e.Rules.DeniedTools, r.DeniedTools...)
		default:
			return fmt.Errorf("不支持的导入 %q", ref)
		}
		if err != nil {
			return err
		}
		e.Versions[ref] = rv
	}
	for _, tool := range e.Plan.Tools {
		if slices.Contains(e.Rules.DeniedTools, tool) {
			return fmt.Errorf("规则禁止工具 %s", tool)
		}
	}
	return nil
}

func Validator(src Reader, kind string) func([]byte) error {
	return func(raw []byte) error {
		var doc struct {
			Metadata struct{ Scope, Name string }
			Spec     yaml.Node
		}
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			return err
		}
		var dst any
		switch kind {
		case schemelib.KindMemoryScheme, schemelib.KindMemoryMode:
			dst = &Memory{}
		case schemelib.KindRuleScheme:
			dst = &Rule{}
		case schemelib.KindTaskTemplate:
			dst = &schemelib.TaskTemplateSpec{}
		default:
			dst = &Plan{}
		}
		b, err := yaml.Marshal(&doc.Spec)
		if err != nil {
			return err
		}
		dec := yaml.NewDecoder(strings.NewReader(string(b)))
		dec.KnownFields(true)
		if err = dec.Decode(dst); err != nil {
			return err
		}
		switch v := dst.(type) {
		case *schemelib.TaskTemplateSpec:
			return ValidateTaskContract(v)
		case *Memory:
			return CheckMemory(*v)
		case *Rule:
			if v.Type != "" && v.Type != "rule" {
				return fmt.Errorf("RuleScheme type 只支持 rule，收到 %q", v.Type)
			}
			for _, ref := range v.RefRules {
				if !strings.HasPrefix(ref, "DesignDoc/") && !strings.HasPrefix(ref, "Rule/") {
					return fmt.Errorf("不支持的规则文档引用 %q", ref)
				}
			}
			if err := checkDiffRefs(doc.Metadata.Scope, *v); err != nil {
				return err
			}
			if err := checkWorkflowBindings(doc.Metadata.Scope, doc.Metadata.Name, *v); err != nil {
				return err
			}
			if doc.Metadata.Name == WorkflowRunPolicy || v.OneShotRef != "" {
				if v.DocValidate != nil || doc.Metadata.Name == docalign.Name {
					return errors.New("文档规则和一次性任务路由应分别保存")
				}
				var systems lifecycle.WorkflowSystems
				if doc.Metadata.Scope != "global" {
					reader, ok := src.(lifecycle.Reader)
					if !ok {
						return errors.New("无法核对工作流规则的系统作用域")
					}
					if err := lifecycle.CheckWorkflowOwner(context.Background(), reader, raw); err != nil {
						return err
					}
					var err error
					systems, err = lifecycle.LoadWorkflowSystems(context.Background(), reader)
					if err != nil {
						return err
					}
				}
				return checkOneShotRef(systems, doc.Metadata.Scope, v.OneShotRef)
			}
			if v.DocValidate != nil {
				// Named copies are independent templates. Only the canonical project slot resolves inheritance.
				if v.DocValidate.Inherit && doc.Metadata.Name != docalign.Name {
					return fmt.Errorf("仅 %s 支持继承", docalign.Name)
				}
				return v.DocValidate.Validate(doc.Metadata.Scope)
			}
			if doc.Metadata.Name == docalign.Name {
				return errors.New("缺少 docValidate 文档规则")
			}
			if v.IncludeDocumentDiffs == nil && v.SyncFlow == nil && len(v.DocumentDiffRefs)+len(v.RefRules)+len(v.DeniedTools)+len(v.RequiredInputs)+len(v.RequiredOutputs) == 0 {
				return errors.New("规则不能为空")
			}
		case *Plan:
			if err = validatePlan(kind, *v); err != nil {
				return err
			}
			e := Effective{Plan: *v, Versions: map[string]int64{}}
			if err := e.compose(context.Background(), src, doc.Metadata.Scope, kind, nil); err != nil {
				return err
			}
			if kind == schemelib.KindChatScheme && len(e.Rules.RequiredInputs)+len(e.Rules.RequiredOutputs) > 0 {
				return fmt.Errorf("对话无法满足 Worker 输入输出规则")
			}
		}
		return nil
	}
}

func checkDiffRefs(scope string, r Rule) error {
	for _, ref := range r.DocumentDiffRefs {
		k, owner, _, err := Split(ref)
		if err != nil || k != "DesignDoc" && (k != schemelib.KindDoc || owner != "global" && owner != scope) {
			return fmt.Errorf("无效的文档差异引用 %q", ref)
		}
	}
	return nil
}
