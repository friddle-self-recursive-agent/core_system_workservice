package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apply"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

const translateScheme = `apiVersion: core/v1
kind: Scheme
metadata: {name: t}
spec:
  version: t
  kinds:
    - {kind: Scheme, builtin: true, storage: core/scheme.yaml}
    - {kind: ServiceDesc, builtin: true, storage: systems/<name>/system.yaml, spec: {}}
    - {kind: Workflow, builtin: true, storage: "global/workflows/<name>.yaml | systems/<s>/workflows/<name>.yaml", spec: {}}
`

func TestTranslateSystemImportsMaterializesWorkflowAndScope(t *testing.T) {
	sch, err := scheme.Load([]byte(translateScheme))
	if err != nil {
		t.Fatalf("scheme: %v", err)
	}
	dir := t.TempDir()
	repo, err := repository.NewGit(dir, sch, &repository.Options{})
	if err != nil {
		t.Fatalf("repo: %v", err)
	}
	defer repo.Close()
	engine := &apply.Engine{
		Sch: sch, Repo: repo, Perm: permission.NewLoadedSystem(), // #455：装载=内置 seed 在册（零值=全拒）
		Subject: permission.Subject{User: "cored:test", Roles: []string{permission.DefaultAdmin}},
	}
	// 安装清单：system.yaml（frontmatter + spec）
	sys := []byte("---\nname: retail\ndocType: ServiceDesc\nscope: retail\n---\nspec:\n  domains: [retail]\n  defaultWorkflows:\n    - {name: builtin-retail-core, tier: builtin-default}\n")
	if _, _, err := repo.Write(context.Background(), &repository.Object{
		Kind: "ServiceDesc", Scope: "retail", Name: "retail", Content: sys,
	}, "test", "install"); err != nil {
		t.Fatalf("写 ServiceDesc: %v", err)
	}
	// 安装模板
	inst := t.TempDir()
	wfDir := filepath.Join(inst, "examples", "workflows")
	if err := os.MkdirAll(wfDir, 0o755); err != nil {
		t.Fatal(err)
	}
	wf := []byte("apiVersion: core/v1\nkind: Workflow\nmetadata: {name: builtin-retail-core, scope: retail}\nspec: {}\n")
	if err := os.WriteFile(filepath.Join(wfDir, "builtin-retail-core.yaml"), wf, 0o644); err != nil {
		t.Fatal(err)
	}
	rep := translateSystemImports(context.Background(), repo, engine, sch, inst)
	if rep.Systems != 1 || rep.Workflows != 1 {
		t.Fatalf("翻译回执不符: %+v", rep)
	}
	if !sch.ScopeRegistered("retail") {
		t.Fatal("system 自带 scope 应注册进运行时注册表")
	}
	o, err := repo.Get(context.Background(), "Workflow", "retail", "builtin-retail-core")
	if err != nil || o == nil {
		t.Fatalf("defaultWorkflow 未物化: %v", err)
	}
	// 幂等：二次翻译不再写、不覆盖
	rep2 := translateSystemImports(context.Background(), repo, engine, sch, inst)
	if rep2.Workflows != 0 || len(rep2.Skipped) != 0 {
		t.Fatalf("二次翻译应幂等跳过: %+v", rep2)
	}
}

func TestTranslateSystemImportsSkipsWithoutTemplate(t *testing.T) {
	sch, _ := scheme.Load([]byte(translateScheme))
	dir := t.TempDir()
	repo, _ := repository.NewGit(dir, sch, &repository.Options{})
	defer repo.Close()
	engine := &apply.Engine{Sch: sch, Repo: repo, Perm: permission.NewLoadedSystem(), // #455
		Subject: permission.Subject{User: "cored:test", Roles: []string{permission.DefaultAdmin}}}
	sys := []byte("---\nname: no-tpl\ndocType: ServiceDesc\nscope: no-tpl\n---\nspec:\n  defaultWorkflows:\n    - {name: missing-wf}\n")
	_, _, _ = repo.Write(context.Background(), &repository.Object{Kind: "ServiceDesc", Scope: "no-tpl", Name: "no-tpl", Content: sys}, "test", "")
	rep := translateSystemImports(context.Background(), repo, engine, sch, t.TempDir())
	if rep.Workflows != 0 || len(rep.Skipped) == 0 {
		t.Fatalf("模板缺席应跳过并报告: %+v", rep)
	}
}

