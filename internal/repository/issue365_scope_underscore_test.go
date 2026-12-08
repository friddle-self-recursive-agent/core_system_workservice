// issue365_scope_underscore_test.go —— #365 验收：--design-repo 声明的既有仓名自带下划线
// （core_design / core_system_instance）。修复前 storage 模板的 scope 段命名规则只许小写中划线/点号，
// 报「repository: scope 与 storage 模板不相容: 段 "core_design" 不合命名规则（小写中划线）」，
// 致 DesignDoc/<repo>/<path> 正文拉取、apply 预检、SessionLog 引用三面全断。
// 本测试钉死：下划线段放行；存量中划线词形不回退；越界防护（大写/路径穿越/超层）不放宽。
package repository

import (
	"context"
	"path/filepath"
	"testing"
)

func TestScopeDirAcceptsUnderscoreRepoName(t *testing.T) {
	cases := []struct{ scope, want string }{
		{"core_design", "systems/core_design"},
		{"core_system_instance", "systems/core_system_instance"},
		{"core_design/my_instance", "systems/core_design/instances/my_instance"},
		{"developer-system", "systems/developer-system"}, // 存量中划线不回退
		{"builtin", "core"},
		{"global", "global"},
	}
	for _, c := range cases {
		got, err := scopeDir(c.scope)
		if err != nil {
			t.Fatalf("scopeDir(%q) 应放行，得 %v", c.scope, err)
		}
		if got != c.want {
			t.Fatalf("scopeDir(%q)=%q，要 %q", c.scope, got, c.want)
		}
	}
}

func TestConcretePathUnderscoreScope(t *testing.T) {
	r := newRepo(t)
	k, err := mustScheme(t).Lookup("ServiceInstance")
	if err != nil {
		t.Fatal(err)
	}
	got, err := r.concretePath(k, "core_design", "my_instance")
	if err != nil {
		t.Fatalf("concretePath(core_design, my_instance) 应放行: %v", err)
	}
	want := filepath.Join(r.root, "systems", "core_design", "instances", "my_instance", "instance.yaml")
	if got != want {
		t.Fatalf("concretePath=%q，要 %q", got, want)
	}
}

func TestNameSegStillRejectsUnsafe(t *testing.T) {
	for _, bad := range []string{
		"Bad_Name",     // 大写仍拒（与 lint/写面同闸）
		"../escape",    // 路径穿越仍拒
		"a/b/c",        // 段内斜杠仍拒
		"-leading",     // 首尾非字母数字仍拒
		"trailing-",    // 同上
		"core_design/", // 尾斜杠仍拒
	} {
		if nameSeg.MatchString(bad) {
			t.Fatalf("nameSeg 不应放行 %q", bad)
		}
	}
	if _, err := scopeDir("../escape"); err == nil {
		t.Fatal("scopeDir 不应放行路径穿越")
	}
	if _, err := scopeDir("a/b/c"); err == nil {
		t.Fatal("scopeDir 不应放行超两层")
	}
}

// 对象名含下划线（scope=global）走完整写→读闭环，证明放宽的是寻址闸门而非只改正则。
func TestObjectNameUnderscoreRoundTrip(t *testing.T) {
	r := newRepo(t)
	ctx := context.Background()
	name := "core_design"
	if _, _, err := r.Write(ctx, &Object{Kind: "Agent", Name: name, Scope: "global",
		Content: agentYAML(name, "")}, "human:friddle", "issue-365"); err != nil {
		t.Fatalf("Write 下划线对象名: %v", err)
	}
	obj, err := r.Get(ctx, "Agent", "global", name)
	if err != nil {
		t.Fatalf("Get 下划线对象名: %v", err)
	}
	if obj.Name != name {
		t.Fatalf("回读对象名=%q，要 %q", obj.Name, name)
	}
}
