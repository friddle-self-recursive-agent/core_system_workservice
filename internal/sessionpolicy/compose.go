package sessionpolicy

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

func IsChat(ref string) bool {
	return strings.HasPrefix(ref, schemelib.KindChatModeScheme+"/") || strings.HasPrefix(ref, schemelib.KindChatScheme+"/")
}
func IsWork(ref string) bool {
	return strings.HasPrefix(ref, schemelib.KindAgentWorkScheme+"/") || strings.HasPrefix(ref, schemelib.KindWorkScheme+"/")
}

// Existing scoped choices take precedence over the global builtin. Never
// replace an unavailable or disabled policy with a more permissive default.
func chatDefault(ctx context.Context, src Reader, scope string) (string, error) {
	if src != nil {
		for _, owner := range []string{scope, "global"} {
			var builtin string
			for _, kind := range []string{schemelib.KindChatModeScheme, schemelib.KindChatScheme} {
				obj, err := src.Get(ctx, kind, owner, "default")
				if err == nil && obj != nil {
					ref := kind + "/" + owner + "/default"
					if owner == "global" {
						// A freshly seeded default must not shadow a customized legacy default.
						var spec map[string]any
						if repository.DecodeObjectSpec(obj.Content, &spec) == nil && reflect.DeepEqual(spec, DefaultSpec(kind)) {
							if builtin == "" {
								builtin = ref
							}
							continue
						}
					}
					return ref, nil
				}
				if err != nil && !errors.Is(err, repository.ErrNotFound) && !errors.Is(err, repository.ErrScope) && !errors.Is(err, repository.ErrNotRegistered) {
					return "", err
				}
			}
			if builtin != "" {
				return builtin, nil
			}
			if owner == "global" {
				break
			}
		}
	}
	return DefaultChat, nil
}

func Union(groups ...[]string) []string {
	seen := map[string]bool{}
	var out []string
	for _, group := range groups {
		for _, v := range group {
			if !seen[v] {
				seen[v] = true
				out = append(out, v)
			}
		}
	}
	return out
}

func checkRefs(scope string, p Plan) error {
	for _, ref := range append(slices.Clone(p.RefDocs), p.RefRules...) {
		k, s, _, err := Split(ref)
		if err != nil || k != "DesignDoc" && ((k != "Rule" && k != schemelib.KindDoc) || (s != "global" && s != scope)) {
			return fmt.Errorf("不可读取方案资料 %s", ref)
		}
		if k == schemelib.KindDoc && slices.Contains(p.RefRules, ref) {
			return fmt.Errorf("规则引用需要 Rule 或 DesignDoc: %s", ref)
		}
	}
	return nil
}

// Compose shared policy first, then the consumer and finally workflow/node
// imports. All paths use the same dependency set for preview and dispatch.
func (e *Effective) compose(ctx context.Context, src Reader, scope, kind string, extra []string) error {
	if scope == "" {
		scope = "global"
	}
	p := &e.Plan
	var shared Plan
	sessions := []string{}
	if p.SessionSchemeRef != "" {
		sessions = append(sessions, p.SessionSchemeRef)
	}
	var imports []string
	for _, ref := range Union(p.Imports, extra) {
		if strings.HasPrefix(ref, schemelib.KindSessionScheme+"/") {
			sessions = Union(sessions, []string{ref})
		} else {
			imports = append(imports, ref)
		}
	}
	if len(sessions) > 1 || kind == schemelib.KindSessionScheme && len(sessions) > 0 {
		return errors.New("只能引用一个 SessionScheme，且不能嵌套")
	}
	if kind == schemelib.KindSessionScheme {
		shared = *p
	} else {
		if len(sessions) == 0 && (kind == schemelib.KindAgentWorkScheme || kind == schemelib.KindChatModeScheme) {
			sessions = []string{DefaultSession}
		}
		if len(sessions) > 0 {
			ref := sessions[0]
			k, owner, _, err := Split(ref)
			if err != nil || k != schemelib.KindSessionScheme || (owner != scope && owner != "global") {
				return fmt.Errorf("不可引用会话方案 %q", ref)
			}
			rv, err := Read(ctx, src, ref, &shared)
			if err != nil {
				return err
			}
			if shared.Enabled != nil && !*shared.Enabled {
				return fmt.Errorf("已停用 %s", ref)
			}
			if err = validatePlan(k, shared); err != nil {
				return err
			}
			if err = checkRefs(owner, shared); err != nil {
				return err
			}
			if err = e.resolveImports(ctx, src, owner, shared.Imports); err != nil {
				return err
			}
			e.Versions[ref] = rv
			p.SessionSchemeRef = ref
			p.RefDocs = Union(shared.RefDocs, p.RefDocs)
			p.RefRules = Union(shared.RefRules, p.RefRules)
			p.Template.Parts = append(slices.Clone(shared.Template.Parts), p.Template.Parts...)
			if shared.Template.Budget > 0 && (p.Template.Budget == 0 || p.Template.Budget > shared.Template.Budget) {
				p.Template.Budget = shared.Template.Budget
			}
		}
	}
	if ref := shared.MemoryModeRef; ref != "" {
		k, _, _, err := Split(ref)
		if err != nil || k != schemelib.KindMemoryScheme && k != schemelib.KindMemoryMode {
			return fmt.Errorf("memoryModeRef 需要记忆引用")
		}
		owner := scope
		if p.SessionSchemeRef != "" {
			_, owner, _, _ = Split(p.SessionSchemeRef)
		}
		if err = e.resolveImports(ctx, src, owner, []string{ref}); err != nil {
			return err
		}
	}
	if err := e.resolveImports(ctx, src, scope, imports); err != nil {
		return err
	}
	e.Rules.RefRules = Union(e.Rules.RefRules)
	e.Rules.RequiredInputs = Union(e.Rules.RequiredInputs)
	e.Rules.RequiredOutputs = Union(e.Rules.RequiredOutputs)
	e.Rules.DeniedTools = Union(e.Rules.DeniedTools)
	p.RefRules = Union(p.RefRules, e.Rules.RefRules)
	p.RefDocs = slices.DeleteFunc(Union(p.RefDocs), func(ref string) bool { return slices.Contains(p.RefRules, ref) })
	if err := checkRefs(scope, *p); err != nil {
		return err
	}
	if (kind == schemelib.KindChatModeScheme || kind == schemelib.KindChatScheme) && len(e.Rules.RequiredInputs)+len(e.Rules.RequiredOutputs) > 0 {
		return errors.New("对话无法满足 Worker 输入输出规则")
	}
	if kind == schemelib.KindChatModeScheme || kind == schemelib.KindAgentWorkScheme {
		for _, id := range []string{"s1", "s3"} {
			stage := p.Stages[id]
			if id == "s1" && !slices.Equal(stage.Outputs, []string{"ContextPack"}) || id == "s3" && !slices.Contains(stage.Outputs, "SessionWriteback") {
				return fmt.Errorf("无效阶段产物 %s", id)
			}
		}
		if kind == schemelib.KindAgentWorkScheme {
			keys := p.Stages["s2"].Outputs
			if len(keys) != len(Union(keys)) {
				return errors.New("重复的工作产物")
			}
			for _, k := range keys {
				if strings.TrimSpace(k) == "" || strings.TrimSpace(k) != k || len(k) > 128 {
					return errors.New("无效产物名")
				}
			}
			for _, k := range e.Rules.RequiredOutputs {
				if !slices.Contains(keys, k) {
					return fmt.Errorf("缺少产物声明 %s", k)
				}
			}
		}
	}
	return p.Template.Validate(p.RefDocs, p.RefRules)
}