func TestTranslateSystemImportsSharedFacetsKeepStorageOwners(t *testing.T) {
	sch, err := scheme.Load([]byte(translateScheme + "  scopes: [{name: user, system: identity}, {name: retail, system: base}]\n"))
	if err != nil {
		t.Fatalf("scheme: %v", err)
	}
	dir := t.TempDir()
	repo, err := repository.NewGit(dir, sch, &repository.Options{})
	if err != nil {
		t.Fatalf("repo: %v", err)
	}
	defer repo.Close()
	engine := &apply.Engine{Sch: sch, Repo: repo, Perm: permission.NewLoadedSystem(), // #455
		Subject: permission.Subject{User: "cored:test", Roles: []string{permission.DefaultAdmin}}}
	for _, name := range []string{"a-retail", "b-retail"} {
		sys := []byte("---\nname: " + name + "\ndocType: ServiceDesc\nscope: " + name +
			"\n---\nspec:\n  domains: [retail-shared, devops, user]\n  scopeRef: retail\n")
		if _, _, err := repo.Write(context.Background(), &repository.Object{
			Kind: "ServiceDesc", Scope: name, Name: name, Content: sys,
		}, "test", "install"); err != nil {
			t.Fatalf("写 ServiceDesc %s: %v", name, err)
		}
	}
	rep := translateSystemImports(context.Background(), repo, engine, sch, t.TempDir())
	if rep.Scopes != 1 || len(rep.Skipped) != 0 {
		t.Fatalf("only retail-shared needs registration: %+v", rep)
	}
	if got, ok := sch.LookupScope("retail-shared"); !ok || got.System != "" {
		t.Fatalf("a participant claimed a shared domain: %+v", got)
	}
	for key, want := range map[string]string{"user": "identity", "retail": "base", "a-retail": "a-retail", "b-retail/main": "b-retail"} {
		if got, ok := sch.ScopeSystem(key); !ok || got != want {
			t.Fatalf("owner of %s: %q, want %q", key, got, want)
		}
	}
	if sch.ScopeRegistered("a-retail") || sch.ScopeRegistered("b-retail") {
		t.Fatal("storage keys must not register domains")
	}
	if rep := translateSystemImports(context.Background(), repo, engine, sch, ""); rep.Scopes != 0 || len(rep.Skipped) != 0 {
		t.Fatalf("reinstall should be idempotent: %+v", rep)
	}
}

func TestTranslateSystemImportsUniqueSharedWorkflow(t *testing.T) {
	sch, err := scheme.Load([]byte(translateScheme))
	if err != nil {
		t.Fatal(err)
	}
	sch.Spec.Runtime = map[string]any{"workflows": map[string]any{"installed": []any{"shared"}}}
	repo, err := repository.NewGit(t.TempDir(), sch, &repository.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	ctx := context.Background()
	put := func(k, s, n, b string) {
		t.Helper()
		_, _, err := repo.Write(ctx, &repository.Object{Kind: k, Scope: s, Name: n, Content: []byte("apiVersion: core/v1\nkind: " + k + "\nmetadata: {name: " + n + ", scope: " + s + "}\n" + b + "\n")}, "test", "install")
		if err != nil {
			t.Fatal(err)
		}
	}
	put("ServiceDesc", "demo", "demo", "spec: {defaultWorkflows: [{name: shared}, {name: missing}]}")
	put("Workflow", "other", "shared", "spec: {}")
	engine := &apply.Engine{Sch: sch, Repo: repo, Perm: permission.NewLoadedSystem()}
	rep := translateSystemImports(ctx, repo, engine, sch, "")
	if len(rep.Skipped) != 1 || !strings.Contains(rep.Skipped[0], "missing") || rep.Workflows != 0 {
		t.Fatal(rep)
	}
	put("Workflow", "third", "shared", "spec: {}")
	rep = translateSystemImports(ctx, repo, engine, sch, "")
	if len(rep.Skipped) != 2 || !strings.Contains(rep.Skipped[0], "不唯一") {
		t.Fatal(rep)
	}
}
