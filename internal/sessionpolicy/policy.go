// Package sessionpolicy resolves versioned session imports shared by Chat and Workflow.
package sessionpolicy

import (
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workcontext"

	"context"
	_ "embed"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docalign"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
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
type Memory struct {
	Type         string   `json:"type,omitempty" yaml:"type,omitempty"`
	Enabled      bool     `json:"enabled" yaml:"enabled"`
	Sources      []string `json:"sources" yaml:"sources"`
	HistoryTurns int      `json:"historyTurns" yaml:"historyTurns"`
	MaxChars     int      `json:"maxChars" yaml:"maxChars"`
	TTLMinutes   int      `json:"ttlMinutes" yaml:"ttlMinutes"`
	MaxLessons   int      `json:"maxLessons" yaml:"maxLessons"`
	Writeback    bool     `json:"writeback" yaml:"writeback"`
	// ── 完全体（full）扩展字段（2026-12-17 用户令「基础方案 + 完全体方案并存」）：
	// 空 Mode 或 "basic"=既有配额装配（零翻转）；"full"=相关性排序装配——
	// CtxCache 段按 Relevance Score(0–100) 排序取 TopK、过装配门槛，并随包装配
	// docType 概念锚与规则文档锚（concepts/context.md RankScore 口径的召回侧落地）。
	Mode           string `json:"mode,omitempty" yaml:"mode,omitempty"`
	MaxDocs        int    `json:"maxDocs,omitempty" yaml:"maxDocs,omitempty"`               // full：CtxCache TopK（缺省 8；1–50）
	MinRelevance   int    `json:"minRelevance,omitempty" yaml:"minRelevance,omitempty"`     // full：装配门槛 0–100（缺省 0=不过滤）
	InjectRules    bool   `json:"injectRules,omitempty" yaml:"injectRules,omitempty"`       // full：规则文档锚随包
	InjectConcepts bool   `json:"injectConcepts,omitempty" yaml:"injectConcepts,omitempty"` // full：docType 概念锚随包
	LessonsInChat  bool   `json:"lessonsInChat,omitempty" yaml:"lessonsInChat,omitempty"`   // chat 会话声明消费经验回读（分区面仍按 scope/work/repo——chat 无分区=诚实缺席）
}

// Full 完全体判定（显式 mode=full；其余形态一律按既有 basic 配额装配——不猜）。
func (m Memory) Full() bool { return m.Enabled && m.Mode == "full" }

func (m Memory) Uses(name string) bool { return m.Enabled && slices.Contains(m.Sources, name) }

type Rule struct {
	DocValidate          *docalign.Scheme `json:"docValidate,omitempty" yaml:"docValidate,omitempty"`
	DocumentDiffRefs     []string         `json:"documentDiffRefs,omitempty" yaml:"documentDiffRefs,omitempty"`
	IncludeDocumentDiffs *bool            `json:"includeDocumentDiffs,omitempty" yaml:"includeDocumentDiffs,omitempty"`
	Enabled              *bool            `json:"enabled,omitempty" yaml:"enabled,omitempty"`
	Type                 string           `json:"type,omitempty" yaml:"type,omitempty"`
	RefRules             []string         `json:"refRules,omitempty" yaml:"refRules"`
	RequiredInputs       []string         `json:"requiredInputs,omitempty" yaml:"requiredInputs"`
	RequiredOutputs      []string         `json:"requiredOutputs,omitempty" yaml:"requiredOutputs"`
	DeniedTools          []string         `json:"deniedTools,omitempty" yaml:"deniedTools"`
}

func (r Rule) DocumentDiffsEnabled() bool {
	return r.IncludeDocumentDiffs == nil || *r.IncludeDocumentDiffs
}

type Plan struct {
	SessionSchemeRef string               `json:"sessionSchemeRef,omitempty" yaml:"sessionSchemeRef"`
	MemoryModeRef    string               `json:"memoryModeRef,omitempty" yaml:"memoryModeRef"`
	Template         workcontext.Template `json:"contextTemplate,omitempty" yaml:"contextTemplate"`
	ProviderRefs     []string             `json:"providerRefs,omitempty" yaml:"providerRefs"`
	Enabled          *bool                `json:"enabled,omitempty" yaml:"enabled,omitempty"`
	Type             string               `json:"type,omitempty" yaml:"type"`
	Imports          []string             `json:"imports" yaml:"imports"`
	Modes            []string             `json:"modes,omitempty" yaml:"modes"`
	DesignApply      string               `json:"designApply,omitempty" yaml:"designApply"`
	Stages           map[string]Stage     `json:"stages" yaml:"stages"`
	Prompt           string               `json:"prompt,omitempty" yaml:"prompt"`
	Tools            []string             `json:"tools,omitempty" yaml:"tools"`
	RefDocs          []string             `json:"refDocs,omitempty" yaml:"refDocs"`
	RefRules         []string             `json:"refRules,omitempty" yaml:"refRules"`
	RefTags          []string             `json:"refTags,omitempty" yaml:"refTags"`
	TagRules         []string             `json:"tagRules,omitempty" yaml:"tagRules"`
}
type Effective struct {
	Ref       string           `json:"ref"`
	Plan      Plan             `json:"plan"`
	MemoryRef string           `json:"memoryRef,omitempty"`
	Memory    Memory           `json:"memory"`
	Rules     Rule             `json:"rules"`
	Versions  map[string]int64 `json:"versions"`
}

const DefaultChat = "ChatModeScheme/global/default"
const DefaultSession = "SessionScheme/global/default"
const DefaultWork = "AgentWorkScheme/global/default"
const DefaultMemory = "MemoryScheme/global/default"

func Register(s *scheme.Scheme) {
	kinds := map[string]map[string]any{
		"MemoryScheme": {"type": "?memory", "enabled": "!bool", "sources": "[]string", "maxChars": "!int", "ttlMinutes": "!int", "maxLessons": "!int", "historyTurns": "!int", "writeback": "!bool", "mode": "?string", "maxDocs": "?int", "minRelevance": "?int", "injectRules": "?bool", "injectConcepts": "?bool", "lessonsInChat": "?bool"},
		"RuleScheme":   {"type": "?rule", "docValidate": "?object", "includeDocumentDiffs": "?bool", "documentDiffRefs": "?[]ref", "requiredInputs": "?[]string", "requiredOutputs": "?[]string", "deniedTools": "?[]string", "refRules": "?[]ref"},
		"ChatScheme":   {"type": "?chat", "imports": "?[]ref", "modes": "[]string", "designApply": "!confirm|direct", "stages": "!object"},
		"WorkScheme":   {"contextTemplate": "?object", "type": "!agentwork|agent", "imports": "?[]ref", "providerRefs": "?[]ref", "refDocs": "?[]ref", "refRules": "?[]ref", "refTags": "?[]string", "tagRules": "?[]string", "prompt": "!string", "tools": "?[]string", "stages": "!object"},
	}
	kinds["MemoryMode"] = kinds["MemoryScheme"]
	kinds["ChatModeScheme"] = kinds["ChatScheme"]
	kinds["AgentWorkScheme"] = kinds["WorkScheme"]
	kinds["SessionScheme"] = map[string]any{"type": "?session", "imports": "?[]ref", "memoryModeRef": "?ref"}
	for _, name := range []string{"ChatScheme", "WorkScheme", "SessionScheme"} {
		kinds[name]["refDocs"] = "?[]ref"
		kinds[name]["refRules"] = "?[]ref"
		kinds[name]["contextTemplate"] = "?object"
		if name != "SessionScheme" {
			kinds[name]["sessionSchemeRef"] = "?ref"
		}
	}
	for kind, fields := range kinds {
		if kind != "MemoryScheme" && kind != "MemoryMode" {
			fields["enabled"] = "?bool"
		}
		if _, err := s.Lookup(kind); err != nil {
			dir := strings.ToLower(kind) + "s/<name>.yaml"
			s.RegisterRuntimeKind(scheme.Kind{Name: kind, Builtin: true, Storage: "global/" + dir + " | systems/<s>/" + dir + " | systems/<s>/instances/<i>/" + dir, Spec: fields, DesignRef: "concepts/" + strings.ToLower(kind) + ".md"})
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
	if kind == "MemoryMode" {
		kind = "MemoryScheme"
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
		case n == docalign.Name && k == "RuleScheme":
			spec = DefaultSpec(docalign.Name)
		case n == "full" && (k == "MemoryScheme" || k == "MemoryMode"):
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
	for _, s := range m.Sources {
		if s != "history" && s != "CtxCache" && s != "session_writeback" {
			return fmt.Errorf("未知记忆源 %s", s)
		}
	}
	return nil
}

func validatePlan(k string, p Plan) error {
	if k == "SessionScheme" {
		if p.Type != "" && p.Type != "session" || p.SessionSchemeRef != "" || len(p.Stages)+len(p.ProviderRefs)+len(p.Tools)+len(p.Modes)+len(p.RefTags)+len(p.TagRules) > 0 || p.Prompt != "" || p.DesignApply != "" || p.Template.Remote {
			return errors.New("SessionScheme 仅定义共用记忆、规则、文档与装配模板")
		}
		return nil
	}
	if p.MemoryModeRef != "" {
		return errors.New("memoryModeRef 属于 SessionScheme")
	}
	if k == "AgentWorkScheme" {
		k = "WorkScheme"
	}
	if k == "ChatModeScheme" {
		k = "ChatScheme"
	}
	if k != "WorkScheme" && (len(p.ProviderRefs) > 0) {
		return errors.New("Provider 引用只适用于 WorkScheme")
	}
	for _, ref := range p.ProviderRefs {
		kind, _, _, err := Split(ref)
		if err != nil || kind != "Provider" {
			return errors.New("工作资源需要 Provider 引用")
		}
	}
	acts := []string{"assemble", "draft", "reconcile"}
	if k == "WorkScheme" {
		// agentwork=现行 type（人话标题「AgentWork规则」）；agent=旧值兼容存量对象。
		if p.Type != "agentwork" && p.Type != "agent" || strings.TrimSpace(p.Prompt) == "" {
			return errors.New("需要 agentwork 类型与工作指令")
		}
		acts = []string{"assemble", "execute", "record"}
	} else if k == "ChatScheme" {
		if p.Template.Remote {
			return errors.New("remote requires AgentWorkScheme")
		}
		if p.DesignApply != "confirm" && p.DesignApply != "direct" {
			return errors.New("designApply 只支持 confirm 或 direct")
		}
		if len(p.Modes) == 0 {
			return errors.New("需要至少一种对话模式")
		}
		for _, m := range p.Modes {
			// debug=记忆/上下文装配调试模式（2026-12-17 用户令「chat-debug-mode scheme」）——
			// 专用于 ChatScheme/global/debug 观测方案，不进日常判别枚举。
			if !slices.Contains([]string{"talk", "direct", "doc-edit", "task", "debug", "install"}, m) {
				return fmt.Errorf("未知模式 %q", m)
			}
		}
	} else {
		return errors.New("需要 ChatScheme 或 WorkScheme")
	}
	if k == "ChatScheme" && ((p.Type != "" && p.Type != "chat") || p.Prompt != "" || len(p.Tools)+len(p.RefTags)+len(p.TagRules) > 0) {
		return errors.New("对话资料与工具请在 ChatMode 中声明")
	}
	if k == "WorkScheme" && (p.DesignApply != "" || len(p.Modes) > 0) {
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
		case "MemoryScheme", "MemoryMode":
			if e.MemoryRef != "" {
				return errors.New("多个记忆方案冲突，请指定唯一的 MemoryScheme")
			}
			e.MemoryRef = ref
			rv, err = Read(ctx, src, ref, &e.Memory)
			if err == nil {
				err = CheckMemory(e.Memory)
			}
		case "RuleScheme":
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
		case "MemoryScheme", "MemoryMode":
			dst = &Memory{}
		case "RuleScheme":
			dst = &Rule{}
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
			if v.IncludeDocumentDiffs == nil && len(v.DocumentDiffRefs)+len(v.RefRules)+len(v.DeniedTools)+len(v.RequiredInputs)+len(v.RequiredOutputs) == 0 {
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
			if kind == "ChatScheme" && len(e.Rules.RequiredInputs)+len(e.Rules.RequiredOutputs) > 0 {
				return fmt.Errorf("对话无法满足 Worker 输入输出规则")
			}
		}
		return nil
	}
}

func checkDiffRefs(scope string, r Rule) error {
	for _, ref := range r.DocumentDiffRefs {
		k, owner, _, err := Split(ref)
		if err != nil || k != "DesignDoc" && (k != "Doc" || owner != "global" && owner != scope) {
			return fmt.Errorf("无效的文档差异引用 %q", ref)
		}
	}
	return nil
}
