package main

import (
	"context"
	"os"
	"path/filepath"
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
		Sch: sch, Repo: repo, Perm: &permission.System{},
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
	engine := &apply.Engine{Sch: sch, Repo: repo, Perm: &permission.System{},
		Subject: permission.Subject{User: "cored:test", Roles: []string{permission.DefaultAdmin}}}
	sys := []byte("---\nname: no-tpl\ndocType: ServiceDesc\nscope: no-tpl\n---\nspec:\n  defaultWorkflows:\n    - {name: missing-wf}\n")
	_, _, _ = repo.Write(context.Background(), &repository.Object{Kind: "ServiceDesc", Scope: "no-tpl", Name: "no-tpl", Content: sys}, "test", "")
	rep := translateSystemImports(context.Background(), repo, engine, sch, t.TempDir())
	if rep.Workflows != 0 || len(rep.Skipped) == 0 {
		t.Fatalf("模板缺席应跳过并报告: %+v", rep)
	}
}
