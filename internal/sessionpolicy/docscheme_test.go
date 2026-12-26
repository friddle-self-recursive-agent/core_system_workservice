package sessionpolicy

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docalign"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"gopkg.in/yaml.v3"
)

type ruleSource map[string]*repository.Object

func (src ruleSource) Get(_ context.Context, k, s, n string) (*repository.Object, error) {
	if k != "RuleScheme" || n != docalign.Name {
		return nil, errors.New("bad key")
	}
	if o, ok := src[s]; ok {
		return o, nil
	}
	return nil, repository.ErrNotFound
}
func TestSystemDocumentRuleScope(t *testing.T) {
	src := ruleSource{}
	read := func(system string) DocumentPolicy {
		p, err := DocumentRules(t.Context(), src, system)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	save := func(scope string, spec Rule, rv int64) {
		raw, _ := yaml.Marshal(map[string]any{"kind": "RuleScheme", "metadata": map[string]string{"name": docalign.Name, "scope": scope}, "spec": spec})
		if err := Validator(src, "RuleScheme")(raw); err != nil {
			t.Fatal(err)
		}
		src[scope] = &repository.Object{Content: raw, ResourceVersion: rv}
	}
	p := read("alpha")
	if len(p.Rule.DocValidate.Types) != 11 || p.ProjectRevision != 0 || !slices.Equal(p.Rule.DocValidate.Rules, docalign.Rules) {
		t.Fatal(p)
	}
	save("global", p.Rule, 4)
	p.Rule.DocValidate.Types[6].Required = false
	save("alpha", p.Rule, 2)
	if a, b := read("alpha"), read("beta"); a.ProjectRevision != 2 || a.Revision != 2 || a.Rule.DocValidate.Types[6].Required || b.Revision != 4 || !b.Rule.DocValidate.Types[6].Required {
		t.Fatal(a, b)
	}
	save("alpha", Rule{DocValidate: &docalign.Scheme{Inherit: true}}, 3)
	if a := read("alpha"); a.ProjectRevision != 3 || a.Revision != 4 || !a.Rule.DocValidate.Types[6].Required {
		t.Fatal(a)
	}
	for _, bad := range []string{"global", "builtin", "a/b", "../other", ""} {
		if _, err := DocumentRules(t.Context(), src, bad); err == nil {
			t.Fatal(bad)
		}
	}
	raw := string(src["global"].Content)
	for _, pair := range [][2]string{{"goal.md", "../goal.md"}, {"goal.md", "design.md"}, {"boundary\n", "unknown\n"}, {"type: Goal", "type: Desc"}, {"related:", "bad: "}, {"type: Goal", "type: Other"}, {"docValidate:", "foo:"}} {
		v := strings.Replace(raw, pair[0], pair[1], 1)
		if v == raw || Validator(src, "RuleScheme")([]byte(v)) == nil {
			t.Error("bad policy accepted", pair)
		}
	}
	src["alpha"].Content = []byte("not a scheme")
	if _, err := DocumentRules(t.Context(), src, "alpha"); err == nil {
		t.Fatal("invalid project silently inherited")
	}
}

func TestDocumentRuleProseAndNamedFork(t *testing.T) {
	p, err := DocumentRules(t.Context(), nil, "alpha")
	if err != nil || p.Rule.DocValidate.Instructions == "" {
		t.Fatal(err, p)
	}
	p.Rule.DocValidate.Instructions = "退款按同一编号核账。\n保留示例。"
	spec := map[string]any{"kind": "RuleScheme", "metadata": map[string]string{"name": "refund", "scope": "alpha"}, "spec": p.Rule}
	raw, err := yaml.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	validate := Validator(nil, "RuleScheme")
	if err = validate(raw); err != nil {
		t.Fatal(err)
	}
	var r Rule
	if err = repository.DecodeObjectSpec(raw, &r); err != nil || r.DocValidate.Instructions != p.Rule.DocValidate.Instructions {
		t.Fatal(err, r)
	}
	if next, _ := DocumentRules(t.Context(), nil, "alpha"); next.Rule.DocValidate.Instructions == p.Rule.DocValidate.Instructions {
		t.Fatal("modified global rule")
	}
	for _, d := range []docalign.Scheme{{Inherit: true}, {Inherit: true, Instructions: "ignored"}, {Instructions: "no types"}} {
		spec["spec"] = Rule{DocValidate: &d}
		b, _ := yaml.Marshal(spec)
		if validate(b) == nil {
			t.Fatal("invalid template", d)
		}
	}
}
