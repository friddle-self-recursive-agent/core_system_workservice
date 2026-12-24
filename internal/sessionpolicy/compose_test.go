package sessionpolicy

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"gopkg.in/yaml.v3"
)

type policyObjects map[string]map[string]any

func (f policyObjects) Get(_ context.Context, kind, scope, name string) (*repository.Object, error) {
	spec, ok := f[kind+"/"+scope+"/"+name]
	if !ok {
		return nil, repository.ErrNotFound
	}
	raw, err := yaml.Marshal(map[string]any{"metadata": map[string]string{"scope": scope, "name": name}, "kind": kind, "spec": spec})
	return &repository.Object{Content: raw, ResourceVersion: 4}, err
}

func TestSessionComposition(t *testing.T) {
	const shared = "SessionScheme/team/shared"
	const memory = "MemoryMode/team/short"
	const doc = "DesignDoc/sample/common.md"
	const rule = "Rule/team/review"
	f := policyObjects{shared: {"memoryModeRef": memory, "imports": []string{"RuleScheme/team/base"}, "refDocs": []string{doc}},
		memory: DefaultSpec("MemoryMode"), "RuleScheme/team/base": {"refRules": []string{rule}, "deniedTools": []string{"publish"}}}
	for _, kind := range []string{"ChatModeScheme", "AgentWorkScheme"} {
		ref := kind + "/team/test"
		p := DefaultSpec(kind)
		p["sessionSchemeRef"] = shared
		p["imports"] = []string{"RuleScheme/team/base", "RuleScheme/global/default"}
		p["refDocs"] = []string{doc, "Doc/team/work", rule}
		f[ref] = p
		e, err := Resolve(t.Context(), f, "team", ref, nil)
		if err != nil || e.MemoryRef != memory || len(e.Versions) != 5 || e.Versions[shared] != 4 || !slices.Equal(e.Plan.RefDocs, []string{doc, "Doc/team/work"}) || len(e.Plan.RefRules) != 2 || len(e.Rules.DeniedTools) != 1 {
			t.Fatalf("%s: %+v %v", ref, e, err)
		}
		for _, extra := range []string{DefaultSession, DefaultMemory} {
			if _, err = Resolve(t.Context(), f, "team", ref, []string{extra}); err == nil {
				t.Fatal("accepted conflicting import", extra)
			}
		}
	}
	for _, bad := range []string{"SessionScheme/foreign/other", shared} {
		f[shared]["sessionSchemeRef"] = bad
		if _, err := Resolve(t.Context(), f, "team", "AgentWorkScheme/team/test", nil); err == nil {
			t.Fatal("nested scheme")
		}
	}
	delete(f[shared], "sessionSchemeRef")
	f[shared]["enabled"] = false
	if _, err := Resolve(t.Context(), f, "team", "ChatModeScheme/team/test", nil); err == nil {
		t.Fatal("disabled session")
	}
}

func TestOldChatSelectionAndCanonicalOutputs(t *testing.T) {
	f := policyObjects{DefaultChat: DefaultSpec("ChatModeScheme"), "ChatScheme/global/default": DefaultSpec("ChatScheme")}
	e, err := Resolve(t.Context(), f, "global", "", nil)
	if err != nil || e.Ref != DefaultChat {
		t.Fatal(e.Ref, err)
	}
	f["ChatScheme/global/default"]["modes"] = []string{"talk"}
	e, err = Resolve(t.Context(), f, "global", "", nil)
	if err != nil || e.Ref != "ChatScheme/global/default" || !slices.Equal(e.Plan.Modes, []string{"talk"}) {
		t.Fatal(e.Ref, err)
	}
	for _, stage := range []string{"s1", "s3"} {
		p := DefaultSpec("AgentWorkScheme")
		p["stages"].(map[string]any)[stage].(map[string]any)["outputs"] = []string{"wrong"}
		f[DefaultWork] = p
		if _, err = Resolve(t.Context(), f, "global", DefaultWork, nil); err == nil || !strings.Contains(err.Error(), stage) {
			t.Fatal(stage, err)
		}
	}
}
